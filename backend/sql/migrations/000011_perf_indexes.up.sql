-- Performance indexes derived from EXPLAIN ANALYZE against the 1M-submission
-- seed profile. Each one closes a specific plan problem observed in
-- .agent/bench/bench-large.md; nothing here is speculative.

-- ProblemService.GetVisibleProblems tests membership by user_id alone, but
-- these tables only have PRIMARY KEY(problem_id, user_id). A composite index
-- cannot serve a lookup that omits its leading column, so the planner fell
-- back to a sequential scan re-executed once per candidate problem.
CREATE INDEX idx_problem_authors_user ON problem_authors(user_id);
CREATE INDEX idx_problem_curators_user ON problem_curators(user_id);
CREATE INDEX idx_problem_testers_user ON problem_testers(user_id);

-- Same shape, same reason: the banned-user check in SubmissionService.Submit
-- and the allowed-language lookup both filter on the trailing column.
CREATE INDEX idx_problem_banned_users_user ON problem_banned_users(user_id);
CREATE INDEX idx_problem_allowed_languages_language ON problem_allowed_languages(language_id);

-- ComputeProblemStats joins every submission for a problem against users just
-- to exclude unlisted accounts, which produced a full scan of users on each
-- call. That call happens after every single grading, so it sits directly on
-- judge throughput. A partial index keeps only the ~95% of rows that qualify.
CREATE INDEX idx_users_listed ON users(id) WHERE is_unlisted = FALSE;

-- ListProblemSubmissionsForRescore filters on (problem_id, status) but the
-- closest existing index is (problem_id, result), so status was applied as a
-- post-filter that discarded rows after reading them.
CREATE INDEX idx_sub_problem_status ON submissions(problem_id, status);

-- CalculatePoints runs GetUserBestSubmissionsPerProblem after every grading.
-- Including points makes it index-only, avoiding a heap fetch per row.
CREATE INDEX idx_sub_user_problem_points ON submissions(user_id, problem_id, points DESC)
    WHERE points IS NOT NULL;
