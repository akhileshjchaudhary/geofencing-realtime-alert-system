// FILE OVERVIEW
// This file reads the server's settings when it starts up. Settings come from
// "environment variables": named values (such as DATABASE_URL or PORT) that the
// person running the server sets before launching it, a bit like filling in a
// form before the program begins. This file collects those values, fills in
// sensible defaults for the optional ones, and refuses to start if a required
// or unsafe value is found, so misconfiguration is caught immediately rather
// than causing strange failures later.

// Package config reads runtime settings from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Config holds the server's runtime settings.
// One Config value is built at startup and handed to the rest of the program.
type Config struct {
	// Port is the network port the web server listens on, for example "8080".
	Port string
	// DatabaseURL is the connection address of the PostgreSQL database,
	// including user name and password. It is required.
	DatabaseURL string
	// JWTSecret is the private key used to sign login tokens. Anyone who knows
	// it could forge logins, so it must be long and kept secret.
	JWTSecret string
	// AllowedOrigins lists the website addresses (origins) whose browsers may
	// talk to this API, for example the deployed frontend's address.
	AllowedOrigins Origins
	// AuthRequired is false when the API may be called without an access
	// token. Such requests then act on a shared workspace account, which lets
	// the documented endpoints be exercised exactly as specified.
	AuthRequired bool
	// LocationRateLimit is how many vehicle location updates per second are
	// accepted per user-and-vehicle before extra updates are refused.
	LocationRateLimit float64
	// LocationRateBurst is how many updates may arrive all at once before the
	// per-second limit starts to apply.
	LocationRateBurst int
}

// Load reads the configuration, applying defaults for optional settings.
// It returns an error describing the first problem it finds, so the server
// can print it and stop instead of running with bad settings.
func Load() (Config, error) {
	// Read the text settings, using defaults where a value is optional.
	cfg := Config{
		Port:           envOr("PORT", "8080"),
		DatabaseURL:    os.Getenv("DATABASE_URL"),
		JWTSecret:      os.Getenv("JWT_SECRET"),
		AllowedOrigins: parseOrigins(envOr("ALLOWED_ORIGINS", "http://localhost:5173")),
	}
	// The database address has no sensible default; without it nothing works.
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	// A short signing secret could be guessed, so insist on at least 32 characters.
	if len(cfg.JWTSecret) < 32 {
		return Config{}, errors.New("JWT_SECRET must be at least 32 characters")
	}
	// Login cookies are shared across sites, so "allow every website" is unsafe here.
	if cfg.AllowedOrigins.AllowsAny() {
		return Config{}, errors.New("ALLOWED_ORIGINS must list explicit origins when refresh-token cookies are enabled")
	}

	// Convert the remaining settings from text into true/false and numbers,
	// reporting which setting is wrong if the text cannot be understood.
	var err error
	if cfg.AuthRequired, err = strconv.ParseBool(envOr("AUTH_REQUIRED", "true")); err != nil {
		return Config{}, fmt.Errorf("AUTH_REQUIRED: %w", err)
	}
	if cfg.LocationRateLimit, err = strconv.ParseFloat(envOr("LOCATION_RATE_PER_SEC", "20"), 64); err != nil {
		return Config{}, fmt.Errorf("LOCATION_RATE_PER_SEC: %w", err)
	}
	if cfg.LocationRateBurst, err = strconv.Atoi(envOr("LOCATION_RATE_BURST", "40")); err != nil {
		return Config{}, fmt.Errorf("LOCATION_RATE_BURST: %w", err)
	}
	return cfg, nil
}

// envOr returns the environment variable named key, or the fallback value
// when that variable is not set or is empty.
func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// Origins is the set of browser origins allowed to call the API. The entry
// "*" allows any origin.
// An origin is the scheme plus host plus port of a website, for example
// "https://app.example.com". Browsers block cross-site calls unless the
// server says that origin is welcome, which is what this list controls.
type Origins []string

// parseOrigins splits a comma-separated setting such as
// "https://a.example, https://b.example/" into a clean list. It trims spaces
// and trailing slashes and skips empty entries.
func parseOrigins(raw string) Origins {
	var origins Origins
	for _, origin := range strings.Split(raw, ",") {
		if origin = strings.TrimRight(strings.TrimSpace(origin), "/"); origin != "" {
			origins = append(origins, origin)
		}
	}
	return origins
}

// AllowsAny reports whether every origin is allowed.
// It is true when the list contains the wildcard "*".
func (o Origins) AllowsAny() bool { return slices.Contains(o, "*") }

// Allows reports whether origin may access the API.
// It is true for the wildcard or for an exact match in the list.
func (o Origins) Allows(origin string) bool {
	return o.AllowsAny() || slices.Contains(o, origin)
}
