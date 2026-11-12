// FILE OVERVIEW
// This file handles accounts: signing up, logging in, staying logged in, and
// logging out. Two kinds of credential are involved:
//   - An access token: a short-lived pass (15 minutes) that the browser sends
//     with every request. It is returned in the JSON body.
//   - A refresh token: a long-lived pass (30 days) kept in a protected browser
//     cookie that JavaScript cannot read. When the access token expires, the
//     browser quietly trades the refresh token for a new access token, and the
//     refresh token itself is replaced each time ("rotation"), so a stolen
//     copy quickly becomes useless.
// Passwords are never stored as typed; only a one-way scrambled "hash" is kept.

package api

import (
	"context"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/auth"
	"github.com/akhilesh/geofence-tracker/backend/internal/model"
)

// maxPasswordBytes is the longest password accepted. The bcrypt hashing
// algorithm silently ignores anything beyond 72 bytes, so longer input is
// refused rather than partly ignored.
const maxPasswordBytes = 72

const (
	// refreshCookieName is the name of the browser cookie that holds the refresh token.
	refreshCookieName = "refresh_token"
	// refreshTokenLifetime is how long one refresh token stays valid (30 days).
	refreshTokenLifetime = 30 * 24 * time.Hour
	// refreshFamilyLifetime caps a whole chain of rotated refresh tokens at 90
	// days, after which the user must log in again with their password.
	refreshFamilyLifetime = 90 * 24 * time.Hour
)

// credentialsRequest is the JSON body for both sign-up and login.
type credentialsRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// authResponse is the JSON answer to a successful register, login or refresh.
type authResponse struct {
	AccessToken string `json:"access_token"` // the short-lived pass
	TokenType   string `json:"token_type"`   // always "Bearer"
	ExpiresIn   int    `json:"expires_in"`   // access token lifetime in seconds
	Email       string `json:"email"`        // the account that logged in
	timing
	// refreshToken is deliberately NOT exported to JSON (lowercase name). It
	// is sent only in the HttpOnly cookie, out of reach of page scripts.
	refreshToken string
}

// logoutResponse confirms a logout.
type logoutResponse struct {
	LoggedOut bool `json:"logged_out"`
	timing
}

// register handles POST /auth/register: create a new account and log it in.
func (s *server) register(r *http.Request) (int, responseBody, error) {
	// Step 1: read and check the email and password.
	var req credentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}
	email, problems := validateCredentials(req)
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 2: scramble the password (hash it) and save the account.
	passwordHash, err := auth.HashPassword(req.Password)
	if err != nil {
		return 0, nil, err
	}
	user, err := s.store.CreateUser(r.Context(), email, passwordHash)
	if err != nil {
		return 0, nil, err
	}
	// Step 3: if the browser was already logged in as someone else, end that
	// old session so it cannot linger.
	if err := s.revokePresentedRefreshToken(r); err != nil {
		return 0, nil, err
	}
	// Step 4: issue fresh tokens for the new account. 201 Created means a new
	// record was made.
	response, err := s.newAuthResponse(r.Context(), user, "")
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, response, nil
}

// login handles POST /auth/login: check the password and issue tokens.
func (s *server) login(r *http.Request) (int, responseBody, error) {
	// Step 1: read and check the input.
	var req credentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		return 0, nil, err
	}
	email, problems := validateCredentials(req)
	if len(problems) > 0 {
		return 0, nil, model.Invalid(problems...)
	}

	// Step 2: find the account and compare the password against the stored hash.
	// The same vague message is used whether the email or the password is wrong,
	// so an attacker cannot learn which emails have accounts.
	user, found, err := s.store.UserByEmail(r.Context(), email)
	if err != nil {
		return 0, nil, err
	}
	if !found || !auth.CheckPassword(user.PasswordHash, req.Password) {
		return 0, nil, &model.Error{Kind: model.KindUnauthorized, Message: "email or password is incorrect"}
	}
	// Step 3: end any previous session this browser still holds, then issue tokens.
	if err := s.revokePresentedRefreshToken(r); err != nil {
		return 0, nil, err
	}
	response, err := s.newAuthResponse(r.Context(), user, "")
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, response, nil
}

// revokePresentedRefreshToken ends the session behind the refresh cookie the
// browser sent, if there is one. A missing or malformed cookie is simply
// ignored because there is nothing to revoke.
func (s *server) revokePresentedRefreshToken(r *http.Request) error {
	cookie, err := r.Cookie(refreshCookieName)
	if err != nil {
		return nil
	}
	tokenHash, ok := auth.HashRefreshToken(cookie.Value)
	if !ok {
		return nil
	}
	return s.store.RevokeRefreshSession(r.Context(), tokenHash[:], s.now())
}

