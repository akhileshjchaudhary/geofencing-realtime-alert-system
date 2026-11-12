// FILE OVERVIEW
// This file keeps track of every browser that is watching for live alerts
// and pushes alert messages to them the instant they happen. It uses
// WebSockets: unlike a normal web request where the browser asks and the
// server answers once, a WebSocket is an open phone line that stays
// connected so the server can speak whenever it wants. The Hub is the
// switchboard: it accepts new callers, remembers who is on the line and
// which account they belong to, sends each alert only to that account's
// browsers, sends regular "are you still there?" pings, and hangs up on
// callers that have gone away or are too slow to keep up.

// Package realtime delivers geofence alerts to connected WebSocket clients.
package realtime

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/gorilla/websocket"
)

const (
	// writeWait is how long a single send may take before the client is
	// considered dead.
	writeWait = 10 * time.Second
	// pongWait is how long the server waits for a "pong" reply to its ping
	// before deciding the connection is gone.
	pongWait = 60 * time.Second
	// pingInterval is how often the server sends a "still there?" ping.
	pingInterval = 50 * time.Second // must be shorter than pongWait
	// maxClientMessage caps how much a browser may send us; clients are only
	// listeners, so anything large is suspicious.
	maxClientMessage = 512
	// clientBuffer is how many unsent alerts may pile up for one browser
	// before it is judged too slow and disconnected.
	clientBuffer = 64
)

// client is one connected browser.
type client struct {
	// conn is the open WebSocket line to the browser.
	conn *websocket.Conn
	// send is the outgoing mailbox: messages queued for this browser.
	send chan []byte
	// userID is the account the browser proved it belongs to when connecting.
	userID int64
}

// Hub tracks connected clients and fans messages out to them.
type Hub struct {
	// upgrader turns an ordinary web request into a WebSocket connection.
	upgrader websocket.Upgrader
	// logger records warnings such as failed handshakes.
	logger *slog.Logger

	// mu is a mutex guarding the fields below, because connections come and
	// go on many background tasks at the same time.
	mu sync.Mutex
	// clients is the set of currently connected browsers.
	clients map[*client]struct{}
	// closed becomes true during shutdown so no new browsers are accepted.
	closed bool
}

// NewHub returns a Hub. allowOrigin decides which browser origins may connect.
func NewHub(allowOrigin func(origin string) bool, logger *slog.Logger) *Hub {
	return &Hub{
		upgrader: websocket.Upgrader{
			// "fenceline" is the name of our message protocol; the browser asks
			// for it during the handshake.
			Subprotocols: []string{"fenceline"},
			// Browsers state which website opened the connection; only
			// websites on the allowed list may connect.
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				return origin == "" || allowOrigin(origin) // non-browser clients send no Origin
			},
		},
		logger:  logger,
		clients: make(map[*client]struct{}),
	}
}

// ServeHTTP upgrades the request and registers the new client.
// It runs once for each browser that opens the /ws/alerts connection.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The authentication middleware has already checked the token; refuse
	// anyone it did not identify.
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "a valid access token is required", http.StatusUnauthorized)
		return
	}
	// Switch the connection from plain HTTP to a WebSocket.
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Warn("websocket upgrade failed", "error", err)
		return // Upgrade has already written the HTTP error
	}

	// Register the browser, then start two background tasks: one that writes
	// alerts and pings to it, and one that listens for it hanging up.
	c := &client{conn: conn, send: make(chan []byte, clientBuffer), userID: userID}
	if !h.add(c) {
		conn.Close()
		return
	}
	go c.writeLoop()
	go h.readLoop(c)
}

// BroadcastToUser queues a message only for clients authenticated as that user.
// Other accounts' browsers never see it.
func (h *Hub) BroadcastToUser(userID int64, message []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.userID != userID {
			continue
		}
		// Drop the message into the browser's mailbox. If the mailbox is full
		// the browser is not keeping up, so disconnect it rather than let it
		// hold up alerts for everyone else.
		select {
		case c.send <- message:
		default:
			h.logger.Warn("disconnecting slow websocket client")
			h.removeLocked(c)
		}
	}
}

// ClientCount returns the number of connected clients.
func (h *Hub) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// Close disconnects every client and refuses new ones.
// It is called when the server shuts down.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.clients {
		h.removeLocked(c)
	}
}

// add registers a client, or returns false if the hub is already shutting down.
func (h *Hub) add(c *client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.clients[c] = struct{}{}
	return true
}

// remove unregisters a client, taking the lock first.
func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeLocked(c)
}

// removeLocked closes the client's send channel, which tells writeLoop to
// finish. The map lookup guarantees the channel is closed only once.
// The caller must already hold the lock.
func (h *Hub) removeLocked(c *client) {
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
}

// readLoop exists to process control frames and notice disconnects; clients
// have nothing to say over this connection.
// It runs as a background task for the life of one connection. Reading is
// still necessary because that is how the library handles pong replies and
// detects that the browser has closed the line.
func (h *Hub) readLoop(c *client) {
	// Whatever happens, unregister the client when this loop ends.
	defer h.remove(c)

	// Refuse oversized messages and give up if no pong arrives in time.
	c.conn.SetReadLimit(maxClientMessage)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	// Each pong reply pushes the deadline forward, keeping the line alive.
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	// Keep reading until an error (disconnect or timeout) ends the loop.
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

// writeLoop sends queued alerts to one browser and pings it regularly.
// It is the only task that writes to the connection, which keeps writes
// orderly. It ends when the mailbox is closed or a write fails.
func (c *client) writeLoop() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	defer c.conn.Close() // also ends readLoop

	for {
		select {
		case message, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			// A closed mailbox means the hub removed us: say goodbye politely.
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""))
				return
			}
			// Send the alert as a text message.
			if err := c.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			// Time for the periodic "still there?" ping.
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
