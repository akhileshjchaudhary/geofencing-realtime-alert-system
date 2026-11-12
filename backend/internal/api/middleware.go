// FILE OVERVIEW
// "Middleware" is code that runs on every single request before (or after) the
// real work, like security guards and receptionists at a building entrance.
// This file holds four such layers:
//   1. logRequests   - writes one log line per request (who asked, how long).
//   2. recoverPanics - if a request crashes the code, answer with a tidy 500
//                      error instead of taking the whole server down.
//   3. cors          - tells browsers which websites may call this API.
//   4. requireJWT    - checks the caller's login token and refuses strangers.

package api

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/akhilesh/geofence-tracker/backend/internal/config"
)

// alertSocketPath is the address of the live-alert WebSocket connection.
// A WebSocket is a two-way connection that stays open so the server can push
// alerts to the browser the instant they happen.
const alertSocketPath = "/ws/alerts"

// statusRecorder captures the response status for logging. The standard
// response writer does not let us read back the status code that was sent, so
// this wrapper remembers it as it passes through.
type statusRecorder struct {
	http.ResponseWriter
	status int // the status code that was written, defaulting to 200
}

// WriteHeader records the status code and then sends it on as normal.
func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Hijack lets WebSocket upgrades pass through the recorder. "Hijacking" means
// taking over the raw network connection, which is what a WebSocket upgrade
// needs. The status is logged as 101 Switching Protocols.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	r.status = http.StatusSwitchingProtocols
	return hijacker.Hijack()
}

// logRequests writes one log line per request with the method, path, status
// code and how long it took.
func (s *server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		// Let the rest of the pipeline handle the request, then log it.
		next.ServeHTTP(recorder, r)
		// The path is logged without the query, which may hold a WebSocket token.
		s.logger.Info("request", "method", r.Method, "path", r.URL.Path,
			"status", recorder.status, "duration", time.Since(start).String())
	})
}

// recoverPanics is a safety net. A "panic" is an unexpected crash inside the
// code. Without this layer one bad request could stop the whole server; with
// it, the crash is logged and the client gets a generic 500 error.
func (s *server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// defer runs this check after the handler finishes, even if it crashed.
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic serving request", "path", r.URL.Path, "panic", recovered)
				writeJSON(w, s.logger, http.StatusInternalServerError,
					&errorResponse{Error: "something went wrong, please try again"}, start)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// cors applies the browser cross-origin rules. Browsers block a web page on
// site A from calling an API on site B unless site B explicitly says it is
// allowed. These "Access-Control-*" headers are that permission slip. The
// frontend's address is configured in ALLOWED_ORIGINS.
func cors(origins config.Origins, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The Origin header names the website the request came from.
		origin := r.Header.Get("Origin")
		headers := w.Header()
		// Vary tells caches that the answer depends on the Origin.
		headers.Add("Vary", "Origin")
		if origin != "" && origins.Allows(origin) {
			// With "*" (any site) the browser forbids cookies, so echo the exact
			// origin instead whenever a specific list is configured.
			if origins.AllowsAny() {
				headers.Set("Access-Control-Allow-Origin", "*")
			} else {
				headers.Set("Access-Control-Allow-Origin", origin)
			}
			headers.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			headers.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			// Allow the refresh cookie to travel with requests from a named origin.
			if !origins.AllowsAny() {
				headers.Set("Access-Control-Allow-Credentials", "true")
			}
			// Browsers may remember this permission for 10 minutes.
			headers.Set("Access-Control-Max-Age", "600")
		}
		// A "preflight" is the browser asking "may I?" before the real request.
		// It needs only the headers above and an empty 204 No Content answer.
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireJWT protects application routes with a signed access token. Login,
// registration, and health checks remain available without a token. Browsers
// pass the token as a WebSocket subprotocol because the WebSocket API cannot
// set Authorization headers.
//
// When authentication is optional (a non-zero shared user), a request that
// presents no token at all acts as the shared workspace account. A token that
// is present must still be valid.
//
// A JWT (JSON Web Token) is a signed pass issued at login. The server checks
// the signature with its secret key, so a forged or expired pass is refused.
func (s *server) requireJWT(secret []byte, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Step 1: public routes and browser preflight checks skip the login check.
		if r.URL.Path == "/health" || r.URL.Path == "/auth/register" ||
			r.URL.Path == "/auth/login" || r.URL.Path == "/auth/refresh" ||
			r.URL.Path == "/auth/logout" || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}

		// Step 2: find the token. For the WebSocket route it hides inside the
		// Sec-WebSocket-Protocol header as "bearer.<token>".
		provided := ""
		if r.URL.Path == alertSocketPath {
			for _, protocol := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
				protocol = strings.TrimSpace(protocol)
				if len(protocol) > 7 && strings.EqualFold(protocol[:7], "bearer.") {
					provided = protocol[7:]
					break
				}
			}
		}
		// For normal routes it is the "Authorization: Bearer <token>" header,
		// which takes priority if both are present.
		if value := strings.TrimSpace(r.Header.Get("Authorization")); len(value) > 7 && strings.EqualFold(value[:7], "Bearer ") {
			provided = strings.TrimSpace(value[7:])
		}

		// Step 3: decide who the caller is. Start with the shared account (zero
		// when logins are mandatory). If a token was given, or no shared account
		// exists, the token must check out or the answer is 401 Unauthorized.
		userID := s.sharedUserID
		if provided != "" || userID == 0 {
			var err error
			if userID, err = auth.UserIDFromToken(provided, secret); err != nil {
				writeJSON(w, s.logger, http.StatusUnauthorized, &errorResponse{Error: "a valid access token is required"}, start)
				return
			}
		}
		// Step 4: attach the account number to the request so handlers can read it.
		r = r.WithContext(auth.WithUserID(r.Context(), userID))
		next.ServeHTTP(w, r)
	})
}
