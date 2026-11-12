// FILE OVERVIEW
// This file is the "post room" for live alerts. When a vehicle crosses a
// fence, the request that noticed it should finish quickly and not wait
// while the alert is sent to every open browser. So the request simply drops
// the alert into a queue (Publish) and moves on. A separate background worker
// (Run) takes alerts out of the queue one at a time, converts them to JSON
// text, and hands them to the hub to deliver. If the queue ever fills up, the
// live notification is dropped, but nothing is lost: the alert has already
// been saved in the database and will appear in the alert history.

package realtime

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

// queueCapacity is how many alerts can wait in the queue before new ones are
// dropped. A thousand is far more than the hub needs for normal traffic.
const queueCapacity = 1024

// Broadcaster sends an encoded message to all connected clients.
// It is an interface, meaning "anything that can do this job"; the real
// implementation is the Hub, and tests substitute a simple recorder.
type Broadcaster interface {
	BroadcastToUser(userID int64, message []byte)
}

// Dispatcher moves alert delivery off the request path: Publish only enqueues,
// and a background goroutine does the encoding and fan-out.
// A goroutine is a lightweight background task that runs alongside the rest
// of the program.
type Dispatcher struct {
	// broadcaster is where finished messages are handed for delivery.
	broadcaster Broadcaster
	// queue is a channel: a pipe that one side pushes alerts into and the
	// background worker pulls them out of, in order.
	queue chan model.AlertMessage
	// logger records problems such as a full queue.
	logger *slog.Logger
}

// NewDispatcher returns a Dispatcher; call Run to start delivering.
func NewDispatcher(broadcaster Broadcaster, logger *slog.Logger) *Dispatcher {
	return &Dispatcher{
		broadcaster: broadcaster,
		queue:       make(chan model.AlertMessage, queueCapacity),
		logger:      logger,
	}
}

// Publish enqueues alerts without blocking. If the queue is full the live
// notification is dropped; the alert itself is already in the database.
func (d *Dispatcher) Publish(alerts []model.AlertMessage) {
	for _, alert := range alerts {
		// Try to push the alert into the pipe; if there is no room, log and
		// carry on rather than making the caller wait.
		select {
		case d.queue <- alert:
		default:
			d.logger.Error("alert queue full, dropping live notification", "event_id", alert.EventID)
		}
	}
}

// Run delivers queued alerts until ctx is cancelled.
// The context (ctx) is the server's "we are shutting down" signal; when it
// fires, the loop stops.
func (d *Dispatcher) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case alert := <-d.queue:
			// Turn the alert into JSON text, the format browsers understand.
			encoded, err := json.Marshal(alert)
			if err != nil {
				d.logger.Error("encode alert", "event_id", alert.EventID, "error", err)
				continue
			}
			// Deliver only to browsers logged in as the alert's owner.
			d.broadcaster.BroadcastToUser(alert.UserID, encoded)
		}
	}
}
