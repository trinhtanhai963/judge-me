package handlers

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/quota"
	"vnoj-refresh/pkg/settings"
	"vnoj-refresh/pkg/storage"
)

// problemCodeRe mirrors DMOJ: letters, digits, underscore, at most 32 chars.
var problemCodeRe = regexp.MustCompile(`^[a-zA-Z0-9_]{1,32}$`)

// MaxTestDataUpload caps a single test-data upload.
const MaxTestDataUpload = 128 * 1024 * 1024

type ProblemHandler struct {
	repo     *repositories.Queries
	service  *services.ProblemService
	perms    *services.PermissionService
	store    storage.Storage
	cache    cache.Store
	settings *settings.Store
	quotaDB  *sql.DB
}

func NewProblemHandler(repo *repositories.Queries, service *services.ProblemService, perms *services.PermissionService, store storage.Storage, cacheStore cache.Store, settingsStore *settings.Store) *ProblemHandler {
	return &ProblemHandler{repo: repo, service: service, perms: perms, store: store, cache: cacheStore, settings: settingsStore}
}

// SetQuotaDB enables atomic organization storage quota enforcement on testdata uploads/deletes.
func (h *ProblemHandler) SetQuotaDB(db *sql.DB) {
	h.quotaDB = db
}

// List returns problems visible to the caller. GET /api/v1/problems
func (h *ProblemHandler) List(c *fiber.Ctx) error {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 50)
	if perPage < 1 || perPage > 100 {
		perPage = 50
	}

	filter := services.ProblemFilter{
		Search: strings.TrimSpace(c.Query("search")),
		Limit:  int32(perPage),
		Offset: int32((page - 1) * perPage),
	}
	switch c.Query("visibility") {
	case "public":
		filter.IsPublic = ptrBool(true)
	case "private":
		filter.IsPublic = ptrBool(false)
	}
	if v := c.QueryInt("group_id", 0); v > 0 {
		id := int32(v)
		filter.GroupID = &id
	}
	if v := c.QueryInt("type_id", 0); v > 0 {
		id := int32(v)
		filter.TypeID = &id
	}
	if raw := c.Query("min_points"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			filter.MinPoints = &v
		}
	}
	if raw := c.Query("max_points"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			filter.MaxPoints = &v
		}
	}

	if raw := c.Query("hide_solved"); raw == "1" || raw == "true" {
		filter.HideSolved = true
	}

	problems, total, err := h.service.GetVisibleProblems(
		c.Context(), middleware.UserID(c), middleware.IsStaff(c), filter)
	if err != nil {
		fmt.Printf("GetVisibleProblems error: %v\n", err)
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list problems")
	}

	problemTypes := make(map[int32][]string, len(problems))
	for _, p := range problems {
		types, err := h.repo.GetProblemTypes(c.Context(), p.ID)
		if err != nil || len(types) == 0 {
			continue
		}
		names := make([]string, 0, len(types))
		for _, pt := range types {
			if name := derefS(pt.FullName); name != "" {
				names = append(names, name)
			} else if name := derefS(pt.Name); name != "" {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			problemTypes[p.ID] = names
		}
	}

	return c.JSON(fiber.Map{
		"problems":      problems,
		"problem_types": problemTypes,
		"total":         total,
		"page":          page,
		"per_page":      perPage,
	})
}

// Get returns full problem detail. GET /api/v1/problems/:code
func (h *ProblemHandler) Get(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	if problem.DeletedAt != nil && !middleware.IsStaff(c) {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	ok, err := h.perms.IsProblemAccessible(c.Context(), problem.ID, middleware.UserID(c), middleware.IsStaff(c))
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "you do not have access to this problem")
	}

	limits, _ := h.repo.GetLanguageLimitsForProblem(c.Context(), problem.ID)
	languages, _ := h.repo.GetProblemAllowedLanguages(c.Context(), problem.ID)
	types, _ := h.repo.GetProblemTypes(c.Context(), problem.ID)
	authors, _ := h.repo.GetProblemAuthors(c.Context(), problem.ID)

	// Serve the caller's preferred translation when one exists.
	name, description := problem.Name, derefS(problem.Description)
	if lang := c.Query("lang"); lang != "" {
		if tr, err := h.repo.GetProblemTranslation(c.Context(), repositories.GetProblemTranslationParams{
			ProblemID: problem.ID,
			Language:  ptrString(lang),
		}); err == nil {
			if tr.Name != nil {
				name = derefS(tr.Name)
			}
			if tr.Description != nil {
				description = derefS(tr.Description)
			}
		}
	}

	return c.JSON(fiber.Map{
		"problem":           problem,
		"name":              name,
		"description":       description,
		"language_limits":   limits,
		"allowed_languages": languages,
		"types":             types,
		"authors":           authors,
		"editable":          h.canEdit(c, problem.ID),
	})
}

