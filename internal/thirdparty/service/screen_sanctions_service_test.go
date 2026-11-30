package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/service"
	"github.com/stretchr/testify/require"
)

func TestScreenSanctionsSkipsProvider(t *testing.T) {
	malformed := validIdentity()
	malformed.IDNumber = "bad"
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelDeadline := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancelDeadline()
	identity := validIdentity()

	for _, tt := range []struct {
		name     string
		ctx      context.Context
		identity *domain.Identity
		wantErr  error
	}{
		{"missing identity", context.Background(), nil, domain.ErrInvalidIdentity},
		{"malformed identity", context.Background(), &malformed, domain.ErrInvalidIdentity},
		{"canceled context", canceled, &identity, context.Canceled},
		{"expired deadline", expired, &identity, context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider := NewMockSanctionsScreener(t)
			sut := service.NewScreenSanctionsService(provider)

			clear, err := sut.ScreenSanctions(tt.ctx, tt.identity)

			require.False(t, clear)
			require.ErrorIs(t, err, tt.wantErr)
			provider.AssertNotCalled(t, "ScreenSanctions")
		})
	}
}

func TestScreenSanctionsProviderOutcomes(t *testing.T) {
	for _, tt := range []struct {
		name          string
		providerClear bool
		providerErr   error
		wantClear     bool
	}{
		{"clear", true, nil, true},
		{"sanctions match is successful", false, nil, false},
		{"unavailable overrides clear", true, fmt.Errorf("wrapped: %w", service.ErrSanctionsProviderUnavailable), false},
		{"canceled overrides clear", true, fmt.Errorf("wrapped: %w", context.Canceled), false},
		{"deadline overrides clear", true, fmt.Errorf("wrapped: %w", context.DeadlineExceeded), false},
		{"unexpected error overrides clear", true, errors.New("provider failure"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			identity := validIdentity()
			identity.FullName = " Mock Citizen "
			email := ""
			identity.Email = &email
			type contextKey struct{}
			ctx := context.WithValue(context.Background(), contextKey{}, "caller")
			provider := NewMockSanctionsScreener(t)
			provider.On("ScreenSanctions", ctx, identity).
				Return(tt.providerClear, tt.providerErr).Once()
			sut := service.NewScreenSanctionsService(provider)

			clear, err := sut.ScreenSanctions(ctx, &identity)

			require.Equal(t, tt.wantClear, clear)
			if tt.providerErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.providerErr)
			}
		})
	}
}
