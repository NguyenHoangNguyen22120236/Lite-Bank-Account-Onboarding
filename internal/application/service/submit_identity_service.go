package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
)

// SubmitIdentityRepository is the persistence subset consumed by SubmitIdentityService.
type SubmitIdentityRepository interface {
	GetByIDForUpdate(context.Context, uuid.UUID) (domain.Application, error)
	AdvanceAfterIdentity(context.Context, domain.Identity) (domain.Application, error)
	GetIdentity(context.Context, uuid.UUID) (*domain.Identity, error)
	InsertIdentity(context.Context, domain.Identity) error
}

// IdentitySubmittedSignaler delivers the committed identity reference to orchestration.
type IdentitySubmittedSignaler interface {
	SignalIdentitySubmitted(context.Context, string) error
}

type SubmitIdentityService struct {
	transactor Transactor
	repository SubmitIdentityRepository
	signaler   IdentitySubmittedSignaler
	logger     Logger
}

func NewSubmitIdentityService(transactor Transactor, repository SubmitIdentityRepository, signaler IdentitySubmittedSignaler, loggers ...Logger) *SubmitIdentityService {
	return &SubmitIdentityService{transactor: transactor, repository: repository, signaler: signaler, logger: useLogger(loggers)}
}

func (s *SubmitIdentityService) SubmitIdentity(ctx context.Context, applicationID string, input *domain.Identity) (domain.Application, error) {
	var replayed bool
	id, err := uuid.Parse(applicationID)
	if err != nil || id == uuid.Nil {
		return domain.Application{}, ErrInvalidApplicationID
	}
	loggedID := id.String()
	if err := domain.ValidateIdentityStructure(input); err != nil {
		return domain.Application{}, fmt.Errorf("validate identity structure: %w", err)
	}
	i := *input
	i.ApplicationID, i.CreatedAt = id, time.Now().UTC()
	if input.Email != nil {
		email := *input.Email
		i.Email = &email
	}
	var app domain.Application
	step := "begin_transaction"
	err = s.transactor.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		step = "lock_application"
		app, err = s.repository.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		step = "read_identity"
		existing, err := s.repository.GetIdentity(txCtx, id)
		if err != nil {
			return err
		}
		step = "validate_identity_submission"
		replay, err := domain.CheckIdentitySubmission(app.Status, existing, i, i.CreatedAt)
		if err != nil {
			return err
		}
		if replay {
			replayed = true
			step = "commit_transaction"
			return nil
		}
		step = "insert_identity"
		if err := s.repository.InsertIdentity(txCtx, i); err != nil {
			return err
		}
		step = "advance_after_identity"
		app, err = s.repository.AdvanceAfterIdentity(txCtx, i)
		if err != nil {
			return err
		}
		step = "commit_transaction"
		return nil
	})
	if err != nil {
		return domain.Application{}, fmt.Errorf("submit identity %s: %w", step, err)
	}
	if replayed {
		s.logger.Log(ctx, slog.LevelDebug, "Identity submission replay resolved", "application_id", loggedID)
	} else {
		s.logger.Log(ctx, slog.LevelInfo, "Identity submission committed", "application_id", loggedID, "status", string(app.Status))
	}
	if app.Status.Terminal() {
		s.logger.Log(ctx, slog.LevelDebug, "Terminal replay skips identity signal", "application_id", loggedID)
		return app, nil
	}
	// Exact nonterminal replay also redelivers after its read-only transaction.
	// Delivery failure cannot undo the committed identity or business status.
	if s.signaler == nil {
		return domain.Application{}, fmt.Errorf("identity signaler not configured: %w", ErrIdentitySignalDelivery)
	}
	if err := s.signaler.SignalIdentitySubmitted(ctx, id.String()); err != nil {
		return domain.Application{}, fmt.Errorf("signal submitted identity after commit: %w", err)
	}
	s.logger.Log(ctx, slog.LevelDebug, "Identity signal accepted by Temporal", "application_id", loggedID)
	return app, nil
}
