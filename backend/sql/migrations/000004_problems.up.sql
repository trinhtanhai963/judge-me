CREATE TABLE problem_groups (
    id SERIAL PRIMARY KEY,
    name VARCHAR(20) UNIQUE,
    full_name VARCHAR(100)
);

CREATE TABLE problem_types (
    id SERIAL PRIMARY KEY,
    name VARCHAR(20) UNIQUE,
    full_name VARCHAR(100)
);

CREATE TABLE licenses (
    id SERIAL PRIMARY KEY,
    key VARCHAR(20) UNIQUE,
    link VARCHAR(256),
    name VARCHAR(256),
    display VARCHAR(256) DEFAULT '',
    icon VARCHAR(256) DEFAULT '',
    text TEXT
);

CREATE TABLE problems (
    id SERIAL PRIMARY KEY,
    code VARCHAR(32) UNIQUE NOT NULL,
    name VARCHAR(100) NOT NULL,
    description TEXT DEFAULT '',
    pdf_url VARCHAR(200) DEFAULT '',
    source VARCHAR(200) DEFAULT '',
    time_limit DOUBLE PRECISION NOT NULL,
    memory_limit INTEGER NOT NULL,
    points DOUBLE PRECISION NOT NULL,
    partial BOOLEAN DEFAULT FALSE,
    short_circuit BOOLEAN DEFAULT FALSE,
    is_public BOOLEAN DEFAULT FALSE,
    is_organization_private BOOLEAN DEFAULT FALSE,
    organization_id INTEGER REFERENCES organizations(id) ON DELETE SET NULL,
    is_manually_managed BOOLEAN DEFAULT FALSE,
    is_full_markup BOOLEAN DEFAULT FALSE,
    submission_source_visibility_mode CHAR(1) DEFAULT 'F',
    testcase_visibility_mode CHAR(1) DEFAULT 'O',
    testcase_result_visibility_mode CHAR(1) DEFAULT 'A',
    allow_view_feedback BOOLEAN DEFAULT FALSE,
    group_id INTEGER REFERENCES problem_groups(id) ON DELETE SET NULL,
    license_id INTEGER REFERENCES licenses(id) ON DELETE SET NULL,
    og_image VARCHAR(150) DEFAULT '',
    summary TEXT DEFAULT '',
    user_count INTEGER DEFAULT 0,
    ac_rate DOUBLE PRECISION DEFAULT 0,
    date TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE problem_authors (
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(problem_id, user_id)
);

CREATE TABLE problem_curators (
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(problem_id, user_id)
);

CREATE TABLE problem_testers (
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(problem_id, user_id)
);

CREATE TABLE problem_type_mappings (
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    type_id INTEGER NOT NULL REFERENCES problem_types(id) ON DELETE CASCADE,
    PRIMARY KEY(problem_id, type_id)
);

CREATE TABLE problem_allowed_languages (
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    language_id INTEGER NOT NULL REFERENCES languages(id) ON DELETE CASCADE,
    PRIMARY KEY(problem_id, language_id)
);

CREATE TABLE problem_banned_users (
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(problem_id, user_id)
);

CREATE TABLE language_limits (
    id SERIAL PRIMARY KEY,
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    language_id INTEGER NOT NULL REFERENCES languages(id) ON DELETE CASCADE,
    time_limit DOUBLE PRECISION NOT NULL,
    memory_limit INTEGER NOT NULL,
    UNIQUE(problem_id, language_id)
);

CREATE TABLE problem_translations (
    id SERIAL PRIMARY KEY,
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    language VARCHAR(7),
    name VARCHAR(100),
    description TEXT,
    UNIQUE(problem_id, language)
);

CREATE TABLE problem_clarifications (
    id SERIAL PRIMARY KEY,
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    description TEXT NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE solutions (
    id SERIAL PRIMARY KEY,
    problem_id INTEGER UNIQUE REFERENCES problems(id) ON DELETE CASCADE,
    is_public BOOLEAN DEFAULT FALSE,
    publish_on TIMESTAMPTZ,
    content TEXT NOT NULL
);

CREATE TABLE solution_authors (
    solution_id INTEGER NOT NULL REFERENCES solutions(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(solution_id, user_id)
);

CREATE INDEX idx_problems_visibility ON problems(is_public, is_organization_private, date DESC);
CREATE INDEX idx_problems_code ON problems(code);
CREATE INDEX idx_problems_search ON problems USING GIN (to_tsvector('english', code || ' ' || name));
