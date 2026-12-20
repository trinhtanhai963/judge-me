CREATE TABLE IF NOT EXISTS contest_replay_snapshots (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    is_unfrozen BOOLEAN NOT NULL DEFAULT FALSE,
    version INTEGER NOT NULL DEFAULT 1,
    payload_gzip BYTEA NOT NULL,
    uncompressed_size INTEGER NOT NULL DEFAULT 0,
    computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (contest_id, is_unfrozen)
);

ALTER TABLE plagiarism_reports
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ DEFAULT NOW(),
    ADD COLUMN IF NOT EXISTS error_message TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS options_json JSONB DEFAULT '{}'::jsonb;
