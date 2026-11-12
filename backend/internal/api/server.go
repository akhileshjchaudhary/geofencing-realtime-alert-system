// FILE OVERVIEW
// This file is the "front desk" of the web API. It lists every web address
// (route) the server answers, such as POST /vehicles or GET /health, and says
// which piece of code handles each one. It also contains the shared plumbing
// that every answer goes through: measuring how long the request took (the
// time_ns value), turning the answer into JSON text, and converting internal
// errors into the right HTTP status code (200 means OK, 400 means the request
// was wrong, 401 means not logged in, 404 means not found, 500 means the
// server itself failed).

// Package api implements the HTTP interface: it receives web requests, checks
// them, asks the data store to do the work, and sends back JSON answers.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/akhilesh/geofence-tracker/backend/internal/config"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/akhilesh/geofence-tracker/backend/internal/ratelimit"
)

const (
	// maxRequestBytes is the largest request body the server will read. Bigger
	// bodies are rejected so a client cannot exhaust memory by sending junk.
	maxRequestBytes = 1 << 20 // 1 MiB

	// sqlStateInvalidText is PostgreSQL's error for text it cannot store: a
	// NUL character or invalid UTF-8.
	sqlStateInvalidText = "22021"
)

// Store is the persistence the API depends on. It is a list of the database
// operations the API needs (create a user, list geofences, save a location,
// and so on). Any type that provides all of these methods can be plugged in,
// which is how the tests swap the real PostgreSQL store for a fake one.
type Store interface {
	// Ping checks that the database is reachable; used by the health check.
	Ping(ctx context.Context) error
	// CreateUser stores a new account with an already-hashed password.
	CreateUser(ctx context.Context, email, passwordHash string) (model.User, error)
	// UserByEmail looks up an account; the bool reports whether it exists.
	UserByEmail(ctx context.Context, email string) (model.User, bool, error)
	// CreateRefreshSession records a new long-lived login session.
	CreateRefreshSession(ctx context.Context, userID int64, tokenHash, familyID []byte, expiresAt, familyExpiresAt time.Time) error
	// RotateRefreshSession swaps a used refresh token for a fresh one.
	RotateRefreshSession(ctx context.Context, oldHash, newHash []byte, now, expiresAt time.Time) (model.User, error)
	// RevokeRefreshSession ends a login session (log out).
	RevokeRefreshSession(ctx context.Context, tokenHash []byte, now time.Time) error
	// CreateGeofence saves a new map area.
	CreateGeofence(ctx context.Context, input model.NewGeofence) (model.Geofence, error)
	// ListGeofences returns the caller's geofences, optionally by category and page.
	ListGeofences(ctx context.Context, userID int64, category string, page model.Page) ([]model.Geofence, int, error)
	// CreateVehicle saves a new vehicle record.
	CreateVehicle(ctx context.Context, input model.NewVehicle) (model.Vehicle, error)
	// ListVehicles returns the caller's vehicles, optionally one page at a time.
	ListVehicles(ctx context.Context, userID int64, page model.Page) ([]model.Vehicle, int, error)
	// ApplyLocation saves a GPS report and works out any geofence entries or exits.
	ApplyLocation(ctx context.Context, update model.LocationUpdate) (model.LocationResult, error)
	// VehicleStatus returns where a vehicle is now and which geofences it is inside.
	VehicleStatus(ctx context.Context, userID int64, vehicleID string) (model.VehicleStatus, error)
	// CreateAlertRule saves a rule such as "tell me when vehicle X enters zone Y".
	CreateAlertRule(ctx context.Context, input model.NewAlertRule) (model.AlertRule, error)
	// ListAlertRules returns the caller's alert rules matching a filter.
	ListAlertRules(ctx context.Context, filter model.AlertRuleFilter, page model.Page) ([]model.AlertRule, int, error)
	// SetAlertRuleStatus switches a rule between active and inactive.
	SetAlertRuleStatus(ctx context.Context, userID int64, id, status string) (model.AlertRule, error)
	// DeleteAlertRule removes a rule permanently.
	DeleteAlertRule(ctx context.Context, userID int64, id string) error
	// ListViolations returns past entry/exit events matching a filter.
	ListViolations(ctx context.Context, filter model.ViolationFilter) ([]model.Violation, int, error)
}

// AlertPublisher hands alerts to the realtime system without blocking. The API
// calls Publish and moves on immediately; delivering the alerts to connected
// browsers happens in the background.
type AlertPublisher interface {
	// Publish queues alerts for delivery to live WebSocket clients.
	Publish(alerts []model.AlertMessage)
}

// Options configures optional server behaviour. It is filled in by main.go
// from the environment settings.
type Options struct {
	// AllowedOrigins lists the website addresses allowed to call this API
	// from a browser (the CORS rules).
	AllowedOrigins config.Origins
	// JWTSecret is the secret key used to sign and verify access tokens. A JWT
	// (JSON Web Token) is a tamper-proof "pass" the browser shows on each request.
	JWTSecret []byte
	// LocationLimiter throttles how often one vehicle may report its position.
	LocationLimiter *ratelimit.Limiter
	// SharedUserID, when non-zero, is the account that requests without an
	// access token act as. Zero means every request needs a valid token.
	SharedUserID int64
	// Logger receives diagnostic messages.
	Logger *slog.Logger
}

