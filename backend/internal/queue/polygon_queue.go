package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

const (
	// PolygonQueue is the logical queue name for Polygon import/update jobs.
	PolygonQueue = "polygon_tasks"

	PolygonStatusQueued     = "queued"
	PolygonStatusExtracting = "extracting"
	PolygonStatusConverting = "converting"
	PolygonStatusVerifying  = "verifying"
	PolygonStatusDone       = "done"
	PolygonStatusError      = "error"

	PolygonModeImport = "import"
	PolygonModeUpdate = "update"

	defaultPolygonPollInterval     = 2 * time.Second
	defaultPolygonMaxRetries       = 3
	defaultPolygonStaleTimeout     = 15 * time.Minute
	defaultPolygonRecoveryInterval = 2 * time.Minute
)

// PolygonJobMessage carries only the durable task ID (never raw ZIP bytes).
type PolygonJobMessage struct {
	TaskID int64 `json:"task_id"`
}

// PolygonTaskRecord mirrors a row in polygon_tasks.
type PolygonTaskRecord struct {
	ID           int64           `json:"id"`
	ProblemCode  string          `json:"problem_code"`
	RequestedBy  *int32          `json:"requested_by,omitempty"`
	Mode         string          `json:"mode"`
	ArchivePath  string          `json:"archive_path,omitempty"`
	Status       string          `json:"status"`
	Progress     int             `json:"progress"`
	SummaryJSON  json.RawMessage `json:"summary_json"`
	ErrorMessage string          `json:"error_message,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

// PermanentError marks a processing failure that must not be retried (e.g.
// invalid archive, zip-slip, duplicate problem code on import).
type PermanentError struct {
	Err error
}

func (e PermanentError) Error() string { return e.Err.Error() }
func (e PermanentError) Unwrap() error { return e.Err }

// Permanent wraps err so workers mark the task failed immediately without retry.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return PermanentError{Err: err}
}

// IsPermanentPolygonError reports whether err is non-retryable.
func IsPermanentPolygonError(err error) bool {
	var pe PermanentError
	return errors.As(err, &pe)
}

// PolygonProcessor executes one claimed Polygon task.
type PolygonProcessor func(ctx context.Context, task PolygonTaskRecord) error

// PolygonQueueService coordinates durable Postgres-backed Polygon tasks with a
// bounded worker pool, idempotent retries, and clean shutdown.
type PolygonQueueService struct {
	db               *sql.DB
	logger           *slog.Logger
	processor        PolygonProcessor
	pollInterval     time.Duration
	maxRetries       int
	staleTimeout     time.Duration
	recoveryInterval time.Duration
	brokerPub        func(ctx context.Context, msg PolygonJobMessage) error
	rmq              *RabbitMQ

	wakeup chan struct{}

	mu       sync.Mutex
	attempts map[int64]int
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	started  bool
}

// NewPolygonQueueService constructs a PolygonQueueService backed by db.
func NewPolygonQueueService(db *sql.DB, logger *slog.Logger, processor PolygonProcessor) *PolygonQueueService {
	if logger == nil {
		logger = slog.Default()
	}
	return &PolygonQueueService{
		db:               db,
		logger:           logger,
		processor:        processor,
		pollInterval:     defaultPolygonPollInterval,
		maxRetries:       defaultPolygonMaxRetries,
		staleTimeout:     defaultPolygonStaleTimeout,
		recoveryInterval: defaultPolygonRecoveryInterval,
		wakeup:           make(chan struct{}, 64),
		attempts:         make(map[int64]int),
	}
}

// SetPollInterval overrides the idle DB poll interval for queued tasks.
func (s *PolygonQueueService) SetPollInterval(d time.Duration) {
	if d > 0 {
		s.pollInterval = d
	}
}

// SetMaxRetries overrides the maximum attempts for transient failures.
func (s *PolygonQueueService) SetMaxRetries(n int) {
	if n > 0 {
		s.maxRetries = n
	}
}

// SetStaleTimeout overrides how long a running task may sit idle before recovery.
func (s *PolygonQueueService) SetStaleTimeout(d time.Duration) {
	if d > 0 {
		s.staleTimeout = d
	}
}

// SetRecoveryInterval overrides how frequently stale running tasks are checked.
func (s *PolygonQueueService) SetRecoveryInterval(d time.Duration) {
	if d > 0 {
		s.recoveryInterval = d
	}
}

// AttachRabbitMQ enables optional RabbitMQ publishing/consumption of job IDs
// on PolygonQueue while keeping polygon_tasks as the durable source of truth.
func (s *PolygonQueueService) AttachRabbitMQ(rmq *RabbitMQ) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rmq = rmq
}

// PublishPolygonTaskID publishes a PolygonJobMessage (task ID only) to the
// attached RabbitMQ instance, if configured.
func (s *PolygonQueueService) PublishPolygonTaskID(ctx context.Context, taskID int64) error {
	s.mu.Lock()
	rmq := s.rmq
	s.mu.Unlock()
	if rmq == nil {
		return errors.New("rabbitMQ not attached")
	}
	return rmq.Publish(ctx, PolygonQueue, PolygonJobMessage{TaskID: taskID})
}

// StartRabbitConsumer subscribes to PolygonQueue on an attached RabbitMQ
// instance using reconnect-safe ConsumePersistent. Deliveries carry only a
// task ID and are claimed idempotently via polygon_tasks before execution.
func (s *PolygonQueueService) StartRabbitConsumer(ctx context.Context) error {
	s.mu.Lock()
	rmq := s.rmq
	proc := s.processor
	s.mu.Unlock()
	if rmq == nil {
		return errors.New("rabbitMQ not attached")
	}
	if proc == nil {
		return errors.New("polygon processor not configured")
	}
	msgs, err := rmq.ConsumePersistent(ctx, PolygonQueue, "polygon-consumer", false)
	if err != nil {
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-msgs:
				if !ok {
					return
				}
				var job PolygonJobMessage
				if err := json.Unmarshal(msg.Body, &job); err != nil || job.TaskID <= 0 {
					s.logger.Error("invalid polygon job payload", "error", err)
					_ = msg.Nack(false, false)
					continue
				}
				task, claimed, err := s.claimByID(ctx, job.TaskID)
				if err != nil {
					s.logger.Warn("polygon rabbit claim failed; will rely on durable db poll", "task_id", job.TaskID, "error", err)
					_ = msg.Ack(false)
					s.notify()
					continue
				}
				if !claimed {
					// Already claimed/completed by another worker or poller.
					_ = msg.Ack(false)
					continue
				}
				s.runClaimedTask(ctx, task)
				_ = msg.Ack(false)
			}
		}
	}()
	return nil
}

// SetBroker registers an optional external broker publish hook (receives job ID only).
func (s *PolygonQueueService) SetBroker(pub func(ctx context.Context, msg PolygonJobMessage) error) {
	s.brokerPub = pub
}

// CreateTask inserts a new durable queued row in polygon_tasks.
func (s *PolygonQueueService) CreateTask(ctx context.Context, code string, requestedBy *int32, mode, archivePath string) (PolygonTaskRecord, error) {
	if mode != PolygonModeImport && mode != PolygonModeUpdate {
		return PolygonTaskRecord{}, fmt.Errorf("invalid polygon mode: %q", mode)
	}
	var rec PolygonTaskRecord
	var reqBy sql.NullInt32
	if requestedBy != nil && *requestedBy > 0 {
		reqBy = sql.NullInt32{Int32: *requestedBy, Valid: true}
	}
	var pCode sql.NullString
	if code != "" {
		pCode = sql.NullString{String: code, Valid: true}
	}
	var summaryBytes []byte
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO polygon_tasks (problem_code, requested_by, mode, archive_path, status, progress)
		VALUES ($1, $2, $3, $4, $5, 0)
		RETURNING id, problem_code, requested_by, mode, archive_path, status, progress, summary_json, error_message, created_at, updated_at
	`, pCode, reqBy, mode, archivePath, PolygonStatusQueued).Scan(
		&rec.ID,
		&pCode,
		&reqBy,
		&rec.Mode,
		&rec.ArchivePath,
		&rec.Status,
		&rec.Progress,
		&summaryBytes,
		&rec.ErrorMessage,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if err != nil {
		return PolygonTaskRecord{}, err
	}
	rec.ProblemCode = pCode.String
	if reqBy.Valid {
		v := reqBy.Int32
		rec.RequestedBy = &v
	}
	if len(summaryBytes) > 0 {
		rec.SummaryJSON = json.RawMessage(summaryBytes)
	} else {
		rec.SummaryJSON = json.RawMessage(`{}`)
	}
	return rec, nil
}

