package service

import (
	"context"
	"errors"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/domain"
)

var ErrSanctionsProviderUnavailable = errors.New("sanctions screening provider unavailable")

// SanctionsScreener is the consumer-owned port for a sanctions provider.
type SanctionsScreener interface {
	ScreenSanctions(context.Context, domain.Identity) (bool, error)
}

type ScreenSanctionsService struct {
	provider SanctionsScreener
}

func NewScreenSanctionsService(provider SanctionsScreener) *ScreenSanctionsService {
	return &ScreenSanctionsService{provider: provider}
}

func (s *ScreenSanctionsService) ScreenSanctions(ctx context.Context, identity *domain.Identity) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := domain.ValidateIdentityStructure(identity); err != nil {
		return false, err
	}
	clear, err := s.provider.ScreenSanctions(ctx, *identity)
	if err != nil {
		return false, err
	}
	return clear, nil
}
