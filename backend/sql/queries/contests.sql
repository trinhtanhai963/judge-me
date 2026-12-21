-- name: CreateContest :one
INSERT INTO contests (
    key, name, description, start_time, end_time, is_visible, is_rated,
    format_name, organization_id, time_limit, frozen_last_minutes,
    is_organization_private, hide_problem_tags, scoreboard_visibility,
    run_pretests_only, use_clarifications, points_precision, rate_all,
    rate_disqualified, rating_floor, rating_ceiling, access_code, summary
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, ($10::bigint * INTERVAL '1 microsecond'), $11, $12, $13, $14,
          $15, $16, $17, $18, $19, $20, $21, $22, $23)
RETURNING id, key, name, description, terms, start_time, end_time, registration_start, registration_end, (EXTRACT(EPOCH FROM time_limit) * 1000000)::bigint AS time_limit, frozen_last_minutes, is_visible, is_rated, is_organization_private, hide_problem_tags, scoreboard_visibility, run_pretests_only, use_clarifications, format_name, format_config, og_image, summary, access_code, banned_users_reason, points_precision, rate_all, organization_id, created_at, rate_disqualified, rating_floor, rating_ceiling;

-- name: UpdateContest :one
UPDATE contests SET
    name = $2, description = $3, start_time = $4, end_time = $5,
    is_visible = $6, is_rated = $7, format_name = $8, organization_id = $9,
    time_limit = ($10::bigint * INTERVAL '1 microsecond'), frozen_last_minutes = $11, is_organization_private = $12,
    hide_problem_tags = $13, scoreboard_visibility = $14, run_pretests_only = $15,
    use_clarifications = $16, points_precision = $17, rate_all = $18,
    rate_disqualified = $19, rating_floor = $20, rating_ceiling = $21,
    access_code = $22, summary = $23
WHERE key = $1
RETURNING id, key, name, description, terms, start_time, end_time, registration_start, registration_end, (EXTRACT(EPOCH FROM time_limit) * 1000000)::bigint AS time_limit, frozen_last_minutes, is_visible, is_rated, is_organization_private, hide_problem_tags, scoreboard_visibility, run_pretests_only, use_clarifications, format_name, format_config, og_image, summary, access_code, banned_users_reason, points_precision, rate_all, organization_id, created_at, rate_disqualified, rating_floor, rating_ceiling;

-- name: DeleteContest :execrows
DELETE FROM contests WHERE key = $1;

-- name: ReplaceContestProblems :exec
DELETE FROM contest_problems WHERE contest_id = $1;

-- name: AddContestProblem :one
INSERT INTO contest_problems (contest_id, problem_id, points, partial, "order", short_name)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ReplaceContestAuthors :exec
DELETE FROM contest_authors WHERE contest_id = $1;

