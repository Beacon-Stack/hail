-- name: CreateRequest :one
INSERT INTO requests (id, user_id, kind, tmdb_id, title, year, poster_path, note, all_seasons, seasons, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetRequest :one
SELECT * FROM requests WHERE id = ?;

-- name: GetOpenRequest :one
-- The request in progress for a title, if there is one.
SELECT * FROM requests
WHERE kind = ? AND tmdb_id = ? AND status IN ('pending', 'processing', 'failed');

-- name: AddFollower :execrows
-- Changes no row for someone who has already joined.
INSERT INTO request_followers (request_id, user_id, created_at) VALUES (?, ?, ?)
ON CONFLICT DO NOTHING;

-- name: ListRequests :many
-- Every request, waiting ones first, with who asked and who decided.
SELECT r.*, u.name AS user_name, COALESCE(d.name, '') AS decided_by_name,
       (SELECT COUNT(*) FROM request_followers f WHERE f.request_id = r.id) AS followers
FROM requests r
JOIN users u ON u.id = r.user_id
LEFT JOIN users d ON d.id = r.decided_by
ORDER BY CASE r.status WHEN 'pending' THEN 0 WHEN 'failed' THEN 1 ELSE 2 END, r.created_at DESC;

-- name: ListRequestIDsForUser :many
-- The requests a person asked for or joined.
SELECT id FROM requests WHERE requests.user_id = sqlc.arg(user_id)
UNION
SELECT request_id FROM request_followers WHERE request_followers.user_id = sqlc.arg(user_id);

-- name: ListOpenRequests :many
SELECT * FROM requests WHERE status IN ('pending', 'processing', 'failed');

-- name: ListProcessingRequests :many
SELECT * FROM requests WHERE status = 'processing';

-- name: DecideRequest :execrows
-- Moves a request out of a state only if it is still in it, so two
-- admins deciding at once cannot both win.
UPDATE requests
SET status = sqlc.arg(status), decline_reason = sqlc.arg(decline_reason), error = sqlc.arg(error),
    target_id = sqlc.arg(target_id), decided_by = sqlc.arg(decided_by), decided_at = sqlc.arg(decided_at)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(from_status);

-- name: MarkRequestAvailable :execrows
UPDATE requests SET status = 'available', available_at = ?
WHERE id = ? AND status = 'processing';

-- name: WidenRequest :execrows
-- Adds seasons to a request nobody has decided on yet.
UPDATE requests SET all_seasons = ?, seasons = ?
WHERE id = ? AND status = 'pending';
