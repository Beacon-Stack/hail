-- name: GetSetting :one
SELECT value FROM settings WHERE key = ?;

-- name: SetSetting :exec
INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at;

-- name: SetSettingIfUnset :execrows
-- Claims a setting for the first caller only.
INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (key) DO NOTHING;

-- name: GetUser :one
SELECT * FROM users WHERE id = ?;

-- name: GetUserByPlexAccount :one
SELECT * FROM users WHERE plex_account_id = ?;

-- name: CreateUser :one
INSERT INTO users (id, plex_account_id, name, avatar_url, role, created_at, last_seen_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: UpdateUserSeen :one
-- Refreshes what Plex says about a person when they sign in.
UPDATE users SET name = ?, avatar_url = ?, role = ?, last_seen_at = ?
WHERE id = ?
RETURNING *;

-- name: UpdateUserAccess :one
UPDATE users SET role = ?, blocked = ? WHERE id = ?
RETURNING *;

-- name: ListUsers :many
SELECT * FROM users ORDER BY role, name COLLATE NOCASE;

-- name: CountAdmins :one
SELECT COUNT(*) FROM users WHERE role = 'admin' AND blocked = FALSE;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?);

-- name: GetSessionUser :one
-- The person a live session belongs to. Blocked people have none.
SELECT u.* FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = ? AND s.expires_at > ? AND u.blocked = FALSE;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = ?;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = ?;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at <= ?;
