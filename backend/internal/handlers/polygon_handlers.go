package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/handlers/middleware"
	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/internal/services"
	"vnoj-refresh/pkg/polygon"
	"vnoj-refresh/pkg/storage"
)

// PDFTemplateVersion is bumped whenever the built-in PDF layout changes,
// invalidating cached PDFs cleanly.
const (
	PDFTemplateVersion       = "v1"
	defaultPDFMaxConcurrency = 2
	defaultPDFRenderTimeout  = 15 * time.Second
)

type pdfCall struct {
	done chan struct{}
	data []byte
	err  error
}

// ProgressHook receives stage/progress updates for Polygon background tasks.
type ProgressHook func(userID int32, taskID int64, stage string, progress int, msg string)

// QuotaHook updates organization storage usage deltas when assets are written.
type QuotaHook func(ctx context.Context, orgID int32, delta int64) error

// PDFSample holds a sample input/output pair rendered in problem PDFs.
type PDFSample struct {
	Index  int
	Input  string
	Output string
}

// ProblemPDFDoc is the sanitized input model passed to a PDFRenderer.
type ProblemPDFDoc struct {
	Code          string
	Title         string
	Language      string
	TimeLimitSec  float64
	MemoryLimitKB int
	Points        float64
	Statement     string
	Samples       []PDFSample
}

// PDFRenderer renders a ProblemPDFDoc into PDF bytes.
type PDFRenderer interface {
	Render(ctx context.Context, doc ProblemPDFDoc) ([]byte, error)
}

// PolygonHandler serves async durable Polygon import/update endpoints, task status
// lookups, and cached Auto PDF generation.
type PolygonHandler struct {
	db               *sql.DB
	repo             *repositories.Queries
	perms            *services.PermissionService
	store            storage.Storage
	cache            cache.Store
	queue            *queue.PolygonQueueService
	spoolDir         string
	pdfCacheDir      string
	maxUploadBytes   int64
	logger           *slog.Logger
	progressHook     ProgressHook
	quotaHook        QuotaHook
	pdfRenderer      PDFRenderer
	pdfSem           chan struct{}
	pdfRenderTimeout time.Duration
	pdfFlightMu      sync.Mutex
	pdfFlights       map[string]*pdfCall
}

// NewPolygonHandler constructs a PolygonHandler with its own durable queue service.
func NewPolygonHandler(
	db *sql.DB,
	repo *repositories.Queries,
	perms *services.PermissionService,
	store storage.Storage,
	cacheStore cache.Store,
	spoolDir string,
	pdfCacheDir string,
	logger *slog.Logger,
) *PolygonHandler {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(spoolDir) == "" {
		spoolDir = filepath.Join(os.TempDir(), "vnoj-polygon-spool")
	}
	if strings.TrimSpace(pdfCacheDir) == "" {
		pdfCacheDir = filepath.Join(os.TempDir(), "vnoj-pdf-cache")
	}
	h := &PolygonHandler{
		db:               db,
		repo:             repo,
		perms:            perms,
		store:            store,
		cache:            cacheStore,
		spoolDir:         filepath.Clean(spoolDir),
		pdfCacheDir:      filepath.Clean(pdfCacheDir),
		maxUploadBytes:   MaxTestDataUpload,
		logger:           logger,
		pdfRenderer:      BuiltinPDFRenderer{},
		pdfSem:           make(chan struct{}, defaultPDFMaxConcurrency),
		pdfRenderTimeout: defaultPDFRenderTimeout,
		pdfFlights:       make(map[string]*pdfCall),
	}
	h.queue = queue.NewPolygonQueueService(db, logger, h.processTask)
	return h
}

// SetProgressHook wires WebSocket/notification progress callbacks.
func (h *PolygonHandler) SetProgressHook(fn func(userID int32, taskID int64, stage string, progress int, msg string)) {
	h.progressHook = fn
}

// SetQuotaHook wires organization storage quota accounting.
func (h *PolygonHandler) SetQuotaHook(fn func(ctx context.Context, orgID int32, delta int64) error) {
	h.quotaHook = fn
}

// SetPDFRenderer allows injecting an external sandboxed PDF renderer later.
func (h *PolygonHandler) SetPDFRenderer(r PDFRenderer) {
	if r != nil {
		h.pdfRenderer = r
	}
}

// SetMaxUploadBytes overrides the maximum accepted Polygon ZIP upload size.
func (h *PolygonHandler) SetMaxUploadBytes(n int64) {
	if n > 0 {
		h.maxUploadBytes = n
	}
}

// SetPDFConcurrency overrides the bounded worker semaphore size for PDF rendering.
func (h *PolygonHandler) SetPDFConcurrency(n int) {
	if n > 0 {
		h.pdfSem = make(chan struct{}, n)
	}
}

// SetPDFRenderTimeout overrides the per-render context timeout for PDF generation.
func (h *PolygonHandler) SetPDFRenderTimeout(d time.Duration) {
	if d > 0 {
		h.pdfRenderTimeout = d
	}
}

// Queue exposes the underlying durable PolygonQueueService (e.g. for broker hooks).
func (h *PolygonHandler) Queue() *queue.PolygonQueueService {
	return h.queue
}

