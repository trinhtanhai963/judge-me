-- name: GetJudgeByName :one
SELECT * FROM judges WHERE name = $1;

-- name: CreateJudge :one
INSERT INTO judges (name, auth_key, tier, description)
VALUES ($1, $2, $3, $4)
RETURNING id, name, auth_key, is_blocked, is_disabled, tier, online, start_time, ping, load, description, last_ip, created_at;

-- name: DeleteJudgeByName :exec
DELETE FROM judges WHERE name = $1;

-- name: UpdateJudgeOnline :exec
UPDATE judges
SET online = $2, start_time = $3, last_ip = $4
WHERE id = $1;

-- name: SetJudgeOffline :exec
UPDATE judges SET online = FALSE WHERE id = $1;

-- name: UpdateJudgePingLoad :exec
UPDATE judges SET ping = $2, load = $3 WHERE name = $1;

-- name: ListOnlineJudges :many
SELECT * FROM judges WHERE online = TRUE ORDER BY name;

-- name: ListAllJudges :many
SELECT * FROM judges ORDER BY name;

-- name: SetJudgeDisabled :exec
UPDATE judges SET is_disabled = $2 WHERE name = $1;

-- name: DeleteRuntimeVersionsByJudge :exec
DELETE FROM runtime_versions WHERE judge_id = $1;

-- name: CreateRuntimeVersion :exec
INSERT INTO runtime_versions (language_id, judge_id, name, version, priority)
VALUES ($1, $2, $3, $4, $5);

-- name: ClearJudgeRuntimes :exec
DELETE FROM judge_runtimes WHERE judge_id = $1;

-- name: AddJudgeRuntime :exec
INSERT INTO judge_runtimes (judge_id, language_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: ClearJudgeProblems :exec
DELETE FROM judge_problems WHERE judge_id = $1;

-- name: AddJudgeProblem :exec
INSERT INTO judge_problems (judge_id, problem_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: GetLanguageByKey :one
SELECT * FROM languages WHERE key = $1;

-- name: GetLanguageByID :one
SELECT * FROM languages WHERE id = $1;

-- name: ListLanguages :many
SELECT * FROM languages ORDER BY key;

-- name: GetLanguageIDsByKeys :many
SELECT id, key FROM languages WHERE key = ANY($1::text[]);

-- name: GetProblemIDsByCodes :many
SELECT id, code FROM problems WHERE code = ANY($1::text[]);
