-- name: CreateProblem :one
INSERT INTO problems (
    code, name, description, time_limit, memory_limit, points, partial,
    short_circuit, is_public, group_id, organization_id, pdf_url, source,
    summary, is_organization_private, is_manually_managed, is_full_markup,
    submission_source_visibility_mode, testcase_visibility_mode,
    testcase_result_visibility_mode, allow_view_feedback, date
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13,
    $14, $15, $16, $17, $18, $19, $20, $21, $22
)
RETURNING *;

-- name: GetProblemByID :one
SELECT * FROM problems WHERE id = $1;

-- name: GetProblemByCode :one
SELECT * FROM problems WHERE code = $1;

-- name: UpdateProblem :exec
UPDATE problems
SET name = $2, description = $3, time_limit = $4, memory_limit = $5,
    points = $6, partial = $7, short_circuit = $8, is_public = $9,
    group_id = $10, organization_id = $11, pdf_url = $12, source = $13,
    summary = $14, is_organization_private = $15, is_manually_managed = $16,
    is_full_markup = $17, submission_source_visibility_mode = $18,
    testcase_visibility_mode = $19, testcase_result_visibility_mode = $20,
    allow_view_feedback = $21, date = $22, updated_at = NOW()
WHERE id = $1;

-- name: SoftDeleteProblem :exec
UPDATE problems SET deleted_at = NOW() WHERE id = $1;

-- name: RestoreProblem :exec
UPDATE problems SET deleted_at = NULL WHERE id = $1;

-- name: ListProblems :many
SELECT id, code, name, points, partial, is_public, ac_rate, user_count,
       group_id, date, created_at
FROM problems
WHERE deleted_at IS NULL
ORDER BY code
LIMIT $1 OFFSET $2;

-- name: ListPublicProblems :many
SELECT id, code, name, points, partial, ac_rate, user_count, group_id, date
FROM problems
WHERE deleted_at IS NULL AND is_public = TRUE AND is_organization_private = FALSE
ORDER BY code
LIMIT $1 OFFSET $2;

-- name: CountProblems :one
SELECT COUNT(*) FROM problems WHERE deleted_at IS NULL;

-- name: CountPublicProblems :one
SELECT COUNT(*) FROM problems
WHERE deleted_at IS NULL AND is_public = TRUE AND is_organization_private = FALSE;

-- name: SearchProblems :many
SELECT id, code, name, points, ac_rate, user_count
FROM problems
WHERE deleted_at IS NULL AND is_public = TRUE
  AND (code ILIKE $1 OR name ILIKE $1)
ORDER BY code
LIMIT $2;

-- name: UpdateProblemStats :exec
UPDATE problems SET user_count = $2, ac_rate = $3, updated_at = NOW()
WHERE id = $1;

-- name: GetLanguageLimitsForProblem :many
SELECT ll.id, ll.language_id, l.key AS language_key, l.name AS language_name,
       ll.time_limit, ll.memory_limit
FROM language_limits ll
JOIN languages l ON l.id = ll.language_id
WHERE ll.problem_id = $1;

