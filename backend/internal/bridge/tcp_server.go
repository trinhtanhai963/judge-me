package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
)

// pendingAcks holds queue deliveries that have been handed to a judge but not
// yet confirmed. A message is only acked once the judge sends
// submission-acknowledged, so a crash mid-dispatch redelivers the work.
type pendingAcks struct {
	mu      sync.Mutex
	pending map[int]amqp.Delivery
	logger  *slog.Logger
}

func newPendingAcks(logger *slog.Logger) *pendingAcks {
	return &pendingAcks{pending: make(map[int]amqp.Delivery), logger: logger}
}

func (p *pendingAcks) track(submissionID int, delivery amqp.Delivery) {
	p.mu.Lock()
	p.pending[submissionID] = delivery
	p.mu.Unlock()
}

func (p *pendingAcks) AckSubmission(submissionID int) {
	p.mu.Lock()
	delivery, ok := p.pending[submissionID]
	delete(p.pending, submissionID)
	p.mu.Unlock()

	if !ok {
		return
	}
	if err := delivery.Ack(false); err != nil {
		p.logger.Error("Failed to ack submission task", "submission_id", submissionID, "error", err)
	}
}

func (p *pendingAcks) NackSubmission(submissionID int, requeue bool) {
	p.mu.Lock()
	delivery, ok := p.pending[submissionID]
	delete(p.pending, submissionID)
	p.mu.Unlock()

	if !ok {
		return
	}
	if err := delivery.Nack(false, requeue); err != nil {
		p.logger.Error("Failed to nack submission task", "submission_id", submissionID, "error", err)
	}
}

// TCPServer accepts judge connections and owns the single queue consumer that
// feeds the JudgeList. Judges never read the queue themselves.
type TCPServer struct {
	addr     string
	logger   *slog.Logger
	repo     *repositories.Queries
	list     *JudgeList
	grader   *Grader
	acks     *pendingAcks
	tasksCh  <-chan amqp.Delivery
	listener net.Listener
}

func NewTCPServer(addr string, logger *slog.Logger, repo *repositories.Queries, grader *Grader, tasksCh <-chan amqp.Delivery) *TCPServer {
	list := NewJudgeList(logger)
	return &TCPServer{
		addr:    addr,
		logger:  logger,
		repo:    repo,
		list:    list,
		grader:  grader,
		acks:    newPendingAcks(logger),
		tasksCh: tasksCh,
	}
}

// JudgeList exposes the dispatcher so the HTTP layer can query and control judges.
func (s *TCPServer) JudgeList() *JudgeList { return s.list }

// AckSubmission acknowledges a pending queue delivery for submissionID.
func (s *TCPServer) AckSubmission(submissionID int) {
	if s != nil && s.acks != nil {
		s.acks.AckSubmission(submissionID)
	}
}

func (s *TCPServer) Start() error {
	listener, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("failed to start TCP server on %s: %w", s.addr, err)
	}
	s.listener = listener
	defer listener.Close()

	go s.consumeTasks()

	s.logger.Info("TCP Bridge Server listening", "addr", s.addr)

	for {
		conn, err := listener.Accept()
		if err != nil {
			// A closed listener means shutdown; anything else is transient.
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			s.logger.Error("Failed to accept connection", "error", err)
			continue
		}
		client := NewJudgeClient(conn, s.logger, s.repo, s.list, s.grader, s.acks)
		go client.Handle()
	}
}

func (s *TCPServer) Close() error {
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

// consumeTasks is the single point that pulls submissions off the queue and
// hands them to the dispatcher.
func (s *TCPServer) consumeTasks() {
	for delivery := range s.tasksCh {
		var task queue.SubmissionTask
		if err := json.Unmarshal(delivery.Body, &task); err != nil {
			s.logger.Error("Malformed submission task, discarding", "error", err)
			_ = delivery.Nack(false, false) // don't requeue a message we can't parse
			continue
		}

		if s.repo != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			status, err := s.repo.GetSubmissionStatus(ctx, int32(task.SubmissionID))
			cancel()
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					s.logger.Warn("Submission missing, discarding stale task", "submission_id", task.SubmissionID)
					_ = delivery.Ack(false)
					continue
				}
				s.logger.Error("Failed to check submission status before dispatch", "submission_id", task.SubmissionID, "error", err)
			} else if isTerminalOrAbortedStatus(status) {
				s.logger.Info("Discarding stale submission task",
					"submission_id", task.SubmissionID, "status", status, "is_rejudge", task.IsRejudge)
				_ = delivery.Ack(false)
				continue
			}
		}

		s.acks.track(task.SubmissionID, delivery)
		s.list.Judge(&queuedTask{
			SubmissionID: task.SubmissionID,
			ProblemCode:  task.ProblemCode,
			Language:     task.LanguageKey,
			Source:       task.Source,
			JudgeID:      task.JudgeID,
			Priority:     clampPriority(task.Priority),
		})
	}
	s.logger.Warn("Submission task channel closed")
}

func clampPriority(priority int) int {
	if priority < 0 {
		return 0
	}
	if priority >= PriorityCount {
		return PriorityCount - 1
	}
	return priority
}
