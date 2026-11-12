// FILE OVERVIEW
// These are automated tests for the web API. A test is a small program that
// sends a pretend request to the server code and checks the answer, so that
// mistakes are caught before real users see them. No real database or network
// is used: a "fake store" stands in for PostgreSQL and a "fake publisher"
// stands in for the live-alert system, so the tests run in milliseconds.
// Each Test function tells one story: set up the scene, send a request, and
// check the status code, the JSON body, and any side effects.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/akhilesh/geofence-tracker/backend/internal/config"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/akhilesh/geofence-tracker/backend/internal/ratelimit"
)

// testJWTSecret is the signing key used only inside these tests.
const testJWTSecret = "test-secret-with-more-than-32-characters"

// fakeStore overrides only what each test needs; calling anything else panics,
// which recoverPanics turns into a failing 500.
// It embeds the Store interface so it "has" every method, but only the ones
// defined below actually work. Each test plugs in small functions (the fields
// ending in a function type) to script the answers it wants.
type fakeStore struct {
	Store
	applyLocation func(model.LocationUpdate) (model.LocationResult, error) // scripted GPS result
	listVehicles  func() ([]model.Vehicle, int, error)                     // scripted vehicle list
	lastFilter    model.ViolationFilter                                    // remembers the last history query
	lastUserID    int64                                                    // remembers who asked for vehicles
	createUser    func(string, string) (model.User, error)                 // scripted sign-up
	userByEmail   func(string) (model.User, bool, error)                   // scripted account lookup
	refreshHash   []byte                                                   // last stored refresh-token hash
	rotateRefresh func([]byte, []byte, time.Time, time.Time) (model.User, error)
	revokeRefresh func([]byte, time.Time) error
}

// ApplyLocation hands the GPS report to the test's scripted function.
func (f *fakeStore) ApplyLocation(_ context.Context, update model.LocationUpdate) (model.LocationResult, error) {
	return f.applyLocation(update)
}

// ListVehicles records which user asked and returns the scripted list.
func (f *fakeStore) ListVehicles(_ context.Context, userID int64, _ model.Page) ([]model.Vehicle, int, error) {
	f.lastUserID = userID
	return f.listVehicles()
}

// ListViolations records the filter it was given and returns an empty list.
func (f *fakeStore) ListViolations(_ context.Context, filter model.ViolationFilter) ([]model.Violation, int, error) {
	f.lastFilter = filter
	return []model.Violation{}, 0, nil
}

// CreateUser hands sign-up to the scripted function.
func (f *fakeStore) CreateUser(_ context.Context, email, passwordHash string) (model.User, error) {
	return f.createUser(email, passwordHash)
}

// UserByEmail hands account lookup to the scripted function.
func (f *fakeStore) UserByEmail(_ context.Context, email string) (model.User, bool, error) {
	return f.userByEmail(email)
}

// CreateRefreshSession just remembers the token hash so a test can inspect it.
func (f *fakeStore) CreateRefreshSession(_ context.Context, _ int64, tokenHash, _ []byte, _, _ time.Time) error {
	f.refreshHash = append([]byte(nil), tokenHash...)
	return nil
}

// RotateRefreshSession uses the scripted function if one is set; otherwise it
// behaves like an unknown token.
func (f *fakeStore) RotateRefreshSession(_ context.Context, oldHash, newHash []byte, now, expiresAt time.Time) (model.User, error) {
	if f.rotateRefresh != nil {
		return f.rotateRefresh(oldHash, newHash, now, expiresAt)
	}
	return model.User{}, refreshUnauthorized()
}

// RevokeRefreshSession uses the scripted function if one is set; otherwise
// it silently succeeds.
func (f *fakeStore) RevokeRefreshSession(_ context.Context, tokenHash []byte, now time.Time) error {
	if f.revokeRefresh != nil {
		return f.revokeRefresh(tokenHash, now)
	}
	return nil
}

// Ping always reports the fake database as healthy.
func (f *fakeStore) Ping(context.Context) error { return nil }

// CreateGeofence pretends to save and returns a fixed ID.
func (f *fakeStore) CreateGeofence(_ context.Context, input model.NewGeofence) (model.Geofence, error) {
	return model.Geofence{ID: "geo_1", Name: input.Name, Status: model.StatusActive}, nil
}

