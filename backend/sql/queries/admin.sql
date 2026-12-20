-- name: GetAdminUserStats :one
SELECT
    COUNT(*)::bigint AS total,
    COUNT(*) FILTER (WHERE is_active = TRUE)::bigint AS active,
    COUNT(*) FILTER (WHERE is_active = FALSE)::bigint AS disabled
FROM users;

-- name: GetAdminProblemStats :one
SELECT
    COUNT(*) FILTER (WHERE deleted_at IS NULL)::bigint AS total,
    COUNT(*) FILTER (
        WHERE deleted_at IS NULL
          AND (is_public = FALSE OR is_public IS NULL)
    )::bigint AS private,
    COUNT(*) FILTER (WHERE deleted_at IS NOT NULL)::bigint AS deleted
FROM problems;

-- name: GetAdminSubmissionStats :one
SELECT
    COUNT(*) FILTER (WHERE date >= date_trunc('day', NOW()))::bigint AS today,
    COUNT(*) FILTER (WHERE status = 'QU')::bigint AS queued,
    COUNT(*) FILTER (WHERE status IN ('P', 'G'))::bigint AS grading,
    COUNT(*) FILTER (
        WHERE date >= date_trunc('day', NOW())
          AND status IN ('IE', 'CE')
    )::bigint AS failed_today
FROM submissions;

-- name: ListAdminUsers :many
SELECT id, username, email, display_name, is_active, is_staff, is_superuser,
       is_unlisted, points, performance_points, problem_count, rating,
       avatar_url, last_access, created_at, ban_reason, banned_at, banned_by
FROM users
WHERE (sqlc.narg(search)::text IS NULL
       OR username ILIKE '%' || sqlc.narg(search) || '%'
       OR email ILIKE '%' || sqlc.narg(search) || '%'
       OR display_name ILIKE '%' || sqlc.narg(search) || '%')
  AND (sqlc.narg(status)::text IS NULL
       OR sqlc.narg(status) = 'active' AND COALESCE(is_active, TRUE) = TRUE
       OR sqlc.narg(status) = 'disabled' AND COALESCE(is_active, TRUE) = FALSE)
  AND (sqlc.narg(role)::text IS NULL
       OR sqlc.narg(role) = 'user' AND COALESCE(is_staff, FALSE) = FALSE AND COALESCE(is_superuser, FALSE) = FALSE
       OR sqlc.narg(role) = 'staff' AND COALESCE(is_staff, FALSE) = TRUE AND COALESCE(is_superuser, FALSE) = FALSE
       OR sqlc.narg(role) = 'superuser' AND COALESCE(is_superuser, FALSE) = TRUE)
ORDER BY id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountAdminUsers :one
SELECT COUNT(*)
FROM users
WHERE (sqlc.narg(search)::text IS NULL
       OR username ILIKE '%' || sqlc.narg(search) || '%'
       OR email ILIKE '%' || sqlc.narg(search) || '%'
       OR display_name ILIKE '%' || sqlc.narg(search) || '%')
  AND (sqlc.narg(status)::text IS NULL
       OR sqlc.narg(status) = 'active' AND COALESCE(is_active, TRUE) = TRUE
       OR sqlc.narg(status) = 'disabled' AND COALESCE(is_active, TRUE) = FALSE)
  AND (sqlc.narg(role)::text IS NULL
       OR sqlc.narg(role) = 'user' AND COALESCE(is_staff, FALSE) = FALSE AND COALESCE(is_superuser, FALSE) = FALSE
       OR sqlc.narg(role) = 'staff' AND COALESCE(is_staff, FALSE) = TRUE AND COALESCE(is_superuser, FALSE) = FALSE
       OR sqlc.narg(role) = 'superuser' AND COALESCE(is_superuser, FALSE) = TRUE);

-- name: UpdateAdminUser :exec
UPDATE users
SET email = $2, display_name = $3, about = $4, timezone = $5,
    language_id = $6, is_active = $7, is_staff = $8,
    is_superuser = $9, is_unlisted = $10, updated_at = NOW()
WHERE id = $1;

-- name: ModerateUser :exec
UPDATE users
SET is_active = $2,
    ban_reason = CASE WHEN $2 THEN NULL ELSE $3 END,
    banned_at = CASE WHEN $2 THEN NULL ELSE NOW() END,
    banned_by = CASE WHEN $2 THEN NULL ELSE $4 END,
    updated_at = NOW()
WHERE id = $1;
