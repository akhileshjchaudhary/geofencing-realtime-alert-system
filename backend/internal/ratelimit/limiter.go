// FILE OVERVIEW
// This file stops any one vehicle from flooding the server with location
// reports. It uses a "token bucket": imagine each vehicle has a small bucket
// of tokens, every report spends one token, and tokens drip back into the
// bucket at a steady rate. A vehicle can send a quick burst (the bucket
// size) but then must slow down to the drip rate. Each vehicle gets its own
// bucket, and buckets that have been unused for a while are thrown away so
// memory does not grow forever.

// Package ratelimit provides an in-memory token bucket per key.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// idleTTL is how long a bucket may go unused before it is forgotten.
const idleTTL = 5 * time.Minute

// entry is one bucket together with the last time it was used.
type entry struct {
	// bucket does the actual counting of tokens for one key.
	bucket *rate.Limiter
	// lastSeen is when this key last made a request; used to expire idle keys.
	lastSeen time.Time
}

// Limiter applies a separate token bucket to each key and forgets keys that
// have been idle for a while. A nil Limiter allows everything.
// The key is any text that identifies the caller, such as "user:vehicle".
type Limiter struct {
	// mu is a mutex: a lock that lets only one request touch the map at a time,
	// because many requests may arrive at once on different CPU cores.
	mu sync.Mutex
	// limit is the steady drip rate (tokens per second).
	limit rate.Limit
	// burst is the bucket size: how many requests may arrive at once.
	burst int
	// entries holds one bucket per key.
	entries map[string]*entry
	// lastSweep is when idle keys were last cleaned out.
	lastSweep time.Time
}

// New returns a Limiter, or nil when perSecond is not positive.
// Returning nil is how "rate limiting switched off" is represented.
func New(perSecond float64, burst int) *Limiter {
	if perSecond <= 0 {
		return nil
	}
	return &Limiter{
		limit:     rate.Limit(perSecond),
		burst:     burst,
		entries:   make(map[string]*entry),
		lastSweep: time.Now(),
	}
}

// Allow reports whether a request for key may proceed now.
// A nil Limiter always says yes.
func (l *Limiter) Allow(key string) bool {
	if l == nil {
		return true
	}
	return l.allowAt(key, time.Now())
}

// allowAt is Allow with the clock passed in, so tests can pretend time has
// moved without actually waiting.
func (l *Limiter) allowAt(key string, now time.Time) bool {
	// Take the lock so two requests cannot change the map at the same moment.
	l.mu.Lock()
	defer l.mu.Unlock()

	// Every few minutes, throw away buckets nobody has used recently.
	if now.Sub(l.lastSweep) > idleTTL {
		for k, e := range l.entries {
			if now.Sub(e.lastSeen) > idleTTL {
				delete(l.entries, k)
			}
		}
		l.lastSweep = now
	}

	// Find this key's bucket, creating a full one on first sight.
	e, ok := l.entries[key]
	if !ok {
		e = &entry{bucket: rate.NewLimiter(l.limit, l.burst)}
		l.entries[key] = e
	}
	e.lastSeen = now
	// Try to spend one token; false means the bucket is empty right now.
	return e.bucket.AllowN(now, 1)
}
