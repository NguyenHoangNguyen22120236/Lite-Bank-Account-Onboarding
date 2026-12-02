package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
)

var (
	ErrReviewUnavailable    = errors.New("review update unavailable; retry the identical review request")
	ErrReviewReconciliation = errors.New("review outcome unresolved; operational reconciliation required")
	ErrReviewUpdate         = errors.New("could not complete review update; outcome may be committed")
)

// ReviewReader is the durable identity subset consumed by both review use cases.
type ReviewReader interface {
	GetReviewByRequestID(context.Context, uuid.UUID) (domain.ApplicationReview, error)
	GetReviewByApplicationID(context.Context, uuid.UUID) (domain.ApplicationReview, error)
}

type ReviewApplicationRepository interface {
	ReviewReader
	GetByID(context.Context, uuid.UUID) (domain.Application, error)
}

type ReviewUpdater interface {
	UpdateReview(context.Context, domain.ReviewCommand) (domain.ReviewResult, error)
}

type ReviewApplicationService struct {
	repository ReviewApplicationRepository
	updater    ReviewUpdater
	logger     Logger
}

func NewReviewApplicationService(repo ReviewApplicationRepository, updater ReviewUpdater, logger ...Logger) *ReviewApplicationService {
	return &ReviewApplicationService{repository: repo, updater: updater, logger: useLogger(logger)}
}

func (s *ReviewApplicationService) ReviewApplication(ctx context.Context, applicationID, requestID string, decision domain.HumanReviewDecision, reason *string) (domain.ReviewResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command, err := domain.NewReviewCommand(applicationID, requestID, decision, reason)
	if err != nil {
		return domain.ReviewResult{}, err
	}
	record, found, err := findReview(ctx, s.repository, command)
	if err != nil {
		return domain.ReviewResult{}, fmt.Errorf("resolve review replay: %w", err)
	}
	if found {
		s.logger.Log(ctx, slog.LevelDebug, "Durable review replay; skipping Temporal", "application_id", command.ApplicationID.String())
		return record.Result, nil
	}
	app, err := s.repository.GetByID(ctx, command.ApplicationID)
	if err != nil {
		return domain.ReviewResult{}, fmt.Errorf("read application for review: %w", err)
	}
	if _, _, err := domain.ApplyReview(app, command, time.Now()); err != nil {
		return domain.ReviewResult{}, err
	}
	_, updateErr := s.updater.UpdateReview(ctx, command)
	if ctx.Err() != nil {
		return domain.ReviewResult{}, ctx.Err()
	}
	// Temporal may deduplicate an Update without comparing its new payload.
	// The durable original request, rather than the Update response, is authoritative.
	record, err = s.repository.GetReviewByRequestID(ctx, command.ReviewRequestID)
	if errors.Is(err, repository.ErrReviewNotFound) {
		if updateErr != nil {
			return domain.ReviewResult{}, updateErr
		}
		return domain.ReviewResult{}, ErrReviewReconciliation
	}
	if err != nil {
		return domain.ReviewResult{}, fmt.Errorf("confirm durable review: %w", err)
	}
	if err := domain.ValidateReviewResult(command, record); err != nil {
		if errors.Is(err, domain.ErrConflictingReview) {
			return domain.ReviewResult{}, err
		}
		return domain.ReviewResult{}, ErrReviewReconciliation
	}
	return record.Result, nil
}

// findReview resolves identity before eligibility, including terminal/closed replay.
func findReview(ctx context.Context, reader ReviewReader, command domain.ReviewCommand) (domain.ApplicationReview, bool, error) {
	record, err := reader.GetReviewByRequestID(ctx, command.ReviewRequestID)
	if err == nil {
		if err := domain.ValidateReviewResult(command, record); err != nil {
			return domain.ApplicationReview{}, false, err
		}
		return record, true, nil
	}
	if !errors.Is(err, repository.ErrReviewNotFound) {
		return domain.ApplicationReview{}, false, err
	}
	_, err = reader.GetReviewByApplicationID(ctx, command.ApplicationID)
	if err == nil {
		return domain.ApplicationReview{}, false, domain.ErrConflictingReview
	}
	if !errors.Is(err, repository.ErrReviewNotFound) {
		return domain.ApplicationReview{}, false, err
	}
	return domain.ApplicationReview{}, false, nil
}