// fakePublisher collects alerts instead of sending them, so tests can check
// what would have been delivered.
type fakePublisher struct{ published []model.AlertMessage }

// Publish appends the alerts to the collected list.
func (f *fakePublisher) Publish(alerts []model.AlertMessage) {
	f.published = append(f.published, alerts...)
}

// harness bundles a fully built API handler with its fakes, so each test can
// poke at the fakes and send requests through the real routing code.
type harness struct {
	store     *fakeStore
	publisher *fakePublisher
	handler   http.Handler
}

// newHarness builds the API exactly as main.go would, but with fakes, logs
// thrown away, and sensible defaults for anything the test did not set.
func newHarness(opts Options) *harness {
	h := &harness{store: &fakeStore{}, publisher: &fakePublisher{}}
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	if opts.AllowedOrigins == nil {
		opts.AllowedOrigins = config.Origins{"*"}
	}
	if opts.JWTSecret == nil {
		opts.JWTSecret = []byte(testJWTSecret)
	}
	// The WebSocket route is replaced by a stub that answers 418 "I'm a teapot",
	// an intentionally silly code that proves the request reached the route.
	socket := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h.handler = NewHandler(h.store, h.publisher, socket, opts)
	return h
}

// do sends one request as logged-in user number 1 and returns the raw
// response plus its JSON body decoded into a map for easy checks.
func (h *harness) do(method, target, body string) (*httptest.ResponseRecorder, map[string]any) {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	token, err := auth.CreateToken(1, []byte(testJWTSecret), time.Now())
	if err != nil {
		panic(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)

	var decoded map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

// recent returns a timestamp one minute ago, a safe "not in the future" value.
func recent() string { return time.Now().Add(-time.Minute).UTC().Format(time.RFC3339) }

// This test checks that every kind of answer (success, validation failure,
// unreadable body, unknown address) includes time_ns as a text string, which
// the assessment requires on every response.
func TestEveryJSONResponseCarriesTimeAsString(t *testing.T) {
	h := newHarness(Options{})
	h.store.listVehicles = func() ([]model.Vehicle, int, error) { return []model.Vehicle{}, 0, nil }

	tests := []struct {
		name, method, target, body string
		wantStatus                 int
	}{
		{"success", http.MethodGet, "/vehicles", "", http.StatusOK},
		{"validation failure", http.MethodPost, "/geofences", `{}`, http.StatusBadRequest},
		{"malformed body", http.MethodPost, "/vehicles", `{not json`, http.StatusBadRequest},
		{"unknown route", http.MethodGet, "/nope", "", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder, body := h.do(tt.method, tt.target, tt.body)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.wantStatus, recorder.Body)
			}
			// time_ns must exist and be a non-empty string, never a number.
			if value, ok := body["time_ns"].(string); !ok || value == "" {
				t.Fatalf("time_ns missing or not a string: %s", recorder.Body)
			}
		})
	}
}

// sqlStateError imitates a PostgreSQL error carrying a specific error code.
type sqlStateError string

func (e sqlStateError) Error() string    { return "database error" }
func (e sqlStateError) SQLState() string { return string(e) }

// This test checks that a database complaint about unstorable text becomes a
// 400 "your input is wrong" answer, while any other database failure is
// reported as a 500 server error.
func TestDatabaseErrorsMapToStatus(t *testing.T) {
	tests := []struct {
		name       string
		state      string
		wantStatus int
	}{
		{"text the database cannot store", sqlStateInvalidText, http.StatusBadRequest},
		{"any other database failure", "57014", http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(Options{})
			h.store.listVehicles = func() ([]model.Vehicle, int, error) {
				return nil, 0, fmt.Errorf("query vehicles: %w", sqlStateError(tt.state))
			}
			if recorder, _ := h.do(http.MethodGet, "/vehicles", ""); recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.wantStatus, recorder.Body)
			}
		})
	}
}

