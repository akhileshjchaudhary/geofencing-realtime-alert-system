// FILE OVERVIEW
// This file is the filing clerk for user accounts. It is the only code that
// reads and writes the "app_users" drawer of the database. It can:
//   - create a new account when someone registers (CreateUser),
//   - look an account up by email when someone logs in (UserByEmail),
//   - make sure a special "shared workspace" account exists, used only when
//     the server is configured to run without logins (EnsureSharedUser).
// Passwords are never stored as typed. The caller gives this file a "hash", a
// scrambled fingerprint of the password that cannot be turned back into the
// original text.

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

// CreateUser saves a new account. Email addresses are unique regardless of case.
// passwordHash is the scrambled password fingerprint, never the password itself.
// If the email is already taken the caller receives a "conflict" error, which
// the web layer turns into a friendly "already exists" message.
func (s *Store) CreateUser(ctx context.Context, email, passwordHash string) (model.User, error) {
	var user model.User
	// Insert the row and read back the ID the database assigned to it.
	err := s.pool.QueryRow(ctx, `
		INSERT INTO app_users (email, password_hash)
		VALUES ($1, $2)
		RETURNING id, email`, email, passwordHash,
	).Scan(&user.ID, &user.Email)
	// A "unique violation" means another account already uses this email.
	if _, duplicate := isPgError(err, pgUniqueViolation); duplicate {
		return model.User{}, model.Conflict("an account with this email already exists")
	}
	if err != nil {
		return model.User{}, fmt.Errorf("create account: %w", err)
	}
	return user, nil
}

// UserByEmail finds an account for login. The boolean is false when no account
// matches, keeping that expected case separate from database failures.
// The returned record includes the password hash so the login code can compare
// it against the password the person typed.
func (s *Store) UserByEmail(ctx context.Context, email string) (model.User, bool, error) {
	var user model.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, email, password_hash
		FROM app_users
		WHERE email = $1`, email,
	).Scan(&user.ID, &user.Email, &user.PasswordHash)
	// "No rows" is not a failure: it simply means nobody registered this email.
	if errors.Is(err, pgx.ErrNoRows) {
		return model.User{}, false, nil
	}
	if err != nil {
		return model.User{}, false, fmt.Errorf("find account: %w", err)
	}
	return user, true, nil
}

// SharedUserEmail identifies the account that requests without an access
// token act as when authentication is optional. Its password hash is not a
// valid bcrypt hash, so nobody can log in to it.
const SharedUserEmail = "shared@workspace.local"

// EnsureSharedUser creates the shared workspace account if it does not exist
// and returns its ID. It runs once at start-up when the AUTH_REQUIRED setting
// is false. Running it again is harmless: the "ON CONFLICT ... DO UPDATE"
// part (an "upsert", insert-or-update) makes the existing row be returned
// instead of creating a duplicate.
func (s *Store) EnsureSharedUser(ctx context.Context) (int64, error) {
	var id int64
	// The password hash '*' can never match a real password, so the account
	// cannot be logged into; it exists only to own data.
	err := s.pool.QueryRow(ctx, `
		INSERT INTO app_users (email, password_hash)
		VALUES ($1, '*')
		ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
		RETURNING id`, SharedUserEmail,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("ensure shared workspace account: %w", err)
	}
	return id, nil
}
