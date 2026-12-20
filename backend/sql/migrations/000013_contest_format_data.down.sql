DROP INDEX IF EXISTS idx_contest_submissions_participation_id;
ALTER TABLE contest_submissions DROP CONSTRAINT IF EXISTS contest_submissions_submission_id_key;
ALTER TABLE contest_participations DROP COLUMN IF EXISTS format_data;
