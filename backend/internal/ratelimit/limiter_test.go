// FILE OVERVIEW
// These tests prove that the token-bucket limiter (limiter.go) behaves as
// promised: a short burst is allowed, the next request is refused, every key
// has its own bucket, buckets refill as time passes, idle buckets are
// forgotten, and a switched-off limiter lets everything through. The tests
// pass in fake clock values so they run instantly instead of sleeping.

package ratelimit

import (
	"testing"
	"time"
)

// TestLimiterEnforcesBurstPerKeyAndRefills checks a limiter set to one request
// per second with a burst of two: the first two requests for key "a" pass,
// the third is refused, key "b" is unaffected, and one second later "a" is
// allowed again because a token has dripped back in.
func TestLimiterEnforcesBurstPerKeyAndRefills(t *testing.T) {
	limiter := New(1, 2)
	now := time.Now()

	// Two requests fit inside the burst of two.
	if !limiter.allowAt("a", now) || !limiter.allowAt("a", now) {
		t.Fatal("requests within the burst should be allowed")
	}
	// A third request at the same instant finds the bucket empty.
	if limiter.allowAt("a", now) {
		t.Fatal("request beyond the burst should be rejected")
	}
	// A different key has a separate, still full, bucket.
	if !limiter.allowAt("b", now) {
		t.Fatal("a different key must have its own bucket")
	}
	// After one second, one token has refilled for key "a".
	if !limiter.allowAt("a", now.Add(time.Second)) {
		t.Fatal("bucket should refill over time")
	}
}

// TestLimiterForgetsIdleKeys checks that a key not seen for longer than the
// idle limit is removed from memory the next time any request arrives.
func TestLimiterForgetsIdleKeys(t *testing.T) {
	limiter := New(1, 1)
	now := time.Now()
	limiter.allowAt("idle", now)

	// A request well after the idle limit triggers the cleanup sweep.
	limiter.allowAt("active", now.Add(idleTTL+time.Minute))

	if _, ok := limiter.entries["idle"]; ok {
		t.Fatal("idle key should have been evicted")
	}
}

// TestNilLimiterAllowsEverything checks that asking for a rate of zero
// produces a nil limiter, and that a nil limiter never refuses a request.
func TestNilLimiterAllowsEverything(t *testing.T) {
	limiter := New(0, 0)
	if limiter != nil {
		t.Fatal("a non-positive rate should disable limiting")
	}
	if !limiter.Allow("anything") {
		t.Fatal("nil limiter should allow requests")
	}
}