// This test checks that an empty list comes back as [] (not null), that
// total_count is left out when no page was requested, and that the store was
// asked for the logged-in user's data (user 1).
func TestEmptyListSerializesAsArray(t *testing.T) {
	h := newHarness(Options{})
	h.store.listVehicles = func() ([]model.Vehicle, int, error) { return []model.Vehicle{}, 0, nil }

	recorder, _ := h.do(http.MethodGet, "/vehicles", "")

	if !strings.Contains(recorder.Body.String(), `"vehicles":[]`) {
		t.Fatalf("expected an empty array: %s", recorder.Body)
	}
	if strings.Contains(recorder.Body.String(), "total_count") {
		t.Fatalf("total_count should only appear on paged requests: %s", recorder.Body)
	}
	if h.store.lastUserID != 1 {
		t.Fatalf("store received user ID %d, want authenticated user 1", h.store.lastUserID)
	}
}

// This test checks that the account number inside the access token (42 here)
// is the one passed to the database, so users only ever see their own data.
func TestAuthenticatedIdentityReachesDataStore(t *testing.T) {
	h := newHarness(Options{})
	h.store.listVehicles = func() ([]model.Vehicle, int, error) { return []model.Vehicle{}, 0, nil }
	token, err := auth.CreateToken(42, []byte(testJWTSecret), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/vehicles", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()

	h.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if h.store.lastUserID != 42 {
		t.Fatalf("store received user ID %d, want 42", h.store.lastUserID)
	}
}

// This test checks the rules for drawing a geofence: a good one is accepted
// with 201, and each kind of mistake (blank name, unknown category, missing or
// unclosed shape, wrong data type) is refused with 400 and a clear message.
func TestCreateGeofenceValidation(t *testing.T) {
	h := newHarness(Options{})
	valid := `[[1,1],[2,1],[2,2],[1,1]]`

	tests := []struct {
		name, body string
		wantStatus int
		wantDetail string
	}{
		{"valid", `{"name":"A","category":"toll_zone","coordinates":` + valid + `}`, http.StatusCreated, ""},
		{"blank name", `{"name":"  ","category":"toll_zone","coordinates":` + valid + `}`, http.StatusBadRequest, "name is required"},
		{"bad category", `{"name":"A","category":"park","coordinates":` + valid + `}`, http.StatusBadRequest, "category must be"},
		{"missing coordinates", `{"name":"A","category":"toll_zone"}`, http.StatusBadRequest, "coordinates is required"},
		{"open ring", `{"name":"A","category":"toll_zone","coordinates":[[1,1],[2,1],[2,2],[3,3]]}`, http.StatusBadRequest, "closed polygon"},
		{"wrong type", `{"name":"A","category":"toll_zone","coordinates":"nope"}`, http.StatusBadRequest, "wrong type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder, _ := h.do(http.MethodPost, "/geofences", tt.body)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.wantStatus, recorder.Body)
			}
			if !strings.Contains(recorder.Body.String(), tt.wantDetail) {
				t.Fatalf("body %s does not mention %q", recorder.Body, tt.wantDetail)
			}
		})
	}
}

// This test checks the rules for a GPS report: zero coordinates are a real
// place and must be accepted, while missing or out-of-range coordinates, an
// unreadable or future timestamp, and a missing vehicle ID are each refused.
func TestUpdateLocationValidation(t *testing.T) {
	h := newHarness(Options{})
	h.store.applyLocation = func(model.LocationUpdate) (model.LocationResult, error) {
		return model.LocationResult{Applied: true, Geofences: []model.GeofenceRef{}}, nil
	}
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	tests := []struct {
		name, body string
		wantStatus int
		wantDetail string
	}{
		{"zero coordinates are valid", `{"vehicle_id":"v","latitude":0,"longitude":0,"timestamp":"` + recent() + `"}`, http.StatusOK, `"current_geofences":[]`},
		{"missing latitude", `{"vehicle_id":"v","longitude":0,"timestamp":"` + recent() + `"}`, http.StatusBadRequest, "latitude is required"},
		{"latitude out of range", `{"vehicle_id":"v","latitude":90.5,"longitude":0,"timestamp":"` + recent() + `"}`, http.StatusBadRequest, "latitude must be"},
		{"longitude out of range", `{"vehicle_id":"v","latitude":0,"longitude":-181,"timestamp":"` + recent() + `"}`, http.StatusBadRequest, "longitude must be"},
		{"bad timestamp", `{"vehicle_id":"v","latitude":0,"longitude":0,"timestamp":"yesterday"}`, http.StatusBadRequest, "ISO 8601"},
		{"future timestamp", `{"vehicle_id":"v","latitude":0,"longitude":0,"timestamp":"` + future + `"}`, http.StatusBadRequest, "future"},
		{"missing vehicle", `{"latitude":0,"longitude":0,"timestamp":"` + recent() + `"}`, http.StatusBadRequest, "vehicle_id is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder, _ := h.do(http.MethodPost, "/vehicles/location", tt.body)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tt.wantStatus, recorder.Body)
			}
			if !strings.Contains(recorder.Body.String(), tt.wantDetail) {
				t.Fatalf("body %s does not mention %q", recorder.Body, tt.wantDetail)
			}
		})
	}
}

