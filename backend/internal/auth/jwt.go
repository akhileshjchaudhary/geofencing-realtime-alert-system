// FILE OVERVIEW
// This file is the server's "security desk". It does three jobs:
//  1. Turns passwords into scrambled hashes so the real password is never stored.
//  2. Hands out short-lived access tokens (JWTs) when someone logs in. A JWT is
//     like a signed wristband at an event: the server writes who you are on it,
//     signs it, and later only has to check the signature to trust it.
//  3. Creates and checks long-lived refresh tokens, which are like a ticket stub
//     that lets you get a fresh wristband without typing your password again.

// Package auth handles password hashing and signed access tokens.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// accessTokenLifetime is how long an access token stays valid after it is
// issued. Fifteen minutes is short on purpose: if a token leaks, it is only
// useful to an attacker for a few minutes.
const accessTokenLifetime = 15 * time.Minute

// errInvalidToken is the single error returned for every kind of bad token
// (wrong signature, expired, malformed). Using one message avoids telling an
// attacker exactly what was wrong with their forged token.
var errInvalidToken = errors.New("invalid or expired access token")

// userIDContextKey is a private "label" used to tuck the logged-in user's ID
// into a request context. A context is a bag of information that travels
// with one web request from start to finish.
type userIDContextKey struct{}

// WithUserID adds the verified account ID to a request context.
// The middleware calls this once it has checked a token, so later code can ask
// "who is making this request?" without re-checking the token.
func WithUserID(ctx context.Context, userID int64) context.Context {
	return context.WithValue(ctx, userIDContextKey{}, userID)
}

// UserIDFromContext returns the verified account ID stored by authentication middleware.
// The second result is false when no valid user was attached to the request.
func UserIDFromContext(ctx context.Context) (int64, bool) {
	// Look up the value stored under our private label and make sure it is a number.
	userID, ok := ctx.Value(userIDContextKey{}).(int64)
	return userID, ok && userID > 0
}

// HashPassword stores a one-way password hash instead of the original password.
// bcrypt is a deliberately slow scrambling method: it is quick enough for one
// login but far too slow for someone trying millions of guesses. The result
// cannot be turned back into the password.
func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// CheckPassword compares a password supplied at login with its saved hash.
// It scrambles the typed password the same way and reports whether the two
// scrambles match. Returns true only for the correct password.
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// AccessTokenLifetime is the lifetime of a signed access token.
// Other packages use it to tell the browser when the token will expire.
func AccessTokenLifetime() time.Duration { return accessTokenLifetime }

// CreateToken signs a token identifying the logged-in user.
// The token carries the user's ID, who issued it, when it was issued and when
// it expires. It is signed with HS256, meaning a secret key known only to the
// server is mixed in, so nobody else can forge or alter a token.
func CreateToken(userID int64, secret []byte, now time.Time) (string, error) {
	// Give every token a random ID so two tokens for the same user are never identical.
	var tokenID [16]byte
	if _, err := rand.Read(tokenID[:]); err != nil {
		return "", fmt.Errorf("generate access token ID: %w", err)
	}
	// "Claims" are the facts written on the token.
	claims := jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(userID, 10),
		Issuer:    "geofence-tracker",
		ID:        base64.RawURLEncoding.EncodeToString(tokenID[:]),
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(accessTokenLifetime)),
	}

	// Sign the claims with the server secret and produce the final text token.
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(secret)
	if err != nil {
		return "", fmt.Errorf("sign access token: %w", err)
	}
	return signed, nil
}

// NewRefreshToken creates an unguessable opaque token and its database-safe hash.
// "Opaque" means the token is just random bytes with no readable meaning.
// The browser keeps the token; the database keeps only its SHA-256 hash
// (a fingerprint), so a stolen database copy cannot be used to log in.
func NewRefreshToken() (string, [32]byte, error) {
	// 32 random bytes gives far more combinations than anyone could ever guess.
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", [32]byte{}, fmt.Errorf("generate refresh token: %w", err)
	}
	// Return the token as web-safe text, plus the fingerprint to store.
	return base64.RawURLEncoding.EncodeToString(raw[:]), sha256.Sum256(raw[:]), nil
}

// HashRefreshToken validates and hashes an opaque refresh token.
// It converts the text token back to bytes, checks that it is the expected
// size, and returns the fingerprint used to look it up in the database.
// The second result is false when the text is not a well-formed token.
func HashRefreshToken(value string) ([32]byte, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, false
	}
	return sha256.Sum256(raw), true
}

// UserIDFromToken verifies the token's signature, issuer, and expiry before
// returning the account ID it represents.
// This is the "check the wristband" step performed on every protected request.
func UserIDFromToken(value string, secret []byte) (int64, error) {
	claims := &jwt.RegisteredClaims{}
	// Parse the token and verify it. The small function in the middle supplies
	// the secret key, but only if the token claims to use HS256; accepting any
	// other signing method would open a well-known forgery trick.
	token, err := jwt.ParseWithClaims(value, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, errInvalidToken
		}
		return secret, nil
	}, jwt.WithIssuer("geofence-tracker"), jwt.WithIssuedAt())
	// Any failure (bad signature, expired, wrong issuer, issued in the future) is rejected.
	if err != nil || !token.Valid {
		return 0, errInvalidToken
	}
	// The "subject" field holds the user ID as text; turn it back into a number.
	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || userID < 1 {
		return 0, errInvalidToken
	}
	return userID, nil
}
