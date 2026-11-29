package service

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
)

// AcceptTermsRepository is the persistence subset consumed by AcceptTermsService.
type AcceptTermsRepository interface {
	GetTermIDs(context.Context, uuid.UUID) ([]string, error)
	InsertTermsAcceptance(context.Context, domain.TermsAcceptance) error
	GetByIDForUpdate(context.Context, uuid.UUID) (domain.Application, error)
	AdvanceAfterTerms(context.Context, domain.TermsAcceptance) error
}

// TermsAcceptedSignaler delivers a committed acceptance fact to orchestration.
type TermsAcceptedSignaler interface {
	SignalTermsAccepted(context.Context, string, string) error
}

type AcceptTermsService struct {
	transactor Transactor
	repository AcceptTermsRepository
	signaler   TermsAcceptedSignaler
	logger     Logger
}

func NewAcceptTermsService(transactor Transactor, repository AcceptTermsRepository, signaler TermsAcceptedSignaler, loggers ...Logger) *AcceptTermsService {
	return &AcceptTermsService{transactor: transactor, repository: repository, signaler: signaler, logger: useLogger(loggers)}
}

func (s *AcceptTermsService) AcceptTerms(ctx context.Context, applicationID, termID string) error {
	var replayed bool
	id, err := uuid.Parse(applicationID)
	if err != nil || id == uuid.Nil {
		return ErrInvalidApplicationID
	}
	loggedID := id.String()
	if strings.TrimSpace(termID) == "" || strings.ContainsRune(termID, '\x00') {
		return ErrInvalidTermID
	}
	acceptance := domain.TermsAcceptance{
		AcceptanceID: uuid.New(), ApplicationID: id,
		TermID: termID, AcceptedAt: time.Now().UTC(),
	}
	var terminal bool
	step := "begin_transaction"
	if err := s.transactor.WithinTx(ctx, func(txCtx context.Context) error {
		step = "lock_application"
		app, err := s.repository.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		step = "read_terms"
		terms, err := s.repository.GetTermIDs(txCtx, id)
		if err != nil {
			return err
		}
		step = "validate_terms_acceptance"
		replay, err := domain.CheckTermsAcceptance(app.Status, terms, termID)
		if err != nil {
			return err
		}
		terminal = app.Status.Terminal()
		replayed = replay
		if replay {
			step = "commit_transaction"
			return nil
		}
		step = "insert_terms_acceptance"
		if err := s.repository.InsertTermsAcceptance(txCtx, acceptance); err != nil {
			return err
		}
		step = "advance_after_terms"
		if err := s.repository.AdvanceAfterTerms(txCtx, acceptance); err != nil {
			return err
		}
		step = "commit_transaction"
		return nil
	}); err != nil {
		return fmt.Errorf("accept terms %s: %w", step, err)
	}
	if replayed {
		s.logger.Log(ctx, slog.LevelDebug, "Terms acceptance replay resolved", "application_id", loggedID)
	} else {
		s.logger.Log(ctx, slog.LevelInfo, "Terms acceptance committed", "application_id", loggedID)
	}
	if terminal {
		s.logger.Log(ctx, slog.LevelDebug, "Terminal replay skips terms signal", "application_id", loggedID)
		return nil
	}
	// Even exact replay redelivers after the read-only transaction commits.
	// Delivery failure cannot undo the already committed business acceptance.
	if s.signaler == nil {
		return fmt.Errorf("terms signaler not configured: %w", ErrTermsSignalDelivery)
	}
	if err := s.signaler.SignalTermsAccepted(ctx, id.String(), termID); err != nil {
		return fmt.Errorf("signal accepted terms after commit: %w", err)
	}
	s.logger.Log(ctx, slog.LevelDebug, "Terms signal accepted by Temporal", "application_id", loggedID)
	return nil
}
