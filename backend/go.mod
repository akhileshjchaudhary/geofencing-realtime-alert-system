// FILE OVERVIEW
// This is the backend's "ingredients list". It names the project (the module),
// the version of the Go language it is written for, and every external library
// it relies on, each pinned to an exact version so that every build uses the
// same code. The companion file go.sum stores a fingerprint (checksum) of each
// library so a tampered download would be detected. go.sum cannot hold comments.

// The unique name of this project. Other code imports packages using this prefix.
module github.com/akhilesh/geofence-tracker/backend

// The minimum Go language version needed to compile this project.
go 1.26.0

// Libraries this project uses directly.
require (
	github.com/golang-jwt/jwt/v5 v5.3.1    // creates and checks JWT login tokens
	github.com/gorilla/websocket v1.5.3    // WebSocket connections for live alerts
	github.com/jackc/pgx/v5 v5.12.0        // PostgreSQL database driver
	golang.org/x/crypto v0.58.0            // bcrypt password hashing
	golang.org/x/time v0.16.0              // token-bucket rate limiter
)

// Libraries pulled in only because the ones above need them ("indirect").
require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)
