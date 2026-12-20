package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
)

var judgeNameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,50}$`)

// JudgeHandler exposes judge/bridge control to staff.
type JudgeHandler struct {
	api  services.JudgeAPIService
	repo *repositories.Queries
}

func NewJudgeHandler(api services.JudgeAPIService, repo *repositories.Queries) *JudgeHandler {
	return &JudgeHandler{api: api, repo: repo}
}

// judgeView is the public projection of a judge row. The stored row carries
// auth_key and last_ip, neither of which may leave the server.
type judgeView struct {
	ID          int32    `json:"id"`
	Name        string   `json:"name"`
	Online      bool     `json:"online"`
	Disabled    bool     `json:"disabled"`
	Tier        *int32   `json:"tier"`
	Ping        *float64 `json:"ping"`
	Load        *float64 `json:"load"`
	Description *string  `json:"description"`
	// Seconds since the judge connected; null when it is offline.
	Uptime *float64 `json:"uptime"`
}

// List returns every registered judge for the public status page.
// GET /api/v1/judges
func (h *JudgeHandler) List(c *fiber.Ctx) error {
	rows, err := h.repo.ListAllJudges(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list judges")
	}

	out := make([]judgeView, 0, len(rows))
	for _, j := range rows {
		v := judgeView{
			ID:          j.ID,
			Name:        j.Name,
			Online:      derefB(j.Online),
			Disabled:    derefB(j.IsDisabled),
			Tier:        j.Tier,
			Description: j.Description,
		}
		// Ping and load are stale once a judge drops, so they are only
		// reported while it is connected — same rule as judge-status-table.html.
		if v.Online {
			v.Ping = j.Ping
			v.Load = j.Load
			if j.StartTime != nil {
				up := time.Since(*j.StartTime).Seconds()
				v.Uptime = &up
			}
		}
		out = append(out, v)
	}

	judges, queued := h.api.Stats()
	return c.JSON(fiber.Map{"judges": out, "connected": judges, "queued": queued})
}

// Status reports connected judges and queue depth. GET /api/v1/judges/status
func (h *JudgeHandler) Status(c *fiber.Ctx) error {
	judges, queued := h.api.Stats()
	return c.JSON(fiber.Map{"judges": judges, "queued": queued})
}

// RuntimeMatrix returns connected judges and their reported language versions.
// GET /api/v1/languages/matrix
func (h *JudgeHandler) RuntimeMatrix(c *fiber.Ctx) error {
	rows := h.api.RuntimeMatrix()
	langSet := make(map[string]struct{})
	for _, row := range rows {
		for lang := range row.Executors {
			langSet[lang] = struct{}{}
		}
	}
	langs := make([]string, 0, len(langSet))
	for lang := range langSet {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	return c.JSON(fiber.Map{"judges": rows, "languages": langs})
}

// Rejudge requeues a submission. POST /api/v1/judges/rejudge/:id
func (h *JudgeHandler) Rejudge(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
	}
	// Rejudges run at the lowest priority so they never delay live submissions.
	if err := h.api.JudgeSubmission(c.Context(), id, true, 3); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"message": "rejudge queued", "submission_id": id})
}

// Abort terminates a submission. POST /api/v1/judges/abort/:id
func (h *JudgeHandler) Abort(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
	}
	return c.JSON(fiber.Map{"aborted_on_judge": h.api.AbortSubmission(c.Context(), id)})
}

// Disconnect drops a judge connection. POST /api/v1/judges/:name/disconnect
func (h *JudgeHandler) Disconnect(c *fiber.Ctx) error {
	h.api.DisconnectJudge(c.Params("name"), c.QueryBool("force", false))
	return c.JSON(fiber.Map{"message": "disconnect requested"})
}

// SetDisabled enables or disables a judge. POST /api/v1/judges/:name/disable
func (h *JudgeHandler) SetDisabled(c *fiber.Ctx) error {
	var body struct {
		Disabled bool `json:"disabled"`
	}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.api.UpdateDisableJudge(c.Context(), c.Params("name"), body.Disabled); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"message": "updated", "disabled": body.Disabled})
}

// Create registers a new judge and returns its auth key once.
// POST /api/v1/judges
func (h *JudgeHandler) Create(c *fiber.Ctx) error {
	var body struct {
		Name        string  `json:"name"`
		Tier        *int32  `json:"tier"`
		Description *string `json:"description"`
		AuthKey     string  `json:"auth_key"`
	}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	name := strings.TrimSpace(body.Name)
	if !judgeNameRe.MatchString(name) {
		return fiber.NewError(fiber.StatusBadRequest, "name must be 2-50 characters of letters, digits, ., _, -")
	}

	tier := int32(1)
	if body.Tier != nil {
		if *body.Tier < 1 {
			return fiber.NewError(fiber.StatusBadRequest, "tier must be >= 1")
		}
		tier = *body.Tier
	}

	authKey := strings.TrimSpace(body.AuthKey)
	if authKey == "" {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to generate auth key")
		}
		authKey = hex.EncodeToString(raw[:])
	} else if len(authKey) > 100 {
		return fiber.NewError(fiber.StatusBadRequest, "auth_key must be at most 100 characters")
	}

	var desc *string
	if body.Description != nil {
		trimmed := strings.TrimSpace(*body.Description)
		if trimmed != "" {
			desc = &trimmed
		}
	}

	j, err := h.repo.CreateJudge(c.Context(), repositories.CreateJudgeParams{
		Name:        name,
		AuthKey:     authKey,
		Tier:        ptrInt32(tier),
		Description: desc,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fiber.NewError(fiber.StatusConflict, "judge name already exists")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create judge")
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"judge": judgeView{
			ID:          j.ID,
			Name:        j.Name,
			Online:      derefB(j.Online),
			Disabled:    derefB(j.IsDisabled),
			Tier:        j.Tier,
			Description: j.Description,
		},
		"auth_key": authKey,
	})
}

// Delete removes a judge by name after forcefully disconnecting it.
// DELETE /api/v1/judges/:name
func (h *JudgeHandler) Delete(c *fiber.Ctx) error {
	name := c.Params("name")
	if _, err := h.repo.GetJudgeByName(c.Context(), name); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "judge not found")
	}
	h.api.DisconnectJudge(name, true)
	if err := h.repo.DeleteJudgeByName(c.Context(), name); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete judge")
	}
	return c.JSON(fiber.Map{"message": "judge deleted"})
}
