package handlers

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
)

// SubmissionExtrasHandler serves Wave 4 submission utilities: source download and diff.
type SubmissionExtrasHandler struct {
	repo  *repositories.Queries
	perms *services.PermissionService
}

func NewSubmissionExtrasHandler(repo *repositories.Queries, perms *services.PermissionService) *SubmissionExtrasHandler {
	return &SubmissionExtrasHandler{repo: repo, perms: perms}
}

// DownloadSource serves GET /api/v1/submissions/:id/download with proper filename extension.
func (h *SubmissionExtrasHandler) DownloadSource(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid submission id")
	}
	sub, err := h.repo.GetSubmissionWithDetails(c.Context(), int32(id))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "submission not found")
	}
	ok, err := h.perms.CanSeeSubmissionDetail(c.Context(), int32(id), middleware.UserID(c), middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "you cannot download this submission")
	}
	source, err := h.repo.GetSubmissionSource(c.Context(), int32(id))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "source not found")
	}
	ext := langFileExt(sub.LanguageKey)
	c.Set("Content-Type", "text/plain; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_%d.%s"`, sub.ProblemCode, id, ext))
	return c.SendString(source)
}

type diffLine struct {
	Type string `json:"type"` // "eq", "del", "add"
	Text string `json:"text"`
}

// Diff compares two submissions after verifying CanSeeSubmissionDetail on BOTH.
// GET /api/v1/submissions/diff?a=<id>&b=<id>
func (h *SubmissionExtrasHandler) Diff(c *fiber.Ctx) error {
	idA, errA := strconv.Atoi(c.Query("a"))
	idB, errB := strconv.Atoi(c.Query("b"))
	if errA != nil || errB != nil || idA <= 0 || idB <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "query params a and b must be valid submission ids")
	}
	uid := middleware.UserID(c)
	isStaff := middleware.IsStaff(c)

	okA, err := h.perms.CanSeeSubmissionDetail(c.Context(), int32(idA), uid, isStaff)
	if err != nil || !okA {
		return fiber.NewError(fiber.StatusForbidden, "cannot view submission a")
	}
	okB, err := h.perms.CanSeeSubmissionDetail(c.Context(), int32(idB), uid, isStaff)
	if err != nil || !okB {
		return fiber.NewError(fiber.StatusForbidden, "cannot view submission b")
	}

	srcA, err := h.repo.GetSubmissionSource(c.Context(), int32(idA))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "submission a source not found")
	}
	srcB, err := h.repo.GetSubmissionSource(c.Context(), int32(idB))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "submission b source not found")
	}

	var langA, langB string
	if subA, err := h.repo.GetSubmissionWithDetails(c.Context(), int32(idA)); err == nil {
		langA = subA.LanguageKey
	}
	if subB, err := h.repo.GetSubmissionWithDetails(c.Context(), int32(idB)); err == nil {
		langB = subB.LanguageKey
	}

	mode := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	var lines []diffLine
	var truncated bool
	if mode == "client" {
		lines = []diffLine{}
	} else {
		lines, truncated = computeLineDiffBounded(srcA, srcB, maxDiffOutputLines)
	}

	return c.JSON(fiber.Map{
		"a":         idA,
		"b":         idB,
		"lang_a":    langA,
		"lang_b":    langB,
		"source_a":  srcA,
		"source_b":  srcB,
		"truncated": truncated,
		"lines":     lines,
	})
}

const (
	maxDiffLCSCells    = 160000 // 400 x 400 trimmed middle
	maxDiffOutputLines = 2000
)

func computeLineDiff(a, b string) []diffLine {
	lines, _ := computeLineDiffBounded(a, b, maxDiffOutputLines)
	return lines
}

// computeLineDiffBounded trims matching prefix/suffix lines before running LCS
// on the differing middle section, and caps total returned lines.
func computeLineDiffBounded(a, b string, maxLines int) ([]diffLine, bool) {
	la := strings.Split(strings.ReplaceAll(a, "\r\n", "\n"), "\n")
	lb := strings.Split(strings.ReplaceAll(b, "\r\n", "\n"), "\n")

	prefix := 0
	for prefix < len(la) && prefix < len(lb) && la[prefix] == lb[prefix] {
		prefix++
	}

	truncated := false
	out := make([]diffLine, 0, min(len(la)+len(lb), maxCap(maxLines)))
	appendLine := func(typ, text string) bool {
		if maxLines > 0 && len(out) >= maxLines {
			truncated = true
			return false
		}
		out = append(out, diffLine{Type: typ, Text: text})
		return true
	}

	// Fast path: identical sources (even >400 lines) return all eq lines.
	if prefix == len(la) && prefix == len(lb) {
		for _, s := range la {
			if !appendLine("eq", s) {
				break
			}
		}
		return out, truncated
	}

	suffix := 0
	for suffix < len(la)-prefix && suffix < len(lb)-prefix &&
		la[len(la)-1-suffix] == lb[len(lb)-1-suffix] {
		suffix++
	}

	for i := 0; i < prefix; i++ {
		if !appendLine("eq", la[i]) {
			return out, true
		}
	}

	midA := la[prefix : len(la)-suffix]
	midB := lb[prefix : len(lb)-suffix]
	m, n := len(midA), len(midB)

	if m == 0 {
		for _, s := range midB {
			if !appendLine("add", s) {
				return out, true
			}
		}
	} else if n == 0 {
		for _, s := range midA {
			if !appendLine("del", s) {
				return out, true
			}
		}
	} else if m*n > maxDiffLCSCells {
		// Cap LCS matrix size for huge differing middles while keeping prefix/suffix eq lines.
		for _, s := range midA {
			if !appendLine("del", s) {
				return out, true
			}
		}
		for _, s := range midB {
			if !appendLine("add", s) {
				return out, true
			}
		}
	} else {
		dp := make([][]int, m+1)
		for i := range dp {
			dp[i] = make([]int, n+1)
		}
		for i := m - 1; i >= 0; i-- {
			for j := n - 1; j >= 0; j-- {
				if midA[i] == midB[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}

		i, j := 0, 0
		for i < m && j < n {
			if midA[i] == midB[j] {
				if !appendLine("eq", midA[i]) {
					return out, true
				}
				i++
				j++
			} else if dp[i+1][j] >= dp[i][j+1] {
				if !appendLine("del", midA[i]) {
					return out, true
				}
				i++
			} else {
				if !appendLine("add", midB[j]) {
					return out, true
				}
				j++
			}
		}
		for ; i < m; i++ {
			if !appendLine("del", midA[i]) {
				return out, true
			}
		}
		for ; j < n; j++ {
			if !appendLine("add", midB[j]) {
				return out, true
			}
		}
	}

	for i := len(la) - suffix; i < len(la); i++ {
		if !appendLine("eq", la[i]) {
			return out, true
		}
	}
	return out, truncated
}

func maxCap(maxLines int) int {
	if maxLines <= 0 {
		return 1024
	}
	return maxLines
}
