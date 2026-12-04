-- +goose Up

-- Things the app decides once and keeps: its identity towards plex.tv,
-- and which Plex server's people may sign in.
CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- Everyone who has signed in. A person is their Plex account; there are
-- no passwords here.
CREATE TABLE users (
    id              TEXT PRIMARY KEY,
    plex_account_id INTEGER NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    avatar_url      TEXT NOT NULL DEFAULT '',
    -- admin: runs the app. requester: may ask for things.
    role            TEXT NOT NULL DEFAULT 'requester' CHECK (role IN ('admin', 'requester')),
    -- A blocked person cannot sign in and their sessions stop working.
    blocked         BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TEXT NOT NULL,
    last_seen_at    TEXT NOT NULL
);

-- Browser sessions. token_hash is the SHA-256 of the cookie's value, so
-- a copy of this table does not let anyone in.
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

-- +goose Down

DROP TABLE sessions;
DROP TABLE users;
DROP TABLE settings;
