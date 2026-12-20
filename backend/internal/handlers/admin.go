package handlers

import (
	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
)

// AdminHandler exposes aggregate operational data that does not belong to a
// public resource endpoint. Every route using it must stay behind
// middleware.RequireStaff in cmd/api/main.go.
type AdminHandler struct {
	repo     *repositories.Queries
	judgeAPI services.JudgeAPIService
}

func NewAdminHandler(repo *repositories.Queries, judgeAPI services.JudgeAPIService) *AdminHandler {
	return &AdminHandler{repo: repo, judgeAPI: judgeAPI}
}

// Overview returns the compact snapshot used by the admin landing page.
// GET /api/v1/admin/overview
func (h *AdminHandler) Overview(c *fiber.Ctx) error {
	users, err := h.repo.GetAdminUserStats(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load user statistics")
	}

	problems, err := h.repo.GetAdminProblemStats(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load problem statistics")
	}

	submissions, err := h.repo.GetAdminSubmissionStats(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load submission statistics")
	}

	recent, err := h.repo.ListSubmissionsFiltered(c.Context(), repositories.ListSubmissionsFilteredParams{
		Lim: 8,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load recent submissions")
	}

	judgeRows, err := h.repo.ListAllJudges(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load judge statistics")
	}

	connected, queued := h.judgeAPI.Stats()
	offline := 0
	disabled := 0
	for _, judge := range judgeRows {
		if !derefB(judge.Online) {
			offline++
		}
		if derefB(judge.IsDisabled) {
			disabled++
		}
	}

	return c.JSON(fiber.Map{
		"users": fiber.Map{
			"total":    users.Total,
			"active":   users.Active,
			"disabled": users.Disabled,
		},
		"problems": fiber.Map{
			"total":   problems.Total,
			"private": problems.Private,
			"deleted": problems.Deleted,
		},
		"submissions": fiber.Map{
			"today":        submissions.Today,
			"queued":       submissions.Queued,
			"grading":      submissions.Grading,
			"failed_today": submissions.FailedToday,
		},
		"judges": fiber.Map{
			"online":   connected,
			"offline":  offline,
			"disabled": disabled,
			"queue":    queued,
		},
		"recent_submissions": recent,
	})
}
