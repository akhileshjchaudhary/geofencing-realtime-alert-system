// FILE OVERVIEW
// This file is the front door of the "store" package, the part of the backend
// that talks to the database. Think of the database as a filing cabinet and this
// package as the filing clerk: no other part of the program opens the drawers
// directly, it always asks the clerk. This particular file handles three jobs:
//   1. Opening the connection to the database when the server starts (Open).
//   2. Making sure the cabinet has the right drawers and labels before use
//      (Migrate runs the SQL scripts in the migrations folder, once each).
//   3. Small helpers that the other files in this package share, such as
//      recognising specific database errors and building the "WHERE" part of
//      a search.

// Package store persists the domain in PostgreSQL with PostGIS.
//
// "Persist" means "save so it survives a restart". PostgreSQL is the database
// product used, and PostGIS is its add-on for maps: it understands shapes such
// as polygons and points and can answer "is this point inside this shape?".
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// connectTimeout is how long Open keeps trying to reach the database before
	// giving up. When the app and the database start together (for example in
	// Docker Compose) the database can take a few seconds to be ready.
	connectTimeout = 60 * time.Second
	// connectBackoff is the pause between two connection attempts.
	connectBackoff = 2 * time.Second

	// migrationLockKey is an arbitrary constant that stops two instances
	// starting at once from migrating concurrently. PostgreSQL offers
	// "advisory locks": a numbered lock that any connection can hold. Whoever
	// holds lock number 74201963 is the one allowed to update the tables.
	migrationLockKey = 74201963

	// pgUniqueViolation is PostgreSQL's error code for "this value must be
	// unique but it already exists" (for example a duplicate email address).
	pgUniqueViolation = "23505"
	// pgForeignKeyViolation is the error code for "you referred to a record
	// that does not exist" (for example an alert rule for an unknown vehicle).
	pgForeignKeyViolation = "23503"
)

// migrationFiles holds the SQL scripts from the migrations folder, copied into
// the program itself at build time ("embedded"). The server therefore never
// needs the folder to exist on disk when it runs.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store is the PostgreSQL implementation of the application's persistence.
// Every function that reads or writes data hangs off this type. It owns a
// "pool": a small set of ready-made database connections that are shared and
// reused, because opening a fresh connection for every request would be slow.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to the database, retrying while it starts up. databaseURL is
// the address and credentials of the database, read from configuration. ctx
// (a "context") carries the signal to abandon the attempt if the program is
// told to stop while still connecting.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	// Prepare the connection pool. This only checks that the address is well
	// formed; no network traffic happens yet.
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database config: %w", err)
	}

	// Keep knocking on the door until the database answers or time runs out.
	deadline := time.Now().Add(connectTimeout)
	for {
		err = pool.Ping(ctx)
		if err == nil {
			return &Store{pool: pool}, nil
		}
		// Give up if the deadline passed or the program is shutting down.
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("connect to database: %w", err)
		}
		time.Sleep(connectBackoff)
	}
}

// Close releases all database connections. Called once when the server stops.
func (s *Store) Close() { s.pool.Close() }

// Ping verifies the database is reachable. The health-check endpoint uses it.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate applies any embedded migrations that have not yet run.
//
// A "migration" is a numbered SQL script that creates or changes tables. The
// scripts are applied in file-name order, and the database remembers which
// ones have already run (in the schema_migrations table), so starting the
// server many times is safe: each script runs exactly once.
func (s *Store) Migrate(ctx context.Context) error {
	// Take one dedicated connection from the pool for the whole procedure.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	// Grab the advisory lock so that if two copies of the server start at the
	// same time, only one of them updates the tables while the other waits.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrationLockKey); err != nil {
		return fmt.Errorf("take migration lock: %w", err)
	}
	defer func() {
		// The request context may already be cancelled, and a held lock would
		// otherwise stay with this pooled connection.
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, migrationLockKey)
	}()

	// Create the bookkeeping table that records which scripts have been run.
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("create migrations table: %w", err)
	}

	// List the embedded scripts and sort them so 001 runs before 002 and so on.
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Strings(names)

	// Apply each script in turn; the first failure stops the server start-up.
	for _, name := range names {
		if err := applyMigration(ctx, conn.Conn(), name); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// applyMigration runs one SQL script unless the bookkeeping table says it has
// already run. The whole file is sent to the database as a single script, so
// SQL comments (lines starting with --) inside it are simply ignored.
func applyMigration(ctx context.Context, conn *pgx.Conn, name string) error {
	// Load the script text from the embedded files.
	script, err := migrationFiles.ReadFile(name)
	if err != nil {
		return err
	}
	// A "transaction" groups several database steps so they either all
	// succeed or all roll back together. Here the bookkeeping entry and the
	// script itself are one unit: a half-applied script is never recorded as
	// done.
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		// Try to record the script name. "ON CONFLICT DO NOTHING" means that
		// if the name is already there, nothing is inserted and no error is
		// raised.
		tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT DO NOTHING`, name)
		if err != nil {
			return err
		}
		// Zero rows inserted means the name was already present: skip it.
		if tag.RowsAffected() == 0 {
			return nil // already applied
		}
		// Otherwise run the script now.
		_, err = tx.Exec(ctx, string(script))
		return err
	})
}

// isPgError reports whether err is a PostgreSQL error with the given code.
// The database describes problems with five-character codes; this helper lets
// the rest of the package ask "was that a duplicate?" in one line.
func isPgError(err error, code string) (*pgconn.PgError, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == code {
		return pgErr, true
	}
	return nil, false
}

// conditions accumulates a parameterised WHERE clause.
//
// In SQL (the language used to ask the database questions) the WHERE part of
// a query lists the filters, for example "WHERE user_id = 7 AND category =
// 'toll_zone'". This small helper collects such filters one at a time, so a
// listing function can add only the filters the caller actually asked for.
// Values are never pasted into the text; they are passed separately as
// numbered placeholders ($1, $2, ...) which keeps the queries safe from
// "SQL injection" attacks.
type conditions struct {
	// clauses holds the filter texts, each with its placeholder number filled in.
	clauses []string
	// args holds the actual values, in the same order as the placeholders.
	args []any
}

// add appends a clause whose single %d placeholder receives the argument's
// parameter number. For example add("user_id = $%d", 7) stores "user_id = $1"
// and remembers 7 as the first argument.
func (c *conditions) add(clause string, arg any) {
	c.args = append(c.args, arg)
	c.clauses = append(c.clauses, fmt.Sprintf(clause, len(c.args)))
}

// where joins the collected filters into " WHERE a AND b AND c", or returns an
// empty string when there are no filters at all.
func (c *conditions) where() string {
	if len(c.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(c.clauses, " AND ")
}

// pageClause returns a LIMIT/OFFSET clause and the arguments including the
// paging values. A LIMIT of NULL means no limit in PostgreSQL.
//
// "Paging" means returning results in chunks, like pages of a book: LIMIT is
// how many rows to return and OFFSET is how many to skip first. A limit of 0
// is turned into NULL, which PostgreSQL treats as "return everything".
func (c *conditions) pageClause(limit, offset int) (string, []any) {
	// Copy the filter values and add the two paging values on the end.
	args := append(append([]any{}, c.args...), limit, offset)
	return fmt.Sprintf(" LIMIT NULLIF($%d::bigint, 0) OFFSET $%d::bigint", len(args)-1, len(args)), args
}
