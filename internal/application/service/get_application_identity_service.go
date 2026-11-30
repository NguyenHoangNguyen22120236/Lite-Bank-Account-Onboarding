package service

import (
	"context"
	"fmt"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/google/uuid"
)

type GetApplicationIdentityRepository interface {
	GetIdentity(context.Context, uuid.UUID) (*domain.Identity, error)
}

type GetApplicationIdentityService struct {
	repository GetApplicationIdentityRepository
}

func NewGetApplicationIdentityService(repo GetApplicationIdentityRepository) *GetApplicationIdentityService {
	return &GetApplicationIdentityService{repository: repo}
}

func (s *GetApplicationIdentityService) GetApplicationIdentity(ctx context.Context, applicationID string) (*domain.Identity, error) {
	id, err := uuid.Parse(applicationID)
	if err != nil || id == uuid.Nil {
		return nil, ErrInvalidApplicationID
	}
	identity, err := s.repository.GetIdentity(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get application identity: %w", err)
	}
	if identity == nil {
		return nil, repository.ErrNotFound
	}
	return identity, nil
}
