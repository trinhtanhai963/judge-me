DROP INDEX IF EXISTS idx_users_admin_status;

ALTER TABLE users
    DROP COLUMN IF EXISTS banned_by,
    DROP COLUMN IF EXISTS banned_at,
    DROP COLUMN IF EXISTS ban_reason;
