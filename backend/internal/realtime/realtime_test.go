// FILE OVERVIEW
// These tests prove that live alert delivery works end to end. They start a
// real (temporary) web server with a Hub, connect to it with real WebSocket
// clients, and check that: a message reaches every browser of the right
// account, a browser that hangs up is forgotten, a browser that is too slow
// is cut off without stalling the server, one account never receives
// another account's alerts, browsers from unapproved websites are refused,
// and the dispatcher produces JSON in exactly the format the frontend
// expects.

package realtime

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/gorilla/websocket"
)

// discardLogger throws log output away so test runs stay quiet.
var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// allowAll is an origin check that accepts every website.
func allowAll(string) bool { return true }

// startHub launches a temporary web server whose only page is the hub, with
// every connection pretending to be logged in as user 1. It returns the hub
// and the ws:// address to connect to, and tears everything down afterwards.
func startHub(t *testing.T, allow func(string) bool) (*Hub, string) {
	t.Helper()
	hub := NewHub(allow, discardLogger)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeHTTP(w, r.WithContext(auth.WithUserID(r.Context(), 1)))
	}))
	t.Cleanup(func() {
		hub.Close()
		server.Close()
	})
	return hub, "ws" + strings.TrimPrefix(server.URL, "http")
}

// dial opens a WebSocket connection to the test server and closes it when the
// test finishes.
func dial(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// waitForClients waits (up to two seconds) until the hub reports the expected
// number of connected browsers, because connections register asynchronously.
func waitForClients(t *testing.T, hub *Hub, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for hub.ClientCount() != want {
		if time.Now().After(deadline) {
			t.Fatalf("client count = %d, want %d", hub.ClientCount(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestBroadcastReachesAllClients checks that when two browsers of the same
// account are connected, one broadcast arrives at both of them unchanged.
func TestBroadcastReachesAllClients(t *testing.T) {
	hub, url := startHub(t, allowAll)
	first, second := dial(t, url), dial(t, url)
	waitForClients(t, hub, 2)

	hub.BroadcastToUser(1, []byte(`{"event_id":"evt_1"}`))

	// Each browser must receive exactly the message that was sent.
	for _, conn := range []*websocket.Conn{first, second} {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, message, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if string(message) != `{"event_id":"evt_1"}` {
			t.Fatalf("unexpected message %s", message)
		}
	}
}

// TestDisconnectedClientIsRemoved checks that when a browser hangs up, the hub
// notices and stops counting it.
func TestDisconnectedClientIsRemoved(t *testing.T) {
	hub, url := startHub(t, allowAll)
	conn := dial(t, url)
	waitForClients(t, hub, 1)

	conn.Close()

	waitForClients(t, hub, 0)
}

// TestSlowClientIsDroppedWithoutBlocking checks that a browser whose mailbox
// holds only one message is disconnected when a second message arrives
// before the first was read, and that the broadcast call itself never hangs.
func TestSlowClientIsDroppedWithoutBlocking(t *testing.T) {
	hub := NewHub(allowAll, discardLogger)
	slow := &client{send: make(chan []byte, 1), userID: 1}
	if !hub.add(slow) {
		t.Fatal("add failed")
	}

	hub.BroadcastToUser(1, []byte("fills the buffer"))
	hub.BroadcastToUser(1, []byte("overflows the buffer"))

	if hub.ClientCount() != 0 {
		t.Fatal("slow client should have been removed")
	}
}

// TestBroadcastIsScopedToAuthenticatedUser checks privacy: a message for
// account 1 lands in account 1's mailbox and never in account 2's.
func TestBroadcastIsScopedToAuthenticatedUser(t *testing.T) {
	hub := NewHub(allowAll, discardLogger)
	first := &client{send: make(chan []byte, 1), userID: 1}
	second := &client{send: make(chan []byte, 1), userID: 2}
	hub.add(first)
	hub.add(second)

	hub.BroadcastToUser(1, []byte("private"))

	// Account 1 got the message.
	if got := string(<-first.send); got != "private" {
		t.Fatalf("first user message = %q", got)
	}
	// Account 2's mailbox must still be empty.
	select {
	case got := <-second.send:
		t.Fatalf("message leaked to another user: %q", got)
	default:
	}
	hub.Close()
}

// TestDisallowedOriginIsRejected checks that a browser from a website not on
// the allowed list is turned away with a 403 Forbidden before any
// connection is established.
func TestDisallowedOriginIsRejected(t *testing.T) {
	_, url := startHub(t, func(string) bool { return false })

	_, response, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {"https://evil.example"}})
	if err == nil {
		t.Fatal("expected the handshake to fail")
	}
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.StatusCode)
	}
}

// recordingBroadcaster is a stand-in for the Hub that simply captures every
// message it is asked to send, so the test can inspect it.
type recordingBroadcaster chan []byte

// BroadcastToUser records the message instead of delivering it.
func (r recordingBroadcaster) BroadcastToUser(_ int64, message []byte) { r <- message }

// TestDispatcherEncodesContractFormat checks that an alert pushed through the
// dispatcher comes out as JSON with the exact field names the frontend and
// the assessment contract expect (event_id, timestamp in UTC, vehicle_number,
// geofence_name, latitude and so on).
func TestDispatcherEncodesContractFormat(t *testing.T) {
	sink := make(recordingBroadcaster, 1)
	dispatcher := NewDispatcher(sink, discardLogger)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go dispatcher.Run(ctx)

	// Publish one fully populated alert.
	dispatcher.Publish([]model.AlertMessage{{
		UserID:    1,
		EventID:   "evt_999",
		EventType: model.EventEntry,
		Timestamp: time.Date(2025, 1, 15, 10, 35, 0, 0, time.UTC),
		Vehicle:   model.AlertVehicle{ID: "veh_456", Number: "KA-01-AB-1234", DriverName: "John Doe"},
		Geofence:  model.GeofenceRef{ID: "geo_123", Name: "Downtown", Category: "delivery_zone"},
		Location:  model.AlertLocation{Latitude: 37.7849, Longitude: -122.4194},
	}})

	// Wait for the background worker to deliver it, then check the JSON.
	select {
	case encoded := <-sink:
		var got map[string]any
		if err := json.Unmarshal(encoded, &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got["event_id"] != "evt_999" || got["timestamp"] != "2025-01-15T10:35:00Z" {
			t.Fatalf("unexpected top-level fields: %s", encoded)
		}
		if got["vehicle"].(map[string]any)["vehicle_number"] != "KA-01-AB-1234" {
			t.Fatalf("unexpected vehicle: %s", encoded)
		}
		if got["geofence"].(map[string]any)["geofence_name"] != "Downtown" {
			t.Fatalf("unexpected geofence: %s", encoded)
		}
		if got["location"].(map[string]any)["latitude"] != 37.7849 {
			t.Fatalf("unexpected location: %s", encoded)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("alert was not delivered")
	}
}