type problemWriteRequest struct {
	Code                           string     `json:"code"`
	Name                           string     `json:"name"`
	Description                    string     `json:"description"`
	TimeLimit                      float64    `json:"time_limit"`
	MemoryLimit                    int32      `json:"memory_limit"`
	Points                         float64    `json:"points"`
	Partial                        bool       `json:"partial"`
	ShortCircuit                   bool       `json:"short_circuit"`
	IsPublic                       bool       `json:"is_public"`
	GroupID                        *int32     `json:"group_id"`
	PdfURL                         string     `json:"pdf_url"`
	Source                         string     `json:"source"`
	Summary                        string     `json:"summary"`
	IsOrganizationPrivate          bool       `json:"is_organization_private"`
	OrganizationID                 *int32     `json:"organization_id"`
	IsManuallyManaged              bool       `json:"is_manually_managed"`
	IsFullMarkup                   bool       `json:"is_full_markup"`
	SubmissionSourceVisibilityMode string     `json:"submission_source_visibility_mode"`
	TestcaseVisibilityMode         string     `json:"testcase_visibility_mode"`
	TestcaseResultVisibilityMode   string     `json:"testcase_result_visibility_mode"`
	AllowViewFeedback              bool       `json:"allow_view_feedback"`
	Date                           *time.Time `json:"date"`
	TypeIDs                        []int32    `json:"type_ids"`
	LanguageIDs                    []int32    `json:"language_ids"`
}

func (r problemWriteRequest) validate(requireCode bool) error {
	if requireCode && !problemCodeRe.MatchString(r.Code) {
		return errors.New("code must be 1-32 characters of letters, digits, underscore")
	}
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("name is required")
	}
	if r.TimeLimit <= 0 {
		return errors.New("time_limit must be positive")
	}
	if r.MemoryLimit <= 0 {
		return errors.New("memory_limit must be positive")
	}
	if r.Points < 0 {
		return errors.New("points cannot be negative")
	}
	if r.IsOrganizationPrivate && r.OrganizationID == nil {
		return errors.New("organization_id is required for an organization-private problem")
	}
	if r.SubmissionSourceVisibilityMode != "" && !oneOf(r.SubmissionSourceVisibilityMode, "F", "A", "S", "O") {
		return errors.New("invalid submission_source_visibility_mode")
	}
	if r.TestcaseVisibilityMode != "" && !oneOf(r.TestcaseVisibilityMode, "O", "C", "A") {
		return errors.New("invalid testcase_visibility_mode")
	}
	if r.TestcaseResultVisibilityMode != "" && !oneOf(r.TestcaseResultVisibilityMode, "A", "B", "S") {
		return errors.New("invalid testcase_result_visibility_mode")
	}
	return nil
}

func (h *ProblemHandler) validateJudgeLimits(r problemWriteRequest) error {
	if h.settings == nil {
		return nil
	}
	lim := h.settings.JudgeLimits()
	if r.TimeLimit < lim.MinTimeLimit || r.TimeLimit > lim.MaxTimeLimit {
		return fmt.Errorf("time_limit must be between %g and %g", lim.MinTimeLimit, lim.MaxTimeLimit)
	}
	if int(r.MemoryLimit) < lim.MinMemoryLimit || int(r.MemoryLimit) > lim.MaxMemoryLimit {
		return fmt.Errorf("memory_limit must be between %d and %d", lim.MinMemoryLimit, lim.MaxMemoryLimit)
	}
	if r.Points < lim.MinPoints {
		return fmt.Errorf("points must be at least %g", lim.MinPoints)
	}
	return nil
}

// Create adds a problem. POST /api/v1/problems (staff only)
func (h *ProblemHandler) Create(c *fiber.Ctx) error {
	var req problemWriteRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := req.validate(true); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if err := h.validateJudgeLimits(req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	if _, err := h.repo.GetProblemByCode(c.Context(), req.Code); err == nil {
		return fiber.NewError(fiber.StatusConflict, "problem code already exists")
	}

	var problem repositories.Problem
	writeCreate := func(q *repositories.Queries) error {
		created, err := q.CreateProblem(c.Context(), repositories.CreateProblemParams{
			Code:                           req.Code,
			Name:                           req.Name,
			Description:                    ptrString(req.Description),
			TimeLimit:                      req.TimeLimit,
			MemoryLimit:                    req.MemoryLimit,
			Points:                         req.Points,
			Partial:                        ptrBool(req.Partial),
			ShortCircuit:                   ptrBool(req.ShortCircuit),
			IsPublic:                       ptrBool(req.IsPublic),
			GroupID:                        req.GroupID,
			OrganizationID:                 req.OrganizationID,
			PdfUrl:                         ptrString(req.PdfURL),
			Source:                         ptrString(req.Source),
			Summary:                        ptrString(req.Summary),
			IsOrganizationPrivate:          ptrBool(req.IsOrganizationPrivate),
			IsManuallyManaged:              ptrBool(req.IsManuallyManaged),
			IsFullMarkup:                   ptrBool(req.IsFullMarkup),
			SubmissionSourceVisibilityMode: ptrString(defaultString(req.SubmissionSourceVisibilityMode, "F")),
			TestcaseVisibilityMode:         ptrString(defaultString(req.TestcaseVisibilityMode, "O")),
			TestcaseResultVisibilityMode:   ptrString(defaultString(req.TestcaseResultVisibilityMode, "A")),
			AllowViewFeedback:              ptrBool(req.AllowViewFeedback),
			Date:                           req.Date,
		})
		if err != nil {
			return fmt.Errorf("failed to create problem: %w", err)
		}
		// The creator becomes an author so they can edit without being staff later.
		if userID := middleware.UserID(c); userID != 0 {
			if err := q.AddProblemAuthor(c.Context(), repositories.AddProblemAuthorParams{
				ProblemID: created.ID, UserID: userID,
			}); err != nil {
				return fmt.Errorf("failed to assign problem author: %w", err)
			}
		}
		if err := h.syncTypesAndLanguages(c.Context(), q, created.ID, req); err != nil {
			return err
		}
		problem = created
		return nil
	}

	if h.quotaDB != nil {
		tx, err := h.quotaDB.BeginTx(c.Context(), nil)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to begin transaction")
		}
		defer tx.Rollback()
		if err := writeCreate(h.repo.WithTx(tx)); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if err := tx.Commit(); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to commit problem")
		}
	} else if err := writeCreate(h.repo); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"problem": problem})
}

