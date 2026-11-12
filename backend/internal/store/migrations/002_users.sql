-- FILE OVERVIEW
-- Second migration: adds the table of user accounts so people can register and
-- log in. It runs once, after 001_init.sql. Passwords are never stored as
-- typed; only a scrambled fingerprint ("hash") is kept, which cannot be turned
-- back into the original password.

-- app_users: one row per registered person.
CREATE TABLE app_users (
    -- id: a plain running number assigned by the database.
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- email: the login name. UNIQUE means no two accounts can share it.
    email         text NOT NULL UNIQUE,
    -- password_hash: the scrambled fingerprint of the password (bcrypt).
    password_hash text NOT NULL,
    -- created_at: when the account was created; set automatically.
    created_at    timestamptz NOT NULL DEFAULT now()
);
