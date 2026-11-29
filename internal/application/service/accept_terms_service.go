package service

import (
	"context"
	"fmt"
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
}

func NewAcceptTermsService(transactor Transactor, repository AcceptTermsRepository, signaler TermsAcceptedSignaler) *AcceptTermsService {
	return &AcceptTermsService{transactor: transactor, repository: repository, signaler: signaler}
}

func (s *AcceptTermsService) AcceptTerms(ctx context.Context, applicationID, termID string) error {
	id, err := uuid.Parse(applicationID)
	if err != nil || id == uuid.Nil {
		return ErrInvalidApplicationID
	}
	if strings.TrimSpace(termID) == "" || strings.ContainsRune(termID, '\x00') {
		return ErrInvalidTermID
	}
	acceptance := domain.TermsAcceptance{
		AcceptanceID: uuid.New(), ApplicationID: id,
		TermID: termID, AcceptedAt: time.Now().UTC(),
	}
	var terminal bool
	if err := s.transactor.WithinTx(ctx, func(txCtx context.Context) error {
		app, err := s.repository.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		terms, err := s.repository.GetTermIDs(txCtx, id)
		if err != nil {
			return err
		}
		replay, err := domain.CheckTermsAcceptance(app.Status, terms, termID)
		if err != nil {
			return err
		}
		terminal = app.Status.Terminal()
		if replay {
			return nil
		}
		if err := s.repository.InsertTermsAcceptance(txCtx, acceptance); err != nil {
			return err
		}
		return s.repository.AdvanceAfterTerms(txCtx, acceptance)
	}); err != nil {
		return fmt.Errorf("accept terms: %w", err)
	}
	if terminal {
		return nil
	}
	// Even exact replay redelivers after the read-only transaction commits.
	// Delivery failure cannot undo the already committed business acceptance.
	if s.signaler == nil {
		return ErrTermsSignalDelivery
	}
	if err := s.signaler.SignalTermsAccepted(ctx, id.String(), termID); err != nil {
		return fmt.Errorf("signal accepted terms: %w", err)
	}
	return nil
}