// Update edits a problem. PUT /api/v1/problems/:code
func (h *ProblemHandler) Update(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	var req problemWriteRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := req.validate(false); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if err := h.validateJudgeLimits(req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	pointsChanged := req.Points != problem.Points || req.Partial != derefB(problem.Partial)

	writeUpdate := func(q *repositories.Queries) error {
		if err := q.UpdateProblem(c.Context(), repositories.UpdateProblemParams{
			ID:                             problem.ID,
			Name:                           req.Name,
			Description:                    ptrString(req.Description),
			TimeLimit:                      req.TimeLimit,
			MemoryLimit:                    req.MemoryLimit,
			Points:                         req.Points,
			Partial:                        ptrBool(req.Partial),
			ShortCircuit:                   ptrBool(req.ShortCircuit),
			IsPublic:                       ptrBool(req.IsPublic),
			GroupID:                        req.GroupID,
			OrganizationID:                 req.OrganizationID,
			PdfUrl:                         ptrString(req.PdfURL),
			Source:                         ptrString(req.Source),
			Summary:                        ptrString(req.Summary),
			IsOrganizationPrivate:          ptrBool(req.IsOrganizationPrivate),
			IsManuallyManaged:              ptrBool(req.IsManuallyManaged),
			IsFullMarkup:                   ptrBool(req.IsFullMarkup),
			SubmissionSourceVisibilityMode: ptrString(defaultString(req.SubmissionSourceVisibilityMode, "F")),
			TestcaseVisibilityMode:         ptrString(defaultString(req.TestcaseVisibilityMode, "O")),
			TestcaseResultVisibilityMode:   ptrString(defaultString(req.TestcaseResultVisibilityMode, "A")),
			AllowViewFeedback:              ptrBool(req.AllowViewFeedback),
			Date:                           req.Date,
		}); err != nil {
			return fmt.Errorf("failed to update problem: %w", err)
		}
		return h.syncTypesAndLanguages(c.Context(), q, problem.ID, req)
	}

	if h.quotaDB != nil {
		tx, err := h.quotaDB.BeginTx(c.Context(), nil)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to begin transaction")
		}
		defer tx.Rollback()
		if err := writeUpdate(h.repo.WithTx(tx)); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if err := tx.Commit(); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to commit problem")
		}
	} else if err := writeUpdate(h.repo); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	// Changing the point value invalidates every stored submission score.
	rescored := 0
	rescoreErr := ""
	if pointsChanged {
		n, err := h.service.Rescore(c.Context(), problem.ID)
		rescored = n
		if err != nil {
			rescoreErr = err.Error()
		}
	}
	cache.InvalidatePrefix(c.Context(), h.cache, cache.ProblemDetailPrefix(problem.Code))
	cache.InvalidatePrefix(c.Context(), h.cache, "tag:")

	resp := fiber.Map{"message": "problem updated", "rescored_submissions": rescored}
	if rescoreErr != "" {
		resp["rescore_error"] = rescoreErr
	}
	return c.JSON(resp)
}

// Delete soft-deletes a problem. DELETE /api/v1/problems/:code
func (h *ProblemHandler) Delete(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	if err := h.repo.SoftDeleteProblem(c.Context(), problem.ID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete problem")
	}
	cache.InvalidatePrefix(c.Context(), h.cache, cache.ProblemDetailPrefix(problem.Code))
	cache.InvalidatePrefix(c.Context(), h.cache, "tag:")
	cache.InvalidatePrefix(c.Context(), h.cache, "prob-rank:"+problem.Code+":")
	return c.JSON(fiber.Map{"message": "problem deleted"})
}

// Clone copies a problem under a new code. POST /api/v1/problems/:code/clone
func (h *ProblemHandler) Clone(c *fiber.Ctx) error {
	source, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	var req struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if !problemCodeRe.MatchString(req.Code) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid target code")
	}
	if _, err := h.repo.GetProblemByCode(c.Context(), req.Code); err == nil {
		return fiber.NewError(fiber.StatusConflict, "target code already exists")
	}
	if req.Name == "" {
		req.Name = source.Name + " (clone)"
	}

	// A clone starts private: the copy is a draft until someone publishes it.
	clone, err := h.repo.CreateProblem(c.Context(), repositories.CreateProblemParams{
		Code:                           req.Code,
		Name:                           req.Name,
		Description:                    source.Description,
		TimeLimit:                      source.TimeLimit,
		MemoryLimit:                    source.MemoryLimit,
		Points:                         source.Points,
		Partial:                        source.Partial,
		ShortCircuit:                   source.ShortCircuit,
		IsPublic:                       ptrBool(false),
		GroupID:                        source.GroupID,
		OrganizationID:                 source.OrganizationID,
		PdfUrl:                         source.PdfUrl,
		Source:                         source.Source,
		Summary:                        source.Summary,
		IsOrganizationPrivate:          source.IsOrganizationPrivate,
		IsManuallyManaged:              source.IsManuallyManaged,
		IsFullMarkup:                   source.IsFullMarkup,
		SubmissionSourceVisibilityMode: source.SubmissionSourceVisibilityMode,
		TestcaseVisibilityMode:         source.TestcaseVisibilityMode,
		TestcaseResultVisibilityMode:   source.TestcaseResultVisibilityMode,
		AllowViewFeedback:              source.AllowViewFeedback,
		Date:                           source.Date,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to clone problem")
	}

	if types, err := h.repo.GetProblemTypes(c.Context(), source.ID); err == nil {
		for _, t := range types {
			_ = h.repo.AddProblemType(c.Context(), repositories.AddProblemTypeParams{
				ProblemID: clone.ID, TypeID: t.ID,
			})
		}
	}
	if langs, err := h.repo.GetProblemAllowedLanguages(c.Context(), source.ID); err == nil {
		for _, l := range langs {
			_ = h.repo.AddProblemAllowedLanguage(c.Context(), repositories.AddProblemAllowedLanguageParams{
				ProblemID: clone.ID, LanguageID: l.ID,
			})
		}
	}
	if userID := middleware.UserID(c); userID != 0 {
		_ = h.repo.AddProblemAuthor(c.Context(), repositories.AddProblemAuthorParams{
			ProblemID: clone.ID, UserID: userID,
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"problem": clone})
}

// ListTestData returns test case metadata. GET /api/v1/problems/:code/testdata
func (h *ProblemHandler) ListTestData(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	cases, err := h.repo.ListProblemTestCases(c.Context(), ptrInt32(problem.ID))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list test cases")
	}
	data, _ := h.repo.GetProblemData(c.Context(), ptrInt32(problem.ID))
	files, _ := h.store.List(storage.ProblemPrefix(problem.Code))

	return c.JSON(fiber.Map{"problem_data": data, "test_cases": cases, "files": files})
}

