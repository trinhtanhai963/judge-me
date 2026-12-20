package handlers

import (
	"errors"
	"net/mail"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/auth"
)

type UserHandler struct {
	repo    *repositories.Queries
	service *services.UserService
	cache   cache.Store
}

func NewUserHandler(repo *repositories.Queries, service *services.UserService, cacheStore cache.Store) *UserHandler {
	return &UserHandler{repo: repo, service: service, cache: cacheStore}
}

// AdminListUsers returns every account, including disabled and unlisted users.
// GET /api/v1/admin/users
func (h *UserHandler) AdminListUsers(c *fiber.Ctx) error {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 50)
	if perPage < 1 || perPage > 100 {
		perPage = 50
	}

	search := strings.TrimSpace(c.Query("search"))
	status := strings.TrimSpace(c.Query("status"))
	role := strings.TrimSpace(c.Query("role"))
	if !oneOf(status, "", "active", "disabled") {
		return fiber.NewError(fiber.StatusBadRequest, "invalid status filter")
	}
	if !oneOf(role, "", "user", "staff", "superuser") {
		return fiber.NewError(fiber.StatusBadRequest, "invalid role filter")
	}

	params := repositories.ListAdminUsersParams{
		Search: nullIfEmpty(search),
		Status: nullIfEmpty(status),
		Role:   nullIfEmpty(role),
		Off:    int32((page - 1) * perPage),
		Lim:    int32(perPage),
	}
	users, err := h.repo.ListAdminUsers(c.Context(), params)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list users")
	}
	total, err := h.repo.CountAdminUsers(c.Context(), repositories.CountAdminUsersParams{
		Search: params.Search,
		Status: params.Status,
		Role:   params.Role,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to count users")
	}

	return c.JSON(fiber.Map{
		"users":    users,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

type adminUserRequest struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	About       string `json:"about"`
	Timezone    string `json:"timezone"`
	LanguageID  string `json:"language_id"`
	IsActive    *bool  `json:"is_active"`
	IsStaff     bool   `json:"is_staff"`
	IsSuperuser bool   `json:"is_superuser"`
	IsUnlisted  bool   `json:"is_unlisted"`
}

func validateAdminUserRequest(req adminUserRequest, requirePassword bool) error {
	if !usernameRe.MatchString(req.Username) {
		return errors.New("username must be 3-30 characters of letters, digits, underscore")
	}
	if _, err := mail.ParseAddress(req.Email); err != nil {
		return errors.New("invalid email address")
	}
	if requirePassword && len(req.Password) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	if req.Password != "" && len(req.Password) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	return nil
}

// AdminCreateUser creates an account without opening a public registration
// flow. POST /api/v1/admin/users
func (h *UserHandler) AdminCreateUser(c *fiber.Ctx) error {
	var req adminUserRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := validateAdminUserRequest(req, true); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if (req.IsStaff || req.IsSuperuser) && !middleware.IsSuperuser(c) {
		return fiber.NewError(fiber.StatusForbidden, "only a superuser can grant staff roles")
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	user, err := h.repo.CreateUser(c.Context(), repositories.CreateUserParams{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: hash,
		DisplayName:  ptrString(req.DisplayName),
		Timezone:     ptrString(defaultString(req.Timezone, "UTC")),
		LanguageID:   ptrString(defaultString(req.LanguageID, "PY3")),
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fiber.NewError(fiber.StatusConflict, "username or email already exists")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create user")
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	isStaff := req.IsStaff || req.IsSuperuser
	if err := h.repo.UpdateAdminUser(c.Context(), repositories.UpdateAdminUserParams{
		ID:          user.ID,
		Email:       req.Email,
		DisplayName: ptrString(req.DisplayName),
		About:       ptrString(req.About),
		Timezone:    ptrString(defaultString(req.Timezone, "UTC")),
		LanguageID:  ptrString(defaultString(req.LanguageID, "PY3")),
		IsActive:    ptrBool(isActive),
		IsStaff:     ptrBool(isStaff),
		IsSuperuser: ptrBool(req.IsSuperuser),
		IsUnlisted:  ptrBool(req.IsUnlisted),
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to finish user creation")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": user.ID, "username": user.Username})
}

// AdminUpdateUser edits account details and roles. A regular staff account may
// edit profiles but cannot grant/revoke staff or superuser access.
// PUT /api/v1/admin/users/:username
func (h *UserHandler) AdminUpdateUser(c *fiber.Ctx) error {
	target, err := h.repo.GetUserByUsername(c.Context(), c.Params("username"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "user not found")
	}

	var req adminUserRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	req.Username = target.Username
	if err := validateAdminUserRequest(req, false); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	isSuperuser := middleware.IsSuperuser(c)
	if derefB(target.IsSuperuser) && !isSuperuser {
		return fiber.NewError(fiber.StatusForbidden, "only a superuser can edit another superuser")
	}
	if !isSuperuser && (req.IsStaff != derefB(target.IsStaff) || req.IsSuperuser != derefB(target.IsSuperuser)) {
		return fiber.NewError(fiber.StatusForbidden, "only a superuser can change staff roles")
	}

	isActive := derefB(target.IsActive)
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	isStaff := req.IsStaff || req.IsSuperuser
	if target.ID == middleware.UserID(c) && (!isActive || !isStaff) {
		return fiber.NewError(fiber.StatusBadRequest, "you cannot disable or remove your own staff access")
	}

	if err := h.repo.UpdateAdminUser(c.Context(), repositories.UpdateAdminUserParams{
		ID:          target.ID,
		Email:       req.Email,
		DisplayName: ptrString(req.DisplayName),
		About:       ptrString(req.About),
		Timezone:    ptrString(defaultString(req.Timezone, derefS(target.Timezone))),
		LanguageID:  ptrString(defaultString(req.LanguageID, derefS(target.LanguageID))),
		IsActive:    ptrBool(isActive),
		IsStaff:     ptrBool(isStaff),
		IsSuperuser: ptrBool(req.IsSuperuser),
		IsUnlisted:  ptrBool(req.IsUnlisted),
	}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fiber.NewError(fiber.StatusConflict, "email already exists")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update user")
	}
	if req.Password != "" {
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		if err := h.repo.UpdateUserPassword(c.Context(), repositories.UpdateUserPasswordParams{ID: target.ID, PasswordHash: hash}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to update password")
		}
	}
	return c.JSON(fiber.Map{"message": "user updated"})
}

// AdminModerateUser locks or unlocks an account and records the reason/auditor.
// POST /api/v1/admin/users/:username/moderation
func (h *UserHandler) AdminModerateUser(c *fiber.Ctx) error {
	target, err := h.repo.GetUserByUsername(c.Context(), c.Params("username"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "user not found")
	}
	var req struct {
		Active bool   `json:"active"`
		Reason string `json:"reason"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if !req.Active && strings.TrimSpace(req.Reason) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "a reason is required when disabling an account")
	}
	if target.ID == middleware.UserID(c) && !req.Active {
		return fiber.NewError(fiber.StatusBadRequest, "you cannot disable your own account")
	}
	if derefB(target.IsSuperuser) && !middleware.IsSuperuser(c) {
		return fiber.NewError(fiber.StatusForbidden, "only a superuser can moderate another superuser")
	}

	if err := h.repo.ModerateUser(c.Context(), repositories.ModerateUserParams{
		ID:        target.ID,
		IsActive:  ptrBool(req.Active),
		BanReason: ptrString(strings.TrimSpace(req.Reason)),
		BannedBy:  ptrInt32(middleware.UserID(c)),
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to moderate user")
	}
	return c.JSON(fiber.Map{"message": "moderation updated", "active": req.Active})
}

// ListUsers godoc — GET /api/v1/users?page=1&per_page=50&search=
func (h *UserHandler) ListUsers(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	perPage := c.QueryInt("per_page", 50)
	if perPage > 100 {
		perPage = 100
	}
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * perPage

	search := c.Query("search")

	if search != "" {
		users, err := h.repo.SearchUsers(c.Context(), repositories.SearchUsersParams{
			Username: "%" + search + "%",
			Limit:    int32(perPage),
		})
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": "failed to search users"})
		}
		return c.JSON(fiber.Map{"users": users})
	}

	users, err := h.repo.ListUsers(c.Context(), repositories.ListUsersParams{
		Limit:  int32(perPage),
		Offset: int32(offset),
	})
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to list users"})
	}

	total, _ := h.repo.CountUsers(c.Context())

	return c.JSON(fiber.Map{
		"users":    users,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

type UserProfileResponse struct {
	User        repositories.GetUserProfileRow         `json:"user"`
	SolvedCount int64                                  `json:"solved_count"`
	Orgs        []repositories.GetUserOrganizationsRow `json:"organizations"`
}

// GetUser godoc — GET /api/v1/users/:username
func (h *UserHandler) GetUser(c *fiber.Ctx) error {
	username := c.Params("username")
	cacheKey := cache.KeyUserProfile(username)

	if cached, ok := cache.GetJSON[UserProfileResponse](c.Context(), h.cache, cacheKey); ok {
		return c.JSON(fiber.Map{
			"user":          cached.User,
			"solved_count":  cached.SolvedCount,
			"organizations": cached.Orgs,
		})
	}

	user, err := h.repo.GetUserProfile(c.Context(), username)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	// Get solved count
	solvedCount, _ := h.repo.GetUserSolvedCount(c.Context(), user.ID)

	// Get organizations
	orgs, _ := h.repo.GetUserOrganizations(c.Context(), user.ID)

	resp := UserProfileResponse{
		User:        user,
		SolvedCount: solvedCount,
		Orgs:        orgs,
	}
	cache.SetJSON(c.Context(), h.cache, cacheKey, resp, cache.TTLUserProfile)

	return c.JSON(fiber.Map{
		"user":          resp.User,
		"solved_count":  resp.SolvedCount,
		"organizations": resp.Orgs,
	})
}

// UpdateUser godoc — PUT /api/v1/users/:username
func (h *UserHandler) UpdateUser(c *fiber.Ctx) error {
	username := c.Params("username")

	// Only the user themselves (or staff) can edit
	currentUsername, _ := c.Locals(middleware.LocalUsername).(string)
	isStaff, _ := c.Locals(middleware.LocalIsStaff).(bool)

	if currentUsername != username && !isStaff {
		return c.Status(403).JSON(fiber.Map{"error": "forbidden"})
	}

	user, err := h.repo.GetUserByUsername(c.Context(), username)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	var req struct {
		DisplayName *string `json:"display_name"`
		About       *string `json:"about"`
		Timezone    *string `json:"timezone"`
		LanguageID  *string `json:"language_id"`
		AceTheme    *string `json:"ace_theme"`
		SiteTheme   *string `json:"site_theme"`
		MathEngine  *string `json:"math_engine"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "invalid request body"})
	}

	// Use existing values as defaults, override with provided values
	displayName := user.DisplayName
	if req.DisplayName != nil {
		displayName = ptrString(*req.DisplayName)
	}
	about := user.About
	if req.About != nil {
		about = ptrString(*req.About)
	}
	timezone := user.Timezone
	if req.Timezone != nil {
		timezone = ptrString(*req.Timezone)
	}
	languageID := user.LanguageID
	if req.LanguageID != nil {
		languageID = ptrString(*req.LanguageID)
	}
	aceTheme := user.AceTheme
	if req.AceTheme != nil {
		aceTheme = ptrString(*req.AceTheme)
	}
	siteTheme := user.SiteTheme
	if req.SiteTheme != nil {
		siteTheme = ptrString(*req.SiteTheme)
	}
	mathEngine := user.MathEngine
	if req.MathEngine != nil {
		mathEngine = ptrString(*req.MathEngine)
	}

	err = h.repo.UpdateUserProfile(c.Context(), repositories.UpdateUserProfileParams{
		ID:          user.ID,
		DisplayName: displayName,
		About:       about,
		Timezone:    timezone,
		LanguageID:  languageID,
		AceTheme:    aceTheme,
		SiteTheme:   siteTheme,
		MathEngine:  mathEngine,
	})
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to update profile"})
	}
	if h.cache != nil {
		_ = h.cache.Del(c.Context(), cache.KeyUserProfile(username))
	}

	return c.JSON(fiber.Map{"message": "profile updated"})
}

// GetUserSubmissions godoc — GET /api/v1/users/:username/submissions?page=1&per_page=20
func (h *UserHandler) GetUserSubmissions(c *fiber.Ctx) error {
	username := c.Params("username")

	user, err := h.repo.GetUserByUsername(c.Context(), username)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	page := c.QueryInt("page", 1)
	perPage := c.QueryInt("per_page", 20)
	if perPage > 50 {
		perPage = 50
	}
	offset := (page - 1) * perPage

	subs, err := h.repo.ListUserSubmissions(c.Context(), repositories.ListUserSubmissionsParams{
		UserID: user.ID,
		Limit:  int32(perPage),
		Offset: int32(offset),
	})
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to list submissions"})
	}

	return c.JSON(fiber.Map{
		"submissions": subs,
		"page":        page,
		"per_page":    perPage,
	})
}

// GetUserSolved godoc — GET /api/v1/users/:username/solved
func (h *UserHandler) GetUserSolved(c *fiber.Ctx) error {
	username := c.Params("username")

	user, err := h.repo.GetUserByUsername(c.Context(), username)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	problemIDs, err := h.repo.GetUserSolvedProblemIDs(c.Context(), user.ID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to get solved problems"})
	}

	return c.JSON(fiber.Map{
		"solved":      problemIDs,
		"total_count": len(problemIDs),
	})
}

// GetUserOrganizations godoc — GET /api/v1/users/:username/organizations
func (h *UserHandler) GetUserOrganizations(c *fiber.Ctx) error {
	username := c.Params("username")

	user, err := h.repo.GetUserByUsername(c.Context(), username)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	orgs, err := h.repo.GetUserOrganizations(c.Context(), user.ID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to get organizations"})
	}

	return c.JSON(fiber.Map{"organizations": orgs})
}

// GetUserHeatmap godoc — GET /api/v1/users/:username/heatmap?days=365
func (h *UserHandler) GetUserHeatmap(c *fiber.Ctx) error {
	username := c.Params("username")

	user, err := h.repo.GetUserByUsername(c.Context(), username)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": "user not found"})
	}

	daysStr := c.Query("days", "365")
	days, err := strconv.Atoi(daysStr)
	if err != nil || days < 1 || days > 730 {
		days = 365
	}

	heatmap, err := h.service.GetSubmissionHeatmap(c.Context(), user.ID, days)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "failed to get heatmap"})
	}

	return c.JSON(fiber.Map{"heatmap": heatmap})
}
