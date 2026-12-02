package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
)

func TestUpdaterUsesStableIdentityAndWaitsForCompletedResult(t *testing.T) {
	command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}
	want := domain.ReviewResult{ApplicationID: command.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}
	sdk, handle := NewMockUpdateClient(t), NewMockWorkflowUpdateHandle(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	sdk.EXPECT().UpdateWorkflow(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, options client.UpdateWorkflowOptions) (client.WorkflowUpdateHandle, error) {
		actualDeadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.Equal(t, deadline, actualDeadline, "preserve earlier caller deadline")
		require.Equal(t, command.ApplicationID.String(), options.WorkflowID)
		require.Empty(t, options.RunID)
		require.Equal(t, command.ReviewRequestID.String(), options.UpdateID)
		require.Equal(t, "ReviewApplication", options.UpdateName)
		require.Equal(t, client.WorkflowUpdateStageCompleted, options.WaitForStage)
		require.Equal(t, []any{command}, options.Args)
		return handle, nil
	}).Once()
	handle.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, result any) error {
		*result.(*domain.ReviewResult) = want
		return nil
	}).Once()

	got, err := NewUpdater(sdk).UpdateReview(ctx, command)

	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestUpdaterMapsDeliveryAndHandlerFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		failure   error
		completed bool
		want      error
	}{
		{"unavailable", &serviceerror.Unavailable{Message: "private reason"}, false, service.ErrReviewUnavailable},
		{"missing workflow", &serviceerror.NotFound{Message: "private reason"}, false, service.ErrReviewReconciliation},
		{"deadline", context.DeadlineExceeded, false, context.DeadlineExceeded},
		{"canceled", context.Canceled, false, context.Canceled},
		{"conflict", temporal.NewNonRetryableApplicationError("private reason", "ReviewConflict", nil), true, domain.ErrConflictingReview},
		{"invalid phase", temporal.NewNonRetryableApplicationError("private reason", "ReviewInvalidState", nil), true, domain.ErrInvalidReviewState},
		{"unresolved", temporal.NewNonRetryableApplicationError("private reason", "ReviewPersistenceUnresolved", nil), true, service.ErrReviewReconciliation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}
			sdk := NewMockUpdateClient(t)
			if tc.completed {
				handle := NewMockWorkflowUpdateHandle(t)
				sdk.EXPECT().UpdateWorkflow(mock.Anything, mock.Anything).Return(handle, nil).Once()
				handle.EXPECT().Get(mock.Anything, mock.Anything).Return(tc.failure).Once()
			} else {
				sdk.EXPECT().UpdateWorkflow(mock.Anything, mock.Anything).Return(nil, tc.failure).Once()
			}

			got, err := NewUpdater(sdk).UpdateReview(context.Background(), command)

			require.ErrorIs(t, err, tc.want)
			require.Empty(t, got)
			require.NotContains(t, err.Error(), "private reason")
		})
	}
}