// UploadTestData accepts a multipart file. A .zip is expanded into the
// problem's storage directory; anything else is stored verbatim.
// POST /api/v1/problems/:code/testdata
func (h *ProblemHandler) UploadTestData(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	if derefB(problem.IsManuallyManaged) {
		return fiber.NewError(fiber.StatusConflict, "problem test data is manually managed")
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "file field is required")
	}
	if fileHeader.Size > MaxTestDataUpload {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "file exceeds the upload limit")
	}

	src, err := fileHeader.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to read upload")
	}
	defer src.Close()

	prefix := storage.ProblemPrefix(problem.Code)
	name := filepath.Base(fileHeader.Filename)

	if strings.EqualFold(filepath.Ext(name), ".zip") {
		// zip.OpenReader needs a real file, so stage the upload on disk first.
		tmp, err := os.CreateTemp("", "vnoj-testdata-*.zip")
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to stage upload")
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()

		if _, err := io.Copy(tmp, io.LimitReader(src, MaxTestDataUpload)); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to stage upload")
		}
		if err := tmp.Sync(); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to stage upload")
		}

		var oldTotal, reserved int64
		var trackQuota bool
		if h.quotaDB != nil && problem.OrganizationID != nil {
			trackQuota = true
			oldTotal, _ = quota.PrefixBytes(h.store, prefix)
			if estDelta, err := expectedZipDelta(h.store, prefix, tmp.Name()); err == nil && estDelta > 0 {
				if err := quota.ReserveBytes(c.Context(), h.quotaDB, *problem.OrganizationID, estDelta); err != nil {
					if errors.Is(err, quota.ErrQuotaExceeded) {
						return fiber.NewError(fiber.StatusRequestEntityTooLarge, "organization storage quota exceeded")
					}
					return fiber.NewError(fiber.StatusInternalServerError, "failed to reserve organization storage quota")
				}
				reserved = estDelta
			}
		}

		extracted, err := storage.ExtractZip(h.store, prefix, tmp.Name())
		if err != nil {
			if trackQuota && reserved > 0 {
				_ = quota.ReleaseBytes(c.Context(), h.quotaDB, *problem.OrganizationID, reserved)
			}
			if errors.Is(err, storage.ErrUnsafePath) {
				return fiber.NewError(fiber.StatusBadRequest, "archive contains unsafe paths")
			}
			return fiber.NewError(fiber.StatusInternalServerError, "failed to extract archive")
		}
		if trackQuota {
			if newTotal, err := quota.PrefixBytes(h.store, prefix); err == nil {
				adjust := (newTotal - oldTotal) - reserved
				if adjust > 0 {
					_ = quota.ReserveBytes(c.Context(), h.quotaDB, *problem.OrganizationID, adjust)
				} else if adjust < 0 {
					_ = quota.ReleaseBytes(c.Context(), h.quotaDB, *problem.OrganizationID, -adjust)
				}
			}
		}

		h.recordZipfile(c, problem.ID, name)

		hasInitYML := false
		for _, p := range extracted {
			if strings.EqualFold(p, prefix+"/init.yml") {
				hasInitYML = true
				break
			}
		}

		autoDetected := 0
		initGenerated := false
		if !hasInitYML {
			if existingCases, err := h.repo.ListProblemTestCases(c.Context(), ptrInt32(problem.ID)); err == nil && len(existingCases) == 0 {
				detected := storage.AutoDetectTestCases(extracted, prefix)
				if len(detected) > 0 {
					if dataID, err := h.ensureProblemData(c, problem.ID); err == nil {
						for i, dc := range detected {
							if _, err := h.repo.CreateProblemTestCase(c.Context(), repositories.CreateProblemTestCaseParams{
								ProblemDataID: dataID,
								Order:         int32(i + 1),
								Type:          ptrString("C"),
								InputFile:     ptrString(dc.In),
								OutputFile:    ptrString(dc.Out),
								Points:        ptrFloat64(dc.Points),
								IsPretest:     ptrBool(false),
								Checker:       ptrString(""),
								CheckerArgs:   ptrString(""),
								GeneratorArgs: ptrString(""),
							}); err == nil {
								autoDetected++
							}
						}
					}
				}
			}
			if written, err := h.syncInitYML(c.Context(), problem); err == nil {
				initGenerated = written
			}
		}

		return c.JSON(fiber.Map{
			"message":             "archive extracted",
			"files":               extracted,
			"auto_detected_cases": autoDetected,
			"init_yml_generated":  initGenerated,
		})
	}

	targetPath := prefix + "/" + name
	var oldSize, reserved int64
	var trackQuota bool
	var existed bool
	if h.quotaDB != nil && problem.OrganizationID != nil {
		trackQuota = true
		if sz, err := h.store.Size(targetPath); err == nil {
			oldSize = sz
			existed = true
		}
		if estDelta := fileHeader.Size - oldSize; estDelta > 0 {
			if err := quota.ReserveBytes(c.Context(), h.quotaDB, *problem.OrganizationID, estDelta); err != nil {
				if errors.Is(err, quota.ErrQuotaExceeded) {
					return fiber.NewError(fiber.StatusRequestEntityTooLarge, "organization storage quota exceeded")
				}
				return fiber.NewError(fiber.StatusInternalServerError, "failed to reserve organization storage quota")
			}
			reserved = estDelta
		}
	}

	written, err := h.store.Save(targetPath, io.LimitReader(src, MaxTestDataUpload))
	if err != nil {
		if trackQuota && reserved > 0 {
			_ = quota.ReleaseBytes(c.Context(), h.quotaDB, *problem.OrganizationID, reserved)
		}
		if errors.Is(err, storage.ErrUnsafePath) {
			return fiber.NewError(fiber.StatusBadRequest, "unsafe filename")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to store file")
	}
	if trackQuota {
		adjust := (written - oldSize) - reserved
		if adjust > 0 {
			if err := quota.ReserveBytes(c.Context(), h.quotaDB, *problem.OrganizationID, adjust); err != nil {
				if !existed {
					_ = h.store.Delete(targetPath)
				}
				if reserved > 0 {
					_ = quota.ReleaseBytes(c.Context(), h.quotaDB, *problem.OrganizationID, reserved)
				}
				if errors.Is(err, quota.ErrQuotaExceeded) {
					return fiber.NewError(fiber.StatusRequestEntityTooLarge, "organization storage quota exceeded")
				}
				return fiber.NewError(fiber.StatusInternalServerError, "failed to reserve organization storage quota")
			}
		} else if adjust < 0 {
			_ = quota.ReleaseBytes(c.Context(), h.quotaDB, *problem.OrganizationID, -adjust)
		}
	}
	return c.JSON(fiber.Map{"message": "file stored", "path": targetPath, "bytes": written})
}

