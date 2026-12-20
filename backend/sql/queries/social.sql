-- name: CreateComment :one
INSERT INTO comments (author_id, page, body, parent_id)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetComment :one
SELECT c.*, u.username AS author_username
FROM comments c
JOIN users u ON c.author_id = u.id
WHERE c.id = $1;

-- name: ListCommentsByPage :many
SELECT c.*, u.username AS author_username, u.display_name AS author_display_name
FROM comments c
JOIN users u ON c.author_id = u.id
WHERE c.page = $1 AND c.hidden = FALSE
ORDER BY c.time;

-- name: HideComment :exec
UPDATE comments SET hidden = TRUE WHERE id = $1;

-- name: VoteComment :exec
INSERT INTO comment_votes (voter_id, comment_id, score) VALUES ($1, $2, $3)
ON CONFLICT (voter_id, comment_id) DO UPDATE SET score = $3;

-- name: UpdateCommentScore :exec
UPDATE comments SET score = (SELECT COALESCE(SUM(score), 0) FROM comment_votes WHERE comment_id = $1)
WHERE id = $1;

-- name: CreateBlogPost :one
INSERT INTO blog_posts (title, slug, content, publish_on, is_visible, author_id, organization_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetBlogPost :one
SELECT bp.*, u.username AS author_username
FROM blog_posts bp
JOIN users u ON bp.author_id = u.id
WHERE bp.id = $1;

-- name: ListBlogPosts :many
SELECT bp.id, bp.title, bp.slug, bp.publish_on, bp.is_visible, bp.summary,
       bp.author_id, u.username AS author_username
FROM blog_posts bp
JOIN users u ON bp.author_id = u.id
WHERE bp.is_visible = TRUE AND bp.publish_on <= NOW()
ORDER BY bp.publish_on DESC
LIMIT $1 OFFSET $2;

-- name: CreateNotification :exec
INSERT INTO notifications (owner_id, author_id, category, html_link, body)
VALUES ($1, $2, $3, $4, $5);

-- name: GetUnreadNotifications :many
SELECT * FROM notifications
WHERE owner_id = $1 AND read = FALSE
ORDER BY time DESC;

-- name: CountUnreadNotifications :one
SELECT COUNT(*) FROM notifications WHERE owner_id = $1 AND read = FALSE;

-- name: MarkNotificationsRead :exec
UPDATE notifications SET read = TRUE WHERE owner_id = $1 AND read = FALSE;

-- name: CreateTicket :one
INSERT INTO tickets (title, user_id, content_type, object_id, linked_item)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetTicket :one
SELECT t.*, u.username AS user_username
FROM tickets t
JOIN users u ON t.user_id = u.id
WHERE t.id = $1;

-- name: ListOpenTickets :many
SELECT t.id, t.title, t.user_id, t.time, t.is_open,
       u.username AS user_username
FROM tickets t
JOIN users u ON t.user_id = u.id
WHERE t.is_open = TRUE
ORDER BY t.time DESC
LIMIT $1 OFFSET $2;

-- name: CreateTicketMessage :one
INSERT INTO ticket_messages (ticket_id, user_id, body)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetTicketMessages :many
SELECT tm.*, u.username AS user_username
FROM ticket_messages tm
JOIN users u ON tm.user_id = u.id
WHERE tm.ticket_id = $1
ORDER BY tm.time;

-- name: ToggleTicketOpen :exec
UPDATE tickets SET is_open = NOT is_open WHERE id = $1;
