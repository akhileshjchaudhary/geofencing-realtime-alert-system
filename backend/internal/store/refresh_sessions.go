// FILE OVERVIEW
// This file keeps track of "refresh tokens", the long-lived keys that let a
// logged-in browser stay logged in without typing the password again.
// Picture a cloakroom ticket: the browser hands in its ticket, the server
// checks it is genuine and unused, then issues a brand-new ticket and cancels
// the old one ("rotation"). All tickets issued from one login belong to the
// same "family". If an old, already-cancelled ticket is ever presented again,
// that is a sign the ticket was stolen, so the whole family is cancelled and
// the person must log in afresh. Tokens are stored only as "hashes"
// (scrambled fingerprints), so a leaked database does not leak usable keys.
// This file can create a session, rotate it, revoke it, and clean up expired
// families.

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/akhilesh/geofence-tracker/backend/internal/model"
	"github.com/jackc/pgx/v5"
)

// CreateRefreshSession starts a new token family at login and stores the
// first token in it. tokenHash is the fingerprint of the token the browser
// receives, familyID names the family, expiresAt is when this token stops
// working and familyExpiresAt is the absolute end of the whole family (after
// which no amount of rotating keeps the login alive).
func (s *Store) CreateRefreshSession(ctx context.Context, userID int64, tokenHash, familyID []byte, expiresAt, familyExpiresAt time.Time) error {
	// Family and first token are created together in one transaction.
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO refresh_token_families (family_id, user_id, expires_at)
			VALUES ($1, $2, $3)`, familyID, userID, familyExpiresAt); err != nil {
			return fmt.Errorf("create refresh-token family: %w", err)
		}
		// LEAST picks the earlier of the two dates, so a token can never
		// outlive its family.
		if _, err := tx.Exec(ctx, `
			INSERT INTO refresh_sessions (token_hash, family_id, expires_at)
			VALUES ($1, $2, LEAST($3::timestamptz, $4::timestamptz))`, tokenHash, familyID, expiresAt, familyExpiresAt); err != nil {
			return fmt.Errorf("create refresh token: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("create refresh session: %w", err)
	}
	return nil
}

// RotateRefreshSession swaps a presented token (oldHash) for a new one
// (newHash) and returns the account it belongs to. If the old token is
// unknown, expired or already used, the request is refused; a reused token
// additionally revokes its entire family as a safety measure.
func (s *Store) RotateRefreshSession(ctx context.Context, oldHash, newHash []byte, now, expiresAt time.Time) (model.User, error) {
	var (
		user           model.User
		invalidSession bool
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var (
			familyID      []byte
			sessionExpiry time.Time
			familyExpiry  time.Time
			tokenRevoked  *time.Time
			familyRevoked *time.Time
		)
		// Look the token up together with its family and lock both rows
		// ("FOR UPDATE") so two refreshes with the same token cannot race.
		// The revoked_at columns are nullable: empty means "still valid".
		err := tx.QueryRow(ctx, `
			SELECT t.family_id, f.user_id, t.expires_at, f.expires_at, t.revoked_at, f.revoked_at
			FROM refresh_sessions t
			JOIN refresh_token_families f ON f.family_id = t.family_id
			WHERE t.token_hash = $1
			FOR UPDATE OF t, f`, oldHash,
		).Scan(&familyID, &user.ID, &sessionExpiry, &familyExpiry, &tokenRevoked, &familyRevoked)
		if errors.Is(err, pgx.ErrNoRows) {
			return refreshUnauthorized()
		}
		if err != nil {
			return fmt.Errorf("find refresh session: %w", err)
		}

		// The token is unusable if it or its family was revoked or expired.
		// Presenting such a token is treated as possible theft: revoke the
		// family (COALESCE keeps the original revocation time if there was
		// one) and refuse.
		if tokenRevoked != nil || familyRevoked != nil || !now.Before(sessionExpiry) || !now.Before(familyExpiry) {
			invalidSession = true
			if _, err := tx.Exec(ctx, `
				UPDATE refresh_token_families
				SET revoked_at = COALESCE(revoked_at, $2)
				WHERE family_id = $1`, familyID, now); err != nil {
				return fmt.Errorf("revoke refresh token family: %w", err)
			}
			return nil
		}

		// Mark the old token as used and note which token replaced it.
		if _, err := tx.Exec(ctx, `
			UPDATE refresh_sessions
			SET revoked_at = $2, replaced_by_hash = $3
			WHERE token_hash = $1`, oldHash, now, newHash); err != nil {
			return fmt.Errorf("consume refresh session: %w", err)
		}
		// Issue the new token in the same family, capped by the family expiry.
		if _, err := tx.Exec(ctx, `
			INSERT INTO refresh_sessions (token_hash, family_id, expires_at)
			VALUES ($1, $2, LEAST($3::timestamptz, $4::timestamptz))`,
			newHash, familyID, expiresAt, familyExpiry); err != nil {
			return fmt.Errorf("create rotated refresh session: %w", err)
		}
		// Fetch the email so the caller can build a fresh access token.
		if err := tx.QueryRow(ctx, `SELECT email FROM app_users WHERE id = $1`, user.ID).Scan(&user.Email); err != nil {
			return fmt.Errorf("find refresh-session account: %w", err)
		}
		return nil
	})
	if err != nil {
		return model.User{}, err
	}
	// The transaction committed the family revocation; now report the refusal.
	if invalidSession {
		return model.User{}, refreshUnauthorized()
	}
	if user.ID == 0 {
		return model.User{}, refreshUnauthorized()
	}
	return user, nil
}

// RevokeRefreshSession is used at logout: it cancels the whole family of the
// presented token so none of its past or future tokens work. An unknown token
// is silently ignored, since the outcome (not logged in) is the same.
func (s *Store) RevokeRefreshSession(ctx context.Context, tokenHash []byte, now time.Time) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Find the family this token belongs to, locking the row.
		var familyID []byte
		err := tx.QueryRow(ctx, `
			SELECT family_id FROM refresh_sessions WHERE token_hash = $1 FOR UPDATE`, tokenHash,
		).Scan(&familyID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find refresh session to revoke: %w", err)
		}
		// Stamp the family as revoked, keeping an earlier stamp if present.
		if _, err := tx.Exec(ctx, `
			UPDATE refresh_token_families
			SET revoked_at = COALESCE(revoked_at, $2)
			WHERE family_id = $1`, familyID, now); err != nil {
			return fmt.Errorf("revoke refresh session family: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("revoke refresh session: %w", err)
	}
	return nil
}

// PruneExpiredRefreshTokenFamilies deletes up to limit families whose end
// date has passed, and returns how many it removed. A background task calls
// it once a day. Deleting a family also deletes its tokens (the table was
// created with ON DELETE CASCADE). "SKIP LOCKED" lets two servers prune at
// the same time without waiting on each other.
func (s *Store) PruneExpiredRefreshTokenFamilies(ctx context.Context, now time.Time, limit int) (int64, error) {
	if limit <= 0 {
		return 0, errors.New("refresh-token family prune limit must be positive")
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM refresh_token_families
		WHERE family_id IN (
			SELECT family_id
			FROM refresh_token_families
			WHERE expires_at <= $1
			ORDER BY expires_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)`, now, limit)
	if err != nil {
		return 0, fmt.Errorf("prune expired refresh-token families: %w", err)
	}
	return tag.RowsAffected(), nil
}

// refreshUnauthorized builds the standard "please log in again" error. The
// message is deliberately vague so an attacker learns nothing about why a
// token was rejected.
func refreshUnauthorized() error {
	return &model.Error{Kind: model.KindUnauthorized, Message: "refresh token is invalid or expired"}
}