func expectedZipDelta(store storage.Storage, prefix, zipPath string) (int64, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	var delta int64
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		name := filepath.ToSlash(filepath.Clean(entry.Name))
		if strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") || name == ".." {
			return 0, storage.ErrUnsafePath
		}
		var oldSize int64
		if sz, err := store.Size(prefix + "/" + name); err == nil {
			oldSize = sz
		}
		delta += int64(entry.UncompressedSize64) - oldSize
	}
	return delta, nil
}

type problemDataRequest struct {
	Generator        string `json:"generator"`
	OutputPrefix     *int32 `json:"output_prefix"`
	OutputLimit      *int32 `json:"output_limit"`
	Feedback         string `json:"feedback"`
	Grader           string `json:"grader"`
	GraderArgs       string `json:"grader_args"`
	Checker          string `json:"checker"`
	CheckerArgs      string `json:"checker_args"`
	CustomChecker    string `json:"custom_checker"`
	CustomValidator  string `json:"custom_validator"`
	InteractiveJudge string `json:"interactive_judge"`
	Unicode          bool   `json:"unicode"`
	NoBigMath        bool   `json:"nobigmath"`
	Precision        int32  `json:"precision"`
}

// UpdateTestDataConfig edits the checker/grader configuration while preserving
// the uploaded archive reference. PUT /api/v1/problems/:code/testdata/config
func (h *ProblemHandler) UpdateTestDataConfig(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	var req problemDataRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Precision < 0 || req.Precision > 20 {
		return fiber.NewError(fiber.StatusBadRequest, "precision must be between 0 and 20")
	}
	if req.OutputPrefix != nil && *req.OutputPrefix < 0 {
		return fiber.NewError(fiber.StatusBadRequest, "output_prefix cannot be negative")
	}
	if req.OutputLimit != nil && *req.OutputLimit < 0 {
		return fiber.NewError(fiber.StatusBadRequest, "output_limit cannot be negative")
	}

	key := ptrInt32(problem.ID)
	var zipfile *string
	if existing, err := h.repo.GetProblemData(c.Context(), key); err == nil {
		zipfile = existing.Zipfile
	}

	data, err := h.repo.UpsertProblemData(c.Context(), repositories.UpsertProblemDataParams{
		ProblemID:        key,
		Zipfile:          zipfile,
		Generator:        ptrString(req.Generator),
		OutputPrefix:     req.OutputPrefix,
		OutputLimit:      req.OutputLimit,
		Feedback:         ptrString(req.Feedback),
		Grader:           ptrString(defaultString(req.Grader, "standard")),
		GraderArgs:       ptrString(req.GraderArgs),
		Checker:          ptrString(defaultString(req.Checker, "standard")),
		CheckerArgs:      ptrString(req.CheckerArgs),
		CustomChecker:    ptrString(req.CustomChecker),
		CustomValidator:  ptrString(req.CustomValidator),
		InteractiveJudge: ptrString(req.InteractiveJudge),
		Unicode:          ptrBool(req.Unicode),
		Nobigmath:        ptrBool(req.NoBigMath),
		Precision:        ptrInt32(req.Precision),
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update problem data")
	}
	_, _ = h.syncInitYML(c.Context(), problem)
	return c.JSON(fiber.Map{"problem_data": data})
}

// DeleteTestDataFile removes one file scoped to the problem's storage prefix.
// DELETE /api/v1/problems/:code/testdata/files/*
func (h *ProblemHandler) DeleteTestDataFile(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	if derefB(problem.IsManuallyManaged) {
		return fiber.NewError(fiber.StatusConflict, "problem test data is manually managed")
	}
	name := strings.TrimPrefix(filepath.ToSlash(c.Params("*")), "/")
	if name == "" {
		return fiber.NewError(fiber.StatusBadRequest, "file path is required")
	}
	path := storage.ProblemPrefix(problem.Code) + "/" + name
	var oldSize int64
	if h.quotaDB != nil && problem.OrganizationID != nil {
		if sz, err := h.store.Size(path); err == nil {
			oldSize = sz
		}
	}
	if err := h.store.Delete(path); err != nil {
		if errors.Is(err, storage.ErrUnsafePath) {
			return fiber.NewError(fiber.StatusBadRequest, "unsafe file path")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete file")
	}
	if h.quotaDB != nil && problem.OrganizationID != nil && oldSize > 0 {
		_ = quota.ReleaseBytes(c.Context(), h.quotaDB, *problem.OrganizationID, oldSize)
	}
	return c.JSON(fiber.Map{"message": "file deleted", "path": path})
}

type testCaseRequest struct {
	Order         int32   `json:"order"`
	Type          string  `json:"type"`
	InputFile     string  `json:"input_file"`
	OutputFile    string  `json:"output_file"`
	Points        float64 `json:"points"`
	IsPretest     bool    `json:"is_pretest"`
	OutputPrefix  *int32  `json:"output_prefix"`
	OutputLimit   *int32  `json:"output_limit"`
	Checker       string  `json:"checker"`
	CheckerArgs   string  `json:"checker_args"`
	GeneratorArgs string  `json:"generator_args"`
}

func (r testCaseRequest) validate() error {
	if r.Order < 0 {
		return errors.New("order cannot be negative")
	}
	if r.Type != "" && !oneOf(r.Type, "C", "S", "E") {
		return errors.New("type must be C, S, or E")
	}
	if r.Points < 0 {
		return errors.New("points cannot be negative")
	}
	return nil
}

// CreateTestCase adds test case metadata. POST /api/v1/problems/:code/testcases
func (h *ProblemHandler) CreateTestCase(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	var req testCaseRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := req.validate(); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	dataID, err := h.ensureProblemData(c, problem.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to prepare problem data")
	}

	tc, err := h.repo.CreateProblemTestCase(c.Context(), repositories.CreateProblemTestCaseParams{
		ProblemDataID: dataID,
		Order:         req.Order,
		Type:          nullStringOr(req.Type, "C"),
		InputFile:     nullStringOr(req.InputFile, ""),
		OutputFile:    nullStringOr(req.OutputFile, ""),
		Points:        ptrFloat64(req.Points),
		IsPretest:     ptrBool(req.IsPretest),
		OutputPrefix:  req.OutputPrefix,
		OutputLimit:   req.OutputLimit,
		Checker:       nullStringOr(req.Checker, ""),
		CheckerArgs:   nullStringOr(req.CheckerArgs, ""),
		GeneratorArgs: nullStringOr(req.GeneratorArgs, ""),
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create test case")
	}
	_, _ = h.syncInitYML(c.Context(), problem)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"test_case": tc})
}

// UpdateTestCase edits test case metadata. PUT /api/v1/problems/:code/testdata/:id
func (h *ProblemHandler) UpdateTestCase(c *fiber.Ctx) error {
	problem, tc, err := h.testCaseForProblem(c)
	if err != nil {
		return err
	}

	var req testCaseRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := req.validate(); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	if err := h.repo.UpdateProblemTestCase(c.Context(), repositories.UpdateProblemTestCaseParams{
		ID:            tc.ID,
		Order:         req.Order,
		Type:          nullStringOr(req.Type, "C"),
		InputFile:     nullStringOr(req.InputFile, ""),
		OutputFile:    nullStringOr(req.OutputFile, ""),
		Points:        ptrFloat64(req.Points),
		IsPretest:     ptrBool(req.IsPretest),
		OutputPrefix:  req.OutputPrefix,
		OutputLimit:   req.OutputLimit,
		Checker:       nullStringOr(req.Checker, ""),
		CheckerArgs:   nullStringOr(req.CheckerArgs, ""),
		GeneratorArgs: nullStringOr(req.GeneratorArgs, ""),
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update test case")
	}
	_, _ = h.syncInitYML(c.Context(), problem)
	return c.JSON(fiber.Map{"message": "test case updated"})
}

// DeleteTestCase removes test case metadata. DELETE /api/v1/problems/:code/testdata/:id
func (h *ProblemHandler) DeleteTestCase(c *fiber.Ctx) error {
	problem, tc, err := h.testCaseForProblem(c)
	if err != nil {
		return err
	}
	if err := h.repo.DeleteProblemTestCase(c.Context(), tc.ID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to delete test case")
	}
	_, _ = h.syncInitYML(c.Context(), problem)
	return c.JSON(fiber.Map{"message": "test case deleted"})
}

// ReplaceTestCases replaces all test case metadata rows for a problem in order.
// PUT /api/v1/problems/:code/testdata/cases
func (h *ProblemHandler) ReplaceTestCases(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	var req struct {
		TestCases []testCaseRequest `json:"test_cases"`
	}
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if len(req.TestCases) > 500 {
		return fiber.NewError(fiber.StatusBadRequest, "too many test cases (max 500)")
	}
	for _, tc := range req.TestCases {
		if err := tc.validate(); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
	}

	dataID, err := h.ensureProblemData(c, problem.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to prepare problem data")
	}

	runReplace := func(q *repositories.Queries) ([]repositories.ProblemTestCase, error) {
		if err := q.DeleteProblemTestCasesByProblem(c.Context(), ptrInt32(problem.ID)); err != nil {
			return nil, err
		}
		created := make([]repositories.ProblemTestCase, 0, len(req.TestCases))
		for i, item := range req.TestCases {
			tc, err := q.CreateProblemTestCase(c.Context(), repositories.CreateProblemTestCaseParams{
				ProblemDataID: dataID,
				Order:         int32(i),
				Type:          nullStringOr(item.Type, "C"),
				InputFile:     nullStringOr(item.InputFile, ""),
				OutputFile:    nullStringOr(item.OutputFile, ""),
				Points:        ptrFloat64(item.Points),
				IsPretest:     ptrBool(item.IsPretest),
				OutputPrefix:  item.OutputPrefix,
				OutputLimit:   item.OutputLimit,
				Checker:       nullStringOr(item.Checker, ""),
				CheckerArgs:   nullStringOr(item.CheckerArgs, ""),
				GeneratorArgs: nullStringOr(item.GeneratorArgs, ""),
			})
			if err != nil {
				return nil, err
			}
			created = append(created, tc)
		}
		return created, nil
	}

	var created []repositories.ProblemTestCase
	if h.quotaDB != nil {
		tx, err := h.quotaDB.BeginTx(c.Context(), nil)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to start transaction")
		}
		defer tx.Rollback()
		created, err = runReplace(h.repo.WithTx(tx))
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to replace test cases")
		}
		if err := tx.Commit(); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to commit test cases")
		}
	} else {
		created, err = runReplace(h.repo)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "failed to replace test cases")
		}
	}

	_, _ = h.syncInitYML(c.Context(), problem)
	return c.JSON(fiber.Map{"test_cases": created})
}

