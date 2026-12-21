package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/services"
)

type ContestHandler struct {
	service     services.ContestService
	rating      services.RatingService
	hub         *Hub
	onRecompute func(ctx context.Context, contestKey string)
}

func NewContestHandler(service services.ContestService, rating services.RatingService, hub ...*Hub) *ContestHandler {
	var h *Hub
	if len(hub) > 0 {
		h = hub[0]
	}
	return &ContestHandler{service: service, rating: rating, hub: h}
}

// SetOnRecompute registers a callback invoked after contest rankings are recomputed.
func (h *ContestHandler) SetOnRecompute(fn func(ctx context.Context, contestKey string)) {
	h.onRecompute = fn
}

// List returns contests (past, current, upcoming, all). GET /api/v1/contests
func (h *ContestHandler) List(c *fiber.Ctx) error {
	tab := c.Query("tab", "all")
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 20)
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	offset := int32((page - 1) * perPage)
	includeHidden := middleware.IsStaff(c) && (c.QueryBool("include_hidden", false) || tab == "all")
	filter := services.ContestListFilter{
		Limit:         int32(perPage),
		Offset:        offset,
		Search:        c.Query("search"),
		IncludeHidden: includeHidden,
	}

	switch tab {
	case "current":
		list, err := h.service.ListCurrentContests(c.Context())
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to list current contests")
		}
		return c.JSON(fiber.Map{"contests": list, "total": len(list), "page": 1, "per_page": len(list)})
	case "upcoming":
		list, err := h.service.ListUpcomingContests(c.Context(), int32(perPage))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to list upcoming contests")
		}
		return c.JSON(fiber.Map{"contests": list, "total": len(list), "page": 1, "per_page": len(list)})
	case "past":
		list, total, err := h.service.ListPastContests(c.Context(), filter)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to list past contests")
		}
		return c.JSON(fiber.Map{"contests": list, "total": total, "page": page, "per_page": perPage})
	default:
		list, total, err := h.service.ListContests(c.Context(), filter)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to list contests")
		}
		return c.JSON(fiber.Map{"contests": list, "total": total, "page": page, "per_page": perPage})
	}
}

// Get returns contest detail. GET /api/v1/contests/:key
func (h *ContestHandler) Get(c *fiber.Ctx) error {
	contest, err := h.service.GetContest(c.Context(), c.Params("key"), middleware.UserID(c), middleware.IsStaff(c))
	if err != nil {
		if err == services.ErrContestNotFound {
			return fiber.NewError(fiber.StatusNotFound, "contest not found")
		}
		if err == services.ErrContestInaccessible {
			return fiber.NewError(fiber.StatusForbidden, "you do not have access to this contest")
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	if p := middleware.Participation(c); p != nil && p.ContestID == contest.ID {
		contest.IsUserJoined = true
		contest.IsVirtual = p.Virtual != 0
	} else {
		contest.IsUserJoined = false
		contest.IsVirtual = false
	}

	return c.JSON(fiber.Map{"contest": contest})
}

// GetProblems returns problems for a contest. GET /api/v1/contests/:key/problems
func (h *ContestHandler) GetProblems(c *fiber.Ctx) error {
	contest, err := h.service.GetContest(c.Context(), c.Params("key"), middleware.UserID(c), middleware.IsStaff(c))
	if err != nil {
		if err == services.ErrContestNotFound {
			return fiber.NewError(fiber.StatusNotFound, "contest not found")
		}
		return fiber.NewError(fiber.StatusForbidden, "access denied")
	}

	problems, err := h.service.GetContestProblems(c.Context(), contest.ID, middleware.UserID(c), middleware.IsStaff(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to get contest problems")
	}
	return c.JSON(fiber.Map{"problems": problems})
}

// GetRanking returns contest scoreboard. GET /api/v1/contests/:key/ranking
func (h *ContestHandler) GetRanking(c *fiber.Ctx) error {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 50)
	if perPage < 1 || perPage > 100 {
		perPage = 50
	}
	forceUnfrozen := middleware.IsStaff(c) && c.QueryBool("unfrozen", false)

	filter := services.RankingFilter{HideVirtual: c.QueryBool("hide_virtual", false)}
	if raw := c.Query("organizations"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &filter.Organizations); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid organization filter")
		}
		for _, name := range filter.Organizations {
			if name == "" {
				return fiber.NewError(fiber.StatusBadRequest, "empty organization name")
			}
		}
	}
	result, err := h.service.GetRanking(
		c.Context(),
		c.Params("key"),
		middleware.UserID(c),
		middleware.IsStaff(c),
		forceUnfrozen,
		int32(page),
		int32(perPage),
		filter,
	)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrContestNotFound):
			return fiber.NewError(fiber.StatusNotFound, "contest not found")
		case errors.Is(err, services.ErrContestInaccessible), errors.Is(err, services.ErrScoreboardHidden):
			return fiber.NewError(fiber.StatusForbidden, err.Error())
		default:
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
	}

	return c.JSON(result)
}