// StartWorkers launches bounded background workers for queued Polygon tasks.
func (h *PolygonHandler) StartWorkers(ctx context.Context, n int) {
	h.queue.StartWorkers(ctx, n)
}

// StopWorkers gracefully shuts down running Polygon workers.
func (h *PolygonHandler) StopWorkers() {
	h.queue.Stop()
}

func (h *PolygonHandler) emitProgress(userID *int32, taskID int64, stage string, progress int, msg string) {
	if h.progressHook == nil {
		return
	}
	var uid int32
	if userID != nil {
		uid = *userID
	}
	h.progressHook(uid, taskID, stage, progress, msg)
}

func validateSafeDir(dir string) error {
	clean := filepath.Clean(dir)
	if clean == "" || clean == "." || clean == string(os.PathSeparator) || clean == "/" {
		return errors.New("unsafe directory path")
	}
	return nil
}

func newSpoolFilename() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]) + ".zip", nil
}

// ImportPolygon handles POST /api/v1/problems/import-polygon.
// It spools the uploaded ZIP directly to disk (bounded streaming), persists a
// durable polygon_tasks row, enqueues only the task ID, and returns 202 Accepted.
func (h *PolygonHandler) ImportPolygon(c *fiber.Ctx) error {
	uid := middleware.UserID(c)
	if uid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
	}
	code := strings.TrimSpace(c.FormValue("code"))
	if code != "" && !problemCodeRe.MatchString(code) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid problem code (1-32 alphanumeric/underscore)")
	}
	return h.spoolAndEnqueue(c, uid, code, queue.PolygonModeImport)
}

// UpdatePolygon handles POST /api/v1/problems/:code/update-polygon.
func (h *PolygonHandler) UpdatePolygon(c *fiber.Ctx) error {
	uid := middleware.UserID(c)
	if uid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
	}
	code := strings.TrimSpace(c.Params("code"))
	if !problemCodeRe.MatchString(code) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid problem code (1-32 alphanumeric/underscore)")
	}
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	isStaff := middleware.IsStaff(c)
	if !isStaff {
		ok, err := h.perms.IsProblemEditable(c.Context(), problem.ID, uid, false)
		if err != nil || !ok {
			return fiber.NewError(fiber.StatusForbidden, "you do not have permission to update this problem")
		}
	}
	return h.spoolAndEnqueue(c, uid, code, queue.PolygonModeUpdate)
}

func (h *PolygonHandler) spoolAndEnqueue(c *fiber.Ctx, uid int32, code, mode string) error {
	if err := validateSafeDir(h.spoolDir); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "invalid polygon spool directory")
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "missing multipart 'file' zip")
	}
	if fh.Size > h.maxUploadBytes {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "polygon zip exceeds upload limit")
	}

	if err := os.MkdirAll(h.spoolDir, 0o755); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to prepare spool directory")
	}
	name, err := newSpoolFilename()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to allocate spool file")
	}
	archivePath := filepath.Join(h.spoolDir, name)
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(archivePath)
		}
	}()

	src, err := fh.Open()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to open uploaded zip")
	}
	defer src.Close()

	dst, err := os.OpenFile(archivePath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to create spool file")
	}
	written, copyErr := io.Copy(dst, io.LimitReader(src, h.maxUploadBytes+1))
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to spool uploaded zip")
	}
	if written == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "uploaded polygon zip is empty")
	}
	if written > h.maxUploadBytes {
		return fiber.NewError(fiber.StatusRequestEntityTooLarge, "polygon zip exceeds upload limit")
	}

	rec, err := h.queue.CreateTask(c.Context(), code, &uid, mode, archivePath)
	if err != nil {
		h.logger.Error("Failed to create polygon task row", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "failed to persist polygon task")
	}
	cleanup = false

	_ = h.queue.Enqueue(c.Context(), rec.ID)
	h.emitProgress(&uid, rec.ID, queue.PolygonStatusQueued, 0, "queued")

	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"task_id":      rec.ID,
		"problem_code": rec.ProblemCode,
		"mode":         rec.Mode,
		"status":       rec.Status,
		"ws_topic":     TopicPolygonTask(rec.ID),
	})
}

// GetPolygonTask handles GET /api/v1/polygon/tasks/:id with strict owner/staff authorization.
func (h *PolygonHandler) GetPolygonTask(c *fiber.Ctx) error {
	uid := middleware.UserID(c)
	if uid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
	}
	taskID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || taskID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "invalid task id")
	}
	rec, err := h.queue.GetTask(c.Context(), taskID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "polygon task not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "failed to load polygon task")
	}
	isStaff := middleware.IsStaff(c)
	isOwner := rec.RequestedBy != nil && *rec.RequestedBy == uid
	if !isStaff && !isOwner {
		return fiber.NewError(fiber.StatusForbidden, "you do not have access to this task")
	}

	var summary any = map[string]any{}
	if len(rec.SummaryJSON) > 0 {
		_ = json.Unmarshal(rec.SummaryJSON, &summary)
	}
	return c.JSON(fiber.Map{
		"id":            rec.ID,
		"problem_code":  rec.ProblemCode,
		"requested_by":  rec.RequestedBy,
		"mode":          rec.Mode,
		"status":        rec.Status,
		"progress":      rec.Progress,
		"summary":       summary,
		"error_message": rec.ErrorMessage,
		"ws_topic":      TopicPolygonTask(rec.ID),
		"created_at":    rec.CreatedAt,
		"updated_at":    rec.UpdatedAt,
	})
}

