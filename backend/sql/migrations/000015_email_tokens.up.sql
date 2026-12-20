ALTER TABLE users ADD COLUMN email_verified BOOLEAN DEFAULT FALSE;
UPDATE users SET email_verified = TRUE;

CREATE TABLE email_tokens (
    id SERIAL PRIMARY KEY,
    user_id INT REFERENCES users(id) ON DELETE CASCADE,
    token_hash VARCHAR(128) NOT NULL,
    purpose VARCHAR(20) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    used_at TIMESTAMPTZ
);

CREATE INDEX idx_email_tokens_hash ON email_tokens(token_hash) WHERE used_at IS NULL;
CREATE INDEX idx_email_tokens_user_purpose ON email_tokens(user_id, purpose);
CREATE INDEX idx_email_tokens_expires ON email_tokens(expires_at);
