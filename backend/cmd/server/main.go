// FILE OVERVIEW
// This is the starting point of the whole backend program. When someone runs
// the server, the computer begins here. Think of it as the "opening the shop"
// routine: it reads the settings, connects to the database, switches on the
// live-alert machinery, opens the front door (the network port) for requests,
// and finally locks up tidily when it is told to stop. Nothing in this file
// handles an individual request; it only wires the pieces together.

// Command server runs the geofencing and vehicle tracking API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/api"
	"github.com/akhilesh/geofence-tracker/backend/internal/config"
	"github.com/akhilesh/geofence-tracker/backend/internal/ratelimit"
	"github.com/akhilesh/geofence-tracker/backend/internal/realtime"
	"github.com/akhilesh/geofence-tracker/backend/internal/store"
)

// shutdownTimeout is how long the server waits for in-progress requests to
// finish once it has been told to stop. After this time it stops anyway.
const shutdownTimeout = 15 * time.Second

// main starts the server. If startup or operation fails, it writes the error
// to the console and exits with a failure status (a non-zero exit code is the
// universal way a program tells the operating system "something went wrong").
func main() {
	// Use structured logs so each message includes details such as its time and severity.
	// "Structured" means each log line is JSON (a machine-readable text format),
	// which makes the logs easy to search in a hosting dashboard.
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// run prepares the database and background services, starts the HTTP API, and
// shuts everything down cleanly when the operating system asks it to stop.
// HTTP is the language browsers and apps use to talk to web servers.
func run(logger *slog.Logger) error {
	// Step 1: read settings such as the database address and the port from
	// environment variables (named values the host provides to the program).
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Step 2: listen for Ctrl+C or a system shutdown so the server can finish safely.
	// A "context" is a Go object that is passed around so every part of the
	// program can notice when it is time to stop.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Step 3: connect to PostgreSQL and make sure the required tables are up to date.
	// "Migrate" means apply any database structure changes that this version
	// of the program needs, like adding a new table or column.
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	// Step 4: with authentication optional, requests that carry no token act as one
	// shared workspace account, so that account must exist before serving.
	// (This is the AUTH_REQUIRED=false setting. The default keeps logins mandatory.)
	var sharedUserID int64
	if !cfg.AuthRequired {
		if sharedUserID, err = db.EnsureSharedUser(ctx); err != nil {
			return fmt.Errorf("prepare shared workspace account: %w", err)
		}
		logger.Warn("authentication is optional: requests without a token use the shared workspace")
	}

	// Step 5: set up live alert delivery: the hub manages connected browsers, and the
	// dispatcher sends new alerts to those browsers in the background.
	// The "go" keyword starts a goroutine: a lightweight background worker
	// that runs at the same time as the rest of the program.
	hub := realtime.NewHub(cfg.AllowedOrigins.Allows, logger)
	dispatcher := realtime.NewDispatcher(hub, logger)
	go dispatcher.Run(ctx)
	go pruneRefreshTokenFamilies(ctx, db, logger)

	// Step 6: build the web server and connect its API routes to the database and
	// alert services. The time limits prevent slow connections from tying up
	// server resources indefinitely.
	server := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: api.NewHandler(db, dispatcher, hub, api.Options{
			AllowedOrigins:  cfg.AllowedOrigins,
			JWTSecret:       []byte(cfg.JWTSecret),
			LocationLimiter: ratelimit.New(cfg.LocationRateLimit, cfg.LocationRateBurst),
			SharedUserID:    sharedUserID,
			Logger:          logger,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Shutdown does not track upgraded connections, so close them explicitly.
	// (WebSocket connections, used for live alerts, are "upgraded" from normal
	// HTTP and the standard shutdown routine does not know about them.)
	server.RegisterOnShutdown(hub.Close)

	// Step 7: start accepting browser and frontend requests without blocking the
	// shutdown signal checks below. The result of ListenAndServe arrives later
	// through the serveErr channel (a channel is a pipe between goroutines).
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("server listening", "port", cfg.Port, "auth_required", cfg.AuthRequired)
		serveErr <- server.ListenAndServe()
	}()

	// Step 8: keep running until the server stops by itself or the operating system
	// sends a shutdown signal. "select" waits for whichever happens first.
	select {
	case err := <-serveErr:
		// ErrServerClosed is the normal "I was asked to close" signal, not a fault.
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	// Step 9: give active requests up to the configured time to finish, then stop
	// accepting requests and close the server's connections.
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// pruneRefreshTokenFamilies is a background housekeeping job. Once a day it
// deletes login sessions ("refresh token families") that expired long ago, so
// the database does not fill up with stale records. It runs immediately on
// start-up and then every 24 hours until the server is told to stop.
func pruneRefreshTokenFamilies(ctx context.Context, db *store.Store, logger *slog.Logger) {
	// A ticker is an alarm clock that rings at a fixed interval.
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		// Delete up to 100 expired families per run. Errors are logged but do
		// not stop the server; a failed clean-up is not critical. The ctx.Err()
		// check avoids logging a noisy error that only happened because we are
		// shutting down.
		if _, err := db.PruneExpiredRefreshTokenFamilies(ctx, time.Now(), 100); err != nil && ctx.Err() == nil {
			logger.Error("prune expired refresh-token families", "error", err)
		}
		// Wait for either the shutdown signal or the next tick of the clock.
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