// refresh handles POST /auth/refresh: trade the refresh cookie for a new
// access token and a new refresh cookie. The old refresh token is retired.
func (s *server) refresh(r *http.Request) (int, responseBody, error) {
	// Step 1: only the real frontend may do this (cross-site forgery protection).
	if err := s.requireTrustedOrigin(r); err != nil {
		return 0, nil, err
	}
	// Step 2: read the current refresh token from the cookie and hash it; the
	// database stores only hashes, never the raw token.
	cookie, err := r.Cookie(refreshCookieName)
	if err != nil {
		return 0, nil, refreshUnauthorized()
	}
	oldHash, ok := auth.HashRefreshToken(cookie.Value)
	if !ok {
		return 0, nil, refreshUnauthorized()
	}
	// Step 3: make a brand-new refresh token and swap it for the old one in the
	// database. The store refuses if the old token is unknown, expired or reused.
	refreshToken, newHash, err := auth.NewRefreshToken()
	if err != nil {
		return 0, nil, err
	}
	now := s.now()
	user, err := s.store.RotateRefreshSession(r.Context(), oldHash[:], newHash[:], now, now.Add(refreshTokenLifetime))
	if err != nil {
		return 0, nil, err
	}
	// Step 4: issue a new access token alongside the new refresh token.
	response, err := s.newAuthResponse(r.Context(), user, refreshToken)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, response, nil
}

// logout handles POST /auth/logout: retire the refresh session so the cookie
// can never be used again. The cookie itself is cleared by endpoint().
func (s *server) logout(r *http.Request) (int, responseBody, error) {
	if err := s.requireTrustedOrigin(r); err != nil {
		return 0, nil, err
	}
	// Revoke the session only if a usable cookie was sent; logging out with no
	// cookie is still a success.
	if cookie, err := r.Cookie(refreshCookieName); err == nil {
		if tokenHash, ok := auth.HashRefreshToken(cookie.Value); ok {
			if err := s.store.RevokeRefreshSession(r.Context(), tokenHash[:], s.now()); err != nil {
				return 0, nil, err
			}
		}
	}
	return http.StatusOK, &logoutResponse{LoggedOut: true}, nil
}

// requireTrustedOrigin makes sure a cookie-based request came from the real
// frontend website. Browsers attach cookies automatically, so without this
// check a malicious site could trigger a refresh or logout on a visitor's
// behalf. A wildcard "*" origin list is not specific enough to be trusted.
func (s *server) requireTrustedOrigin(r *http.Request) error {
	origin := r.Header.Get("Origin")
	if origin == "" || !s.origins.Allows(origin) || s.origins.AllowsAny() {
		return &model.Error{Kind: model.KindUnauthorized, Message: "request origin is not allowed"}
	}
	return nil
}

// newAuthResponse builds the tokens for a logged-in user. When refreshToken is
// empty (register and login) a brand-new session is created in the database;
// when it is supplied (refresh) the session was already rotated by the caller.
func (s *server) newAuthResponse(ctx context.Context, user model.User, refreshToken string) (*authResponse, error) {
	now := s.now()
	if refreshToken == "" {
		// Start a new session "family". The first token's hash doubles as the
		// family ID so every later rotation can be traced back to this login.
		var tokenHash [32]byte
		var err error
		refreshToken, tokenHash, err = auth.NewRefreshToken()
		if err != nil {
			return nil, err
		}
		familyExpiresAt := now.Add(refreshFamilyLifetime)
		if err := s.store.CreateRefreshSession(ctx, user.ID, tokenHash[:], tokenHash[:],
			now.Add(refreshTokenLifetime), familyExpiresAt); err != nil {
			return nil, err
		}
	}
	// Sign a short-lived access token that names this user.
	token, err := auth.CreateToken(user.ID, s.jwtSecret, now)
	if err != nil {
		return nil, err
	}
	return &authResponse{
		AccessToken:  token,
		TokenType:    "Bearer",
		ExpiresIn:    int(auth.AccessTokenLifetime().Seconds()),
		Email:        user.Email,
		refreshToken: refreshToken,
	}, nil
}

// refreshUnauthorized is the single error used for every bad refresh attempt.
func refreshUnauthorized() error {
	return &model.Error{Kind: model.KindUnauthorized, Message: "refresh token is invalid or expired"}
}

// setRefreshCookie stores the refresh token in a protected cookie:
//   - Path /auth: the browser sends it only to the login routes.
//   - HttpOnly: page scripts cannot read it, so a script injection cannot steal it.
//   - Secure: sent only over HTTPS (encrypted connections).
//   - SameSite=None: allowed when the frontend and API live on different domains.
func setRefreshCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    token,
		Path:     "/auth",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteNoneMode,
		MaxAge:   int(refreshTokenLifetime.Seconds()),
		Expires:  time.Now().Add(refreshTokenLifetime),
	})
}

// clearRefreshCookie tells the browser to delete the refresh cookie. The
// attributes must match the ones used when it was set, and a negative MaxAge
// plus an expiry in the past means "remove it now".
func clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/auth",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteNoneMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
	})
}

// validateCredentials tidies the email (lower-case, no surrounding spaces) and
// checks that it looks like a real address and that the password length is
// acceptable. It returns the cleaned email plus a list of any problems found.
func validateCredentials(req credentialsRequest) (string, []string) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	var problems []string
	// mail.ParseAddress accepts forms like "Name <a@b.c>", so also insist the
	// parsed address equals the input exactly. 254 is the maximum email length.
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 254 {
		problems = append(problems, "email must be a valid email address")
	}
	if len(req.Password) < 8 {
		problems = append(problems, "password must be at least 8 characters")
	}
	if len(req.Password) > maxPasswordBytes {
		problems = append(problems, "password must be at most 72 bytes")
	}
	return email, problems
}
