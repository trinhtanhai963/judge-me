CREATE TABLE IF NOT EXISTS problem_testdata_snapshots (
    id BIGSERIAL PRIMARY KEY,
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    manifest_json JSONB NOT NULL,
    created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    note TEXT DEFAULT '',
    created_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(problem_id, version)
);

CREATE INDEX IF NOT EXISTS idx_problem_testdata_snapshots_problem
    ON problem_testdata_snapshots (problem_id, version DESC);