// server holds everything the request handlers need. One instance is built at
// start-up and shared by every request.
type server struct {
	store        Store              // the database layer
	alerts       AlertPublisher     // hands new alerts to the live-delivery system
	jwtSecret    []byte             // key for checking access tokens
	origins      config.Origins     // which websites may call the API
	limiter      *ratelimit.Limiter // per-vehicle location rate limit
	sharedUserID int64              // non-zero when logins are optional
	logger       *slog.Logger       // diagnostic output
	now          func() time.Time   // the clock; replaceable in tests
}

// NewHandler builds the complete HTTP handler. alertSocket serves /ws/alerts.
// The result is the single object the web server hands every incoming request
// to. Each route below pairs a method and path (for example "POST /vehicles")
// with the function that handles it. Unknown paths fall through to
// routeNotFound. Finally the whole router is wrapped in layers ("middleware")
// that run on every request: crash recovery, request logging, browser
// cross-origin (CORS) rules, and the login check.
func NewHandler(store Store, alerts AlertPublisher, alertSocket http.Handler, opts Options) http.Handler {
	s := &server{
		store:        store,
		alerts:       alerts,
		jwtSecret:    opts.JWTSecret,
		origins:      opts.AllowedOrigins,
		limiter:      opts.LocationLimiter,
		sharedUserID: opts.SharedUserID,
		logger:       opts.Logger,
		now:          time.Now,
	}

	// The route table: which code answers which address.
	mux := http.NewServeMux()
	mux.Handle("POST /auth/register", s.endpoint(s.register))
	mux.Handle("POST /auth/login", s.endpoint(s.login))
	mux.Handle("POST /auth/refresh", s.endpoint(s.refresh))
	mux.Handle("POST /auth/logout", s.endpoint(s.logout))
	mux.Handle("POST /geofences", s.endpoint(s.createGeofence))
	mux.Handle("GET /geofences", s.endpoint(s.listGeofences))
	mux.Handle("POST /vehicles", s.endpoint(s.createVehicle))
	mux.Handle("GET /vehicles", s.endpoint(s.listVehicles))
	mux.Handle("POST /vehicles/location", s.endpoint(s.updateLocation))
	mux.Handle("GET /vehicles/location/{vehicle_id}", s.endpoint(s.vehicleLocation))
	mux.Handle("POST /alerts/configure", s.endpoint(s.configureAlert))
	mux.Handle("GET /alerts", s.endpoint(s.listAlerts))
	mux.Handle("PATCH /alerts/{alert_id}", s.endpoint(s.updateAlert))
	mux.Handle("DELETE /alerts/{alert_id}", s.endpoint(s.deleteAlert))
	mux.Handle("GET /violations/history", s.endpoint(s.violationHistory))
	mux.Handle("GET /health", s.endpoint(s.health))
	mux.Handle("GET /ws/alerts", alertSocket)
	mux.Handle("/", s.endpoint(routeNotFound))

	// Wrap the router in the middleware layers. The outermost layer runs first:
	// recoverPanics -> logRequests -> cors -> requireJWT -> the route table.
	return s.recoverPanics(s.logRequests(cors(opts.AllowedOrigins, s.requireJWT(opts.JWTSecret, mux))))
}

// authenticatedUserID reads the logged-in account number that the login
// middleware attached to the request. If none is there, the caller is not
// logged in and a 401 Unauthorized error is returned.
func authenticatedUserID(r *http.Request) (int64, error) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		return 0, &model.Error{Kind: model.KindUnauthorized, Message: "a valid access token is required"}
	}
	return userID, nil
}

// timing is embedded last in every response body so that time_ns is included.
// time_ns is how long the server took to handle the request, in nanoseconds
// (billionths of a second), sent as text so very large numbers are never
// rounded by JavaScript.
type timing struct {
	TimeNS string `json:"time_ns"`
}

// setElapsed fills in time_ns from a measured duration.
func (t *timing) setElapsed(elapsed time.Duration) {
	t.TimeNS = strconv.FormatInt(elapsed.Nanoseconds(), 10)
}

// responseBody is any body carrying the execution time. Every response struct
// in this package embeds timing, so they all satisfy this interface.
type responseBody interface {
	setElapsed(time.Duration)
}

// errorResponse is the JSON shape of every failed request: a short message and,
// for validation failures, a list of specific problems.
type errorResponse struct {
	Error   string   `json:"error"`
	Details []string `json:"details,omitempty"`
	timing
}

// handlerFunc computes a response; endpoint measures it and writes it out.
// Each handler returns the HTTP status, the response body, and an error. When
// the error is non-nil, the status and body are ignored and the error is
// translated into the right status code and message.
type handlerFunc func(r *http.Request) (int, responseBody, error)