// This test checks that when the store reports the vehicle is inside a
// geofence and an alert was raised, the response lists that geofence in the
// documented shape and the alert is handed to the publisher exactly once.
func TestUpdateLocationPublishesAlertsAndShapesResponse(t *testing.T) {
	h := newHarness(Options{})
	alert := model.AlertMessage{EventID: "evt_1"}
	h.store.applyLocation = func(model.LocationUpdate) (model.LocationResult, error) {
		return model.LocationResult{
			Applied:   true,
			Geofences: []model.GeofenceRef{{ID: "geo_1", Name: "Zone", Category: "toll_zone"}},
			Alerts:    []model.AlertMessage{alert},
		}, nil
	}

	recorder, _ := h.do(http.MethodPost, "/vehicles/location",
		`{"vehicle_id":"veh_1","latitude":1,"longitude":2,"timestamp":"`+recent()+`"}`)

	want := `"current_geofences":[{"geofence_id":"geo_1","geofence_name":"Zone","status":"inside"}]`
	if !strings.Contains(recorder.Body.String(), want) {
		t.Fatalf("unexpected body: %s", recorder.Body)
	}
	if len(h.publisher.published) != 1 || h.publisher.published[0].EventID != "evt_1" {
		t.Fatalf("alert not published: %+v", h.publisher.published)
	}
}

// This test checks that a database failure during a GPS report gives a 500,
// that the internal error text (an IP address here) is NOT shown to the
// client, and that no alert is sent for a report that was never saved.
func TestNothingIsPublishedWhenStoreFails(t *testing.T) {
	h := newHarness(Options{})
	h.store.applyLocation = func(model.LocationUpdate) (model.LocationResult, error) {
		return model.LocationResult{}, errors.New("connection reset by 10.0.0.5")
	}

	recorder, _ := h.do(http.MethodPost, "/vehicles/location",
		`{"vehicle_id":"veh_1","latitude":1,"longitude":2,"timestamp":"`+recent()+`"}`)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "10.0.0.5") {
		t.Fatalf("internal detail leaked: %s", recorder.Body)
	}
	if len(h.publisher.published) != 0 {
		t.Fatal("no alert should be published after a failure")
	}
}

// This test checks the rate limit: with a limiter allowing one report and
// refilling almost never, the first GPS report succeeds and the second is
// refused with 429 Too Many Requests, a Retry-After header, and time_ns.
func TestLocationRateLimit(t *testing.T) {
	h := newHarness(Options{LocationLimiter: ratelimit.New(0.001, 1)})
	h.store.applyLocation = func(update model.LocationUpdate) (model.LocationResult, error) {
		if update.UserID != 1 {
			t.Errorf("location update user ID = %d, want 1", update.UserID)
		}
		return model.LocationResult{Applied: true}, nil
	}
	body := `{"vehicle_id":"veh_1","latitude":1,"longitude":2,"timestamp":"` + recent() + `"}`

	if recorder, _ := h.do(http.MethodPost, "/vehicles/location", body); recorder.Code != http.StatusOK {
		t.Fatalf("first request status = %d", recorder.Code)
	}
	recorder, decoded := h.do(http.MethodPost, "/vehicles/location", body)
	if recorder.Code != http.StatusTooManyRequests || recorder.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d", recorder.Code)
	}
	if decoded["time_ns"] == nil {
		t.Fatal("rate limit response must carry time_ns")
	}
}

