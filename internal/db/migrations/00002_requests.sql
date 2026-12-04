-- +goose Up

-- Something a person asked for.
CREATE TABLE requests (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind IN ('movie', 'show')),
    tmdb_id        INTEGER NOT NULL,
    -- Copied when asked, so the list reads without calling Prism or Pilot.
    title          TEXT NOT NULL,
    year           INTEGER NOT NULL DEFAULT 0,
    poster_path    TEXT NOT NULL DEFAULT '',
    -- pending: waiting for an admin. processing: handed to Prism or Pilot,
    -- not ready yet. failed: handing it over went wrong; can be retried.
    status         TEXT NOT NULL DEFAULT 'pending'
                   CHECK (status IN ('pending', 'processing', 'available', 'declined', 'failed')),
    note           TEXT NOT NULL DEFAULT '',
    decline_reason TEXT NOT NULL DEFAULT '',
    -- Why it failed, for the admin.
    error          TEXT NOT NULL DEFAULT '',
    -- The title's id in Prism or Pilot once it has been added there.
    target_id      TEXT NOT NULL DEFAULT '',
    decided_by     TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at     TEXT NOT NULL,
    decided_at     TEXT,
    available_at   TEXT
);

-- One request in progress per title: a second person asking joins it.
CREATE UNIQUE INDEX requests_one_open ON requests(kind, tmdb_id)
    WHERE status IN ('pending', 'processing', 'failed');
CREATE INDEX requests_user ON requests(user_id);
CREATE INDEX requests_status ON requests(status);

-- People who asked for something already asked for.
CREATE TABLE request_followers (
    request_id TEXT NOT NULL REFERENCES requests(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (request_id, user_id)
);

-- +goose Down

DROP TABLE request_followers;
DROP TABLE requests;
