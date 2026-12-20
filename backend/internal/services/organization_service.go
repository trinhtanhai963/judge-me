package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"vnoj-refresh/internal/repositories"
)

var (
	ErrOrgNotFound  = errors.New("organization not found")
	ErrOrgForbidden = errors.New("permission denied for organization")
	ErrOrgConflict  = errors.New("organization conflict")
	ErrOrgBadInput  = errors.New("invalid organization input")
)

var orgSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,60}$`)

type OrgInput struct {
	Name              string `json:"name"`
	Slug              string `json:"slug"`
	ShortName         string `json:"short_name"`
	About             string `json:"about"`
	LogoOverrideImage string `json:"logo_override_image"`
	IsOpen            bool   `json:"is_open"`
}

type OrgAdminSummary struct {
	ID          int32   `json:"id"`
	Username    string  `json:"username"`
	DisplayName *string `json:"display_name"`
}

type OrgListItem struct {
	ID                int32    `json:"id"`
	Name              string   `json:"name"`
	Slug              string   `json:"slug"`
	ShortName         *string  `json:"short_name"`
	IsOpen            *bool    `json:"is_open"`
	IsUnlisted        *bool    `json:"is_unlisted"`
	MemberCount       *int32   `json:"member_count"`
	PerformancePoints *float64 `json:"performance_points"`
}

type OrgDetail struct {
	repositories.Organization
	IsMember          bool              `json:"is_member"`
	IsAdmin           bool              `json:"is_admin"`
	HasPendingRequest bool              `json:"has_pending_request"`
	Admins            []OrgAdminSummary `json:"admins"`
}

type OrgMemberItem struct {
	ID                int32      `json:"id"`
	Username          string     `json:"username"`
	DisplayName       *string    `json:"display_name"`
	PerformancePoints *float64   `json:"performance_points"`
	Rating            *int32     `json:"rating"`
	JoinedAt          *time.Time `json:"joined_at"`
	IsAdmin           bool       `json:"is_admin"`
}

type OrgRequestItem struct {
	ID             int32      `json:"id"`
	UserID         int32      `json:"user_id"`
	OrganizationID int32      `json:"organization_id"`
	Reason         *string    `json:"reason"`
	State          *string    `json:"state"`
	CreatedAt      *time.Time `json:"created_at"`
	Username       string     `json:"username"`
	DisplayName    *string    `json:"display_name"`
}

type OrgProblemItem struct {
	ID                    int32    `json:"id"`
	Code                  string   `json:"code"`
	Name                  string   `json:"name"`
	Points                float64  `json:"points"`
	Partial               *bool    `json:"partial"`
	IsPublic              *bool    `json:"is_public"`
	IsOrganizationPrivate *bool    `json:"is_organization_private"`
	AcRate                *float64 `json:"ac_rate"`
	UserCount             *int32   `json:"user_count"`
}

type OrgContestItem struct {
	ID                    int32     `json:"id"`
	Key                   string    `json:"key"`
	Name                  string    `json:"name"`
	StartTime             time.Time `json:"start_time"`
	EndTime               time.Time `json:"end_time"`
	IsVisible             *bool     `json:"is_visible"`
	IsRated               *bool     `json:"is_rated"`
	IsOrganizationPrivate *bool     `json:"is_organization_private"`
}

type OrganizationService interface {
	List(ctx context.Context, search string, page, perPage int) ([]OrgListItem, int, error)
	ListForUser(ctx context.Context, userID int32) ([]OrgListItem, error)
	GetBySlug(ctx context.Context, slug string, viewerID *int32, isStaff bool) (*OrgDetail, error)
	Create(ctx context.Context, input OrgInput, creatorID int32) (*repositories.Organization, error)
	Update(ctx context.Context, slug string, input OrgInput, actorID int32, isStaff bool) error
	ListMembers(ctx context.Context, slug string, page, perPage int) ([]OrgMemberItem, int, error)
	Join(ctx context.Context, slug string, userID int32, reason string) (string, error)
	Leave(ctx context.Context, slug string, userID int32) error
	KickMember(ctx context.Context, slug string, targetUserID, actorID int32, isStaff bool) error
	SetAdmin(ctx context.Context, slug string, targetUserID int32, grant bool, actorID int32, isStaff bool) error
	ListPendingRequests(ctx context.Context, slug string, actorID int32, isStaff bool) ([]OrgRequestItem, error)
	ReviewRequest(ctx context.Context, slug string, reqID int32, approve bool, actorID int32, isStaff bool) error
	ListProblems(ctx context.Context, slug string, viewerID *int32, isStaff bool, page, perPage int) ([]OrgProblemItem, int, error)
	ListContests(ctx context.Context, slug string, viewerID *int32, isStaff bool, page, perPage int) ([]OrgContestItem, int, error)
}

type organizationService struct {
	repo *repositories.Queries
	db   *sql.DB
	log  *slog.Logger
}

func NewOrganizationService(repo *repositories.Queries, db *sql.DB, log *slog.Logger) OrganizationService {
	return &organizationService{repo: repo, db: db, log: log}
}

func ValidateOrgInput(in OrgInput, requireSlug bool) error {
	if strings.TrimSpace(in.Name) == "" {
		return ErrOrgBadInput
	}
	if len(in.Name) > 150 || len(in.ShortName) > 50 || len(in.LogoOverrideImage) > 256 {
		return ErrOrgBadInput
	}
	if requireSlug && !orgSlugRe.MatchString(strings.TrimSpace(in.Slug)) {
		return ErrOrgBadInput
	}
	return nil
}

func (s *organizationService) canManage(ctx context.Context, orgID, actorID int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	if actorID <= 0 {
		return false, nil
	}
	return s.repo.IsOrganizationAdmin(ctx, repositories.IsOrganizationAdminParams{
		OrganizationID: orgID,
		UserID:         actorID,
	})
}

func (s *organizationService) getOrg(ctx context.Context, slug string) (repositories.Organization, error) {
	org, err := s.repo.GetOrganizationBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repositories.Organization{}, ErrOrgNotFound
		}
		return repositories.Organization{}, err
	}
	return org, nil
}

func (s *organizationService) List(ctx context.Context, search string, page, perPage int) ([]OrgListItem, int, error) {
	search = strings.TrimSpace(search)
	pattern := "%" + search + "%"
	offset := (page - 1) * perPage

	var total int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM organizations
		WHERE is_unlisted = FALSE
		  AND ($1 = '' OR name ILIKE $2 OR COALESCE(short_name, '') ILIKE $2 OR slug ILIKE $2)
	`, search, pattern).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, slug, short_name, is_open, is_unlisted, member_count, performance_points
		FROM organizations
		WHERE is_unlisted = FALSE
		  AND ($1 = '' OR name ILIKE $2 OR COALESCE(short_name, '') ILIKE $2 OR slug ILIKE $2)
		ORDER BY performance_points DESC NULLS LAST, id ASC
		LIMIT $3 OFFSET $4
	`, search, pattern, perPage, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []OrgListItem{}
	for rows.Next() {
		var item OrgListItem
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.Slug,
			&item.ShortName,
			&item.IsOpen,
			&item.IsUnlisted,
			&item.MemberCount,
			&item.PerformancePoints,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *organizationService) ListForUser(ctx context.Context, userID int32) ([]OrgListItem, error) {
	if userID <= 0 {
		return []OrgListItem{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT o.id, o.name, o.slug, o.short_name, o.is_open, o.is_unlisted, o.member_count, o.performance_points
		FROM organizations o
		JOIN organization_members om ON o.id = om.organization_id
		WHERE om.user_id = $1
		ORDER BY o.performance_points DESC NULLS LAST, o.id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []OrgListItem{}
	for rows.Next() {
		var item OrgListItem
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.Slug,
			&item.ShortName,
			&item.IsOpen,
			&item.IsUnlisted,
			&item.MemberCount,
			&item.PerformancePoints,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *organizationService) GetBySlug(ctx context.Context, slug string, viewerID *int32, isStaff bool) (*OrgDetail, error) {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return nil, err
	}

	detail := &OrgDetail{
		Organization: org,
		Admins:       []OrgAdminSummary{},
	}

	adminRows, err := s.db.QueryContext(ctx, `
		SELECT u.id, u.username, u.display_name
		FROM organization_admins oa
		JOIN users u ON u.id = oa.user_id
		WHERE oa.organization_id = $1
		ORDER BY u.username ASC
	`, org.ID)
	if err != nil {
		return nil, err
	}
	defer adminRows.Close()
	for adminRows.Next() {
		var a OrgAdminSummary
		if err := adminRows.Scan(&a.ID, &a.Username, &a.DisplayName); err != nil {
			return nil, err
		}
		detail.Admins = append(detail.Admins, a)
	}
	if err := adminRows.Err(); err != nil {
		return nil, err
	}

	if viewerID != nil && *viewerID > 0 {
		uid := *viewerID
		detail.IsMember, err = s.repo.IsOrganizationMember(ctx, repositories.IsOrganizationMemberParams{
			OrganizationID: org.ID,
			UserID:         uid,
		})
		if err != nil {
			return nil, err
		}
		detail.IsAdmin, err = s.canManage(ctx, org.ID, uid, isStaff)
		if err != nil {
			return nil, err
		}
		if !detail.IsMember {
			var pending bool
			err = s.db.QueryRowContext(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM organization_requests
					WHERE organization_id = $1 AND user_id = $2 AND state = 'P'
				)
			`, org.ID, uid).Scan(&pending)
			if err != nil {
				return nil, err
			}
			detail.HasPendingRequest = pending
		}
	} else if isStaff {
		detail.IsAdmin = true
	}

	return detail, nil
}