// GetTask loads a single task record by ID.
func (s *PolygonQueueService) GetTask(ctx context.Context, id int64) (PolygonTaskRecord, error) {
	var rec PolygonTaskRecord
	var pCode sql.NullString
	var reqBy sql.NullInt32
	var summaryBytes []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT id, problem_code, requested_by, mode, archive_path, status, progress, summary_json, error_message, created_at, updated_at
		FROM polygon_tasks
		WHERE id = $1
	`, id).Scan(
		&rec.ID,
		&pCode,
		&reqBy,
		&rec.Mode,
		&rec.ArchivePath,
		&rec.Status,
		&rec.Progress,
		&summaryBytes,
		&rec.ErrorMessage,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if err != nil {
		return PolygonTaskRecord{}, err
	}
	rec.ProblemCode = pCode.String
	if reqBy.Valid {
		v := reqBy.Int32
		rec.RequestedBy = &v
	}
	if len(summaryBytes) > 0 {
		rec.SummaryJSON = json.RawMessage(summaryBytes)
	} else {
		rec.SummaryJSON = json.RawMessage(`{}`)
	}
	return rec, nil
}

// Enqueue wakes local workers (and notifies RabbitMQ/optional broker) with taskID only.
func (s *PolygonQueueService) Enqueue(ctx context.Context, taskID int64) error {
	s.mu.Lock()
	rmq := s.rmq
	pub := s.brokerPub
	s.mu.Unlock()

	if rmq != nil {
		if err := rmq.Publish(ctx, PolygonQueue, PolygonJobMessage{TaskID: taskID}); err != nil {
			s.logger.Warn("Polygon RabbitMQ publish failed; DB queue remains durable", "task_id", taskID, "error", err)
		}
	}
	if pub != nil {
		if err := pub(ctx, PolygonJobMessage{TaskID: taskID}); err != nil {
			s.logger.Warn("Polygon external broker publish failed; DB queue remains durable", "task_id", taskID, "error", err)
		}
	}
	s.notify()
	return nil
}

func (s *PolygonQueueService) notify() {
	select {
	case s.wakeup <- struct{}{}:
	default:
	}
}

// UpdateProgress updates task status and progress percentage.
func (s *PolygonQueueService) UpdateProgress(ctx context.Context, id int64, status string, progress int) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE polygon_tasks
		SET status = $2, progress = $3, updated_at = NOW()
		WHERE id = $1
	`, id, status, progress)
	return err
}