// Join registers the user for a contest. POST /api/v1/contests/:key/join
func (h *ContestHandler) Join(c *fiber.Ctx) error {
	var body struct {
		AccessCode string `json:"access_code"`
	}
	_ = c.BodyParser(&body)

	part, err := h.service.Join(c.Context(), c.Params("key"), middleware.UserID(c), middleware.IsStaff(c), body.AccessCode)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrContestNotFound):
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		case errors.Is(err, services.ErrContestInaccessible), errors.Is(err, services.ErrInvalidAccessCode), errors.Is(err, services.ErrDisqualified):
			return fiber.NewError(fiber.StatusForbidden, err.Error())
		case errors.Is(err, services.ErrContestNotStarted), errors.Is(err, services.ErrContestEnded), errors.Is(err, services.ErrRegistrationClosed):
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		default:
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
	}
	return c.JSON(fiber.Map{"message": "joined contest", "participation": part})
}

// JoinVirtual starts a virtual run of a finished contest. POST /api/v1/contests/:key/virtual
func (h *ContestHandler) JoinVirtual(c *fiber.Ctx) error {
	var body struct {
		AccessCode string `json:"access_code"`
	}
	_ = c.BodyParser(&body)

	part, err := h.service.JoinVirtual(c.Context(), c.Params("key"), middleware.UserID(c), middleware.IsStaff(c), body.AccessCode)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrContestNotFound):
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		case errors.Is(err, services.ErrContestInaccessible), errors.Is(err, services.ErrInvalidAccessCode):
			return fiber.NewError(fiber.StatusForbidden, err.Error())
		case errors.Is(err, services.ErrVirtualBeforeEnd):
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		default:
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
	}
	return c.JSON(fiber.Map{"message": "virtual participation started", "participation": part})
}

// Leave unsets current contest for the user. POST /api/v1/contests/:key/leave
func (h *ContestHandler) Leave(c *fiber.Ctx) error {
	if err := h.service.Leave(c.Context(), c.Params("key"), middleware.UserID(c)); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"message": "left contest"})
}

func contestWriteError(err error) error {
	var v services.ValidationError
	if errors.As(err, &v) {
		return fiber.NewError(fiber.StatusBadRequest, v.Msg)
	}
	switch {
	case errors.Is(err, services.ErrContestNotFound), errors.Is(err, services.ErrAnnouncementMissing), errors.Is(err, services.ErrParticipationMissing):
		return fiber.NewError(fiber.StatusNotFound, err.Error())
	case errors.Is(err, services.ErrContestKeyTaken):
		return fiber.NewError(fiber.StatusConflict, err.Error())
	case errors.Is(err, services.ErrContestInaccessible):
		return fiber.NewError(fiber.StatusForbidden, err.Error())
	default:
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
}

// Create adds a contest. POST /api/v1/contests (staff)
func (h *ContestHandler) Create(c *fiber.Ctx) error {
	var in services.ContestInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	contest, err := h.service.CreateContest(c.Context(), in, middleware.UserID(c))
	if err != nil {
		return contestWriteError(err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"contest": contest})
}

// Update edits a contest. PUT /api/v1/contests/:key (staff)
func (h *ContestHandler) Update(c *fiber.Ctx) error {
	var in services.ContestInput
	if err := c.BodyParser(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	contest, err := h.service.UpdateContest(c.Context(), c.Params("key"), in)
	if err != nil {
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"contest": contest})
}

// Delete removes a contest. DELETE /api/v1/contests/:key (staff)
func (h *ContestHandler) Delete(c *fiber.Ctx) error {
	if err := h.service.DeleteContest(c.Context(), c.Params("key")); err != nil {
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"message": "contest deleted"})
}