func (s *organizationService) Create(ctx context.Context, input OrgInput, creatorID int32) (*repositories.Organization, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Slug = strings.TrimSpace(input.Slug)
	input.ShortName = strings.TrimSpace(input.ShortName)
	if err := ValidateOrgInput(input, true); err != nil {
		return nil, err
	}

	var shortPtr *string
	if input.ShortName != "" {
		shortPtr = &input.ShortName
	}

	org, err := s.repo.CreateOrganization(ctx, repositories.CreateOrganizationParams{
		Name:      input.Name,
		Slug:      input.Slug,
		ShortName: shortPtr,
		About:     ptrString(input.About),
		IsOpen:    ptrBool(input.IsOpen),
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrOrgConflict
		}
		return nil, err
	}

	if creatorID > 0 {
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO organization_admins (organization_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, org.ID, creatorID); err != nil {
			return nil, err
		}
		if err := s.repo.AddOrganizationMember(ctx, repositories.AddOrganizationMemberParams{
			OrganizationID: org.ID,
			UserID:         creatorID,
		}); err != nil {
			return nil, err
		}
		if err := s.repo.UpdateOrganizationMemberCount(ctx, org.ID); err != nil {
			return nil, err
		}
	}

	return &org, nil
}

func (s *organizationService) Update(ctx context.Context, slug string, input OrgInput, actorID int32, isStaff bool) error {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return err
	}
	allowed, err := s.canManage(ctx, org.ID, actorID, isStaff)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrOrgForbidden
	}

	input.Name = strings.TrimSpace(input.Name)
	input.ShortName = strings.TrimSpace(input.ShortName)
	input.LogoOverrideImage = strings.TrimSpace(input.LogoOverrideImage)
	if err := ValidateOrgInput(input, false); err != nil {
		return err
	}

	var shortPtr, logoPtr *string
	if input.ShortName != "" {
		shortPtr = &input.ShortName
	}
	if input.LogoOverrideImage != "" {
		logoPtr = &input.LogoOverrideImage
	}

	return s.repo.UpdateOrganization(ctx, repositories.UpdateOrganizationParams{
		ID:                org.ID,
		Name:              input.Name,
		ShortName:         shortPtr,
		About:             ptrString(input.About),
		IsOpen:            ptrBool(input.IsOpen),
		LogoOverrideImage: logoPtr,
	})
}

