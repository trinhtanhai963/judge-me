-- name: CreateOrganization :one
INSERT INTO organizations (name, slug, short_name, about, is_open)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetOrganizationBySlug :one
SELECT * FROM organizations WHERE slug = $1;

-- name: GetOrganizationByID :one
SELECT * FROM organizations WHERE id = $1;

-- name: ListOrganizations :many
SELECT id, name, slug, short_name, is_open, is_unlisted, member_count, performance_points
FROM organizations
WHERE is_unlisted = FALSE
ORDER BY performance_points DESC
LIMIT $1 OFFSET $2;

-- name: UpdateOrganization :exec
UPDATE organizations
SET name = $2, short_name = $3, about = $4, is_open = $5, logo_override_image = $6
WHERE id = $1;

-- name: AddOrganizationMember :exec
INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: RemoveOrganizationMember :exec
DELETE FROM organization_members WHERE organization_id = $1 AND user_id = $2;

-- name: IsOrganizationMember :one
SELECT EXISTS(
    SELECT 1 FROM organization_members WHERE organization_id = $1 AND user_id = $2
) AS is_member;

-- name: IsOrganizationAdmin :one
SELECT EXISTS(
    SELECT 1 FROM organization_admins WHERE organization_id = $1 AND user_id = $2
) AS is_admin;

-- name: GetOrganizationMembers :many
SELECT u.id, u.username, u.display_name, u.performance_points, u.rating, om.joined_at
FROM users u
JOIN organization_members om ON u.id = om.user_id
WHERE om.organization_id = $1
ORDER BY u.performance_points DESC
LIMIT $2 OFFSET $3;

-- name: UpdateOrganizationMemberCount :exec
UPDATE organizations SET member_count = (
    SELECT COUNT(*) FROM organization_members WHERE organization_id = $1
) WHERE id = $1;

-- name: UpdateOrganizationPP :exec
UPDATE organizations SET performance_points = $2 WHERE id = $1;

-- name: CreateOrganizationRequest :one
INSERT INTO organization_requests (user_id, organization_id, reason)
VALUES ($1, $2, $3)
RETURNING *;

-- name: ListPendingOrgRequests :many
SELECT orq.*, u.username, u.display_name
FROM organization_requests orq
JOIN users u ON orq.user_id = u.id
WHERE orq.organization_id = $1 AND orq.state = 'P'
ORDER BY orq.created_at;

-- name: UpdateOrgRequestState :exec
UPDATE organization_requests SET state = $2 WHERE id = $1;
