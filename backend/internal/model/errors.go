// FILE OVERVIEW
// This file defines the "polite" errors the server is allowed to show to the
// people using the API. Most errors inside a program are technical and could
// leak private details, so they are kept hidden. The errors defined here are
// different: each has a kind (such as "not found" or "invalid input") and a
// message written for the user. The web layer turns the kind into the right
// HTTP status code (404, 400, 409 and so on) and sends the message back.

package model

import "fmt"

// ErrorKind classifies failures the client can act on.
// Think of it as a category label on an error: the category decides which
// HTTP status code the user sees.
type ErrorKind int

const (
	// KindValidation means the request contained bad or missing data (HTTP 400).
	KindValidation ErrorKind = iota + 1
	// KindNotFound means the requested record does not exist (HTTP 404).
	KindNotFound
	// KindConflict means the request clashes with existing data, for example a
	// duplicate vehicle number (HTTP 409).
	KindConflict
	// KindTooLarge means the request body was bigger than allowed (HTTP 413).
	KindTooLarge
	// KindRateLimited means the caller sent requests too quickly (HTTP 429).
	KindRateLimited
	// KindUnauthorized means the caller is not logged in or not allowed (HTTP 401).
	KindUnauthorized
)

// Error is a failure whose Message is safe to show to API clients. Any other
// error type is treated as internal and never exposed.
type Error struct {
	// Kind is the category of the failure; see the Kind constants above.
	Kind ErrorKind
	// Message is the short human-readable explanation sent to the client.
	Message string
	// Details optionally lists several specific problems, for example every
	// field in a form that was filled in wrongly.
	Details []string
}

// Error returns the message so this type can be used wherever Go expects an
// ordinary error value.
func (e *Error) Error() string { return e.Message }

// Invalid reports request validation problems.
// Each entry in problems describes one thing wrong with the request.
func Invalid(problems ...string) *Error {
	return &Error{Kind: KindValidation, Message: "request validation failed", Details: problems}
}

// NotFound reports that a named resource does not exist.
// The message reads like: vehicle "veh_123" not found.
func NotFound(resource, id string) *Error {
	return &Error{Kind: KindNotFound, Message: fmt.Sprintf("%s %q not found", resource, id)}
}

// Conflict reports that the request collides with existing data.
func Conflict(message string) *Error {
	return &Error{Kind: KindConflict, Message: message}
}