// SyncInitYML regenerates init.yml from database problem_data and test cases.
// POST /api/v1/problems/:code/testdata/sync-init
func (h *ProblemHandler) SyncInitYML(c *fiber.Ctx) error {
	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	written, err := h.syncInitYML(c.Context(), problem)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate init.yml")
	}
	if !written {
		return fiber.NewError(fiber.StatusBadRequest, "no test cases to generate init.yml")
	}
	return c.JSON(fiber.Map{"message": "init.yml generated"})
}

// --- helpers ---

func (h *ProblemHandler) syncInitYML(ctx context.Context, problem repositories.Problem) (bool, error) {
	cases, err := h.repo.ListProblemTestCases(ctx, ptrInt32(problem.ID))
	if err != nil {
		return false, err
	}
	if len(cases) == 0 {
		return false, nil
	}

	cfg := storage.InitYMLConfig{
		Checker: "standard",
	}
	if data, err := h.repo.GetProblemData(ctx, ptrInt32(problem.ID)); err == nil {
		if c := derefS(data.Checker); c != "" {
			cfg.Checker = c
		}
		cfg.OutputPrefix = data.OutputPrefix
		cfg.OutputLimit = data.OutputLimit
		cfg.Generator = derefS(data.Generator)
	}

	cfg.TestCases = make([]storage.InitYMLTestCase, 0, len(cases))
	for _, tc := range cases {
		cfg.TestCases = append(cfg.TestCases, storage.InitYMLTestCase{
			Type:          derefS(tc.Type),
			In:            derefS(tc.InputFile),
			Out:           derefS(tc.OutputFile),
			Points:        derefF(tc.Points),
			IsPretest:     derefB(tc.IsPretest),
			Checker:       derefS(tc.Checker),
			OutputPrefix:  tc.OutputPrefix,
			OutputLimit:   tc.OutputLimit,
			GeneratorArgs: derefS(tc.GeneratorArgs),
		})
	}

	if err := storage.WriteInitYML(h.store, problem.Code, cfg); err != nil {
		return false, err
	}
	return true, nil
}