// MarkDone transitions a task to done with its final summary JSON and removes its spooled archive.
func (s *PolygonQueueService) MarkDone(ctx context.Context, id int64, problemCode string, summaryJSON []byte) error {
	if len(summaryJSON) == 0 {
		summaryJSON = []byte(`{}`)
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE polygon_tasks
		SET problem_code = COALESCE(NULLIF($2, ''), problem_code),
		    status = $3,
		    progress = 100,
		    summary_json = $4::jsonb,
		    error_message = '',
		    updated_at = NOW()
		WHERE id = $1
	`, id, problemCode, PolygonStatusDone, string(summaryJSON))
	return err
}

// MarkError transitions a task to terminal error status.
func (s *PolygonQueueService) MarkError(ctx context.Context, id int64, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE polygon_tasks
		SET status = $2, error_message = $3, updated_at = NOW()
		WHERE id = $1
	`, id, PolygonStatusError, errMsg)
	return err
}

// Requeue puts a task back into queued status for retry after a transient failure.
func (s *PolygonQueueService) Requeue(ctx context.Context, id int64, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE polygon_tasks
		SET status = $2, error_message = $3, updated_at = NOW()
		WHERE id = $1
	`, id, PolygonStatusQueued, errMsg)
	return err
}

// StartWorkers launches n bounded worker goroutines draining queued polygon_tasks.
func (s *PolygonQueueService) StartWorkers(ctx context.Context, n int) {
	if n <= 0 {
		n = 1
	}
	s.mu.Lock()
	if s.started || s.db == nil || s.processor == nil {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.started = true
	s.mu.Unlock()

	for i := 0; i < n; i++ {
		s.wg.Add(1)
		go s.workerLoop(runCtx, i+1)
	}
	s.wg.Add(1)
	go s.staleRecoveryLoop(runCtx)
	s.notify()
}

// RecoverStaleTasks resets jobs stuck in extracting/converting/verifying longer
// than staleTimeout back to queued (or marks error if retry limit is exceeded
// or the spooled archive is missing).
func (s *PolygonQueueService) RecoverStaleTasks(ctx context.Context) (requeued int64, failed int64, err error) {
	if s.db == nil {
		return 0, 0, nil
	}
	cutoffSecs := int64(s.staleTimeout.Seconds())
	if cutoffSecs <= 0 {
		cutoffSecs = int64(defaultPolygonStaleTimeout.Seconds())
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, archive_path
		FROM polygon_tasks
		WHERE status IN ($1, $2, $3)
		  AND updated_at < NOW() - make_interval(secs => $4)
		ORDER BY updated_at ASC
		LIMIT 100
	`, PolygonStatusExtracting, PolygonStatusConverting, PolygonStatusVerifying, cutoffSecs)
	if err != nil {
		return 0, 0, err
	}
	type staleRow struct {
		id          int64
		archivePath string
	}
	var stale []staleRow
	for rows.Next() {
		var r staleRow
		if scanErr := rows.Scan(&r.id, &r.archivePath); scanErr != nil {
			_ = rows.Close()
			return 0, 0, scanErr
		}
		stale = append(stale, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	for _, r := range stale {
		attempt := s.bumpAttempts(r.id)
		archiveMissing := false
		if r.archivePath == "" {
			archiveMissing = true
		} else if _, statErr := os.Stat(r.archivePath); errors.Is(statErr, os.ErrNotExist) {
			archiveMissing = true
		}
		if archiveMissing || attempt >= s.maxRetries {
			reason := fmt.Sprintf("stale job failed after %d attempts", attempt)
			if archiveMissing {
				reason = "stale job failed: spooled archive missing"
			}
			res, execErr := s.db.ExecContext(ctx, `
				UPDATE polygon_tasks
				SET status = $2, error_message = $3, updated_at = NOW()
				WHERE id = $1
				  AND status IN ($4, $5, $6)
				  AND updated_at < NOW() - make_interval(secs => $7)
			`, r.id, PolygonStatusError, reason, PolygonStatusExtracting, PolygonStatusConverting, PolygonStatusVerifying, cutoffSecs)
			if execErr == nil {
				if aff, _ := res.RowsAffected(); aff > 0 {
					failed += aff
					s.clearAttempts(r.id)
					cleanupArchive(r.archivePath)
				}
			}
			continue
		}
		res, execErr := s.db.ExecContext(ctx, `
			UPDATE polygon_tasks
			SET status = $2, error_message = $3, updated_at = NOW()
			WHERE id = $1
			  AND status IN ($4, $5, $6)
			  AND updated_at < NOW() - make_interval(secs => $7)
		`, r.id, PolygonStatusQueued, fmt.Sprintf("recovered stale job (attempt %d)", attempt), PolygonStatusExtracting, PolygonStatusConverting, PolygonStatusVerifying, cutoffSecs)
		if execErr == nil {
			if aff, _ := res.RowsAffected(); aff > 0 {
				requeued += aff
			}
		}
	}
	if requeued > 0 {
		s.notify()
	}
	return requeued, failed, nil
}

func (s *PolygonQueueService) staleRecoveryLoop(ctx context.Context) {
	defer s.wg.Done()
	runCheck := func() {
		requeued, failed, err := s.RecoverStaleTasks(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Warn("Polygon stale task recovery failed", "error", err)
			}
			return
		}
		if requeued > 0 || failed > 0 {
			s.logger.Info("Polygon stale task recovery completed", "requeued", requeued, "failed", failed)
		}
	}
	runCheck()
	ticker := time.NewTicker(s.recoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCheck()
		}
	}
}

