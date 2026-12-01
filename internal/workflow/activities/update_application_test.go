package activities

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

func TestUpdateApplicationStatusActivityForwardsExactCommand(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(map[bool]string{false: "screening", true: "rejection"}[rejected], func(t *testing.T) {
			updater := NewMockStatusUpdater(t)
			ctx := context.Background()
			command := &onboardingv1.UpdateApplicationStatusRequest{ApplicationId: "application",
				ExpectedStatus: onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION,
				NewStatus:      onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING}
			if rejected {
				command.NewStatus = onboardingv1.ApplicationStatus_APPLICATION_STATUS_REJECTED
				command.RejectedAtStep = onboardingv1.RejectedAtStep_REJECTED_AT_STEP_IDENTITY_VERIFICATION.Enum()
			}
			updater.EXPECT().UpdateApplicationStatus(ctx, command).Return(nil).Once()

			err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), updater).UpdateApplicationStatusActivity(ctx, command)

			require.NoError(t, err)
		})
	}
}

func TestUpdateApplicationStatusActivitySanitizesFailures(t *testing.T) {
	for _, tc := range []struct {
		code         connect.Code
		nonRetryable bool
	}{
		{connect.CodeInternal, false},
		{connect.CodeDeadlineExceeded, false},
		{connect.CodeFailedPrecondition, true},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			updater := NewMockStatusUpdater(t)
			updater.EXPECT().UpdateApplicationStatus(mock.Anything, mock.Anything).
				Return(connect.NewError(tc.code, errors.New("synthetic-private-id"))).Once()

			err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), updater).
				UpdateApplicationStatusActivity(context.Background(), &onboardingv1.UpdateApplicationStatusRequest{})

			var appErr *temporal.ApplicationError
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, tc.nonRetryable, appErr.NonRetryable())
			require.NotContains(t, err.Error(), "synthetic-private-id")
			require.Nil(t, errors.Unwrap(appErr))
		})
	}
}

func TestUpdateApplicationStatusActivityPropagatesCancellation(t *testing.T) {
	updater := NewMockStatusUpdater(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updater.EXPECT().UpdateApplicationStatus(ctx, mock.Anything).RunAndReturn(func(context.Context, *onboardingv1.UpdateApplicationStatusRequest) error {
		cancel()
		return context.Canceled
	}).Once()

	err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), updater).
		UpdateApplicationStatusActivity(ctx, &onboardingv1.UpdateApplicationStatusRequest{})

	require.True(t, errors.Is(err, context.Canceled) || temporal.IsCanceledError(err))
}
