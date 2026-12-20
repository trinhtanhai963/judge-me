DROP INDEX IF EXISTS idx_ratings_contest_id;
DROP INDEX IF EXISTS idx_ratings_user_id;
DROP TABLE IF EXISTS contest_rate_exclude;
ALTER TABLE contests DROP COLUMN IF EXISTS rating_ceiling;
ALTER TABLE contests DROP COLUMN IF EXISTS rating_floor;
ALTER TABLE contests DROP COLUMN IF EXISTS rate_disqualified;