func (s *PolygonQueueService) claimByID(ctx context.Context, taskID int64) (PolygonTaskRecord, bool, error) {
	var rec PolygonTaskRecord
	var pCode sql.NullString
	var reqBy sql.NullInt32
	var summaryBytes []byte
	err := s.db.QueryRowContext(ctx, `
		UPDATE polygon_tasks
		SET status = $2, progress = 5, updated_at = NOW()
		WHERE id = $1 AND status = $3
		RETURNING id, problem_code, requested_by, mode, archive_path, status, progress, summary_json, error_message, created_at, updated_at
	`, taskID, PolygonStatusExtracting, PolygonStatusQueued).Scan(
		&rec.ID,
		&pCode,
		&reqBy,
		&rec.Mode,
		&rec.ArchivePath,
		&rec.Status,
		&rec.Progress,
		&summaryBytes,
		&rec.ErrorMessage,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PolygonTaskRecord{}, false, nil
	}
	if err != nil {
		return PolygonTaskRecord{}, false, err
	}
	rec.ProblemCode = pCode.String
	if reqBy.Valid {
		v := reqBy.Int32
		rec.RequestedBy = &v
	}
	if len(summaryBytes) > 0 {
		rec.SummaryJSON = json.RawMessage(summaryBytes)
	}
	return rec, true, nil
}