// This test checks the history page settings: 50 records by default, a cap at
// the maximum page size, and a 400 for nonsense values such as limit=0, a
// negative offset, an unreadable date, or a start date after the end date.
func TestViolationHistoryParameters(t *testing.T) {
	h := newHarness(Options{})

	t.Run("default limit", func(t *testing.T) {
		h.do(http.MethodGet, "/violations/history", "")
		if h.store.lastFilter.Page.Limit != defaultHistoryLimit {
			t.Fatalf("limit = %d", h.store.lastFilter.Page.Limit)
		}
	})
	t.Run("limit is capped", func(t *testing.T) {
		h.do(http.MethodGet, "/violations/history?limit=9000", "")
		if h.store.lastFilter.Page.Limit != maxPageSize {
			t.Fatalf("limit = %d", h.store.lastFilter.Page.Limit)
		}
	})

	rejected := []string{
		"limit=0", "limit=abc", "offset=-1", "start_date=soon",
		"start_date=2025-02-01T00:00:00Z&end_date=2025-01-01T00:00:00Z",
	}
	for _, query := range rejected {
		t.Run(query, func(t *testing.T) {
			if recorder, _ := h.do(http.MethodGet, "/violations/history?"+query, ""); recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d", recorder.Code)
			}
		})
	}
}

// This test checks the login guard: no token or a fake token gets 401, a real
// token gets through, /health and /auth/login stay open to everyone, and a
// WebSocket request can carry its token inside the subprotocol header.
func TestJWTAuthentication(t *testing.T) {
	h := newHarness(Options{})
	h.store.listVehicles = func() ([]model.Vehicle, int, error) { return []model.Vehicle{}, 0, nil }

	// send is a helper that makes a request with an optional Authorization header.
	send := func(target, header string) int {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		return recorder.Code
	}

	if code := send("/vehicles", ""); code != http.StatusUnauthorized {
		t.Fatalf("missing token: %d", code)
	}
	if code := send("/vehicles", "Bearer invalid"); code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", code)
	}
	token, err := auth.CreateToken(1, []byte(testJWTSecret), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if code := send("/vehicles", "Bearer "+token); code != http.StatusOK {
		t.Fatalf("valid token: %d", code)
	}
	if code := send("/health", ""); code != http.StatusOK {
		t.Fatalf("health should be public: %d", code)
	}
	// An empty login body is a 400 (bad input), proving the route was reached
	// rather than blocked by the login guard.
	login := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(""))
	loginResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(loginResponse, login)
	if loginResponse.Code != http.StatusBadRequest {
		t.Fatalf("login should be public: %d", loginResponse.Code)
	}
	// The teapot status proves the WebSocket stub was reached with a valid token.
	socket := httptest.NewRequest(http.MethodGet, "/ws/alerts", nil)
	socket.Header.Set("Sec-WebSocket-Protocol", "fenceline,bearer."+token)
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, socket)
	if recorder.Code != http.StatusTeapot {
		t.Fatalf("valid WebSocket token: %d", recorder.Code)
	}
}

// This test tells the sign-up and login story: registering tidies the email
// to lower case, stores a scrambled password (never the plain one), returns an
// access token in the body, and puts the refresh token only in a protected
// cookie. Logging in then works with the right password and fails with 401
// for the wrong one.
func TestRegisterAndLogin(t *testing.T) {
	h := newHarness(Options{})
	hash, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	var saved model.User
	h.store.createUser = func(email, passwordHash string) (model.User, error) {
		saved = model.User{ID: 7, Email: email, PasswordHash: passwordHash}
		return saved, nil
	}
	h.store.userByEmail = func(email string) (model.User, bool, error) {
		return saved, email == saved.Email, nil
	}

	registered, body := h.do(http.MethodPost, "/auth/register", `{"email":" Test@Example.com ","password":"correct horse battery"}`)
	if registered.Code != http.StatusCreated {
		t.Fatalf("register status = %d: %s", registered.Code, registered.Body)
	}
	if saved.Email != "test@example.com" || saved.PasswordHash == "correct horse battery" {
		t.Fatalf("account was not normalized and hashed: %+v", saved)
	}
	if body["access_token"] == "" {
		t.Fatal("registration response did not contain an access token")
	}
	if body["refresh_token"] != nil {
		t.Fatal("refresh token must not be exposed in the response body")
	}
	// The cookie must carry every protection flag described in auth.go.
	cookie := registered.Result().Cookies()
	if len(cookie) != 1 || cookie[0].Name != refreshCookieName || !cookie[0].HttpOnly ||
		!cookie[0].Secure || cookie[0].SameSite != http.SameSiteNoneMode || cookie[0].Path != "/auth" {
		t.Fatalf("refresh cookie is not protected: %+v", cookie)
	}

	saved.PasswordHash = hash
	loggedIn, loginBody := h.do(http.MethodPost, "/auth/login", `{"email":"TEST@example.com","password":"correct horse battery"}`)
	if loggedIn.Code != http.StatusOK || loginBody["access_token"] == "" {
		t.Fatalf("login failed: status=%d body=%s", loggedIn.Code, loggedIn.Body)
	}
	wrongPassword, _ := h.do(http.MethodPost, "/auth/login", `{"email":"test@example.com","password":"not the password"}`)
	if wrongPassword.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want %d", wrongPassword.Code, http.StatusUnauthorized)
	}
}

