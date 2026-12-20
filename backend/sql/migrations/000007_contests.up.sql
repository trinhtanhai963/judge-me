CREATE TABLE contest_tags (
    id SERIAL PRIMARY KEY,
    name VARCHAR(20) UNIQUE,
    color VARCHAR(7),
    description TEXT DEFAULT ''
);

CREATE TABLE contests (
    id SERIAL PRIMARY KEY,
    key VARCHAR(32) UNIQUE NOT NULL,
    name VARCHAR(100) NOT NULL,
    description TEXT DEFAULT '',
    terms TEXT DEFAULT '',
    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ NOT NULL,
    registration_start TIMESTAMPTZ,
    registration_end TIMESTAMPTZ,
    time_limit INTERVAL,
    frozen_last_minutes INTEGER DEFAULT 0,
    is_visible BOOLEAN DEFAULT FALSE,
    is_rated BOOLEAN DEFAULT FALSE,
    is_organization_private BOOLEAN DEFAULT FALSE,
    hide_problem_tags BOOLEAN DEFAULT FALSE,
    scoreboard_visibility CHAR(1) DEFAULT 'V',
    run_pretests_only BOOLEAN DEFAULT FALSE,
    use_clarifications BOOLEAN DEFAULT FALSE,
    format_name VARCHAR(32) DEFAULT 'default',
    format_config JSONB DEFAULT '{}',
    og_image VARCHAR(150) DEFAULT '',
    summary TEXT DEFAULT '',
    access_code VARCHAR(32),
    banned_users_reason TEXT,
    points_precision INTEGER DEFAULT 3,
    rate_all BOOLEAN DEFAULT FALSE,
    organization_id INTEGER REFERENCES organizations(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE contest_authors (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(contest_id, user_id)
);

CREATE TABLE contest_curators (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(contest_id, user_id)
);

CREATE TABLE contest_testers (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(contest_id, user_id)
);

CREATE TABLE contest_problems (
    id SERIAL PRIMARY KEY,
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    points DOUBLE PRECISION NOT NULL,
    partial BOOLEAN DEFAULT TRUE,
    "order" INTEGER DEFAULT 0,
    short_name VARCHAR(10)
);

CREATE TABLE contest_participations (
    id SERIAL PRIMARY KEY,
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    virtual INTEGER DEFAULT 0,
    real_start TIMESTAMPTZ NOT NULL,
    score DOUBLE PRECISION DEFAULT 0,
    cumtime DOUBLE PRECISION DEFAULT 0,
    tiebreaker DOUBLE PRECISION DEFAULT 0,
    is_disqualified BOOLEAN DEFAULT FALSE,
    UNIQUE(contest_id, user_id, virtual)
);

CREATE TABLE contest_submissions (
    id SERIAL PRIMARY KEY,
    participation_id INTEGER NOT NULL REFERENCES contest_participations(id) ON DELETE CASCADE,
    submission_id INTEGER NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
    problem_id INTEGER NOT NULL REFERENCES contest_problems(id) ON DELETE CASCADE,
    points DOUBLE PRECISION DEFAULT 0
);

CREATE TABLE contest_announcements (
    id SERIAL PRIMARY KEY,
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    title VARCHAR(200),
    description TEXT,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE contest_organizations (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    organization_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    PRIMARY KEY(contest_id, organization_id)
);

CREATE TABLE contest_tag_mappings (
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    tag_id INTEGER NOT NULL REFERENCES contest_tags(id) ON DELETE CASCADE,
    PRIMARY KEY(contest_id, tag_id)
);

CREATE TABLE ratings (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    contest_id INTEGER NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    participation_id INTEGER NOT NULL REFERENCES contest_participations(id) ON DELETE CASCADE,
    rank INTEGER,
    rating INTEGER,
    mean DOUBLE PRECISION,
    performance DOUBLE PRECISION,
    volatility DOUBLE PRECISION,
    last_rated TIMESTAMPTZ
);

ALTER TABLE users ADD CONSTRAINT fk_users_current_contest FOREIGN KEY (current_contest_id) REFERENCES contest_participations(id) ON DELETE SET NULL;

ALTER TABLE submissions ADD CONSTRAINT fk_submissions_contest FOREIGN KEY (contest_object_id) REFERENCES contests(id) ON DELETE SET NULL;