// Stop cancels running workers and waits for in-flight jobs to exit cleanly.
func (s *PolygonQueueService) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.started = false
	s.cancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *PolygonQueueService) workerLoop(ctx context.Context, workerID int) {
	defer s.wg.Done()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	for {
		for {
			if ctx.Err() != nil {
				return
			}
			task, ok, err := s.claimNext(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				s.logger.Warn("Polygon worker claim failed", "worker", workerID, "error", err)
				break
			}
			if !ok {
				break
			}
			s.runClaimedTask(ctx, task)
		}

		select {
		case <-ctx.Done():
			return
		case <-s.wakeup:
		case <-ticker.C:
		}
	}
}

func (s *PolygonQueueService) claimNext(ctx context.Context) (PolygonTaskRecord, bool, error) {
	var rec PolygonTaskRecord
	var pCode sql.NullString
	var reqBy sql.NullInt32
	var summaryBytes []byte
	err := s.db.QueryRowContext(ctx, `
		UPDATE polygon_tasks
		SET status = $1, progress = 5, updated_at = NOW()
		WHERE id = (
			SELECT id FROM polygon_tasks
			WHERE status = $2
			ORDER BY created_at ASC, id ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, problem_code, requested_by, mode, archive_path, status, progress, summary_json, error_message, created_at, updated_at
	`, PolygonStatusExtracting, PolygonStatusQueued).Scan(
		&rec.ID,
		&pCode,
		&reqBy,
		&rec.Mode,
		&rec.ArchivePath,
		&rec.Status,
		&rec.Progress,
		&summaryBytes,
		&rec.ErrorMessage,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PolygonTaskRecord{}, false, nil
	}
	if err != nil {
		return PolygonTaskRecord{}, false, err
	}
	rec.ProblemCode = pCode.String
	if reqBy.Valid {
		v := reqBy.Int32
		rec.RequestedBy = &v
	}
	if len(summaryBytes) > 0 {
		rec.SummaryJSON = json.RawMessage(summaryBytes)
	}
	return rec, true, nil
}

func (s *PolygonQueueService) runClaimedTask(ctx context.Context, task PolygonTaskRecord) {
	err := s.processor(ctx, task)
	if err == nil {
		s.clearAttempts(task.ID)
		cleanupArchive(task.ArchivePath)
		return
	}

	if IsPermanentPolygonError(err) || ctx.Err() != nil {
		s.clearAttempts(task.ID)
		if markErr := s.MarkError(context.Background(), task.ID, err.Error()); markErr != nil {
			s.logger.Error("Failed to mark polygon task error", "task_id", task.ID, "error", markErr)
		}
		if IsPermanentPolygonError(err) {
			cleanupArchive(task.ArchivePath)
		}
		return
	}

	attempt := s.bumpAttempts(task.ID)
	if attempt >= s.maxRetries {
		s.clearAttempts(task.ID)
		msg := fmt.Sprintf("failed after %d attempts: %s", attempt, err.Error())
		if markErr := s.MarkError(context.Background(), task.ID, msg); markErr != nil {
			s.logger.Error("Failed to mark polygon task terminal error", "task_id", task.ID, "error", markErr)
		}
		cleanupArchive(task.ArchivePath)
		return
	}

	s.logger.Warn("Polygon task transient error; requeuing", "task_id", task.ID, "attempt", attempt, "error", err)
	if rqErr := s.Requeue(context.Background(), task.ID, err.Error()); rqErr != nil {
		s.logger.Error("Failed to requeue polygon task", "task_id", task.ID, "error", rqErr)
		return
	}
	s.notify()
}

func (s *PolygonQueueService) bumpAttempts(id int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts[id]++
	return s.attempts[id]
}

func (s *PolygonQueueService) clearAttempts(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.attempts, id)
}

func cleanupArchive(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
