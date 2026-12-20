DROP TABLE IF EXISTS contest_replay_snapshots;

ALTER TABLE plagiarism_reports
    DROP COLUMN IF EXISTS options_json,
    DROP COLUMN IF EXISTS error_message,
    DROP COLUMN IF EXISTS updated_at;