func (h *PolygonHandler) processTask(ctx context.Context, task queue.PolygonTaskRecord) error {
	isImport := task.Mode == queue.PolygonModeImport
	h.emitProgress(task.RequestedBy, task.ID, queue.PolygonStatusExtracting, 15, "extracting archive")

	stageParent := filepath.Join(h.spoolDir, "staging")
	if err := os.MkdirAll(stageParent, 0o755); err != nil {
		return err
	}
	stageDir := filepath.Join(stageParent, fmt.Sprintf("task-%d-%d", task.ID, time.Now().UnixNano()))
	defer os.RemoveAll(stageDir)

	pkg, err := polygon.StageZipToDir(task.ArchivePath, stageDir, polygon.ParseOptions{})
	if err != nil {
		if isPermanentParseErr(err) {
			return queue.Permanent(err)
		}
		return err
	}

	code := strings.TrimSpace(task.ProblemCode)
	if code == "" {
		code = strings.TrimSpace(pkg.ShortName)
	}
	if !problemCodeRe.MatchString(code) {
		return queue.Permanent(fmt.Errorf("invalid problem code %q (1-32 alphanumeric/underscore)", code))
	}

	_ = h.queue.UpdateProgress(ctx, task.ID, queue.PolygonStatusConverting, 45)
	h.emitProgress(task.RequestedBy, task.ID, queue.PolygonStatusConverting, 45, "converting package")

	var problemID int32
	var orgID int32
	createdProblem := false
	metadataChanged := false

	if isImport {
		var exists bool
		if err := h.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM problems WHERE code = $1)`, code).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return queue.Permanent(errors.New("problem already exists; use update-polygon"))
		}
		err := h.db.QueryRowContext(ctx, `
			INSERT INTO problems (code, name, description, time_limit, memory_limit, points, is_public)
			VALUES ($1, $2, $3, $4, $5, 100, FALSE)
			ON CONFLICT (code) DO NOTHING
			RETURNING id
		`, code, pkg.Title, pkg.Statement.Markdown, pkg.TimeLimitSec, pkg.MemoryLimitKB).Scan(&problemID)
		if errors.Is(err, sql.ErrNoRows) {
			return queue.Permanent(errors.New("problem already exists; use update-polygon"))
		}
		if err != nil {
			return err
		}
		createdProblem = true
		metadataChanged = true
	} else {
		var nullableOrg sql.NullInt32
		err := h.db.QueryRowContext(ctx, `
			SELECT id, organization_id FROM problems WHERE code = $1 AND deleted_at IS NULL
		`, code).Scan(&problemID, &nullableOrg)
		if errors.Is(err, sql.ErrNoRows) {
			return queue.Permanent(errors.New("problem not found"))
		}
		if err != nil {
			return err
		}
		if nullableOrg.Valid {
			orgID = nullableOrg.Int32
		}
	}

	// Plan writes + net byte delta first so unchanged files are hash-skipped
	// and never double-charged against org quota.
	plan := planPolygonWrites(h.store, code, stageDir, pkg, isImport)
	commitDB := func() error {
		if isImport {
			return nil
		}
		var res sql.Result
		var dbErr error
		if pkg.Statement.Markdown != "" {
			res, dbErr = h.db.ExecContext(ctx, `
				UPDATE problems
				SET name = $2, description = $3, time_limit = $4, memory_limit = $5, updated_at = NOW()
				WHERE id = $1
				  AND (name IS DISTINCT FROM $2 OR description IS DISTINCT FROM $3 OR time_limit IS DISTINCT FROM $4 OR memory_limit IS DISTINCT FROM $5)
			`, problemID, pkg.Title, pkg.Statement.Markdown, pkg.TimeLimitSec, pkg.MemoryLimitKB)
		} else {
			res, dbErr = h.db.ExecContext(ctx, `
				UPDATE problems
				SET name = $2, time_limit = $3, memory_limit = $4, updated_at = NOW()
				WHERE id = $1
				  AND (name IS DISTINCT FROM $2 OR time_limit IS DISTINCT FROM $3 OR memory_limit IS DISTINCT FROM $4)
			`, problemID, pkg.Title, pkg.TimeLimitSec, pkg.MemoryLimitKB)
		}
		if dbErr != nil {
			return dbErr
		}
		if aff, _ := res.RowsAffected(); aff > 0 {
			metadataChanged = true
		}
		return nil
	}

	written, err := h.applyPolygonPlan(ctx, orgID, stageDir, plan, commitDB)
	if err != nil {
		if createdProblem {
			h.rollbackCreatedImport(ctx, problemID, code)
		}
		return err
	}

	_ = h.queue.UpdateProgress(ctx, task.ID, queue.PolygonStatusVerifying, 90)
	h.emitProgress(task.RequestedBy, task.ID, queue.PolygonStatusVerifying, 90, "verifying package")

	if written > 0 || metadataChanged {
		cache.InvalidatePrefix(ctx, h.cache, cache.ProblemDetailPrefix(code))
	}

	summary := map[string]any{
		"code":               code,
		"title":              pkg.Title,
		"time_limit":         pkg.TimeLimitSec,
		"memory_limit":       pkg.MemoryLimitKB,
		"test_count":         pkg.TestCount,
		"groups":             pkg.Groups,
		"samples_count":      len(pkg.Samples),
		"has_testlib":        pkg.HasTestlib,
		"statement_language": pkg.Statement.Language,
		"statement_images":   pkg.StatementImages,
		"files_written":      written,
		"files_skipped":      plan.skipped,
		"quota_delta":        plan.netDelta,
		"total_bytes":        pkg.TotalBytes,
	}
	summaryBytes, _ := json.Marshal(summary)
	if err := h.queue.MarkDone(ctx, task.ID, code, summaryBytes); err != nil {
		return err
	}
	h.emitProgress(task.RequestedBy, task.ID, queue.PolygonStatusDone, 100, "done")
	return nil
}

func (h *PolygonHandler) rollbackCreatedImport(ctx context.Context, problemID int32, code string) {
	_ = h.store.DeleteDir(code)
	_, _ = h.db.ExecContext(ctx, `DELETE FROM problems WHERE id = $1`, problemID)
}

func isPermanentParseErr(err error) bool {
	return errors.Is(err, polygon.ErrUnsafePath) ||
		errors.Is(err, polygon.ErrDuplicateEntry) ||
		errors.Is(err, polygon.ErrTooManyEntries) ||
		errors.Is(err, polygon.ErrFileTooLarge) ||
		errors.Is(err, polygon.ErrPackageTooLarge) ||
		errors.Is(err, polygon.ErrMissingProblemXML) ||
		errors.Is(err, polygon.ErrMalformedXML)
}

func storeFileMatchesHash(store storage.Storage, path, expectedSHA256 string) (matched bool, size int64, existed bool) {
	rc, err := store.Open(path)
	if err != nil {
		return false, 0, false
	}
	defer rc.Close()
	hasher := sha256.New()
	n, err := io.Copy(hasher, rc)
	if err != nil {
		return false, 0, true
	}
	return hex.EncodeToString(hasher.Sum(nil)) == expectedSHA256, n, true
}

type plannedFile struct {
	relPath   string
	dst       string
	srcPath   string // empty when using inlineContent
	inline    string
	newSize   int64
	oldSize   int64
	existed   bool
	sha256Hex string
}

type writePlan struct {
	toWrite  []plannedFile
	skipped  int
	netDelta int64
}

func planPolygonWrites(store storage.Storage, code, stageDir string, pkg *polygon.ParsedPackage, isImport bool) writePlan {
	var plan writePlan
	for _, pf := range pkg.Files {
		dst := code + "/" + pf.RelPath
		if !isImport {
			if match, oldSize, existed := storeFileMatchesHash(store, dst, pf.SHA256); match {
				plan.skipped++
				continue
			} else {
				plan.toWrite = append(plan.toWrite, plannedFile{
					relPath:   pf.RelPath,
					dst:       dst,
					srcPath:   filepath.Join(stageDir, filepath.FromSlash(pf.RelPath)),
					newSize:   pf.Size,
					oldSize:   oldSize,
					existed:   existed,
					sha256Hex: pf.SHA256,
				})
				plan.netDelta += pf.Size - oldSize
				continue
			}
		}
		plan.toWrite = append(plan.toWrite, plannedFile{
			relPath:   pf.RelPath,
			dst:       dst,
			srcPath:   filepath.Join(stageDir, filepath.FromSlash(pf.RelPath)),
			newSize:   pf.Size,
			oldSize:   0,
			existed:   false,
			sha256Hex: pf.SHA256,
		})
		plan.netDelta += pf.Size
	}

	initSize := int64(len(pkg.InitYML))
	initSum := sha256.Sum256([]byte(pkg.InitYML))
	initHash := hex.EncodeToString(initSum[:])
	initDst := code + "/init.yml"
	if !isImport {
		if match, oldSize, existed := storeFileMatchesHash(store, initDst, initHash); match {
			plan.skipped++
		} else {
			plan.toWrite = append(plan.toWrite, plannedFile{
				relPath:   "init.yml",
				dst:       initDst,
				inline:    pkg.InitYML,
				newSize:   initSize,
				oldSize:   oldSize,
				existed:   existed,
				sha256Hex: initHash,
			})
			plan.netDelta += initSize - oldSize
		}
	} else {
		plan.toWrite = append(plan.toWrite, plannedFile{
			relPath:   "init.yml",
			dst:       initDst,
			inline:    pkg.InitYML,
			newSize:   initSize,
			oldSize:   0,
			existed:   false,
			sha256Hex: initHash,
		})
		plan.netDelta += initSize
	}
	return plan
}

type appliedBackup struct {
	dst        string
	backupPath string // empty if file did not exist before write
}

func (h *PolygonHandler) applyPolygonPlan(ctx context.Context, orgID int32, stageDir string, plan writePlan, commitDB func() error) (written int, err error) {
	// Reserve net positive byte delta upfront so over-quota uploads fail before mutating storage.
	var reservedQuota int64
	if h.quotaHook != nil && orgID > 0 && plan.netDelta > 0 {
		if qErr := h.quotaHook(ctx, orgID, plan.netDelta); qErr != nil {
			return 0, queue.Permanent(fmt.Errorf("storage quota exceeded: %w", qErr))
		}
		reservedQuota = plan.netDelta
	}

	backupRoot := filepath.Join(stageDir, "__rollback")
	var backups []appliedBackup
	rollback := func() {
		for i := len(backups) - 1; i >= 0; i-- {
			b := backups[i]
			if b.backupPath == "" {
				_ = h.store.Delete(b.dst)
				continue
			}
			if bf, openErr := os.Open(b.backupPath); openErr == nil {
				_, _ = h.store.Save(b.dst, bf)
				_ = bf.Close()
			}
		}
		if h.quotaHook != nil && orgID > 0 && reservedQuota > 0 {
			if relErr := h.quotaHook(context.Background(), orgID, -reservedQuota); relErr != nil {
				h.logger.Warn("Failed to release reserved polygon quota during rollback", "org_id", orgID, "bytes", reservedQuota, "error", relErr)
			}
		}
	}

	for _, item := range plan.toWrite {
		backupPath := ""
		if item.existed {
			rc, openErr := h.store.Open(item.dst)
			if openErr != nil {
				rollback()
				return written, fmt.Errorf("backup open %s: %w", item.dst, openErr)
			}
			bp := filepath.Join(backupRoot, filepath.FromSlash(item.relPath))
			if mkErr := os.MkdirAll(filepath.Dir(bp), 0o755); mkErr != nil {
				_ = rc.Close()
				rollback()
				return written, fmt.Errorf("backup mkdir %s: %w", item.dst, mkErr)
			}
			bf, createErr := os.Create(bp)
			if createErr != nil {
				_ = rc.Close()
				rollback()
				return written, fmt.Errorf("backup create %s: %w", item.dst, createErr)
			}
			_, cpErr := io.Copy(bf, rc)
			clErr := bf.Close()
			_ = rc.Close()
			if cpErr != nil {
				rollback()
				return written, fmt.Errorf("backup copy %s: %w", item.dst, cpErr)
			}
			if clErr != nil {
				rollback()
				return written, fmt.Errorf("backup close %s: %w", item.dst, clErr)
			}
			backupPath = bp
		}

		// Register rollback before mutating the live file so failed saves restore prior bytes.
		backups = append(backups, appliedBackup{dst: item.dst, backupPath: backupPath})

		var saveErr error
		if item.srcPath != "" {
			f, openErr := os.Open(item.srcPath)
			if openErr != nil {
				rollback()
				return written, openErr
			}
			_, saveErr = h.store.Save(item.dst, f)
			_ = f.Close()
		} else {
			_, saveErr = h.store.Save(item.dst, strings.NewReader(item.inline))
		}
		if saveErr != nil {
			rollback()
			return written, saveErr
		}
		written++
	}

	if commitDB != nil {
		if dbErr := commitDB(); dbErr != nil {
			rollback()
			return written, dbErr
		}
	}

	// If net storage shrank during update, release the freed bytes.
	if h.quotaHook != nil && orgID > 0 && plan.netDelta < 0 {
		if relErr := h.quotaHook(ctx, orgID, plan.netDelta); relErr != nil {
			h.logger.Warn("Polygon quota release hook failed", "org_id", orgID, "delta", plan.netDelta, "error", relErr)
		}
	}
	return written, nil
}

// ComputePDFCacheKey returns the deterministic SHA-256 cache key for a problem PDF.
func ComputePDFCacheKey(statement, lang, templateVersion string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, statement)
	_, _ = h.Write([]byte{0})
	_, _ = io.WriteString(h, lang)
	_, _ = h.Write([]byte{0})
	_, _ = io.WriteString(h, templateVersion)
	return hex.EncodeToString(h.Sum(nil))
}

// ProblemPDF serves GET /api/v1/problems/:code/pdf with access checks FIRST,
// deterministic disk caching under pdfCacheDir, ETag support, and pure-Go PDF generation.
func (h *PolygonHandler) ProblemPDF(c *fiber.Ctx) error {
	code := strings.TrimSpace(c.Params("code"))
	problem, err := h.repo.GetProblemByCode(c.Context(), code)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}
	isStaff := middleware.IsStaff(c)
	if problem.DeletedAt != nil && !isStaff {
		return fiber.NewError(fiber.StatusNotFound, "problem not found")
	}

	// Enforce access control BEFORE reading cache or generating PDF.
	uid := middleware.UserID(c)
	ok, err := h.perms.IsProblemAccessible(c.Context(), problem.ID, uid, isStaff)
	if err != nil || !ok {
		return fiber.NewError(fiber.StatusForbidden, "you do not have access to this problem")
	}

	if err := validateSafeDir(h.pdfCacheDir); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "invalid pdf cache directory")
	}

	title := problem.Name
	statement := derefS(problem.Description)
	lang := strings.TrimSpace(c.Query("lang"))
	if lang != "" {
		if tr, err := h.repo.GetProblemTranslation(c.Context(), repositories.GetProblemTranslationParams{
			ProblemID: problem.ID,
			Language:  ptrString(lang),
		}); err == nil {
			if tr.Name != nil && strings.TrimSpace(*tr.Name) != "" {
				title = *tr.Name
			}
			if tr.Description != nil {
				statement = *tr.Description
			}
		}
	}

	hash := ComputePDFCacheKey(statement, lang, PDFTemplateVersion)
	etag := `"` + hash + `"`
	isPublic := problem.IsPublic != nil && *problem.IsPublic && (problem.IsOrganizationPrivate == nil || !*problem.IsOrganizationPrivate)

	c.Set(fiber.HeaderETag, etag)
	c.Set("X-Content-Type-Options", "nosniff")
	if isPublic {
		c.Set(fiber.HeaderCacheControl, "public, max-age=3600")
	} else {
		c.Set(fiber.HeaderCacheControl, "private, no-store")
	}
	if match := c.Get(fiber.HeaderIfNoneMatch); match == etag {
		c.Set("X-PDF-Cache", "HIT")
		return c.SendStatus(fiber.StatusNotModified)
	}

	doc := ProblemPDFDoc{
		Code:          problem.Code,
		Title:         title,
		Language:      lang,
		TimeLimitSec:  problem.TimeLimit,
		MemoryLimitKB: int(problem.MemoryLimit),
		Points:        problem.Points,
		Statement:     statement,
	}

	pdfBytes, cacheHit, err := h.getOrRenderPDF(c.Context(), hash, doc)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fiber.NewError(fiber.StatusServiceUnavailable, "pdf generation timed out; please retry")
		}
		h.logger.Error("Failed to render problem PDF", "code", problem.Code, "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "failed to generate problem pdf")
	}
	if cacheHit {
		c.Set("X-PDF-Cache", "HIT")
	} else {
		c.Set("X-PDF-Cache", "MISS")
	}

	if h.db != nil {
		_, _ = h.db.ExecContext(c.Context(), `
			UPDATE problems SET pdf_hash = $2 WHERE id = $1 AND COALESCE(pdf_hash, '') <> $2
		`, problem.ID, hash)
	}

	safeName := problem.Code
	if !problemCodeRe.MatchString(safeName) {
		safeName = "problem"
	}
	c.Set(fiber.HeaderContentType, "application/pdf")
	c.Set(fiber.HeaderContentDisposition, fmt.Sprintf(`inline; filename="%s.pdf"`, safeName))
	return c.Send(pdfBytes)
}

func (h *PolygonHandler) getOrRenderPDF(ctx context.Context, hash string, doc ProblemPDFDoc) ([]byte, bool, error) {
	if err := os.MkdirAll(h.pdfCacheDir, 0o755); err != nil {
		return nil, false, err
	}
	cachePath := filepath.Join(h.pdfCacheDir, hash+".pdf")
	if data, err := os.ReadFile(cachePath); err == nil && bytes.HasPrefix(data, []byte("%PDF-1.")) {
		return data, true, nil
	}

	// Singleflight per cache key prevents thundering-herd CPU/RAM spikes on uncached PDFs.
	h.pdfFlightMu.Lock()
	if h.pdfFlights == nil {
		h.pdfFlights = make(map[string]*pdfCall)
	}
	if inFlight, ok := h.pdfFlights[hash]; ok {
		h.pdfFlightMu.Unlock()
		select {
		case <-inFlight.done:
			if inFlight.err != nil {
				return nil, false, inFlight.err
			}
			return inFlight.data, true, nil
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	call := &pdfCall{done: make(chan struct{})}
	h.pdfFlights[hash] = call
	h.pdfFlightMu.Unlock()

	defer func() {
		h.pdfFlightMu.Lock()
		delete(h.pdfFlights, hash)
		h.pdfFlightMu.Unlock()
		close(call.done)
	}()

	// Re-check disk cache once inside singleflight leadership.
	if data, err := os.ReadFile(cachePath); err == nil && bytes.HasPrefix(data, []byte("%PDF-1.")) {
		call.data = data
		return data, true, nil
	}

	timeout := h.pdfRenderTimeout
	if timeout <= 0 {
		timeout = defaultPDFRenderTimeout
	}
	renderCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Bounded concurrency semaphore caps simultaneous PDF renders.
	if h.pdfSem != nil {
		select {
		case h.pdfSem <- struct{}{}:
			defer func() { <-h.pdfSem }()
		case <-renderCtx.Done():
			call.err = renderCtx.Err()
			return nil, false, call.err
		}
	}

	pdfBytes, err := h.pdfRenderer.Render(renderCtx, doc)
	if err != nil {
		call.err = err
		return nil, false, err
	}
	tmp, err := os.CreateTemp(h.pdfCacheDir, ".pdf-*.tmp")
	if err == nil {
		tmpPath := tmp.Name()
		if _, werr := tmp.Write(pdfBytes); werr == nil {
			if cerr := tmp.Close(); cerr == nil {
				if rerr := os.Rename(tmpPath, cachePath); rerr != nil {
					_ = os.Remove(tmpPath)
				}
			} else {
				_ = os.Remove(tmpPath)
			}
		} else {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}
	call.data = pdfBytes
	return pdfBytes, false, nil
}

// BuiltinPDFRenderer is a pure-Go, zero-dependency, offline-safe PDF 1.4 generator.
// It never executes shell commands, network calls, HTML, or LaTeX.
type BuiltinPDFRenderer struct{}

type pdfLine struct {
	text string
	bold bool
	size int
}

// Render builds a standards-compliant PDF 1.4 document with accurate xref offsets,
// safe ASCII transliteration, proper PDF string escaping, word wrapping, and pagination.
func (BuiltinPDFRenderer) Render(_ context.Context, doc ProblemPDFDoc) ([]byte, error) {
	const (
		pageW      = 595
		pageH      = 842
		marginLeft = 50
		marginTop  = 54
		marginBot  = 54
		bodyWidth  = 86 // approx characters per line in 10pt Helvetica
	)

	var lines []pdfLine
	header := strings.TrimSpace(doc.Code)
	if strings.TrimSpace(doc.Title) != "" {
		if header != "" {
			header += " - " + strings.TrimSpace(doc.Title)
		} else {
			header = strings.TrimSpace(doc.Title)
		}
	}
	if header == "" {
		header = "Problem"
	}
	for _, w := range wrapText(sanitizePDFText(header), 58) {
		lines = append(lines, pdfLine{text: w, bold: true, size: 16})
	}
	limitsLine := fmt.Sprintf("Time limit: %.2fs | Memory limit: %d KB | Points: %g",
		doc.TimeLimitSec, doc.MemoryLimitKB, doc.Points)
	lines = append(lines, pdfLine{text: sanitizePDFText(limitsLine), bold: false, size: 10})
	lines = append(lines, pdfLine{text: strings.Repeat("-", bodyWidth), bold: false, size: 10})
	lines = append(lines, pdfLine{text: "", size: 10})

	stmt := strings.ReplaceAll(doc.Statement, "\r\n", "\n")
	stmt = strings.ReplaceAll(stmt, "\r", "\n")
	if strings.TrimSpace(stmt) == "" {
		lines = append(lines, pdfLine{text: "(No problem statement provided.)", size: 10})
	} else {
		for _, para := range strings.Split(stmt, "\n") {
			clean := sanitizePDFText(para)
			if strings.TrimSpace(clean) == "" {
				lines = append(lines, pdfLine{text: "", size: 10})
				continue
			}
			for _, w := range wrapText(clean, bodyWidth) {
				lines = append(lines, pdfLine{text: w, size: 10})
			}
		}
	}

	if len(doc.Samples) > 0 {
		lines = append(lines, pdfLine{text: "", size: 10})
		lines = append(lines, pdfLine{text: "Samples", bold: true, size: 12})
		for _, s := range doc.Samples {
			lines = append(lines, pdfLine{text: fmt.Sprintf("Sample %d Input:", s.Index), bold: true, size: 10})
			for _, l := range strings.Split(strings.TrimRight(s.Input, "\r\n"), "\n") {
				for _, w := range wrapText(sanitizePDFText(l), bodyWidth) {
					lines = append(lines, pdfLine{text: w, size: 10})
				}
			}
			lines = append(lines, pdfLine{text: fmt.Sprintf("Sample %d Output:", s.Index), bold: true, size: 10})
			for _, l := range strings.Split(strings.TrimRight(s.Output, "\r\n"), "\n") {
				for _, w := range wrapText(sanitizePDFText(l), bodyWidth) {
					lines = append(lines, pdfLine{text: w, size: 10})
				}
			}
			lines = append(lines, pdfLine{text: "", size: 10})
		}
	}

	// Paginate lines into A4 pages.
	var pages [][]pdfLine
	var cur []pdfLine
	y := pageH - marginTop
	for _, ln := range lines {
		step := ln.size + 5
		if y-step < marginBot && len(cur) > 0 {
			pages = append(pages, cur)
			cur = nil
			y = pageH - marginTop
		}
		cur = append(cur, ln)
		y -= step
	}
	if len(cur) > 0 || len(pages) == 0 {
		pages = append(pages, cur)
	}

	// Build PDF objects:
	// 1: Catalog, 2: Pages, 3: Helvetica, 4: Helvetica-Bold
	// For each page i: content stream = 5 + 2*i, page obj = 6 + 2*i
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	totalObjs := 4 + len(pages)*2
	offsets := make([]int, totalObjs+1)

	writeObj := func(id int, body string) {
		offsets[id] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, body)
	}

	var kids strings.Builder
	for i := range pages {
		if i > 0 {
			kids.WriteByte(' ')
		}
		fmt.Fprintf(&kids, "%d 0 R", 6+2*i)
	}

	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), len(pages)))
	writeObj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")

	for i, pageLines := range pages {
		var stream bytes.Buffer
		stream.WriteString("BT\n")
		curY := pageH - marginTop
		for _, ln := range pageLines {
			font := "/F1"
			if ln.bold {
				font = "/F2"
			}
			curY -= ln.size + 5
			if ln.text != "" {
				fmt.Fprintf(&stream, "%s %d Tf 1 0 0 1 %d %d Tm (%s) Tj\n",
					font, ln.size, marginLeft, curY, escapePDFString(ln.text))
			}
		}
		footer := fmt.Sprintf("Page %d of %d", i+1, len(pages))
		fmt.Fprintf(&stream, "/F1 9 Tf 1 0 0 1 %d %d Tm (%s) Tj\n",
			pageW/2-25, 28, escapePDFString(footer))
		stream.WriteString("ET\n")

		contentID := 5 + 2*i
		pageID := 6 + 2*i
		contentBody := fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", stream.Len(), stream.String())
		writeObj(contentID, contentBody)
		pageBody := fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			pageW, pageH, contentID,
		)
		writeObj(pageID, pageBody)
	}

	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", totalObjs+1)
	buf.WriteString("0000000000 65535 f \n")
	for id := 1; id <= totalObjs; id++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[id])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", totalObjs+1, xrefPos)
	return buf.Bytes(), nil
}

func escapePDFString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '(':
			b.WriteString(`\(`)
		case ')':
			b.WriteString(`\)`)
		case '\r', '\n', '\t':
			b.WriteByte(' ')
		default:
			if c >= 0x20 && c <= 0x7E {
				b.WriteByte(c)
			} else {
				b.WriteByte('?')
			}
		}
	}
	return b.String()
}

func sanitizePDFText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\t' {
			b.WriteString("    ")
			continue
		}
		if r >= 0x20 && r <= 0x7E {
			b.WriteRune(r)
			continue
		}
		if rep, ok := translitRune(r); ok {
			b.WriteString(rep)
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteByte('?')
	}
	return b.String()
}

func translitRune(r rune) (string, bool) {
	switch r {
	case 'à', 'á', 'ạ', 'ả', 'ã', 'â', 'ầ', 'ấ', 'ậ', 'ẩ', 'ẫ', 'ă', 'ằ', 'ắ', 'ặ', 'ẳ', 'ẵ':
		return "a", true
	case 'À', 'Á', 'Ạ', 'Ả', 'Ã', 'Â', 'Ầ', 'Ấ', 'Ậ', 'Ẩ', 'Ẫ', 'Ă', 'Ằ', 'Ắ', 'Ặ', 'Ẳ', 'Ẵ':
		return "A", true
	case 'è', 'é', 'ẹ', 'ẻ', 'ẽ', 'ê', 'ề', 'ế', 'ệ', 'ể', 'ễ':
		return "e", true
	case 'È', 'É', 'Ẹ', 'Ẻ', 'Ẽ', 'Ê', 'Ề', 'Ế', 'Ệ', 'Ể', 'Ễ':
		return "E", true
	case 'ì', 'í', 'ị', 'ỉ', 'ĩ':
		return "i", true
	case 'Ì', 'Í', 'Ị', 'Ỉ', 'Ĩ':
		return "I", true
	case 'ò', 'ó', 'ọ', 'ỏ', 'õ', 'ô', 'ồ', 'ố', 'ộ', 'ổ', 'ỗ', 'ơ', 'ờ', 'ớ', 'ợ', 'ở', 'ỡ':
		return "o", true
	case 'Ò', 'Ó', 'Ọ', 'Ỏ', 'Õ', 'Ô', 'Ồ', 'Ố', 'Ộ', 'Ổ', 'Ỗ', 'Ơ', 'Ờ', 'Ớ', 'Ợ', 'Ở', 'Ỡ':
		return "O", true
	case 'ù', 'ú', 'ụ', 'ủ', 'ũ', 'ư', 'ừ', 'ứ', 'ự', 'ử', 'ữ':
		return "u", true
	case 'Ù', 'Ú', 'Ụ', 'Ủ', 'Ũ', 'Ư', 'Ừ', 'Ứ', 'Ự', 'Ử', 'Ữ':
		return "U", true
	case 'ỳ', 'ý', 'ỵ', 'ỷ', 'ỹ':
		return "y", true
	case 'Ỳ', 'Ý', 'Ỵ', 'Ỷ', 'Ỹ':
		return "Y", true
	case 'đ':
		return "d", true
	case 'Đ':
		return "D", true
	case '–', '—', '−':
		return "-", true
	case '‘', '’':
		return "'", true
	case '“', '”':
		return "\"", true
	case '…':
		return "...", true
	case '≤':
		return "<=", true
	case '≥':
		return ">=", true
	case '≠':
		return "!=", true
	case '×':
		return "x", true
	case '÷':
		return "/", true
	case '→':
		return "->", true
	case '←':
		return "<-", true
	case '↔':
		return "<->", true
	case '·', '•':
		return "*", true
	case '\u00a0':
		return " ", true
	}
	return "", false
}

func wrapText(s string, maxWidth int) []string {
	if maxWidth <= 0 || len(s) <= maxWidth {
		return []string{s}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	var cur strings.Builder
	for _, w := range words {
		for len(w) > maxWidth {
			if cur.Len() > 0 {
				lines = append(lines, cur.String())
				cur.Reset()
			}
			lines = append(lines, w[:maxWidth])
			w = w[maxWidth:]
		}
		if cur.Len() == 0 {
			cur.WriteString(w)
		} else if cur.Len()+1+len(w) <= maxWidth {
			cur.WriteByte(' ')
			cur.WriteString(w)
		} else {
			lines = append(lines, cur.String())
			cur.Reset()
			cur.WriteString(w)
		}
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}
