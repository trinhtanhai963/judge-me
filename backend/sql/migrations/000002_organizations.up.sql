CREATE TABLE organizations (
    id SERIAL PRIMARY KEY,
    name VARCHAR(150) NOT NULL,
    slug VARCHAR(150) UNIQUE NOT NULL,
    short_name VARCHAR(50),
    about TEXT DEFAULT '',
    logo_override_image VARCHAR(256),
    is_open BOOLEAN DEFAULT FALSE,
    is_unlisted BOOLEAN DEFAULT FALSE,
    slots INTEGER DEFAULT 0,
    access_code VARCHAR(7),
    performance_points DOUBLE PRECISION DEFAULT 0,
    member_count INTEGER DEFAULT 0,
    current_consumed_credit DOUBLE PRECISION DEFAULT 0,
    paid_credit DOUBLE PRECISION DEFAULT 0,
    free_credit DOUBLE PRECISION DEFAULT 0,
    monthly_free_credit_limit DOUBLE PRECISION DEFAULT 100,
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE organization_members (
    id SERIAL PRIMARY KEY,
    organization_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    joined_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(organization_id, user_id)
);

CREATE TABLE organization_admins (
    id SERIAL PRIMARY KEY,
    organization_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    UNIQUE(organization_id, user_id)
);

CREATE TABLE organization_requests (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    organization_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    reason TEXT DEFAULT '',
    state VARCHAR(1) DEFAULT 'P', -- state: P=pending, A=approved, R=rejected
    created_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX idx_org_members_org_id ON organization_members(organization_id);
CREATE INDEX idx_org_members_user_id ON organization_members(user_id);
CREATE INDEX idx_org_admins_org_id ON organization_admins(organization_id);
CREATE INDEX idx_org_admins_user_id ON organization_admins(user_id);
