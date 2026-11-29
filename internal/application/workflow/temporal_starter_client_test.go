package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
)

func TestStartupOptionsAndDeadline(t *testing.T) {
	for _, earlierDeadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "three second cap", true: "earlier caller deadline"}[earlierDeadline], func(t *testing.T) {
			ctx := context.Background()
			if earlierDeadline {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Second)
				defer cancel()
			}
			id := uuid.NewString()
			before := time.Now()
			c := NewMockClient(t)
			c.EXPECT().ExecuteWorkflow(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				RunAndReturn(func(gotCtx context.Context, options client.StartWorkflowOptions, workflow interface{}, args ...interface{}) (client.WorkflowRun, error) {
					deadline, ok := gotCtx.Deadline()
					require.True(t, ok)
					require.False(t, deadline.After(time.Now().Add(3*time.Second)))
					require.False(t, deadline.Before(before))
					if callerDeadline, ok := ctx.Deadline(); ok {
						require.False(t, deadline.After(callerDeadline))
					}
					require.Equal(t, id, options.ID)
					require.Equal(t, "bank-onboarding", options.TaskQueue)
					require.Equal(t, enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, options.WorkflowIDReusePolicy)
					require.Equal(t, enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, options.WorkflowIDConflictPolicy)
					require.True(t, options.WorkflowExecutionErrorWhenAlreadyStarted)
					require.Nil(t, options.RetryPolicy)
					require.Zero(t, options.WorkflowExecutionTimeout)
					require.Zero(t, options.WorkflowRunTimeout)
					require.Equal(t, "OnboardingWorkflow", workflow)
					require.Len(t, args, 1)
					require.Equal(t, id, args[0])
					return nil, nil
				}).Once()
			got, err := New(c, "bank-onboarding").EnsureStarted(ctx, id, id)
			require.NoError(t, err)
			require.Equal(t, service.WorkflowStartEstablished, got)
		})
	}
}

func TestStartupClosedDuplicateClassification(t *testing.T) {
	for _, tc := range []struct {
		status enumspb.WorkflowExecutionStatus
		want   service.WorkflowStartOutcome
	}{
		{enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING, service.WorkflowStartEstablished},
		{enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, service.WorkflowStartCompleted},
		{enumspb.WORKFLOW_EXECUTION_STATUS_FAILED, service.WorkflowStartClosedUnsuccessfully},
		{enumspb.WORKFLOW_EXECUTION_STATUS_CANCELED, service.WorkflowStartClosedUnsuccessfully},
		{enumspb.WORKFLOW_EXECUTION_STATUS_TERMINATED, service.WorkflowStartClosedUnsuccessfully},
		{enumspb.WORKFLOW_EXECUTION_STATUS_TIMED_OUT, service.WorkflowStartClosedUnsuccessfully},
	} {
		t.Run(tc.status.String(), func(t *testing.T) {
			id := uuid.NewString()
			var startupDeadline time.Time
			c := NewMockClient(t)
			c.EXPECT().ExecuteWorkflow(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, _ client.StartWorkflowOptions, _ interface{}, _ ...interface{}) (client.WorkflowRun, error) {
					startupDeadline, _ = ctx.Deadline()
					return nil, &serviceerror.WorkflowExecutionAlreadyStarted{RunId: "existing-run"}
				}).Once()
			c.EXPECT().DescribeWorkflow(mock.Anything, id, "existing-run").
				RunAndReturn(func(ctx context.Context, workflowID, runID string) (*client.WorkflowExecutionDescription, error) {
					deadline, ok := ctx.Deadline()
					require.True(t, ok)
					require.False(t, deadline.After(startupDeadline))
					require.Equal(t, id, workflowID)
					require.Equal(t, "existing-run", runID)
					return &client.WorkflowExecutionDescription{RawResponse: &workflowservice.DescribeWorkflowExecutionResponse{WorkflowExecutionInfo: &workflowpb.WorkflowExecutionInfo{Status: tc.status}}}, nil
				}).Once()
			got, err := New(c, "bank-onboarding").EnsureStarted(context.Background(), id, id)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestStartupErrorsDoNotRetry(t *testing.T) {
	for _, describeFailure := range []bool{false, true} {
		for _, tc := range []struct {
			name        string
			cause, want error
		}{
			{"unavailable", serviceerror.NewUnavailable("synthetic-sensitive-detail"), service.ErrWorkflowUnavailable},
			{"deadline", context.DeadlineExceeded, context.DeadlineExceeded},
			{"canceled", context.Canceled, context.Canceled},
		} {
			t.Run(tc.name+map[bool]string{false: "/start", true: "/describe"}[describeFailure], func(t *testing.T) {
				id := uuid.NewString()
				c := NewMockClient(t)
				startErr := tc.cause
				if describeFailure {
					startErr = &serviceerror.WorkflowExecutionAlreadyStarted{RunId: "existing-run"}
					c.EXPECT().DescribeWorkflow(mock.Anything, id, "existing-run").Return(nil, tc.cause).Once()
				}
				c.EXPECT().ExecuteWorkflow(mock.Anything, mock.Anything, mock.Anything, []interface{}{id}).Return(nil, startErr).Once()
				_, err := New(c, "bank-onboarding").EnsureStarted(context.Background(), id, id)
				require.ErrorIs(t, err, tc.want)
			})
		}
	}
}
