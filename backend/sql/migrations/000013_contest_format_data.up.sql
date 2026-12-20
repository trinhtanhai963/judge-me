-- Add format_data JSONB to store per-problem breakdown for scoreboards
ALTER TABLE contest_participations ADD COLUMN format_data JSONB DEFAULT '{}';

-- Ensure a submission is mapped to at most one contest submission entry
ALTER TABLE contest_submissions ADD CONSTRAINT contest_submissions_submission_id_key UNIQUE (submission_id);

-- Speed up participation recomputation
CREATE INDEX idx_contest_submissions_participation_id ON contest_submissions (participation_id);