-- name: CreateLanguageLimit :one
INSERT INTO language_limits (problem_id, language_id, time_limit, memory_limit)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: AddProblemAuthor :exec
INSERT INTO problem_authors (problem_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: RemoveProblemAuthor :exec
DELETE FROM problem_authors WHERE problem_id = $1 AND user_id = $2;

-- name: GetProblemAuthors :many
SELECT u.id, u.username, u.display_name
FROM users u
JOIN problem_authors pa ON u.id = pa.user_id
WHERE pa.problem_id = $1;

-- name: GetProblemCurators :many
SELECT u.id, u.username, u.display_name
FROM users u
JOIN problem_curators pc ON u.id = pc.user_id
WHERE pc.problem_id = $1;

-- name: IsProblemAuthorOrCurator :one
SELECT EXISTS(
    SELECT 1 FROM problem_authors pa WHERE pa.problem_id = $1 AND pa.user_id = $2
    UNION
    SELECT 1 FROM problem_curators pc WHERE pc.problem_id = $1 AND pc.user_id = $2
) AS is_editor;

-- name: GetProblemAllowedLanguages :many
SELECT l.id, l.key, l.name, l.common_name, l.extension
FROM languages l
JOIN problem_allowed_languages pal ON l.id = pal.language_id
WHERE pal.problem_id = $1
ORDER BY l.key;

-- name: IsProblemAccessible :one
-- Returns true if the problem is visible to the given user:
-- public OR (org_private AND user is org member) OR user is author/curator OR user is staff
SELECT EXISTS(
    SELECT 1 FROM problems p
    WHERE p.id = $1 AND p.deleted_at IS NULL AND (
        p.is_public = TRUE
        OR EXISTS(SELECT 1 FROM problem_authors pa WHERE pa.problem_id = p.id AND pa.user_id = $2)
        OR EXISTS(SELECT 1 FROM problem_curators pc WHERE pc.problem_id = p.id AND pc.user_id = $2)
        OR EXISTS(SELECT 1 FROM problem_testers pt WHERE pt.problem_id = p.id AND pt.user_id = $2)
        OR (p.is_organization_private = TRUE AND EXISTS(
            SELECT 1 FROM organization_members om WHERE om.organization_id = p.organization_id AND om.user_id = $2
        ))
    )
) AS accessible;

-- name: GetProblemIDByCode :one
SELECT id FROM problems WHERE code = $1;

-- name: ListVisibleProblems :many
-- Visibility mirrors Django Problem.get_visible_problems(): public non-org
-- problems for everyone, plus org-private problems for members, plus anything
-- the user authors/curates/tests. Staff bypass via sqlc.arg(is_staff).
-- Optional filters: group, type, search term. Pass NULL to skip a filter.
SELECT p.id, p.code, p.name, p.points, p.partial, p.is_public,
       p.is_organization_private, p.organization_id,
       p.ac_rate, p.user_count, p.group_id, p.date, p.created_at
FROM problems p
WHERE p.deleted_at IS NULL
  AND (
    sqlc.arg(is_staff)::bool
    OR p.is_public = TRUE AND p.is_organization_private = FALSE
    OR (p.is_organization_private = TRUE AND EXISTS(
        SELECT 1 FROM organization_members om
        WHERE om.organization_id = p.organization_id AND om.user_id = sqlc.arg(user_id)))
    OR EXISTS(SELECT 1 FROM problem_authors pa WHERE pa.problem_id = p.id AND pa.user_id = sqlc.arg(user_id))
    OR EXISTS(SELECT 1 FROM problem_curators pc WHERE pc.problem_id = p.id AND pc.user_id = sqlc.arg(user_id))
    OR EXISTS(SELECT 1 FROM problem_testers pt WHERE pt.problem_id = p.id AND pt.user_id = sqlc.arg(user_id))
  )
  AND (sqlc.narg(group_id)::int IS NULL OR p.group_id = sqlc.narg(group_id))
  AND (sqlc.narg(type_id)::int IS NULL OR EXISTS(
        SELECT 1 FROM problem_type_mappings ptm
        WHERE ptm.problem_id = p.id AND ptm.type_id = sqlc.narg(type_id)))
  AND (sqlc.narg(search)::text IS NULL
       OR p.code ILIKE '%' || sqlc.narg(search) || '%'
       OR p.name ILIKE '%' || sqlc.narg(search) || '%')
  AND (sqlc.narg(min_points)::float8 IS NULL OR p.points >= sqlc.narg(min_points))
  AND (sqlc.narg(max_points)::float8 IS NULL OR p.points <= sqlc.narg(max_points))
  AND (sqlc.narg(is_public)::bool IS NULL OR p.is_public = sqlc.narg(is_public))
  AND (NOT sqlc.arg(hide_solved)::bool OR sqlc.arg(user_id) = 0 OR NOT EXISTS(
        SELECT 1 FROM submissions s
        WHERE s.problem_id = p.id AND s.user_id = sqlc.arg(user_id) AND s.result = 'AC'))
ORDER BY p.code
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: CountVisibleProblems :one
SELECT COUNT(*)
FROM problems p
WHERE p.deleted_at IS NULL
  AND (
    sqlc.arg(is_staff)::bool
    OR p.is_public = TRUE AND p.is_organization_private = FALSE
    OR (p.is_organization_private = TRUE AND EXISTS(
        SELECT 1 FROM organization_members om
        WHERE om.organization_id = p.organization_id AND om.user_id = sqlc.arg(user_id)))
    OR EXISTS(SELECT 1 FROM problem_authors pa WHERE pa.problem_id = p.id AND pa.user_id = sqlc.arg(user_id))
    OR EXISTS(SELECT 1 FROM problem_curators pc WHERE pc.problem_id = p.id AND pc.user_id = sqlc.arg(user_id))
    OR EXISTS(SELECT 1 FROM problem_testers pt WHERE pt.problem_id = p.id AND pt.user_id = sqlc.arg(user_id))
  )
  AND (sqlc.narg(group_id)::int IS NULL OR p.group_id = sqlc.narg(group_id))
  AND (sqlc.narg(type_id)::int IS NULL OR EXISTS(
        SELECT 1 FROM problem_type_mappings ptm
        WHERE ptm.problem_id = p.id AND ptm.type_id = sqlc.narg(type_id)))
  AND (sqlc.narg(search)::text IS NULL
       OR p.code ILIKE '%' || sqlc.narg(search) || '%'
       OR p.name ILIKE '%' || sqlc.narg(search) || '%')
  AND (sqlc.narg(min_points)::float8 IS NULL OR p.points >= sqlc.narg(min_points))
  AND (sqlc.narg(max_points)::float8 IS NULL OR p.points <= sqlc.narg(max_points))
  AND (sqlc.narg(is_public)::bool IS NULL OR p.is_public = sqlc.narg(is_public))
  AND (NOT sqlc.arg(hide_solved)::bool OR sqlc.arg(user_id) = 0 OR NOT EXISTS(
        SELECT 1 FROM submissions s
        WHERE s.problem_id = p.id AND s.user_id = sqlc.arg(user_id) AND s.result = 'AC'));

-- name: ComputeProblemStats :one
-- AC user count and acceptance rate, excluding unlisted users (as Django does).
SELECT
    COUNT(DISTINCT s.user_id) FILTER (WHERE s.result = 'AC')::bigint AS ac_users,
    COUNT(*)::bigint AS total_submissions,
    COUNT(*) FILTER (WHERE s.result = 'AC')::bigint AS ac_submissions
FROM submissions s
JOIN users u ON u.id = s.user_id
WHERE s.problem_id = $1 AND u.is_unlisted = FALSE;

-- name: ListProblemSubmissionsForRescore :many
SELECT id, case_points, case_total FROM submissions
WHERE problem_id = $1 AND status = 'D';

-- name: RescoreSubmission :exec
UPDATE submissions SET points = $2 WHERE id = $1;

-- name: GetProblemTranslations :many
SELECT id, language, name, description FROM problem_translations
WHERE problem_id = $1 ORDER BY language;

-- name: GetProblemTranslation :one
SELECT id, language, name, description FROM problem_translations
WHERE problem_id = $1 AND language = $2;

-- name: ListProblemGroups :many
SELECT id, name, full_name FROM problem_groups ORDER BY name;

-- name: ListProblemTypes :many
SELECT id, name, full_name FROM problem_types ORDER BY name;

-- name: GetProblemTypes :many
SELECT pt.id, pt.name, pt.full_name
FROM problem_types pt
JOIN problem_type_mappings ptm ON pt.id = ptm.type_id
WHERE ptm.problem_id = $1 ORDER BY pt.name;

-- name: AddProblemCurator :exec
INSERT INTO problem_curators (problem_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: AddProblemType :exec
INSERT INTO problem_type_mappings (problem_id, type_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ClearProblemTypes :exec
DELETE FROM problem_type_mappings WHERE problem_id = $1;

-- name: AddProblemAllowedLanguage :exec
INSERT INTO problem_allowed_languages (problem_id, language_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ClearProblemAllowedLanguages :exec
DELETE FROM problem_allowed_languages WHERE problem_id = $1;

-- name: IsUserBannedFromProblem :one
SELECT EXISTS(
    SELECT 1 FROM problem_banned_users WHERE problem_id = $1 AND user_id = $2
) AS banned;

-- Problem data (checker/grader config), one row per problem.

-- name: GetProblemData :one
SELECT * FROM problem_data WHERE problem_id = $1;

-- name: UpsertProblemData :one
INSERT INTO problem_data (
    problem_id, zipfile, generator, output_prefix, output_limit, feedback,
    grader, grader_args, checker, checker_args, custom_checker,
    custom_validator, interactive_judge, unicode, nobigmath, "precision"
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (problem_id) DO UPDATE SET
    zipfile = EXCLUDED.zipfile, generator = EXCLUDED.generator,
    output_prefix = EXCLUDED.output_prefix, output_limit = EXCLUDED.output_limit,
    feedback = EXCLUDED.feedback, grader = EXCLUDED.grader,
    grader_args = EXCLUDED.grader_args, checker = EXCLUDED.checker,
    checker_args = EXCLUDED.checker_args, custom_checker = EXCLUDED.custom_checker,
    custom_validator = EXCLUDED.custom_validator,
    interactive_judge = EXCLUDED.interactive_judge, unicode = EXCLUDED.unicode,
    nobigmath = EXCLUDED.nobigmath, "precision" = EXCLUDED."precision"
RETURNING *;

-- Problem test cases (metadata; the files themselves live in storage).

-- name: ListProblemTestCases :many
SELECT tc.* FROM problem_test_cases tc
JOIN problem_data pd ON pd.id = tc.problem_data_id
WHERE pd.problem_id = $1
ORDER BY tc."order";

-- name: GetProblemTestCase :one
SELECT * FROM problem_test_cases WHERE id = $1;

-- name: CreateProblemTestCase :one
INSERT INTO problem_test_cases (
    problem_data_id, "order", type, input_file, output_file, points,
    is_pretest, output_prefix, output_limit, checker, checker_args, generator_args
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- name: UpdateProblemTestCase :exec
UPDATE problem_test_cases
SET "order" = $2, type = $3, input_file = $4, output_file = $5, points = $6,
    is_pretest = $7, output_prefix = $8, output_limit = $9,
    checker = $10, checker_args = $11, generator_args = $12
WHERE id = $1;

-- name: DeleteProblemTestCase :exec
DELETE FROM problem_test_cases WHERE id = $1;

-- name: DeleteProblemTestCasesByProblem :exec
DELETE FROM problem_test_cases
WHERE problem_data_id IN (SELECT id FROM problem_data WHERE problem_id = $1);