// This test tells the "stay logged in, then log out" story. After
// registering, the browser presents its refresh cookie: the server must accept
// the current token, replace it with a different one, and issue a new access
// token. Logging out must then revoke that latest token and clear the cookie.
func TestRefreshRotatesHttpOnlyCookieAndLogoutRevokesFamily(t *testing.T) {
	h := newHarness(Options{AllowedOrigins: config.Origins{"https://app.example"}})
	hash, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	user := model.User{ID: 7, Email: "test@example.com", PasswordHash: hash}
	h.store.createUser = func(email, passwordHash string) (model.User, error) {
		user.Email = email
		user.PasswordHash = passwordHash
		return user, nil
	}
	h.store.userByEmail = func(email string) (model.User, bool, error) {
		return user, email == user.Email, nil
	}
	registered, registeredBody := h.do(http.MethodPost, "/auth/register", `{"email":"test@example.com","password":"correct horse battery"}`)
	if registered.Code != http.StatusCreated {
		t.Fatalf("register status = %d: %s", registered.Code, registered.Body)
	}
	originalCookie := registered.Result().Cookies()[0]
	originalHash, ok := auth.HashRefreshToken(originalCookie.Value)
	if !ok {
		t.Fatal("server issued a malformed refresh token")
	}
	// Script the rotation: it must be asked for the original token and must
	// receive a different new one.
	h.store.rotateRefresh = func(oldHash, newHash []byte, _, _ time.Time) (model.User, error) {
		if !bytes.Equal(oldHash, originalHash[:]) {
			t.Fatal("refresh request did not present the active token")
		}
		if bytes.Equal(oldHash, newHash) {
			t.Fatal("refresh token was not rotated")
		}
		h.store.refreshHash = append([]byte(nil), newHash...)
		return user, nil
	}
	refreshRequest := httptest.NewRequest(http.MethodPost, "/auth/refresh", nil)
	refreshRequest.AddCookie(originalCookie)
	refreshRequest.Header.Set("Origin", "https://app.example")
	refreshResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(refreshResponse, refreshRequest)
	var refreshed map[string]any
	_ = json.Unmarshal(refreshResponse.Body.Bytes(), &refreshed)
	if refreshResponse.Code != http.StatusOK || refreshed["access_token"] == "" || refreshed["access_token"] == registeredBody["access_token"] {
		t.Fatalf("refresh failed or did not issue a new access token: %d %s", refreshResponse.Code, refreshResponse.Body)
	}
	rotatedCookies := refreshResponse.Result().Cookies()
	if len(rotatedCookies) != 1 || rotatedCookies[0].Value == originalCookie.Value {
		t.Fatalf("refresh token was not rotated: %+v", rotatedCookies)
	}

	// Now log out with the rotated cookie and check it is the one revoked.
	rotatedHash, ok := auth.HashRefreshToken(rotatedCookies[0].Value)
	if !ok {
		t.Fatal("rotated token is malformed")
	}
	h.store.revokeRefresh = func(tokenHash []byte, _ time.Time) error {
		if !bytes.Equal(tokenHash, rotatedHash[:]) {
			t.Fatal("logout did not revoke the active refresh token")
		}
		return nil
	}
	logoutRequest := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	logoutRequest.AddCookie(rotatedCookies[0])
	logoutRequest.Header.Set("Origin", "https://app.example")
	logoutResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(logoutResponse, logoutRequest)
	// A negative MaxAge on the returned cookie means "delete it".
	cleared := logoutResponse.Result().Cookies()
	if logoutResponse.Code != http.StatusOK || len(cleared) != 1 || cleared[0].MaxAge >= 0 {
		t.Fatalf("logout did not clear the refresh cookie: %d %+v", logoutResponse.Code, cleared)
	}
}

