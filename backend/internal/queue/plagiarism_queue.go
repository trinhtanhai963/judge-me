package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"vnoj-refresh/pkg/plagiarism"
)

const (
	// PlagiarismQueueName is the optional RabbitMQ queue name for plagiarism jobs.
	PlagiarismQueueName = "plagiarism_tasks"
)

var (
	// ErrPlagiarismQueueFull is returned when the bounded in-process queue is saturated.
	ErrPlagiarismQueueFull = errors.New("plagiarism queue is full")
	// ErrPlagiarismQueueStopped is returned when attempting to enqueue after Stop.
	ErrPlagiarismQueueStopped = errors.New("plagiarism queue is stopped")
)

// PlagiarismJob describes one asynchronous contest plagiarism check.
type PlagiarismJob struct {
	ReportID          int32              `json:"report_id"`
	ContestID         int32              `json:"contest_id"`
	ContestKey        string             `json:"contest_key"`
	ProblemID         int32              `json:"problem_id,omitempty"`
	Engine            string             `json:"engine"`
	Options           plagiarism.Options `json:"options"`
	AllowExternalMOSS bool               `json:"allow_external_moss,omitempty"`
	RequestedBy       int32              `json:"requested_by,omitempty"`
}

// PlagiarismRunner executes a single PlagiarismJob.
type PlagiarismRunner func(ctx context.Context, job PlagiarismJob) error

// PlagiarismQueue runs plagiarism jobs in a bounded in-process worker pool and
// optionally publishes/consumes via RabbitMQ when AttachRabbitMQ is called.
type PlagiarismQueue struct {
	workers int
	jobs    chan PlagiarismJob
	runner  PlagiarismRunner
	logger  *slog.Logger

	rmq   *RabbitMQ
	mu    sync.RWMutex
	alive bool
	wg    sync.WaitGroup
}

// NewPlagiarismQueue creates a bounded background plagiarism worker pool.
func NewPlagiarismQueue(workers, bufferSize int, runner PlagiarismRunner, logger *slog.Logger) *PlagiarismQueue {
	if workers <= 0 {
		workers = 2
	}
	if bufferSize <= 0 {
		bufferSize = 64
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &PlagiarismQueue{
		workers: workers,
		jobs:    make(chan PlagiarismJob, bufferSize),
		runner:  runner,
		logger:  logger,
	}
}

// SetRunner replaces the job execution callback before Start is called.
func (q *PlagiarismQueue) SetRunner(runner PlagiarismRunner) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.runner = runner
}

// AttachRabbitMQ enables optional RabbitMQ publishing/consumption for plagiarism jobs.
func (q *PlagiarismQueue) AttachRabbitMQ(rmq *RabbitMQ) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.rmq = rmq
}

// Start launches the bounded worker pool.
func (q *PlagiarismQueue) Start(ctx context.Context) {
	q.mu.Lock()
	if q.alive {
		q.mu.Unlock()
		return
	}
	q.alive = true
	q.mu.Unlock()

	for i := 0; i < q.workers; i++ {
		q.wg.Add(1)
		go q.worker(ctx, i+1)
	}
}

// StartRabbitConsumer subscribes to PlagiarismQueueName on an attached RabbitMQ
// instance and dispatches deliveries into the runner.
func (q *PlagiarismQueue) StartRabbitConsumer(ctx context.Context) error {
	q.mu.RLock()
	rmq := q.rmq
	runner := q.runner
	q.mu.RUnlock()
	if rmq == nil {
		return errors.New("rabbitMQ not attached")
	}
	if runner == nil {
		return errors.New("plagiarism runner not configured")
	}
	msgs, err := rmq.ConsumePersistent(ctx, PlagiarismQueueName, "plagiarism-consumer", false)
	if err != nil {
		return err
	}
	q.wg.Add(1)
	go func() {
		defer q.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-msgs:
				if !ok {
					return
				}
				var job PlagiarismJob
				if err := json.Unmarshal(msg.Body, &job); err != nil {
					q.logger.Error("invalid plagiarism job payload", "err", err)
					_ = msg.Nack(false, false)
					continue
				}
				if err := runner(ctx, job); err != nil {
					q.logger.Error("plagiarism job failed", "report_id", job.ReportID, "contest", job.ContestKey, "err", err)
				}
				_ = msg.Ack(false)
			}
		}
	}()
	return nil
}

// Enqueue publishes a job to RabbitMQ if attached, otherwise pushes it onto the
// bounded in-process worker channel.
func (q *PlagiarismQueue) Enqueue(ctx context.Context, job PlagiarismJob) error {
	q.mu.RLock()
	rmq := q.rmq
	alive := q.alive
	q.mu.RUnlock()

	if rmq != nil {
		if err := rmq.Publish(ctx, PlagiarismQueueName, job); err == nil {
			return nil
		} else {
			q.logger.Warn("RabbitMQ plagiarism publish failed; falling back to local pool", "report_id", job.ReportID, "err", err)
		}
	}

	if !alive {
		return ErrPlagiarismQueueStopped
	}
	select {
	case q.jobs <- job:
		return nil
	default:
		return ErrPlagiarismQueueFull
	}
}

// Stop stops accepting new local jobs and waits for active workers to finish.
func (q *PlagiarismQueue) Stop() {
	q.mu.Lock()
	if !q.alive {
		q.mu.Unlock()
		return
	}
	q.alive = false
	close(q.jobs)
	q.mu.Unlock()
	q.wg.Wait()
}

func (q *PlagiarismQueue) worker(ctx context.Context, id int) {
	defer q.wg.Done()
	for job := range q.jobs {
		if ctx.Err() != nil {
			return
		}
		q.mu.RLock()
		runner := q.runner
		q.mu.RUnlock()
		if runner == nil {
			q.logger.Error("plagiarism worker has nil runner", "worker", id, "report_id", job.ReportID)
			continue
		}
		if err := runner(ctx, job); err != nil {
			q.logger.Error("plagiarism job failed", "worker", id, "report_id", job.ReportID, "contest", job.ContestKey, "err", err)
		}
	}
}

// UpdatePlagiarismReportStatus updates job lifecycle status in plagiarism_reports.
func UpdatePlagiarismReportStatus(ctx context.Context, db *sql.DB, reportID int32, status, errMsg string) error {
	if db == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `
		UPDATE plagiarism_reports
		SET status = $2, error_message = $3, updated_at = NOW()
		WHERE id = $1
	`, reportID, status, errMsg)
	if err != nil {
		return fmt.Errorf("update plagiarism report %d status: %w", reportID, err)
	}
	return nil
}

// RecoverStalePlagiarismJobs marks plagiarism jobs stuck in 'queued' or 'running'
// longer than staleAfter as 'failed' so staff can safely re-run them after restarts.
func RecoverStalePlagiarismJobs(ctx context.Context, db *sql.DB, staleAfter time.Duration) (int64, error) {
	if db == nil {
		return 0, nil
	}
	if staleAfter <= 0 {
		staleAfter = 15 * time.Minute
	}
	secs := int64(staleAfter.Seconds())
	if secs < 1 {
		secs = 1
	}
	res, err := db.ExecContext(ctx, `
		UPDATE plagiarism_reports
		SET status = 'failed',
		    error_message = 'job interrupted or timed out; please retry',
		    updated_at = NOW()
		WHERE status IN ('queued', 'running')
		  AND COALESCE(updated_at, created_at) < NOW() - ($1::bigint * INTERVAL '1 second')
	`, secs)
	if err != nil {
		return 0, fmt.Errorf("recover stale plagiarism jobs: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
