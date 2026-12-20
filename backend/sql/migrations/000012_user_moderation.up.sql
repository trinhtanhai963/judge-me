ALTER TABLE users
    ADD COLUMN ban_reason TEXT,
    ADD COLUMN banned_at TIMESTAMPTZ,
    ADD COLUMN banned_by INTEGER REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX idx_users_admin_status ON users(is_active, is_staff, is_superuser);
