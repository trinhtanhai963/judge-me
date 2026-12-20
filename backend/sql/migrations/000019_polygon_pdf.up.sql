CREATE TABLE IF NOT EXISTS polygon_tasks (
    id BIGSERIAL PRIMARY KEY,
    problem_code VARCHAR(32),
    requested_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    mode VARCHAR(16) NOT NULL CHECK (mode IN ('import', 'update')),
    archive_path TEXT NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'extracting', 'converting', 'verifying', 'done', 'error')),
    progress INTEGER NOT NULL DEFAULT 0,
    summary_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_polygon_tasks_status_created
    ON polygon_tasks (status, created_at);

CREATE INDEX IF NOT EXISTS idx_polygon_tasks_requested_by
    ON polygon_tasks (requested_by, created_at DESC);

ALTER TABLE problems
    ADD COLUMN IF NOT EXISTS pdf_hash VARCHAR(64) DEFAULT '';
