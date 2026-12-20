-- name: CreateSubmission :one
INSERT INTO submissions (user_id, problem_id, language_id, status, contest_object_id)
VALUES ($1, $2, $3, 'QU', $4)
RETURNING *;

-- name: CreateSubmissionSource :exec
INSERT INTO submission_sources (submission_id, source) VALUES ($1, $2);

-- name: GetSubmission :one
SELECT * FROM submissions WHERE id = $1;

-- name: GetSubmissionWithDetails :one
SELECT s.*,
       p.code AS problem_code, p.name AS problem_name, p.points AS problem_points,
       p.partial AS problem_partial, p.short_circuit AS problem_short_circuit,
       p.is_public AS problem_is_public, p.is_organization_private AS problem_is_org_private,
       p.testcase_result_visibility_mode AS problem_testcase_result_vis,
       l.key AS language_key, l.name AS language_name,
       l.file_only AS language_file_only, l.file_size_limit AS language_file_size_limit,
       u.username AS user_username
FROM submissions s
JOIN problems p ON s.problem_id = p.id
JOIN languages l ON s.language_id = l.id
JOIN users u ON s.user_id = u.id
WHERE s.id = $1;

-- name: GetSubmissionSource :one
SELECT source FROM submission_sources WHERE submission_id = $1;

-- name: GetSubmissionStatus :one
SELECT status FROM submissions WHERE id = $1;

-- name: UpdateSubmissionStatus :exec
UPDATE submissions SET status = $2 WHERE id = $1;

-- name: UpdateSubmissionProcessing :execrows
UPDATE submissions SET status = 'P', judged_on_id = $2
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: UpdateSubmissionGradingBegin :execrows
UPDATE submissions
SET status = 'G', is_pretested = $2, current_testcase = 1,
    batch = FALSE, judged_date = NOW()
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: UpdateSubmissionCurrentTestcase :exec
UPDATE submissions SET current_testcase = $2
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: UpdateSubmissionResult :execrows
UPDATE submissions
SET status = 'D', time = $2, memory = $3, points = $4,
    case_points = $5, case_total = $6, result = $7
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: UpdateSubmissionCompileError :exec
UPDATE submissions SET status = 'CE', result = 'CE', error = $2
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: UpdateSubmissionInternalError :exec
UPDATE submissions
SET status = 'IE', result = 'IE', error = $2,
    points = 0, case_points = 0, case_total = 0
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: UpdateSubmissionAborted :exec
UPDATE submissions SET status = 'AB', result = 'AB', points = 0
WHERE id = $1 AND status NOT IN ('D', 'CE');

-- name: UpdateSubmissionCompileMessage :exec
UPDATE submissions SET error = $2 WHERE id = $1;

-- name: ResetSubmissionForRejudge :exec
UPDATE submissions
SET status = 'QU', result = NULL, error = NULL, time = NULL, memory = NULL,
    points = NULL, case_points = 0, case_total = 0, current_testcase = 0,
    batch = FALSE, judged_on_id = NULL, judged_date = NULL,
    rejudged_date = NOW()
WHERE id = $1;

-- name: ResetSubmissionForIncompleteRun :exec
UPDATE submissions
SET status = 'QU', result = NULL, error = NULL, time = NULL, memory = NULL,
    points = NULL, case_points = 0, case_total = 0, current_testcase = 0,
    batch = FALSE, judged_on_id = NULL, judged_date = NULL
WHERE id = $1 AND status NOT IN ('AB', 'D', 'CE');

-- name: DeleteSubmissionTestCases :exec
DELETE FROM submission_test_cases WHERE submission_id = $1;

