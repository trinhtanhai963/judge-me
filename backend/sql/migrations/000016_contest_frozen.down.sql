ALTER TABLE contest_participations
    DROP COLUMN IF EXISTS frozen_score,
    DROP COLUMN IF EXISTS frozen_cumtime,
    DROP COLUMN IF EXISTS frozen_tiebreaker,
    DROP COLUMN IF EXISTS frozen_format_data;