func (s *organizationService) ListMembers(ctx context.Context, slug string, page, perPage int) ([]OrgMemberItem, int, error) {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * perPage

	var total int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM organization_members WHERE organization_id = $1
	`, org.ID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT u.id, u.username, u.display_name, u.performance_points, u.rating, om.joined_at,
		       (oa.user_id IS NOT NULL) AS is_admin
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		LEFT JOIN organization_admins oa ON oa.organization_id = om.organization_id AND oa.user_id = om.user_id
		WHERE om.organization_id = $1
		ORDER BY u.performance_points DESC NULLS LAST, u.username ASC
		LIMIT $2 OFFSET $3
	`, org.ID, perPage, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	members := []OrgMemberItem{}
	for rows.Next() {
		var m OrgMemberItem
		if err := rows.Scan(
			&m.ID,
			&m.Username,
			&m.DisplayName,
			&m.PerformancePoints,
			&m.Rating,
			&m.JoinedAt,
			&m.IsAdmin,
		); err != nil {
			return nil, 0, err
		}
		members = append(members, m)
	}
	return members, total, rows.Err()
}

func (s *organizationService) Join(ctx context.Context, slug string, userID int32, reason string) (string, error) {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return "", err
	}

	isMember, err := s.repo.IsOrganizationMember(ctx, repositories.IsOrganizationMemberParams{
		OrganizationID: org.ID,
		UserID:         userID,
	})
	if err != nil {
		return "", err
	}
	if isMember {
		return "member", nil
	}

	if derefB(org.IsOpen) {
		if err := s.repo.AddOrganizationMember(ctx, repositories.AddOrganizationMemberParams{
			OrganizationID: org.ID,
			UserID:         userID,
		}); err != nil {
			return "", err
		}
		if err := s.repo.UpdateOrganizationMemberCount(ctx, org.ID); err != nil {
			return "", err
		}
		return "joined", nil
	}

	var hasPending bool
	if err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM organization_requests
			WHERE organization_id = $1 AND user_id = $2 AND state = 'P'
		)
	`, org.ID, userID).Scan(&hasPending); err != nil {
		return "", err
	}
	if hasPending {
		return "", ErrOrgConflict
	}

	trimmed := strings.TrimSpace(reason)
	if _, err := s.repo.CreateOrganizationRequest(ctx, repositories.CreateOrganizationRequestParams{
		UserID:         userID,
		OrganizationID: org.ID,
		Reason:         ptrString(trimmed),
	}); err != nil {
		return "", err
	}
	return "requested", nil
}

func (s *organizationService) Leave(ctx context.Context, slug string, userID int32) error {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return err
	}
	if err := s.repo.RemoveOrganizationMember(ctx, repositories.RemoveOrganizationMemberParams{
		OrganizationID: org.ID,
		UserID:         userID,
	}); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM organization_admins WHERE organization_id = $1 AND user_id = $2
	`, org.ID, userID); err != nil {
		return err
	}
	return s.repo.UpdateOrganizationMemberCount(ctx, org.ID)
}