// This test checks that a refresh attempt from a website that is not the
// real frontend is refused with 401, even if it carries a cookie.
func TestRefreshRejectsUntrustedOrigin(t *testing.T) {
	h := newHarness(Options{AllowedOrigins: config.Origins{"https://app.example"}})
	request := httptest.NewRequest(http.MethodPost, "/auth/refresh", nil)
	request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "invalid"})
	request.Header.Set("Origin", "https://evil.example")
	recorder := httptest.NewRecorder()

	h.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

// This test checks that sign-up with a malformed email and a too-short
// password is refused with 400.
func TestRegisterRejectsInvalidCredentials(t *testing.T) {
	h := newHarness(Options{})
	recorder, _ := h.do(http.MethodPost, "/auth/register", `{"email":"not-an-email","password":"short"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

// This test checks the browser permission (CORS) answers: the configured
// frontend address gets permission (and permission to send cookies), while an
// unknown website gets no permission header at all.
func TestCORSPreflight(t *testing.T) {
	h := newHarness(Options{AllowedOrigins: config.Origins{"https://app.example"}})

	// preflight sends the "may I?" OPTIONS request a browser makes first.
	preflight := func(origin string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodOptions, "/geofences", nil)
		request.Header.Set("Origin", origin)
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		return recorder
	}

	if got := preflight("https://app.example").Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Fatalf("allowed origin header = %q", got)
	}
	if got := preflight("https://app.example").Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("credentialed cookie origin header = %q", got)
	}
	if got := preflight("https://evil.example").Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed origin got header %q", got)
	}
}

// This test checks the AUTH_REQUIRED=false mode (shared account 42): a request
// with no token is served as user 42, a fake token is still refused, a real
// token still maps to its own account, the WebSocket works without a token,
// and /health reports auth_required=false. A normal server reports true.
func TestOptionalAuthenticationUsesSharedWorkspace(t *testing.T) {
	h := newHarness(Options{SharedUserID: 42})
	h.store.listVehicles = func() ([]model.Vehicle, int, error) { return []model.Vehicle{}, 0, nil }

	send := func(target, header string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		return recorder
	}

	if recorder := send("/vehicles", ""); recorder.Code != http.StatusOK {
		t.Fatalf("missing token with optional auth: %d", recorder.Code)
	}
	if h.store.lastUserID != 42 {
		t.Fatalf("shared user id = %d, want 42", h.store.lastUserID)
	}

	// A token that is present must still be valid.
	if recorder := send("/vehicles", "Bearer invalid"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token with optional auth: %d", recorder.Code)
	}

	// A valid token still identifies its own account rather than the shared one.
	if recorder, _ := h.do(http.MethodGet, "/vehicles", ""); recorder.Code != http.StatusOK {
		t.Fatalf("valid token with optional auth: %d", recorder.Code)
	}
	if h.store.lastUserID != 1 {
		t.Fatalf("token user id = %d, want 1", h.store.lastUserID)
	}

	socket := httptest.NewRequest(http.MethodGet, "/ws/alerts", nil)
	socket.Header.Set("Sec-WebSocket-Protocol", "fenceline")
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, socket)
	if recorder.Code != http.StatusTeapot {
		t.Fatalf("WebSocket without token with optional auth: %d", recorder.Code)
	}

	var health map[string]any
	_ = json.Unmarshal(send("/health", "").Body.Bytes(), &health)
	if health["auth_required"] != false {
		t.Fatalf("health auth_required = %v, want false", health["auth_required"])
	}

	// A server built without a shared user must report that logins are required.
	strict := newHarness(Options{})
	recorder = httptest.NewRecorder()
	strict.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))
	_ = json.Unmarshal(recorder.Body.Bytes(), &health)
	if health["auth_required"] != true {
		t.Fatalf("health auth_required = %v, want true by default", health["auth_required"])
	}
}