// testCaseForProblem loads the :id test case and verifies it belongs to :code,
// so a valid ID cannot be used to edit another problem's data.
func (h *ProblemHandler) testCaseForProblem(c *fiber.Ctx) (repositories.Problem, repositories.ProblemTestCase, error) {
	var zeroProb repositories.Problem
	var zeroCase repositories.ProblemTestCase

	problem, err := h.repo.GetProblemByCode(c.Context(), c.Params("code"))
	if err != nil {
		return zeroProb, zeroCase, fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return zeroProb, zeroCase, fiber.NewError(fiber.StatusBadRequest, "invalid test case id")
	}
	tc, err := h.repo.GetProblemTestCase(c.Context(), int32(id))
	if err != nil {
		return zeroProb, zeroCase, fiber.NewError(fiber.StatusNotFound, "test case not found")
	}
	data, err := h.repo.GetProblemData(c.Context(), ptrInt32(problem.ID))
	if err != nil || data.ID != tc.ProblemDataID {
		return zeroProb, zeroCase, fiber.NewError(fiber.StatusNotFound, "test case not found")
	}
	return problem, tc, nil
}

// ensureProblemData returns the problem_data row ID, creating a default row
// if the problem has none yet.
func (h *ProblemHandler) ensureProblemData(c *fiber.Ctx, problemID int32) (int32, error) {
	key := ptrInt32(problemID)
	if data, err := h.repo.GetProblemData(c.Context(), key); err == nil {
		return data.ID, nil
	}
	data, err := h.repo.UpsertProblemData(c.Context(), repositories.UpsertProblemDataParams{
		ProblemID: key,
		Grader:    ptrString("standard"),
		Checker:   ptrString("standard"),
		Precision: ptrInt32(6),
	})
	if err != nil {
		return 0, err
	}
	return data.ID, nil
}