// endpoint wraps a handler with the behaviour every route shares: start the
// stopwatch, cap the request size, translate errors, set security headers on
// login routes, manage the refresh cookie, and write the JSON answer.
func (s *server) endpoint(handler handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Start timing so time_ns covers the whole request.
		start := time.Now()
		// Refuse to read more than maxRequestBytes of body.
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)

		// Run the actual route logic.
		status, body, err := handler(r)
		if err != nil {
			status, body = s.describeError(w, r, err)
		}
		// Login-related answers contain secrets; tell browsers and proxies
		// never to cache them.
		if strings.HasPrefix(r.URL.Path, "/auth/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
		}
		// A successful login/register/refresh sets the refresh cookie; logout
		// clears it. The cookie is the long-lived "remember me" credential.
		switch authBody := body.(type) {
		case *authResponse:
			setRefreshCookie(w, authBody.refreshToken)
		case *logoutResponse:
			clearRefreshCookie(w)
		}
		// A failed refresh means the cookie is useless; remove it so the
		// browser stops sending it.
		if r.URL.Path == "/auth/refresh" && status == http.StatusUnauthorized {
			clearRefreshCookie(w)
		}
		writeJSON(w, s.logger, status, body, start)
	})
}

// describeError turns an error from a handler into a status code and a safe
// message for the client. Expected problems (bad input, not found, and so on)
// carry a model.Error with a Kind; anything else is an unexpected failure that
// is logged in full but reported to the client only as a generic 500 message,
// so internal details never leak.
func (s *server) describeError(w http.ResponseWriter, r *http.Request, err error) (int, responseBody) {
	// The database rejects text with illegal characters; report that as a
	// validation problem rather than a server crash.
	if isInvalidText(err) {
		err = model.Invalid("text values must be valid UTF-8 and cannot contain null characters")
	}

	var appErr *model.Error
	if !errors.As(err, &appErr) {
		s.logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		return http.StatusInternalServerError, &errorResponse{Error: "something went wrong, please try again"}
	}
	// Retry-After tells a throttled client how many seconds to wait.
	if appErr.Kind == model.KindRateLimited {
		w.Header().Set("Retry-After", "1")
	}
	return statusFor(appErr.Kind), &errorResponse{Error: appErr.Message, Details: appErr.Details}
}

// isInvalidText covers every text field, path value and query parameter in one
// place, because the database is the only layer that rejects them all.
func isInvalidText(err error) bool {
	var database interface{ SQLState() string }
	return errors.As(err, &database) && database.SQLState() == sqlStateInvalidText
}

// statusFor maps each kind of application error to its HTTP status code.
func statusFor(kind model.ErrorKind) int {
	switch kind {
	case model.KindValidation:
		return http.StatusBadRequest // 400: the request itself was wrong
	case model.KindUnauthorized:
		return http.StatusUnauthorized // 401: not logged in or bad token
	case model.KindNotFound:
		return http.StatusNotFound // 404: no such record
	case model.KindConflict:
		return http.StatusConflict // 409: clashes with an existing record
	case model.KindTooLarge:
		return http.StatusRequestEntityTooLarge // 413: body too big
	case model.KindRateLimited:
		return http.StatusTooManyRequests // 429: slow down
	default:
		return http.StatusInternalServerError // 500: server fault
	}
}

// writeJSON stamps the elapsed time on the body, converts it to JSON text, and
// sends it with the given status code. If the conversion itself fails (which
// should never happen), a plain generic error is sent instead.
func writeJSON(w http.ResponseWriter, logger *slog.Logger, status int, body responseBody, start time.Time) {
	body.setElapsed(time.Since(start))
	encoded, err := json.Marshal(body)
	if err != nil {
		logger.Error("encode response", "error", err)
		http.Error(w, `{"error":"something went wrong, please try again"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A write failure usually means the client disconnected; not worth alarming anyone.
	if _, err := w.Write(encoded); err != nil {
		logger.Debug("write response", "error", err)
	}
}

// routeNotFound answers any address that is not in the route table with 404.
func routeNotFound(*http.Request) (int, responseBody, error) {
	return 0, nil, &model.Error{Kind: model.KindNotFound, Message: "route not found"}
}

// healthResponse is the answer to GET /health, used by hosting platforms and
// reviewers to confirm the server is alive and whether logins are required.
type healthResponse struct {
	Status       string `json:"status"`        // "ok" or "unavailable"
	AuthRequired bool   `json:"auth_required"` // false only when AUTH_REQUIRED=false
	timing
}

// health checks the database connection and reports the server's state. It
// returns 503 Service Unavailable when the database cannot be reached.
func (s *server) health(r *http.Request) (int, responseBody, error) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.logger.Error("health check failed", "error", err)
		return http.StatusServiceUnavailable, &healthResponse{Status: "unavailable", AuthRequired: s.sharedUserID == 0}, nil
	}
	return http.StatusOK, &healthResponse{Status: "ok", AuthRequired: s.sharedUserID == 0}, nil
}