func (s *organizationService) KickMember(ctx context.Context, slug string, targetUserID, actorID int32, isStaff bool) error {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return err
	}
	allowed, err := s.canManage(ctx, org.ID, actorID, isStaff)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrOrgForbidden
	}

	if targetUserID == actorID && !isStaff {
		var adminCount int
		if err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM organization_admins WHERE organization_id = $1
		`, org.ID).Scan(&adminCount); err != nil {
			return err
		}
		if adminCount <= 1 {
			return ErrOrgConflict
		}
	}

	if err := s.repo.RemoveOrganizationMember(ctx, repositories.RemoveOrganizationMemberParams{
		OrganizationID: org.ID,
		UserID:         targetUserID,
	}); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM organization_admins WHERE organization_id = $1 AND user_id = $2
	`, org.ID, targetUserID); err != nil {
		return err
	}
	return s.repo.UpdateOrganizationMemberCount(ctx, org.ID)
}

func (s *organizationService) SetAdmin(ctx context.Context, slug string, targetUserID int32, grant bool, actorID int32, isStaff bool) error {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return err
	}
	allowed, err := s.canManage(ctx, org.ID, actorID, isStaff)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrOrgForbidden
	}

	if grant {
		isMember, err := s.repo.IsOrganizationMember(ctx, repositories.IsOrganizationMemberParams{
			OrganizationID: org.ID,
			UserID:         targetUserID,
		})
		if err != nil {
			return err
		}
		if !isMember {
			return ErrOrgBadInput
		}
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO organization_admins (organization_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, org.ID, targetUserID)
		return err
	}

	_, err = s.db.ExecContext(ctx, `
		DELETE FROM organization_admins WHERE organization_id = $1 AND user_id = $2
	`, org.ID, targetUserID)
	return err
}

func (s *organizationService) ListPendingRequests(ctx context.Context, slug string, actorID int32, isStaff bool) ([]OrgRequestItem, error) {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return nil, err
	}
	allowed, err := s.canManage(ctx, org.ID, actorID, isStaff)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrOrgForbidden
	}

	rows, err := s.repo.ListPendingOrgRequests(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	items := make([]OrgRequestItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, OrgRequestItem{
			ID:             r.ID,
			UserID:         r.UserID,
			OrganizationID: r.OrganizationID,
			Reason:         r.Reason,
			State:          r.State,
			CreatedAt:      r.CreatedAt,
			Username:       r.Username,
			DisplayName:    r.DisplayName,
		})
	}
	return items, nil
}

