CREATE TABLE languages (
    id SERIAL PRIMARY KEY,
    key VARCHAR(10) UNIQUE NOT NULL,
    name VARCHAR(20) NOT NULL,
    short_name VARCHAR(10),
    common_name VARCHAR(20) NOT NULL,
    ace_mode VARCHAR(20),
    pygments_name VARCHAR(20),
    template TEXT DEFAULT '',
    info VARCHAR(50) DEFAULT '',
    description TEXT DEFAULT '',
    extension VARCHAR(10) NOT NULL,
    file_only BOOLEAN DEFAULT FALSE,
    file_size_limit INTEGER DEFAULT 0,
    include_in_problem BOOLEAN DEFAULT FALSE
);

CREATE TABLE judges (
    id SERIAL PRIMARY KEY,
    name VARCHAR(50) UNIQUE NOT NULL,
    auth_key VARCHAR(100) NOT NULL,
    is_blocked BOOLEAN DEFAULT FALSE,
    is_disabled BOOLEAN DEFAULT FALSE,
    tier INTEGER DEFAULT 1 CHECK(tier > 0),
    online BOOLEAN DEFAULT FALSE,
    start_time TIMESTAMPTZ,
    ping DOUBLE PRECISION,
    load DOUBLE PRECISION,
    description TEXT DEFAULT '',
    last_ip INET,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

-- Note: problem_id FK deferred to 010
CREATE TABLE judge_problems (
    judge_id INTEGER NOT NULL REFERENCES judges(id) ON DELETE CASCADE,
    problem_id INTEGER NOT NULL
);

CREATE TABLE judge_runtimes (
    judge_id INTEGER NOT NULL REFERENCES judges(id) ON DELETE CASCADE,
    language_id INTEGER NOT NULL REFERENCES languages(id) ON DELETE CASCADE,
    PRIMARY KEY(judge_id, language_id)
);

CREATE TABLE runtime_versions (
    id SERIAL PRIMARY KEY,
    language_id INTEGER NOT NULL REFERENCES languages(id) ON DELETE CASCADE,
    judge_id INTEGER NOT NULL REFERENCES judges(id) ON DELETE CASCADE,
    name VARCHAR(64),
    version VARCHAR(64) DEFAULT '',
    priority INTEGER DEFAULT 0
);
