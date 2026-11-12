// FILE OVERVIEW
// These are automated tests for the security desk (jwt.go). Each test sets up a
// small scenario and checks the outcome, like a checklist a security auditor
// would run: does the password check work, do forged or expired tokens get
// refused, are refresh tokens unique and unguessable. The tests run with
// "go test" and fail loudly if any rule is broken.

package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// TestPasswordHashAndCheck checks that a password is stored scrambled, that the
// right password is accepted, and that a wrong password is refused.
func TestPasswordHashAndCheck(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	// The hash must not simply be the password, and the real password must verify.
	if hash == "correct horse battery" || !CheckPassword(hash, "correct horse battery") {
		t.Fatal("password hash did not verify")
	}
	// A different password must be rejected.
	if CheckPassword(hash, "wrong password") {
		t.Fatal("wrong password unexpectedly verified")
	}
}

// TestUserIDFromToken checks that a token made for user 42 reads back as user 42,
// that a token signed with one secret is refused by a server using another
// secret, and that changing even one character of a token breaks it.
func TestUserIDFromToken(t *testing.T) {
	secret := []byte("test-secret-with-more-than-32-characters")
	token, err := CreateToken(42, secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Happy path: the correct secret recovers the user ID.
	if id, err := UserIDFromToken(token, secret); err != nil || id != 42 {
		t.Fatalf("user ID = %d, error = %v", id, err)
	}
	// A different secret must not accept the token.
	if _, err := UserIDFromToken(token, []byte("different-test-secret-with-more-than-32")); err == nil {
		t.Fatal("token verified with the wrong secret")
	}
	// Tamper with the last character; the signature check must catch it.
	tampered := token[:len(token)-1] + strings.Repeat("x", 1)
	if _, err := UserIDFromToken(tampered, secret); err == nil {
		t.Fatal("tampered token unexpectedly verified")
	}
}

// TestUserIDFromTokenRejectsExpiredToken checks that a token whose expiry time
// is already in the past is refused, even though its signature is genuine.
func TestUserIDFromTokenRejectsExpiredToken(t *testing.T) {
	secret := []byte("test-secret-with-more-than-32-characters")
	now := time.Now()
	// Build a token that was issued two hours ago and expired one hour ago.
	claims := jwt.RegisteredClaims{
		Subject:   "42",
		Issuer:    "geofence-tracker",
		IssuedAt:  jwt.NewNumericDate(now.Add(-2 * time.Hour)),
		ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour)),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UserIDFromToken(token, secret); err == nil {
		t.Fatal("expired token unexpectedly verified")
	}
}

// TestUserIDFromTokenRejectsFutureIssuedToken checks that a token claiming to
// have been issued an hour from now is refused. Such a token can only come
// from a clock problem or from someone tampering, so it is never trusted.
func TestUserIDFromTokenRejectsFutureIssuedToken(t *testing.T) {
	secret := []byte("test-secret-with-more-than-32-characters")
	claims := jwt.RegisteredClaims{
		Subject:   "42",
		Issuer:    "geofence-tracker",
		IssuedAt:  jwt.NewNumericDate(time.Now().Add(time.Hour)),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(2 * time.Hour)),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UserIDFromToken(token, secret); err == nil {
		t.Fatal("future-issued token unexpectedly verified")
	}
}

// TestRefreshTokenIsOpaqueAndHashed checks that two refresh tokens are never the
// same, that a token's fingerprint can be recomputed from the token text, and
// that random junk is not accepted as a refresh token.
func TestRefreshTokenIsOpaqueAndHashed(t *testing.T) {
	first, firstHash, err := NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	// Two tokens generated back to back must differ.
	if first == second {
		t.Fatal("refresh tokens must be unique")
	}
	// Hashing the text token must give exactly the fingerprint returned at creation.
	parsedHash, ok := HashRefreshToken(first)
	if !ok || parsedHash != firstHash {
		t.Fatal("refresh token hash did not match")
	}
	// Text that is not a real token must be rejected.
	if _, ok := HashRefreshToken("not-a-refresh-token"); ok {
		t.Fatal("malformed refresh token was accepted")
	}
}
