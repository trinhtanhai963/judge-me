-- name: CreateUser :one
INSERT INTO users (username, email, password_hash, display_name, timezone, language_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = $1;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: UpdateUserProfile :exec
UPDATE users
SET display_name = $2, about = $3, timezone = $4, language_id = $5,
    ace_theme = $6, site_theme = $7, math_engine = $8, updated_at = NOW()
WHERE id = $1;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = $2, updated_at = NOW() WHERE id = $1;

-- name: UpdateUserPoints :exec
UPDATE users
SET points = $2, performance_points = $3, problem_count = $4, updated_at = NOW()
WHERE id = $1;

-- name: UpdateUserRating :exec
UPDATE users SET rating = $2, max_rating = GREATEST(COALESCE(max_rating, 0), $2), updated_at = NOW()
WHERE id = $1;

-- name: UpdateUserLastAccess :exec
UPDATE users SET last_access = NOW(), ip = $2 WHERE id = $1;

-- name: SetUserCurrentContest :exec
UPDATE users SET current_contest_id = $2 WHERE id = $1;

-- name: ListUsers :many
SELECT id, username, display_name, points, performance_points, problem_count, rating, max_rating, avatar_url, is_unlisted
FROM users
WHERE is_active = TRUE AND is_unlisted = FALSE
ORDER BY performance_points DESC
LIMIT $1 OFFSET $2;

-- name: CountUsers :one
SELECT COUNT(*) FROM users WHERE is_active = TRUE AND is_unlisted = FALSE;

-- name: SearchUsers :many
SELECT id, username, display_name, performance_points, rating
FROM users
WHERE is_active = TRUE AND (username ILIKE $1 OR display_name ILIKE $1)
ORDER BY performance_points DESC
LIMIT $2;

-- name: GetUserOrganizations :many
SELECT o.id, o.name, o.slug, o.short_name, o.logo_override_image
FROM organizations o
JOIN organization_members om ON o.id = om.organization_id
WHERE om.user_id = $1
ORDER BY o.name;

-- name: UpdateUserMFA :exec
UPDATE users SET mfa_enabled = $2, totp_key = $3, scratch_codes = $4, updated_at = NOW()
WHERE id = $1;

-- name: GetUserProfile :one
SELECT id, username, email, display_name, about, timezone, language_id,
       ace_theme, site_theme, math_engine,
       is_active, is_staff, is_superuser, is_unlisted, email_verified,
       points, performance_points, problem_count, rating, max_rating,
       avatar_url, created_at, last_access
FROM users WHERE username = $1;

-- name: GetSubmissionHeatmap :many
SELECT date_trunc('day', date)::date AS day, COUNT(*) AS count
FROM submissions
WHERE user_id = $1 AND date >= $2
GROUP BY day
ORDER BY day;

-- name: GetUserSolvedCount :one
SELECT COUNT(DISTINCT s.problem_id) AS count
FROM submissions s
JOIN problems p ON p.id = s.problem_id
WHERE s.user_id = $1 AND s.result = 'AC'
  AND p.is_public IS TRUE
  AND COALESCE(p.is_organization_private, FALSE) IS FALSE
  AND p.deleted_at IS NULL;

-- name: GetUserBestSubmissionsPerProblem :many
SELECT DISTINCT ON (s.problem_id) s.problem_id, s.points
FROM submissions s
JOIN problems p ON p.id = s.problem_id
WHERE s.user_id = $1 AND s.result IS NOT NULL AND s.status = 'D'
  AND p.is_public IS TRUE
  AND COALESCE(p.is_organization_private, FALSE) IS FALSE
  AND p.deleted_at IS NULL
ORDER BY s.problem_id, s.points DESC;

-- name: SetEmailVerified :exec
UPDATE users SET email_verified = TRUE, updated_at = NOW() WHERE id = $1;

-- name: CreateEmailToken :one
INSERT INTO email_tokens (user_id, token_hash, purpose, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetEmailTokenByHash :one
SELECT * FROM email_tokens
WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > NOW();

-- name: MarkEmailTokenUsed :exec
UPDATE email_tokens SET used_at = NOW() WHERE id = $1;

-- name: InvalidateUserTokens :exec
UPDATE email_tokens SET used_at = NOW()
WHERE user_id = $1 AND purpose = $2 AND used_at IS NULL;

-- name: CountRecentTokensByUser :one
SELECT COUNT(*) FROM email_tokens
WHERE user_id = $1 AND purpose = $2 AND created_at > NOW() - INTERVAL '5 minutes';

-- name: CleanupExpiredTokens :exec
DELETE FROM email_tokens WHERE expires_at < NOW() OR used_at IS NOT NULL;
