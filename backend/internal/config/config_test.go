// FILE OVERVIEW
// These tests prove that the settings loader (config.go) behaves correctly:
// it must accept good settings, apply defaults, and refuse to start when a
// required value is missing or unsafe. Each test pretends to be an operator
// who set particular environment variables and checks what the loader does.
// t.Setenv sets a variable just for the duration of one test.

package config

import "testing"

// TestOrigins checks that the allowed-origins list is parsed correctly: spaces
// and trailing slashes are ignored, listed sites are allowed, unlisted sites
// are refused, and the wildcard "*" allows everything.
func TestOrigins(t *testing.T) {
	origins := parseOrigins(" https://a.example/, https://b.example ,")

	// Both listed sites must be allowed despite the messy input formatting.
	if !origins.Allows("https://a.example") || !origins.Allows("https://b.example") {
		t.Fatalf("listed origins should be allowed: %v", origins)
	}
	// A site that was not listed must be refused.
	if origins.Allows("https://evil.example") {
		t.Fatal("unlisted origin should be rejected")
	}
	// The wildcard must allow any site at all.
	if !parseOrigins("*").Allows("https://anything.example") {
		t.Fatal("wildcard should allow any origin")
	}
}

// TestLoadRequiresDatabaseURL checks that the server refuses to start when no
// database address is given.
func TestLoadRequiresDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("JWT_SECRET", "test-secret-with-more-than-32-characters")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when DATABASE_URL is missing")
	}
}

// TestLoadRequiresStrongJWTSecret checks that a short, guessable signing secret
// is refused.
func TestLoadRequiresStrongJWTSecret(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("JWT_SECRET", "too-short")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when JWT_SECRET is too short")
	}
}

// TestLoadRejectsBadRate checks that a rate limit written as a word instead of
// a number ("fast") is reported as an error rather than silently ignored.
func TestLoadRejectsBadRate(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("JWT_SECRET", "test-secret-with-more-than-32-characters")
	t.Setenv("ALLOWED_ORIGINS", "http://localhost:5173")
	t.Setenv("LOCATION_RATE_PER_SEC", "fast")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a non-numeric rate")
	}
}

// TestLoadRejectsWildcardOriginsForRefreshCookies checks that "allow every
// website" is refused, because login cookies would then be exposed to any site.
func TestLoadRejectsWildcardOriginsForRefreshCookies(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("JWT_SECRET", "test-secret-with-more-than-32-characters")
	t.Setenv("ALLOWED_ORIGINS", "*")
	if _, err := Load(); err == nil {
		t.Fatal("expected wildcard origins to be rejected")
	}
}

// TestLoadParsesAuthRequired checks the AUTH_REQUIRED switch: when it is unset,
// login is required; "false" makes login optional; a value that is neither
// true nor false ("maybe") is an error.
func TestLoadParsesAuthRequired(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("JWT_SECRET", "test-secret-with-more-than-32-characters")
	t.Setenv("ALLOWED_ORIGINS", "http://localhost:5173")

	// Unset: the safe default is to require login.
	t.Setenv("AUTH_REQUIRED", "")
	cfg, err := Load()
	if err != nil || !cfg.AuthRequired {
		t.Fatalf("authentication should be required by default: auth_required=%v err=%v", cfg.AuthRequired, err)
	}

	// "false": login becomes optional.
	t.Setenv("AUTH_REQUIRED", "false")
	if cfg, err = Load(); err != nil || cfg.AuthRequired {
		t.Fatalf("AUTH_REQUIRED=false should make authentication optional: auth_required=%v err=%v", cfg.AuthRequired, err)
	}

	// Nonsense text: refuse to start.
	t.Setenv("AUTH_REQUIRED", "maybe")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a non-boolean AUTH_REQUIRED")
	}
}