-- name: CreateSubmissionTestCase :exec
INSERT INTO submission_test_cases (
    submission_id, "case", status, time, memory, points, total, batch,
    feedback, extended_feedback, output
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: GetSubmissionTestCases :many
SELECT * FROM submission_test_cases
WHERE submission_id = $1
ORDER BY "case";

-- name: ListSubmissions :many
SELECT s.id, s.user_id, s.problem_id, s.language_id, s.date,
       s.time, s.memory, s.points, s.status, s.result,
       u.username AS user_username,
       p.code AS problem_code, p.name AS problem_name,
       l.key AS language_key, l.name AS language_name
FROM submissions s
JOIN users u ON s.user_id = u.id
JOIN problems p ON s.problem_id = p.id
JOIN languages l ON s.language_id = l.id
ORDER BY s.id DESC
LIMIT $1 OFFSET $2;

-- name: CountSubmissions :one
SELECT COUNT(*) FROM submissions;

-- name: ListUserSubmissions :many
SELECT s.id, s.problem_id, s.language_id, s.date,
       s.time, s.memory, s.points, s.status, s.result,
       p.code AS problem_code, p.name AS problem_name,
       l.key AS language_key
FROM submissions s
JOIN problems p ON s.problem_id = p.id
JOIN languages l ON s.language_id = l.id
WHERE s.user_id = $1
ORDER BY s.id DESC
LIMIT $2 OFFSET $3;

-- name: ListProblemSubmissions :many
SELECT s.id, s.user_id, s.language_id, s.date,
       s.time, s.memory, s.points, s.status, s.result,
       u.username AS user_username,
       l.key AS language_key
FROM submissions s
JOIN users u ON s.user_id = u.id
JOIN languages l ON s.language_id = l.id
WHERE s.problem_id = $1
ORDER BY s.id DESC
LIMIT $2 OFFSET $3;

-- name: GetSubmissionDataForJudge :one
SELECT s.id, s.problem_id, s.language_id, s.user_id, s.date, s.is_pretested, s.status,
       p.code AS problem_code, p.time_limit, p.memory_limit, p.short_circuit,
       l.key AS language_key, l.file_only, l.file_size_limit,
       ss.source,
       cp.id AS contest_participation_id, cp.virtual AS contest_virtual,
       ll.time_limit AS lang_time_limit, ll.memory_limit AS lang_memory_limit
FROM submissions s
JOIN problems p ON s.problem_id = p.id
JOIN languages l ON s.language_id = l.id
JOIN submission_sources ss ON ss.submission_id = s.id
LEFT JOIN contest_participations cp ON s.contest_object_id IS NOT NULL
    AND cp.contest_id = s.contest_object_id AND cp.user_id = s.user_id
LEFT JOIN language_limits ll ON ll.problem_id = s.problem_id AND ll.language_id = s.language_id
WHERE s.id = $1;

-- name: SetSubmissionBatch :exec
UPDATE submissions SET batch = TRUE WHERE id = $1;

-- name: MarkSubmissionInternalErrorOnDisconnect :exec
UPDATE submissions SET status = 'IE', result = 'IE', error = ''
WHERE id = $1 AND status NOT IN ('D', 'CE', 'AB');

-- name: GetSubmissionGradingInfo :one
SELECT s.id, s.user_id, s.contest_object_id, s.case_points, s.case_total,
       p.id AS problem_id, p.code AS problem_code, p.points AS problem_points,
       p.partial AS problem_partial, p.is_public AS problem_is_public,
       p.is_organization_private AS problem_is_org_private,
       p.testcase_result_visibility_mode AS testcase_visibility,
       l.key AS language_key
FROM submissions s
JOIN problems p ON s.problem_id = p.id
JOIN languages l ON s.language_id = l.id
WHERE s.id = $1;

-- name: CountUserProblemAttempts :one
SELECT COUNT(*)
FROM submissions
WHERE problem_id = $1 AND user_id = $2 AND date < $3
      AND status NOT IN ('CE', 'IE');

-- name: GetUserSolvedProblemIDs :many
SELECT DISTINCT problem_id
FROM submissions
WHERE user_id = $1 AND result = 'AC';

-- name: GetSubmissionVisibility :one
SELECT s.user_id, s.problem_id, p.submission_source_visibility_mode
FROM submissions s
JOIN problems p ON s.problem_id = p.id
WHERE s.id = $1;

-- name: ListSubmissionsFiltered :many
-- Pass NULL for any filter to skip it.
-- sqlc.narg(before) is a keyset cursor: pass the lowest id from the previous
-- page to continue. It replaces OFFSET, which degrades badly once the offset
-- grows into the tens of thousands (it materialises and discards every skipped
-- row). OFFSET is still accepted for shallow pages.
SELECT s.id, s.user_id, s.problem_id, s.language_id, s.date,
       s.time, s.memory, s.points, s.case_points, s.case_total, s.status, s.result, s.contest_object_id,
       u.username AS user_username,
       p.code AS problem_code, p.name AS problem_name, p.points AS problem_points,
       l.key AS language_key, l.name AS language_name,
       CASE WHEN (
           s.user_id = sqlc.narg(viewer_user_id)
           OR p.submission_source_visibility_mode = 'A'
           OR (
               p.submission_source_visibility_mode = 'S'
               AND EXISTS (
                   SELECT 1
                   FROM submissions solved
                   WHERE solved.user_id = sqlc.narg(viewer_user_id)
                     AND solved.problem_id = s.problem_id
                     AND solved.result = 'AC'
               )
           )
       ) THEN TRUE ELSE FALSE END AS can_view
FROM submissions s
JOIN users u ON s.user_id = u.id
JOIN problems p ON s.problem_id = p.id
JOIN languages l ON s.language_id = l.id
WHERE (sqlc.narg(user_id)::int IS NULL OR s.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(problem_id)::int IS NULL OR s.problem_id = sqlc.narg(problem_id))
  AND (sqlc.narg(language_id)::int IS NULL OR s.language_id = sqlc.narg(language_id))
  AND (sqlc.narg(status)::text IS NULL OR s.status = ANY(string_to_array(sqlc.narg(status), ',')))
  AND (sqlc.narg(result)::text IS NULL OR s.result = ANY(string_to_array(sqlc.narg(result), ',')))
  AND (sqlc.narg(contest_id)::int IS NULL OR s.contest_object_id = sqlc.narg(contest_id))
  AND (sqlc.narg(before)::int IS NULL OR s.id < sqlc.narg(before))
ORDER BY s.id DESC
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountSubmissionsFiltered :one
SELECT COUNT(*)
FROM submissions s
WHERE (sqlc.narg(user_id)::int IS NULL OR s.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(problem_id)::int IS NULL OR s.problem_id = sqlc.narg(problem_id))
  AND (sqlc.narg(language_id)::int IS NULL OR s.language_id = sqlc.narg(language_id))
  AND (sqlc.narg(status)::text IS NULL OR s.status = ANY(string_to_array(sqlc.narg(status), ',')))
  AND (sqlc.narg(result)::text IS NULL OR s.result = ANY(string_to_array(sqlc.narg(result), ',')))
  AND (sqlc.narg(contest_id)::int IS NULL OR s.contest_object_id = sqlc.narg(contest_id));

-- name: CountRecentSubmissionsByUser :one
-- Spam protection: how many submissions this user made in the last N seconds.
SELECT COUNT(*) FROM submissions
WHERE user_id = $1 AND date > NOW() - make_interval(secs => sqlc.arg(window_seconds)::float8);

-- name: ListSubmissionIDsForRejudge :many
SELECT id FROM submissions
WHERE problem_id = $1
  AND (sqlc.narg(language_id)::int IS NULL OR language_id = sqlc.narg(language_id))
  AND (sqlc.narg(result)::text IS NULL OR result = sqlc.narg(result))
ORDER BY id;
