package service

import (
	"context"
	"fmt"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/google/uuid"
)

// UpdateApplicationStatusRepository is the persistence subset consumed by this use case.
type UpdateApplicationStatusRepository interface {
	GetByIDForUpdate(context.Context, uuid.UUID) (domain.Application, error)
	UpdateStatus(context.Context, domain.Application, domain.ApplicationStatus) (domain.Application, error)
}

type UpdateApplicationStatusService struct {
	transactor Transactor
	repository UpdateApplicationStatusRepository
}

func NewUpdateApplicationStatusService(tx Transactor, repo UpdateApplicationStatusRepository) *UpdateApplicationStatusService {
	return &UpdateApplicationStatusService{transactor: tx, repository: repo}
}

func (s *UpdateApplicationStatusService) UpdateApplicationStatus(ctx context.Context, applicationID string, expected, target domain.ApplicationStatus, step *domain.RejectedAtStep) (domain.Application, error) {
	id, err := uuid.Parse(applicationID)
	if err != nil || id == uuid.Nil {
		return domain.Application{}, ErrInvalidApplicationID
	}
	if err := domain.ValidateStatusTransition(expected, target, step); err != nil {
		return domain.Application{}, err
	}
	var app domain.Application
	err = s.transactor.WithinTx(ctx, func(txCtx context.Context) error {
		locked, err := s.repository.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		next, replay, err := domain.ApplyStatusTransition(locked, expected, target, step, time.Now().UTC())
		if err != nil {
			return err
		}
		if replay {
			app = locked
			return nil
		}
		app, err = s.repository.UpdateStatus(txCtx, next, expected)
		return err
	})
	if err != nil {
		return domain.Application{}, fmt.Errorf("update application status: %w", err)
	}
	return app, nil
}
