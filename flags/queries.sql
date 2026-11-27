-- name: ListFeatureFlags :many
SELECT * FROM feature_flags ORDER BY key;

-- name: GetFeatureFlag :one
SELECT * FROM feature_flags WHERE key = $1;

-- name: UpsertFeatureFlag :one
INSERT INTO feature_flags (key, enabled, description, updated_by)
VALUES (sqlc.arg(key), sqlc.arg(enabled), coalesce(sqlc.narg(description), ''), sqlc.narg(updated_by))
ON CONFLICT (key) DO UPDATE SET enabled = EXCLUDED.enabled,
  description = coalesce(sqlc.narg(description), feature_flags.description),
  updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;
