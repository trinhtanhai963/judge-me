-- Rating gating fields from Django's Contest model (judge/models/contest.py),
-- required by rate_contest() in judge/ratings.py.
ALTER TABLE contests ADD COLUMN rate_disqualified BOOLEAN DEFAULT TRUE;
ALTER TABLE contests ADD COLUMN rating_floor INTEGER;
ALTER TABLE contests ADD COLUMN rating_ceiling INTEGER;

-- Users excluded from rating for a specific contest (Django: Contest.rate_exclude).
CREATE TABLE contest_rate_exclude (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(contest_id, user_id)
);

-- rate_contest reads every rating of a user ordered by contest end_time,
-- and deletes prior ratings of a contest before re-rating.
CREATE INDEX idx_ratings_user_id ON ratings(user_id);
CREATE INDEX idx_ratings_contest_id ON ratings(contest_id);