func (s *organizationService) ReviewRequest(ctx context.Context, slug string, reqID int32, approve bool, actorID int32, isStaff bool) error {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return err
	}
	allowed, err := s.canManage(ctx, org.ID, actorID, isStaff)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrOrgForbidden
	}

	var reqUserID int32
	var reqOrgID int32
	var reqState *string
	err = s.db.QueryRowContext(ctx, `
		SELECT user_id, organization_id, state FROM organization_requests WHERE id = $1
	`, reqID).Scan(&reqUserID, &reqOrgID, &reqState)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrOrgNotFound
		}
		return err
	}
	if reqOrgID != org.ID {
		return ErrOrgNotFound
	}
	if derefS(reqState) != "P" {
		return ErrOrgConflict
	}

	nextState := "R"
	if approve {
		nextState = "A"
	}
	if err := s.repo.UpdateOrgRequestState(ctx, repositories.UpdateOrgRequestStateParams{
		ID:    reqID,
		State: &nextState,
	}); err != nil {
		return err
	}

	if approve {
		if err := s.repo.AddOrganizationMember(ctx, repositories.AddOrganizationMemberParams{
			OrganizationID: org.ID,
			UserID:         reqUserID,
		}); err != nil {
			return err
		}
		if err := s.repo.UpdateOrganizationMemberCount(ctx, org.ID); err != nil {
			return err
		}
	}

	msg := fmt.Sprintf("Yêu cầu tham gia tổ chức %s đã bị từ chối.", org.Name)
	if approve {
		msg = fmt.Sprintf("Yêu cầu tham gia tổ chức %s đã được chấp nhận.", org.Name)
	}
	_, _ = s.db.ExecContext(ctx,
		`INSERT INTO notifications (owner_id, author_id, category, html_link, body) VALUES ($1, $2, 'org', $3, $4)`,
		reqUserID, actorID, "/organization/"+org.Slug, msg,
	)
	return nil
}

func (s *organizationService) canSeeOrgPrivate(ctx context.Context, orgID int32, viewerID *int32, isStaff bool) (bool, error) {
	if isStaff {
		return true, nil
	}
	if viewerID == nil || *viewerID <= 0 {
		return false, nil
	}
	return s.repo.IsOrganizationMember(ctx, repositories.IsOrganizationMemberParams{
		OrganizationID: orgID,
		UserID:         *viewerID,
	})
}

func (s *organizationService) ListProblems(ctx context.Context, slug string, viewerID *int32, isStaff bool, page, perPage int) ([]OrgProblemItem, int, error) {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return nil, 0, err
	}
	includePrivate, err := s.canSeeOrgPrivate(ctx, org.ID, viewerID, isStaff)
	if err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * perPage

	var total int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM problems
		WHERE organization_id = $1
		  AND deleted_at IS NULL
		  AND ($2 OR is_public = TRUE)
	`, org.ID, includePrivate).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, code, name, points, partial, is_public, is_organization_private, ac_rate, user_count
		FROM problems
		WHERE organization_id = $1
		  AND deleted_at IS NULL
		  AND ($2 OR is_public = TRUE)
		ORDER BY id DESC
		LIMIT $3 OFFSET $4
	`, org.ID, includePrivate, perPage, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []OrgProblemItem{}
	for rows.Next() {
		var p OrgProblemItem
		if err := rows.Scan(
			&p.ID,
			&p.Code,
			&p.Name,
			&p.Points,
			&p.Partial,
			&p.IsPublic,
			&p.IsOrganizationPrivate,
			&p.AcRate,
			&p.UserCount,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, p)
	}
	return items, total, rows.Err()
}

func (s *organizationService) ListContests(ctx context.Context, slug string, viewerID *int32, isStaff bool, page, perPage int) ([]OrgContestItem, int, error) {
	org, err := s.getOrg(ctx, slug)
	if err != nil {
		return nil, 0, err
	}
	includePrivate, err := s.canSeeOrgPrivate(ctx, org.ID, viewerID, isStaff)
	if err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * perPage

	var total int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM contests c
		WHERE (c.organization_id = $1 OR EXISTS (
			SELECT 1 FROM contest_organizations co WHERE co.contest_id = c.id AND co.organization_id = $1
		))
		  AND ($2 OR c.is_visible = TRUE)
	`, org.ID, includePrivate).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.key, c.name, c.start_time, c.end_time, c.is_visible, c.is_rated, c.is_organization_private
		FROM contests c
		WHERE (c.organization_id = $1 OR EXISTS (
			SELECT 1 FROM contest_organizations co WHERE co.contest_id = c.id AND co.organization_id = $1
		))
		  AND ($2 OR c.is_visible = TRUE)
		ORDER BY c.start_time DESC
		LIMIT $3 OFFSET $4
	`, org.ID, includePrivate, perPage, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := []OrgContestItem{}
	for rows.Next() {
		var cItem OrgContestItem
		if err := rows.Scan(
			&cItem.ID,
			&cItem.Key,
			&cItem.Name,
			&cItem.StartTime,
			&cItem.EndTime,
			&cItem.IsVisible,
			&cItem.IsRated,
			&cItem.IsOrganizationPrivate,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, cItem)
	}
	return items, total, rows.Err()
}
