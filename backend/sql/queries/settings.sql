-- name: ListMiscConfigs :many
SELECT id, key, value FROM misc_configs ORDER BY key;

-- name: UpsertMiscConfig :exec
INSERT INTO misc_configs (key, value)
VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value;
