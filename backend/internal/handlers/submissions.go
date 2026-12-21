package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
)

type SubmissionHandler struct {
	repo     *repositories.Queries
	service  *services.SubmissionService
	judgeAPI services.JudgeAPIService
	perms    *services.PermissionService
	cache    cache.Store
}

func NewSubmissionHandler(repo *repositories.Queries, service *services.SubmissionService, judgeAPI services.JudgeAPIService, perms *services.PermissionService) *SubmissionHandler {
	return &SubmissionHandler{repo: repo, service: service, judgeAPI: judgeAPI, perms: perms}
}

// SetCache wires cache invalidation for rank caches on rejudge.
func (h *SubmissionHandler) SetCache(store cache.Store) {
	h.cache = store
}

type SubmitRequest struct {
	ProblemCode string `json:"problem_code"`
	Language    string `json:"language"`
	SourceCode  string `json:"source_code"`
	ContestKey  string `json:"contest_key"`
}

// Submit queues a new submission. POST /api/v1/submit
func (h *SubmissionHandler) Submit(c *fiber.Ctx) error {
	var req SubmitRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	result, err := h.service.Submit(c.Context(), middleware.UserID(c),
		req.ProblemCode, req.Language, req.SourceCode, req.ContestKey, middleware.IsStaff(c))
	if err != nil {
		return submitError(err)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message":       "submission received",
		"submission_id": result.ID,
		"contest_key":   result.ContestKey,
		"contest_id":    result.ContestID,
	})
}

// submitError maps validation failures onto HTTP status codes.
func submitError(err error) error {
	switch {
	case errors.Is(err, services.ErrSubmissionContestConflict):
		return fiber.NewError(fiber.StatusConflict, err.Error())
	case errors.Is(err, services.ErrProblemNotFound):
		return fiber.NewError(fiber.StatusNotFound, err.Error())
	case errors.Is(err, services.ErrProblemInaccessible), errors.Is(err, services.ErrUserBanned):
		return fiber.NewError(fiber.StatusForbidden, err.Error())
	case errors.Is(err, services.ErrRateLimited):
		return fiber.NewError(fiber.StatusTooManyRequests, err.Error())
	case errors.Is(err, services.ErrEmptySource), errors.Is(err, services.ErrSourceTooLong),
		errors.Is(err, services.ErrLanguageNotFound), errors.Is(err, services.ErrLanguageNotAllowed):
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	default:
		return fiber.NewError(fiber.StatusInternalServerError, "failed to submit")
	}
}

// MaxListOffset caps OFFSET-based paging. Beyond this the database has to
// materialise and discard every skipped row, so callers must switch to the
// `before` cursor instead.
const MaxListOffset = 10000