func (h *ProblemHandler) recordZipfile(c *fiber.Ctx, problemID int32, name string) {
	key := ptrInt32(problemID)
	existing, err := h.repo.GetProblemData(c.Context(), key)
	params := repositories.UpsertProblemDataParams{
		ProblemID: key,
		Zipfile:   ptrString(name),
		Grader:    ptrString("standard"),
		Checker:   ptrString("standard"),
		Precision: ptrInt32(6),
	}
	if err == nil {
		// Preserve the existing checker/grader configuration.
		params.Generator = existing.Generator
		params.OutputPrefix = existing.OutputPrefix
		params.OutputLimit = existing.OutputLimit
		params.Feedback = existing.Feedback
		params.Grader = existing.Grader
		params.GraderArgs = existing.GraderArgs
		params.Checker = existing.Checker
		params.CheckerArgs = existing.CheckerArgs
		params.CustomChecker = existing.CustomChecker
		params.CustomValidator = existing.CustomValidator
		params.InteractiveJudge = existing.InteractiveJudge
		params.Unicode = existing.Unicode
		params.Nobigmath = existing.Nobigmath
		params.Precision = existing.Precision
	}
	_, _ = h.repo.UpsertProblemData(c.Context(), params)
}

func (h *ProblemHandler) syncTypesAndLanguages(ctx context.Context, q *repositories.Queries, problemID int32, req problemWriteRequest) error {
	if req.TypeIDs != nil {
		if err := q.ClearProblemTypes(ctx, problemID); err != nil {
			return fmt.Errorf("failed to clear problem types: %w", err)
		}
		for _, id := range req.TypeIDs {
			if err := q.AddProblemType(ctx, repositories.AddProblemTypeParams{
				ProblemID: problemID, TypeID: id,
			}); err != nil {
				return fmt.Errorf("failed to add problem type %d: %w", id, err)
			}
		}
	}
	if req.LanguageIDs != nil {
		if err := q.ClearProblemAllowedLanguages(ctx, problemID); err != nil {
			return fmt.Errorf("failed to clear allowed languages: %w", err)
		}
		for _, id := range req.LanguageIDs {
			if err := q.AddProblemAllowedLanguage(ctx, repositories.AddProblemAllowedLanguageParams{
				ProblemID: problemID, LanguageID: id,
			}); err != nil {
				return fmt.Errorf("failed to add allowed language %d: %w", id, err)
			}
		}
	}
	return nil
}

func (h *ProblemHandler) canEdit(c *fiber.Ctx, problemID int32) bool {
	ok, err := h.perms.IsProblemEditable(c.Context(), problemID, middleware.UserID(c), middleware.IsStaff(c))
	return err == nil && ok
}

// ListGroups returns problem groups. GET /api/v1/problem-groups
func (h *ProblemHandler) ListGroups(c *fiber.Ctx) error {
	if cached, ok := cache.GetJSON[[]repositories.ProblemGroup](c.Context(), h.cache, cache.KeyProblemGroups()); ok {
		return c.JSON(fiber.Map{"groups": cached})
	}
	groups, err := h.repo.ListProblemGroups(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list groups")
	}
	cache.SetJSON(c.Context(), h.cache, cache.KeyProblemGroups(), groups, cache.TTLProblemMeta)
	return c.JSON(fiber.Map{"groups": groups})
}

// ListTypes returns problem types. GET /api/v1/problem-types
func (h *ProblemHandler) ListTypes(c *fiber.Ctx) error {
	if cached, ok := cache.GetJSON[[]repositories.ProblemType](c.Context(), h.cache, cache.KeyProblemTypes()); ok {
		return c.JSON(fiber.Map{"types": cached})
	}
	types, err := h.repo.ListProblemTypes(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list types")
	}
	cache.SetJSON(c.Context(), h.cache, cache.KeyProblemTypes(), types, cache.TTLProblemMeta)
	return c.JSON(fiber.Map{"types": types})
}

// ListLanguages returns all judge languages. GET /api/v1/languages
func (h *ProblemHandler) ListLanguages(c *fiber.Ctx) error {
	if cached, ok := cache.GetJSON[[]repositories.Language](c.Context(), h.cache, cache.KeyLanguages()); ok {
		return c.JSON(fiber.Map{"languages": cached})
	}
	langs, err := h.repo.ListLanguages(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to list languages")
	}
	cache.SetJSON(c.Context(), h.cache, cache.KeyLanguages(), langs, cache.TTLLanguages)
	return c.JSON(fiber.Map{"languages": langs})
}

func nullStringOr(v, fallback string) *string {
	if v == "" {
		v = fallback
	}
	return &v
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}