// Clone duplicates a contest (staff). POST /api/v1/contests/:key/clone
func (h *ContestHandler) Clone(c *fiber.Ctx) error {
	var body struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	contest, err := h.service.CloneContest(c.Context(), c.Params("key"), body.Key, body.Name, middleware.UserID(c))
	if err != nil {
		return contestWriteError(err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"contest": contest})
}

// Recompute recalculates all participations in a contest (staff). POST /api/v1/contests/:key/recompute
func (h *ContestHandler) Recompute(c *fiber.Ctx) error {
	count, err := h.service.RecomputeContest(c.Context(), c.Params("key"))
	if err != nil {
		return contestWriteError(err)
	}
	if h.onRecompute != nil {
		h.onRecompute(c.Context(), c.Params("key"))
	}
	return c.JSON(fiber.Map{"recomputed": count})
}

// Rate recalculates ratings for a finished contest. POST /api/v1/contests/:key/rate (staff)
func (h *ContestHandler) Rate(c *fiber.Ctx) error {
	rated, err := h.rating.RateContest(c.Context(), c.Params("key"))
	if err != nil {
		if errors.Is(err, services.ErrContestNotRated) {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"message": "contest rated", "participants_rated": rated})
}

// ListAnnouncements returns contest announcements. GET /api/v1/contests/:key/announcements
func (h *ContestHandler) ListAnnouncements(c *fiber.Ctx) error {
	list, err := h.service.ListAnnouncements(c.Context(), c.Params("key"), middleware.UserID(c), middleware.IsStaff(c))
	if err != nil {
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"announcements": list})
}

// CreateAnnouncement posts a contest announcement (staff). POST /api/v1/contests/:key/announcements
func (h *ContestHandler) CreateAnnouncement(c *fiber.Ctx) error {
	var body struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	ann, contestID, err := h.service.CreateAnnouncement(c.Context(), c.Params("key"), body.Title, body.Description)
	if err != nil {
		return contestWriteError(err)
	}
	if h.hub != nil && contestID > 0 {
		h.hub.BroadcastContestUpdate(int(contestID), fiber.Map{"type": "update"})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"announcement": ann})
}

// DeleteAnnouncement removes an announcement (staff). DELETE /api/v1/contests/:key/announcements/:id
func (h *ContestHandler) DeleteAnnouncement(c *fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 32)
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid announcement id")
	}
	if err := h.service.DeleteAnnouncement(c.Context(), c.Params("key"), int32(id)); err != nil {
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}

// ListParticipations lists participations for admin moderation. GET /api/v1/contests/:key/participations
func (h *ContestHandler) ListParticipations(c *fiber.Ctx) error {
	list, err := h.service.ListParticipations(c.Context(), c.Params("key"))
	if err != nil {
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"participations": list})
}

// Disqualify toggles is_disqualified on a participation (staff). POST /api/v1/contests/:key/participations/:id/disqualify
func (h *ContestHandler) Disqualify(c *fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 32)
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid participation id")
	}
	var body struct {
		Disqualified bool `json:"disqualified"`
	}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.service.SetDisqualified(c.Context(), c.Params("key"), int32(id), body.Disqualified); err != nil {
		return contestWriteError(err)
	}
	return c.JSON(fiber.Map{"status": "ok"})
}