// List returns submissions with optional filters. GET /api/v1/submissions
//
// Paging accepts either `page` (simple, shallow) or `before` (a keyset cursor
// holding the lowest id from the previous page). The cursor form stays flat as
// the list grows; `page` is rejected past MaxListOffset.
func (h *SubmissionHandler) List(c *fiber.Ctx) error {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 20)
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}

	params := repositories.ListSubmissionsFilteredParams{
		Lim:          int32(perPage),
		ViewerUserID: ptrInt32(middleware.UserID(c)),
	}

	if before := c.QueryInt("before", 0); before > 0 {
		// Keyset paging: no offset, so cost does not grow with depth.
		params.Before = ptrInt32(int32(before))
	} else {
		offset := (page - 1) * perPage
		if offset > MaxListOffset {
			return fiber.NewError(fiber.StatusBadRequest,
				fmt.Sprintf("page too deep; use ?before=<last_id> instead of page > %d", MaxListOffset/perPage))
		}
		params.Off = int32(offset)
	}

	if username := c.Query("user"); username != "" {
		user, err := h.repo.GetUserByUsername(c.Context(), username)
		if err != nil {
			return c.JSON(emptyList(page, perPage))
		}
		params.UserID = ptrInt32(user.ID)
	}
	if code := c.Query("problem"); code != "" {
		c.Set(fiber.HeaderCacheControl, "private, no-store")
		problem, err := h.repo.GetProblemByCode(c.Context(), code)
		if errors.Is(err, sql.ErrNoRows) {
			return c.JSON(emptyList(page, perPage))
		}
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to load problem")
		}
		params.ProblemID = ptrInt32(problem.ID)
		if middleware.ParticipationLookupFailed(c) {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to resolve current contest")
		}
		if current := middleware.Participation(c); current != nil && current.Virtual >= 0 {
			_, err := h.repo.GetContestProblemForSubmit(c.Context(), repositories.GetContestProblemForSubmitParams{
				ContestID: current.ContestID, ProblemID: problem.ID,
			})
			if err == nil {
				params.ContestID = &current.ContestID
			} else if !errors.Is(err, sql.ErrNoRows) {
				return fiber.NewError(fiber.StatusInternalServerError, "failed to resolve contest problem")
			}
		}
	}
	if key := c.Query("language"); key != "" {
		language, err := h.repo.GetLanguageByKey(c.Context(), strings.ToUpper(key))
		if err == nil {
			params.LanguageID = ptrInt32(language.ID)
		}
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		params.Status = ptrString(strings.ToUpper(status))
	}
	if result := c.Query("result"); result != "" {
		params.Result = ptrString(strings.ToUpper(strings.TrimSpace(result)))
	}
	// The active contest takes precedence over stale URL filters.
	if params.ContestID == nil {
		if contestID := c.QueryInt("contest_id", 0); contestID > 0 {
			params.ContestID = ptrInt32(int32(contestID))
		} else if key := c.Query("contest"); key != "" {
			contest, err := h.repo.GetContestByKey(c.Context(), key)
			if err != nil {
				return c.JSON(emptyList(page, perPage))
			}
			params.ContestID = ptrInt32(contest.ID)
		}
	}

	subs, err := h.repo.ListSubmissionsFiltered(c.Context(), params)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list submissions")
	}
	total, err := h.repo.CountSubmissionsFiltered(c.Context(), repositories.CountSubmissionsFilteredParams{
		UserID:     params.UserID,
		ProblemID:  params.ProblemID,
		LanguageID: params.LanguageID,
		Status:     params.Status,
		Result:     params.Result,
		ContestID:  params.ContestID,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to count submissions")
	}

	if middleware.IsStaff(c) {
		for index := range subs {
			subs[index].CanView = true
		}
	}

	// The cursor for the next page is the lowest id on this one, since the list
	// is ordered by id descending.
	var nextCursor any
	if len(subs) == perPage {
		nextCursor = subs[len(subs)-1].ID
	}

	return c.JSON(fiber.Map{
		"submissions": subs,
		"total":       total,
		"page":        page,
		"per_page":    perPage,
		"next_cursor": nextCursor,
	})
}

// Get returns submission detail, including source only when permitted.
// GET /api/v1/submissions/:id
func (h *SubmissionHandler) Get(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
	}

	sub, err := h.repo.GetSubmissionWithDetails(c.Context(), int32(id))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "submission not found")
	}

	canSeeSource, err := h.perms.CanSeeSubmissionDetail(
		c.Context(), int32(id), middleware.UserID(c), middleware.IsStaff(c))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to check submission permission")
	}
	if !canSeeSource {
		return fiber.NewError(fiber.StatusForbidden, "Bạn không có quyền xem bài nộp này")
	}

	cases, err := h.repo.GetSubmissionTestCases(c.Context(), int32(id))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load submission test cases")
	}
	isAuthor := false
	if !middleware.IsStaff(c) {
		if ok, permErr := h.perms.IsProblemEditable(c.Context(), sub.ProblemID, middleware.UserID(c), false); permErr == nil && ok {
			isAuthor = true
		}
	}
	if !middleware.IsStaff(c) && !isAuthor {
		resultMode := "A"
		tcMode := "O"
		allowFeedback := true
		if prob, probErr := h.repo.GetProblemByID(c.Context(), sub.ProblemID); probErr == nil {
			if prob.TestcaseResultVisibilityMode != nil && *prob.TestcaseResultVisibilityMode != "" {
				resultMode = *prob.TestcaseResultVisibilityMode
			}
			if prob.TestcaseVisibilityMode != nil && *prob.TestcaseVisibilityMode != "" {
				tcMode = *prob.TestcaseVisibilityMode
			}
			if prob.AllowViewFeedback != nil {
				allowFeedback = *prob.AllowViewFeedback
			}
		}

		switch resultMode {
		case "S":
			cases = []repositories.SubmissionTestCase{}
		case "B":
			seenBatch := make(map[int32]bool)
			filtered := make([]repositories.SubmissionTestCase, 0, len(cases))
			for _, tc := range cases {
				if tc.Batch == nil || *tc.Batch == 0 {
					filtered = append(filtered, tc)
					continue
				}
				if !seenBatch[*tc.Batch] {
					seenBatch[*tc.Batch] = true
					filtered = append(filtered, tc)
				}
			}
			cases = filtered
		}

		hideOutput := tcMode == "O" || (tcMode == "C" && sub.ContestObjectID != nil)
		for index := range cases {
			if !allowFeedback {
				cases[index].Feedback = nil
				cases[index].ExtendedFeedback = nil
			}
			if hideOutput {
				cases[index].Output = nil
			}
		}
	}

	response := fiber.Map{"submission": sub, "test_cases": cases}

	if source, err := h.repo.GetSubmissionSource(c.Context(), int32(id)); err == nil {
		response["source"] = source
	}
	response["can_see_source"] = true

	return c.JSON(response)
}

