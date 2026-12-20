ALTER TABLE organizations
    DROP COLUMN IF EXISTS storage_used_bytes,
    DROP COLUMN IF EXISTS storage_quota_bytes;

DROP TABLE IF EXISTS admin_audit_logs;
DROP TABLE IF EXISTS plagiarism_reports;
DROP TABLE IF EXISTS contest_tag_mappings;
DROP TABLE IF EXISTS contest_tags;
DROP TABLE IF EXISTS short_urls;
DROP TABLE IF EXISTS flat_pages;
DROP TABLE IF EXISTS comment_revisions;
DROP TABLE IF EXISTS oauth_accounts;
DROP TABLE IF EXISTS api_tokens;
