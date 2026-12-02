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

type RecordApplicationReviewRepository interface {
	ReviewReader
	GetByIDForUpdate(context.Context, uuid.UUID) (domain.Application, error)
	InsertReview(context.Context, domain.ApplicationReview) error
	UpdateStatus(context.Context, domain.Application, domain.ApplicationStatus) (domain.Application, error)
}

type RecordApplicationReviewService struct {
	transactor Transactor
	repository RecordApplicationReviewRepository
	logger     Logger
}

func NewRecordApplicationReviewService(tx Transactor, repo RecordApplicationReviewRepository, logger ...Logger) *RecordApplicationReviewService {
	return &RecordApplicationReviewService{transactor: tx, repository: repo, logger: useLogger(logger)}
}

func (s *RecordApplicationReviewService) RecordApplicationReview(ctx context.Context, applicationID, requestID string, decision domain.HumanReviewDecision, reason *string) (domain.ApplicationReview, error) {
	command, err := domain.NewReviewCommand(applicationID, requestID, decision, reason)
	if err != nil {
		return domain.ApplicationReview{}, err
	}
	var record domain.ApplicationReview
	replay := false
	err = s.transactor.WithinTx(ctx, func(txCtx context.Context) error {
		app, err := s.repository.GetByIDForUpdate(txCtx, command.ApplicationID)
		if err != nil {
			return err
		}
		existing, found, err := findReview(txCtx, s.repository, command)
		if err != nil {
			return err
		}
		if found {
			replay = true
			record = existing
			return nil
		}
		next, proposed, err := domain.ApplyReview(app, command, time.Now())
		if err != nil {
			return err
		}
		if err := s.repository.InsertReview(txCtx, proposed); err != nil {
			return err
		}
		if _, err := s.repository.UpdateStatus(txCtx, next, app.Status); err != nil {
			return err
		}
		record = proposed
		return nil
	})
	if err != nil {
		if errors.Is(err, repository.ErrReviewConflict) {
			err = domain.ErrConflictingReview
		}
		return domain.ApplicationReview{}, fmt.Errorf("record application review: %w", err)
	}
	level, message := slog.LevelInfo, "Review and terminal application state committed"
	if replay {
		level, message = slog.LevelDebug, "Exact review replay preserves persisted result"
	}
	s.logger.Log(ctx, level, message, "application_id", command.ApplicationID.String(), "status", string(record.Result.Status))
	return record, nil
}