// Rejudge requeues one submission. POST /api/v1/submissions/:id/rejudge (staff)
func (h *SubmissionHandler) Rejudge(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
	}
	// Invalidate cached rankings BEFORE clearing the old score so a rejudge
	// cannot leave a stale personal best in Redis.
	if sub, err := h.repo.GetSubmissionWithDetails(c.Context(), int32(id)); err == nil && sub.ProblemCode != "" {
		cache.InvalidatePrefix(c.Context(), h.cache, "prob-rank:"+sub.ProblemCode+":")
	}
	if err := h.service.Rejudge(c.Context(), int32(id)); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to rejudge")
	}
	return c.JSON(fiber.Map{"message": "rejudge queued", "submission_id": id})
}

// Abort terminates a running submission. POST /api/v1/submissions/:id/abort
func (h *SubmissionHandler) Abort(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
	}

	// The submitter may abort their own run; otherwise staff only.
	sub, err := h.repo.GetSubmission(c.Context(), int32(id))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "submission not found")
	}
	if sub.UserID != middleware.UserID(c) && !middleware.IsStaff(c) {
		return fiber.NewError(fiber.StatusForbidden, "you cannot abort this submission")
	}

	return c.JSON(fiber.Map{"aborted_on_judge": h.judgeAPI.AbortSubmission(c.Context(), id)})
}

// BatchRejudge requeues every matching submission for a problem.
// POST /api/v1/problems/:code/rejudge (staff)
func (h *SubmissionHandler) BatchRejudge(c *fiber.Ctx) error {
	code := c.Params("code")

	var req struct {
		Language string `json:"language"`
		Result   string `json:"result"`
	}
	_ = c.BodyParser(&req)

	var filter services.RejudgeFilter
	if req.Language != "" {
		if language, err := h.repo.GetLanguageByKey(c.Context(), strings.ToUpper(req.Language)); err == nil {
			filter.LanguageID = &language.ID
		}
	}
	if req.Result != "" {
		result := strings.ToUpper(req.Result)
		filter.Result = &result
	}

	cache.InvalidatePrefix(c.Context(), h.cache, "prob-rank:"+code+":")
	queued, err := h.service.BatchRejudge(c.Context(), code, filter)
	if err != nil {
		if errors.Is(err, services.ErrProblemNotFound) {
			return fiber.NewError(fiber.StatusNotFound, "problem not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to enqueue batch rejudge")
	}

	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"message": "batch rejudge queued",
		"problem": code,
		"queued":  queued,
	})
}

// emptyList keeps the response shape identical when a filter matches nothing,
// so clients never have to special-case a missing field.
func emptyList(page, perPage int) fiber.Map {
	return fiber.Map{
		"submissions": []any{},
		"total":       0,
		"page":        page,
		"per_page":    perPage,
		"next_cursor": nil,
	}
}
