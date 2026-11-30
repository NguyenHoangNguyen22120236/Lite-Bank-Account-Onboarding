package mock_test

import (
	"context"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/mock"
	"github.com/stretchr/testify/require"
)

func TestSanctionsScreenerMatchesOnlyFixedIDs(t *testing.T) {
	provider := mock.NewSanctionsScreener()
	for _, tt := range []struct {
		name      string
		id        string
		wantClear bool
	}{
		{"citizen one is clear", "000000000001", true},
		{"citizen two is sanctioned", "000000000002", false},
		{"citizen three is clear", "000000000003", true},
		{"citizen four is clear", "000000000004", true},
		{"citizen five is sanctioned", "000000000005", false},
		{"citizen six is clear", "000000000006", true},
		{"seventh fixture is clear", "079123456789", true},
		{"unknown ID is clear", "000000000999", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Deliberately different non-ID values prove matching depends only on ID.
			email := "different@example.invalid"
			identity := domain.Identity{
				IDNumber: tt.id, FullName: " Different Name ",
				DateOfBirth: "1980-01-01", IDExpiryDate: "2050-01-01",
				PhoneNumber: "0911111111", Email: &email,
			}

			clear, err := provider.ScreenSanctions(context.Background(), identity)

			require.NoError(t, err)
			require.Equal(t, tt.wantClear, clear)
		})
	}
}

func TestSanctionsScreenerHonorsContext(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelDeadline := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancelDeadline()
	for _, tt := range []struct {
		name    string
		ctx     context.Context
		wantErr error
	}{
		{"canceled", canceled, context.Canceled},
		{"deadline exceeded", expired, context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider := mock.NewSanctionsScreener()
			identity := domain.Identity{IDNumber: "000000000001"}

			clear, err := provider.ScreenSanctions(tt.ctx, identity)

			require.False(t, clear)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
