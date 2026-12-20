CREATE TABLE users (
    id SERIAL PRIMARY KEY,
    username VARCHAR(150) UNIQUE NOT NULL,
    email VARCHAR(254) UNIQUE NOT NULL,
    password_hash VARCHAR(256) NOT NULL,
    display_name VARCHAR(150),
    about TEXT DEFAULT '',
    timezone VARCHAR(50) DEFAULT 'UTC',
    language_id VARCHAR(32) DEFAULT 'PY3',
    ace_theme VARCHAR(30) DEFAULT 'github',
    site_theme VARCHAR(10) DEFAULT 'light',
    math_engine VARCHAR(10) DEFAULT 'auto',
    is_active BOOLEAN DEFAULT TRUE,
    is_staff BOOLEAN DEFAULT FALSE,
    is_superuser BOOLEAN DEFAULT FALSE,
    is_unlisted BOOLEAN DEFAULT FALSE,
    points DOUBLE PRECISION DEFAULT 0,
    performance_points DOUBLE PRECISION DEFAULT 0,
    problem_count INTEGER DEFAULT 0,
    rating INTEGER,
    max_rating INTEGER,
    current_contest_id INTEGER,  -- FK added later
    ip INET,
    last_access TIMESTAMPTZ,
    mfa_enabled BOOLEAN DEFAULT FALSE,
    totp_key VARCHAR(256),
    scratch_codes VARCHAR(500),  -- JSON array
    avatar_url VARCHAR(256),
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX idx_users_username ON users(username);
CREATE INDEX idx_users_performance_points ON users(performance_points DESC);
CREATE INDEX idx_users_rating ON users(rating DESC NULLS LAST);

CREATE TABLE webauthn_credentials (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(64) NOT NULL,
    credential_id BYTEA NOT NULL,
    public_key BYTEA NOT NULL,
    sign_count INTEGER DEFAULT 0,
    created_at TIMESTAMPTZ DEFAULT NOW()
);
