package handlers

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/services"
)

type OrganizationHandler struct {
	service services.OrganizationService
}

func NewOrganizationHandler(service services.OrganizationService) *OrganizationHandler {
	return &OrganizationHandler{service: service}
}

func mapOrgError(err error) error {
	switch {
	case errors.Is(err, services.ErrOrgNotFound):
		return fiber.NewError(fiber.StatusNotFound, err.Error())
	case errors.Is(err, services.ErrOrgForbidden):
		return fiber.NewError(fiber.StatusForbidden, err.Error())
	case errors.Is(err, services.ErrOrgConflict):
		return fiber.NewError(fiber.StatusConflict, err.Error())
	case errors.Is(err, services.ErrOrgBadInput):
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	default:
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
}

func optionalViewerID(c *fiber.Ctx) *int32 {
	uid := middleware.UserID(c)
	if uid <= 0 {
		return nil
	}
	return &uid
}

func parsePageParams(c *fiber.Ctx, defaultPerPage int) (int, int) {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", defaultPerPage)
	if perPage < 1 || perPage > 100 {
		perPage = defaultPerPage
	}
	return page, perPage
}

// List returns organizations. GET /api/v1/organizations
func (h *OrganizationHandler) List(c *fiber.Ctx) error {
	page, perPage := parsePageParams(c, 50)
	search := strings.TrimSpace(c.Query("search"))

	orgs, total, err := h.service.List(c.Context(), search, page, perPage)
	if err != nil {
		return mapOrgError(err)
	}

	var userOrgs []services.OrgListItem
	if uid := middleware.UserID(c); uid > 0 {
		list, err := h.service.ListForUser(c.Context(), uid)
		if err != nil {
			return mapOrgError(err)
		}
		userOrgs = list
	} else {
		userOrgs = []services.OrgListItem{}
	}

	return c.JSON(fiber.Map{
		"organizations":      orgs,
		"user_organizations": userOrgs,
		"total":              total,
		"page":               page,
		"per_page":           perPage,
	})
}

// Create creates a new organization (staff only). POST /api/v1/organizations
func (h *OrganizationHandler) Create(c *fiber.Ctx) error {
	var in services.OrgInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	org, err := h.service.Create(c.Context(), in, middleware.UserID(c))
	if err != nil {
		return mapOrgError(err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"organization": org})
}

// Get returns organization detail. GET /api/v1/organizations/:slug
func (h *OrganizationHandler) Get(c *fiber.Ctx) error {
	detail, err := h.service.GetBySlug(c.Context(), c.Params("slug"), optionalViewerID(c), middleware.IsStaff(c))
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"organization": detail})
}

// Update updates organization metadata. PUT /api/v1/organizations/:slug
func (h *OrganizationHandler) Update(c *fiber.Ctx) error {
	var in services.OrgInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if err := h.service.Update(c.Context(), c.Params("slug"), in, middleware.UserID(c), middleware.IsStaff(c)); err != nil {
		return mapOrgError(err)
	}
	detail, err := h.service.GetBySlug(c.Context(), c.Params("slug"), optionalViewerID(c), middleware.IsStaff(c))
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"organization": detail})
}

// ListMembers returns organization members. GET /api/v1/organizations/:slug/members
func (h *OrganizationHandler) ListMembers(c *fiber.Ctx) error {
	page, perPage := parsePageParams(c, 50)
	members, total, err := h.service.ListMembers(c.Context(), c.Params("slug"), page, perPage)
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{
		"members":  members,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

// KickMember removes a member from the organization. DELETE /api/v1/organizations/:slug/members/:userId
func (h *OrganizationHandler) KickMember(c *fiber.Ctx) error {
	uid, err := strconv.ParseInt(c.Params("userId"), 10, 32)
	if err != nil || uid <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid user id")
	}
	if err := h.service.KickMember(c.Context(), c.Params("slug"), int32(uid), middleware.UserID(c), middleware.IsStaff(c)); err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

// SetAdmin grants or revokes admin status for a member. POST /api/v1/organizations/:slug/admins
func (h *OrganizationHandler) SetAdmin(c *fiber.Ctx) error {
	var body struct {
		UserID  int32 `json:"user_id"`
		IsAdmin bool  `json:"is_admin"`
	}
	if err := c.BodyParser(&body); err != nil || body.UserID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.service.SetAdmin(c.Context(), c.Params("slug"), body.UserID, body.IsAdmin, middleware.UserID(c), middleware.IsStaff(c)); err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

// Join joins an open organization or submits a membership request. POST /api/v1/organizations/:slug/join
func (h *OrganizationHandler) Join(c *fiber.Ctx) error {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body)
	status, err := h.service.Join(c.Context(), c.Params("slug"), middleware.UserID(c), body.Reason)
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"status": status})
}

// Leave removes the caller from the organization. POST /api/v1/organizations/:slug/leave
func (h *OrganizationHandler) Leave(c *fiber.Ctx) error {
	if err := h.service.Leave(c.Context(), c.Params("slug"), middleware.UserID(c)); err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"status": "left"})
}

// ListRequests lists pending membership requests. GET /api/v1/organizations/:slug/requests
func (h *OrganizationHandler) ListRequests(c *fiber.Ctx) error {
	reqs, err := h.service.ListPendingRequests(c.Context(), c.Params("slug"), middleware.UserID(c), middleware.IsStaff(c))
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"requests": reqs})
}

// ApproveRequest approves a pending membership request. POST /api/v1/organizations/:slug/requests/:id/approve
func (h *OrganizationHandler) ApproveRequest(c *fiber.Ctx) error {
	reqID, err := strconv.ParseInt(c.Params("id"), 10, 32)
	if err != nil || reqID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request id")
	}
	if err := h.service.ReviewRequest(c.Context(), c.Params("slug"), int32(reqID), true, middleware.UserID(c), middleware.IsStaff(c)); err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"status": "approved"})
}

// RejectRequest rejects a pending membership request. POST /api/v1/organizations/:slug/requests/:id/reject
func (h *OrganizationHandler) RejectRequest(c *fiber.Ctx) error {
	reqID, err := strconv.ParseInt(c.Params("id"), 10, 32)
	if err != nil || reqID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request id")
	}
	if err := h.service.ReviewRequest(c.Context(), c.Params("slug"), int32(reqID), false, middleware.UserID(c), middleware.IsStaff(c)); err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{"status": "rejected"})
}

// ListProblems returns problems owned by the organization. GET /api/v1/organizations/:slug/problems
func (h *OrganizationHandler) ListProblems(c *fiber.Ctx) error {
	page, perPage := parsePageParams(c, 50)
	items, total, err := h.service.ListProblems(c.Context(), c.Params("slug"), optionalViewerID(c), middleware.IsStaff(c), page, perPage)
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{
		"problems": items,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

// ListContests returns contests associated with the organization. GET /api/v1/organizations/:slug/contests
func (h *OrganizationHandler) ListContests(c *fiber.Ctx) error {
	page, perPage := parsePageParams(c, 50)
	items, total, err := h.service.ListContests(c.Context(), c.Params("slug"), optionalViewerID(c), middleware.IsStaff(c), page, perPage)
	if err != nil {
		return mapOrgError(err)
	}
	return c.JSON(fiber.Map{
		"contests": items,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}
