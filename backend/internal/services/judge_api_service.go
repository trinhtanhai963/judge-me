package services

import (
	"context"
	"fmt"
	"log/slog"

	"vnoj-refresh/internal/bridge"
	"vnoj-refresh/internal/queue"
	"vnoj-refresh/internal/repositories"
)

// JudgeAPIService is the control surface the HTTP layer uses to talk to the
// judge bridge. Calls are in-process — no HTTP hop like Django's bridge.
type JudgeAPIService interface {
	JudgeSubmission(ctx context.Context, submissionID int, rejudge bool, priority int) error
	AbortSubmission(ctx context.Context, submissionID int) bool
	DisconnectJudge(judgeName string, force bool)
	UpdateDisableJudge(ctx context.Context, judgeName string, isDisabled bool) error
	Stats() (judges int, queued int)
	RuntimeMatrix() []bridge.JudgeRuntimeRow
}

// SubmissionAcker acknowledges a queued broker delivery once a submission is
// persisted as aborted outside an active judge run.
type SubmissionAcker interface {
	AckSubmission(submissionID int)
}

type judgeAPIService struct {
	repo   *repositories.Queries
	rmq    *queue.RabbitMQ
	list   *bridge.JudgeList
	logger *slog.Logger
	acker  SubmissionAcker
}

func NewJudgeAPIService(repo *repositories.Queries, rmq *queue.RabbitMQ, list *bridge.JudgeList, logger *slog.Logger, ackers ...SubmissionAcker) JudgeAPIService {
	var acker SubmissionAcker
	if len(ackers) > 0 {
		acker = ackers[0]
	}
	return &judgeAPIService{repo: repo, rmq: rmq, list: list, logger: logger, acker: acker}
}

// JudgeSubmission queues a submission for grading. It goes through RabbitMQ
// rather than straight to the JudgeList so work survives a bridge restart.
func (s *judgeAPIService) JudgeSubmission(ctx context.Context, submissionID int, rejudge bool, priority int) error {
	data, err := s.repo.GetSubmissionDataForJudge(ctx, int32(submissionID))
	if err != nil {
		return fmt.Errorf("load submission %d: %w", submissionID, err)
	}
	if rejudge {
		if err := s.repo.ResetSubmissionForRejudge(ctx, int32(submissionID)); err != nil {
			return fmt.Errorf("reset submission %d: %w", submissionID, err)
		}
	}
	return s.rmq.PublishSubmission(ctx, queue.SubmissionTask{
		SubmissionID: submissionID,
		ProblemCode:  data.ProblemCode,
		LanguageKey:  data.LanguageKey,
		Source:       data.Source,
		Priority:     priority,
		IsRejudge:    rejudge,
	})
}

// AbortSubmission terminates a submission. Returns true if a judge was
// actively grading it (an abort was sent), false if it was only dequeued.
func (s *judgeAPIService) AbortSubmission(ctx context.Context, submissionID int) bool {
	aborted := s.list.Abort(submissionID)
	if !aborted {
		// Nothing is grading it, so no judge will report the abort back to us.
		if err := s.repo.UpdateSubmissionAborted(ctx, int32(submissionID)); err != nil {
			s.logger.Error("Failed to mark submission aborted", "submission_id", submissionID, "error", err)
			return false
		}
		if s.acker != nil {
			s.acker.AckSubmission(submissionID)
		}
	}
	return aborted
}

func (s *judgeAPIService) DisconnectJudge(judgeName string, force bool) {
	s.list.Disconnect(judgeName, force)
}

func (s *judgeAPIService) UpdateDisableJudge(ctx context.Context, judgeName string, isDisabled bool) error {
	if err := s.repo.SetJudgeDisabled(ctx, repositories.SetJudgeDisabledParams{
		Name:       judgeName,
		IsDisabled: ptrBool(isDisabled),
	}); err != nil {
		return err
	}
	s.list.UpdateDisableJudge(judgeName, isDisabled)
	return nil
}

func (s *judgeAPIService) Stats() (int, int) {
	return s.list.JudgeCount(), s.list.QueueSize()
}

func (s *judgeAPIService) RuntimeMatrix() []bridge.JudgeRuntimeRow {
	return s.list.RuntimeMatrix()
}
