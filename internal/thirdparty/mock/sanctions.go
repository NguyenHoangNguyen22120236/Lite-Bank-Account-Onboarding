package mock

import (
	"context"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/domain"
)

// SanctionsScreener checks fixed synthetic IDs without mutable state.
type SanctionsScreener struct{}

func NewSanctionsScreener() *SanctionsScreener {
	return &SanctionsScreener{}
}

func (*SanctionsScreener) ScreenSanctions(ctx context.Context, identity domain.Identity) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	switch identity.IDNumber {
	case "000000000002", "000000000005":
		return false, nil
	default:
		return true, nil
	}
}
