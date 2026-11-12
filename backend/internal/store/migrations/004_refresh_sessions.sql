-- FILE OVERVIEW
-- Fourth migration: adds the two tables behind "stay logged in". When someone
-- logs in they receive a long-lived "refresh token"; each time it is used it is
-- swapped for a new one, and all tokens from one login form a "family". If a
-- token that was already swapped is presented again (a sign it was stolen),
-- the whole family is cancelled. See refresh_sessions.go for the logic.
-- Tokens are stored only as 32-byte fingerprints (hashes), never in the clear.
-- "bytea" is the column type for raw bytes; octet_length counts those bytes.

-- refresh_token_families: one row per login that is allowed to stay alive.
CREATE TABLE refresh_token_families (
    -- family_id: a random 32-byte name for this login's chain of tokens.
    family_id    bytea PRIMARY KEY CHECK (octet_length(family_id) = 32),
    -- user_id: the account that logged in; deleting the account deletes
    -- its families.
    user_id      bigint NOT NULL REFERENCES app_users (id) ON DELETE CASCADE,
    -- created_at: when the login happened; set automatically.
    created_at   timestamptz NOT NULL DEFAULT now(),
    -- expires_at: the absolute end of this login, no matter how often the
    -- token is refreshed.
    expires_at   timestamptz NOT NULL,
    -- revoked_at: empty (NULL) while valid; set when logged out or when
    -- token reuse was detected.
    revoked_at   timestamptz
);

-- refresh_sessions: one row per individual refresh token ever issued.
CREATE TABLE refresh_sessions (
    -- token_hash: the fingerprint of the token the browser holds.
    token_hash       bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    -- family_id: which login chain this token belongs to.
    family_id        bytea NOT NULL REFERENCES refresh_token_families (family_id) ON DELETE CASCADE,
    -- created_at: when this token was issued; set automatically.
    created_at       timestamptz NOT NULL DEFAULT now(),
    -- expires_at: when this particular token stops working.
    expires_at       timestamptz NOT NULL,
    -- revoked_at: empty (NULL) until the token is used or cancelled.
    revoked_at       timestamptz,
    -- replaced_by_hash: the fingerprint of the token issued in its place,
    -- empty until the token has been swapped.
    replaced_by_hash bytea CHECK (replaced_by_hash IS NULL OR octet_length(replaced_by_hash) = 32)
);

-- Speed up "all logins of user X", the daily clean-up of expired families,
-- "all tokens in family Y", and expiry checks respectively.
CREATE INDEX refresh_token_families_user_idx ON refresh_token_families (user_id);
CREATE INDEX refresh_token_families_expiry_idx ON refresh_token_families (expires_at);
CREATE INDEX refresh_sessions_family_idx ON refresh_sessions (family_id);
CREATE INDEX refresh_sessions_expiry_idx ON refresh_sessions (expires_at);