-- name: AddContestAuthor :exec
INSERT INTO contest_authors (contest_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: GetContestByKey :one
SELECT id, key, name, description, terms, start_time, end_time, registration_start, registration_end, (EXTRACT(EPOCH FROM time_limit) * 1000000)::bigint AS time_limit, frozen_last_minutes, is_visible, is_rated, is_organization_private, hide_problem_tags, scoreboard_visibility, run_pretests_only, use_clarifications, format_name, format_config, og_image, summary, access_code, banned_users_reason, points_precision, rate_all, organization_id, created_at, rate_disqualified, rating_floor, rating_ceiling FROM contests WHERE key = $1;

-- name: GetContestByID :one
SELECT id, key, name, description, terms, start_time, end_time, registration_start, registration_end, (EXTRACT(EPOCH FROM time_limit) * 1000000)::bigint AS time_limit, frozen_last_minutes, is_visible, is_rated, is_organization_private, hide_problem_tags, scoreboard_visibility, run_pretests_only, use_clarifications, format_name, format_config, og_image, summary, access_code, banned_users_reason, points_precision, rate_all, organization_id, created_at, rate_disqualified, rating_floor, rating_ceiling FROM contests WHERE id = $1;

-- name: ListContests :many
SELECT id, key, name, start_time, end_time, is_visible, is_rated,
       is_organization_private, format_name
FROM contests
WHERE is_visible = TRUE
ORDER BY start_time DESC
LIMIT $1 OFFSET $2;

-- name: ListCurrentContests :many
SELECT id, key, name, start_time, end_time, format_name
FROM contests
WHERE is_visible = TRUE AND start_time <= NOW() AND end_time > NOW()
ORDER BY end_time;

-- name: ListUpcomingContests :many
SELECT id, key, name, start_time, end_time, format_name
FROM contests
WHERE is_visible = TRUE AND start_time > NOW()
ORDER BY start_time
LIMIT $1;

-- name: ListPastContests :many
SELECT id, key, name, start_time, end_time, format_name, is_rated
FROM contests
WHERE is_visible = TRUE AND end_time <= NOW()
ORDER BY end_time DESC
LIMIT $1 OFFSET $2;

-- GetContestProblems reports whether the given user solved or merely attempted
-- each problem inside this contest. Pass user_id = 0 for anonymous callers.
-- name: GetContestProblems :many
SELECT cp.id, cp.problem_id, cp.points, cp.partial, cp."order", cp.short_name,
       p.code AS problem_code, p.name AS problem_name,
       COALESCE(us.solved, FALSE)::bool AS solved,
       COALESCE(us.attempted, FALSE)::bool AS attempted
FROM contest_problems cp
JOIN problems p ON cp.problem_id = p.id
LEFT JOIN (
    SELECT cs.problem_id,
           bool_or(cs.points >= cpi.points) AS solved,
           TRUE AS attempted
    FROM contest_submissions cs
    JOIN contest_problems cpi ON cs.problem_id = cpi.id
    JOIN contest_participations part ON cs.participation_id = part.id
    WHERE part.contest_id = $1 AND part.user_id = sqlc.arg(user_id)::int
    GROUP BY cs.problem_id
) us ON us.problem_id = cp.id
WHERE cp.contest_id = $1
ORDER BY cp."order";

-- name: CreateContestParticipation :one
INSERT INTO contest_participations (contest_id, user_id, virtual, real_start)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetContestParticipation :one
SELECT * FROM contest_participations
WHERE contest_id = $1 AND user_id = $2 AND virtual = $3;

-- name: UpdateContestParticipationScore :exec
UPDATE contest_participations
SET score = $2, cumtime = $3, tiebreaker = $4, format_data = $5
WHERE id = $1;

-- name: CreateContestSubmission :one
INSERT INTO contest_submissions (participation_id, submission_id, problem_id, points)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpdateContestSubmissionPoints :exec
UPDATE contest_submissions SET points = $2 WHERE id = $1;

-- GetContestRanking returns the scoreboard. Virtual participations are
-- included so the client can toggle them; live entries (virtual = 0) always
-- outrank virtual ones at equal score, matching the original site.
-- name: GetContestRanking :many
SELECT cp.id, cp.user_id, cp.score, cp.cumtime, cp.tiebreaker, cp.is_disqualified,
       cp.format_data, cp.virtual, cp.real_start,
       u.username, u.display_name, u.rating,
       -- COALESCE, not a bare subquery: a user with no organization yields NULL
       -- and database/sql refuses to scan NULL into string.
       COALESCE((SELECT o.name FROM organizations o
        JOIN organization_members om ON om.organization_id = o.id
        WHERE om.user_id = cp.user_id
        ORDER BY o.id LIMIT 1), '')::text AS organization
FROM contest_participations cp
JOIN users u ON cp.user_id = u.id
WHERE cp.contest_id = $1 AND cp.is_disqualified = FALSE
ORDER BY cp.virtual, cp.score DESC, cp.cumtime ASC, cp.tiebreaker ASC
LIMIT $2 OFFSET $3;

-- name: CountContestRanking :one
SELECT COUNT(*) FROM contest_participations
WHERE contest_id = $1 AND is_disqualified = FALSE;

-- FirstSolves reports, per contest problem, the earliest submission that
-- reached full points — used to paint the "first solve" cell.
-- name: GetContestFirstSolves :many
SELECT DISTINCT ON (cs.problem_id) cs.problem_id AS contest_problem_id,
       s.id AS submission_id, s.date::timestamptz AS first_solve_date
FROM contest_submissions cs
JOIN contest_problems cp ON cs.problem_id = cp.id
JOIN contest_participations part ON cs.participation_id = part.id
JOIN submissions s ON cs.submission_id = s.id
WHERE part.contest_id = $1 AND COALESCE(part.virtual, 0) = 0 AND part.is_disqualified = FALSE
  AND cs.points >= cp.points AND cp.points > 0 AND s.date IS NOT NULL
ORDER BY cs.problem_id, s.date, s.id;

-- NextVirtualNumber is the participation slot for a new virtual run; the table
-- has UNIQUE(contest_id, user_id, virtual) so each run needs a fresh number.
-- name: NextVirtualNumber :one
SELECT COALESCE(MAX(virtual), 0)::int + 1 AS next_virtual
FROM contest_participations
WHERE contest_id = $1 AND user_id = $2;

-- name: GetContestParticipationByID :one
SELECT * FROM contest_participations WHERE id = $1;

-- The contest a user is currently sitting in, resolved from
-- users.current_contest_id (which stores a *participation* id).
-- name: GetCurrentContestForUser :one
SELECT c.id, c.key, c.name, c.start_time, c.end_time, (EXTRACT(EPOCH FROM c.time_limit) * 1000000)::bigint AS time_limit,
       cp.virtual, cp.real_start
FROM contest_participations cp
JOIN contests c ON cp.contest_id = c.id
WHERE cp.id = $1;

-- name: CountContests :one
SELECT COUNT(*) FROM contests WHERE is_visible = TRUE;

-- name: GetContestSubmissionsForParticipation :many
SELECT cs.id AS contest_submission_id,
       cp.id AS contest_problem_id,
       p.id AS problem_id,
       cs.points AS contest_points,
       s.id AS submission_id,
       s.date AS submission_date
FROM contest_submissions cs
JOIN submissions s ON cs.submission_id = s.id
JOIN contest_problems cp ON cs.problem_id = cp.id
JOIN problems p ON cp.problem_id = p.id
WHERE cs.participation_id = $1;

-- name: GetContestProblemForSubmit :one
SELECT cp.id AS contest_problem_id,
       cp.contest_id,
       cp.problem_id,
       cp.points AS contest_points,
       cp.partial AS contest_partial,
       p.partial AS problem_partial,
       p.code AS problem_code
FROM contest_problems cp
JOIN problems p ON cp.problem_id = p.id
WHERE cp.contest_id = $1 AND cp.problem_id = $2;

-- name: GetContestSubmissionBySubmissionID :one
SELECT cs.id, cs.participation_id, cs.submission_id, cs.problem_id, cs.points,
       cp.points AS contest_problem_points, cp.partial AS contest_partial,
       p.partial AS problem_partial
FROM contest_submissions cs
JOIN contest_problems cp ON cs.problem_id = cp.id
JOIN problems p ON cp.problem_id = p.id
WHERE cs.submission_id = $1;


-- name: CreateRating :one
INSERT INTO ratings (user_id, contest_id, participation_id, rank, rating, mean, performance, volatility, last_rated)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetUserRatings :many
SELECT r.*, c.key AS contest_key, c.name AS contest_name
FROM ratings r
JOIN contests c ON r.contest_id = c.id
WHERE r.user_id = $1
ORDER BY r.last_rated DESC;

-- GetRatingCandidates mirrors the queryset in judge/ratings.py:rate_contest().
-- Ordering (is_disqualified, -score, cumtime, tiebreaker) is what tie_ranker
-- consumes, so it must not change. last_rating/last_mean/times come from the
-- user's most recent Rating row ordered by the rated contest's end_time.
-- name: GetRatingCandidates :many
WITH latest AS (
    SELECT DISTINCT ON (r.user_id) r.user_id, r.rating, r.mean
    FROM ratings r
    JOIN contests rc ON r.contest_id = rc.id
    ORDER BY r.user_id, rc.end_time DESC
), counts AS (
    SELECT user_id, COUNT(*) AS times FROM ratings GROUP BY user_id
)
SELECT
    cp.id AS participation_id,
    cp.user_id,
    cp.score,
    cp.cumtime,
    cp.tiebreaker,
    COALESCE(l.rating, 1200)::int AS last_rating,
    COALESCE(l.mean, 1500.0)::float8 AS last_mean,
    COALESCE(ct.times, 0)::bigint AS times_ranked
FROM contest_participations cp
LEFT JOIN latest l ON l.user_id = cp.user_id
LEFT JOIN counts ct ON ct.user_id = cp.user_id
WHERE cp.contest_id = $1
  AND cp.virtual = 0
  AND NOT EXISTS (
      SELECT 1 FROM contest_rate_exclude re
      WHERE re.contest_id = cp.contest_id AND re.user_id = cp.user_id
  )
  -- rate_all = false keeps only participations that actually submitted.
  AND (sqlc.arg(rate_all)::bool OR EXISTS (
      SELECT 1 FROM contest_submissions cs WHERE cs.participation_id = cp.id
  ))
  AND (sqlc.arg(rate_disqualified)::bool OR cp.is_disqualified = FALSE)
  AND (sqlc.narg(rating_floor)::int IS NULL OR COALESCE(l.rating, 1200) >= sqlc.narg(rating_floor)::int)
  AND (sqlc.narg(rating_ceiling)::int IS NULL OR COALESCE(l.rating, 1200) <= sqlc.narg(rating_ceiling)::int)
ORDER BY cp.is_disqualified, cp.score DESC, cp.cumtime, cp.tiebreaker;

-- Historical performances per user, most recent contest first — the
-- `historical_p` argument of recalculate_ratings().
-- name: GetHistoricalPerformances :many
SELECT r.user_id, r.performance
FROM ratings r
JOIN contests c ON r.contest_id = c.id
WHERE r.user_id = ANY(sqlc.arg(user_ids)::int[])
ORDER BY c.end_time DESC;

-- name: DeleteRatingsForContest :exec
DELETE FROM ratings WHERE contest_id = $1;

-- Sync users.rating with each user's newest Rating row, restricted to the
-- non-virtual participants of the contest just rated (Django does the same
-- with a Subquery on Profile).
-- name: SyncUserRatingsForContest :exec
UPDATE users u SET rating = (
    SELECT r.rating FROM ratings r
    JOIN contests rc ON r.contest_id = rc.id
    WHERE r.user_id = u.id
    ORDER BY rc.end_time DESC
    LIMIT 1
)
WHERE u.id IN (
    SELECT cp.user_id FROM contest_participations cp
    WHERE cp.contest_id = $1 AND cp.virtual = 0
);

-- name: AddContestRateExclude :exec
INSERT INTO contest_rate_exclude (contest_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: IsContestAccessible :one
SELECT EXISTS(
    SELECT 1 FROM contests c
    WHERE c.id = $1 AND (
        c.is_visible = TRUE
        OR EXISTS(SELECT 1 FROM contest_authors ca WHERE ca.contest_id = c.id AND ca.user_id = $2)
        OR EXISTS(SELECT 1 FROM contest_curators cc WHERE cc.contest_id = c.id AND cc.user_id = $2)
        OR EXISTS(SELECT 1 FROM contest_testers ct WHERE ct.contest_id = c.id AND ct.user_id = $2)
        OR (c.is_organization_private = TRUE AND EXISTS(
            SELECT 1 FROM contest_organizations co
            JOIN organization_members om ON om.organization_id = co.organization_id
            WHERE co.contest_id = c.id AND om.user_id = $2
        ))
    )
) AS accessible;

-- name: IsContestEditor :one
SELECT EXISTS(
    SELECT 1 FROM contest_authors ca WHERE ca.contest_id = $1 AND ca.user_id = $2
    UNION
    SELECT 1 FROM contest_curators cc WHERE cc.contest_id = $1 AND cc.user_id = $2
) AS is_editor;
