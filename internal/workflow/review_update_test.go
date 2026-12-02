package workflow

import (
	"context"
	"testing"
	"time"

	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow/activities"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	temporalworkflow "go.temporal.io/sdk/workflow"
)

func reviewWorkflowEnvironment(t *testing.T) (*testsuite.TestWorkflowEnvironment, domain.ReviewCommand, domain.ApplicationReview) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}
	record := domain.ApplicationReview{Command: command, ReviewedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Result: domain.ReviewResult{ApplicationID: command.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}}
	env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) { return true, nil }, activity.RegisterOptions{Name: activities.VerifyIdentityName})
	env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) { return false, nil }, activity.RegisterOptions{Name: activities.ScreenSanctionsName})
	env.RegisterActivityWithOptions(func(_ context.Context, input *pb.UpdateApplicationStatusRequest) error {
		require.NotEqual(t, pb.ApplicationStatus_APPLICATION_STATUS_FAILED_TECHNICAL, input.NewStatus, "review uncertainty must not become technical failure")
		return nil
	}, activity.RegisterOptions{Name: activities.UpdateApplicationStatusName})
	env.RegisterActivityWithOptions(func(context.Context, domain.ReviewCommand) (domain.ApplicationReview, error) {
		return record, nil
	}, activity.RegisterOptions{Name: activities.RecordReviewName})
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(TermsAccepted, termsEvent(t, command.ApplicationID.String(), "v1"))
		env.SignalWorkflow(IdentitySubmitted, identityEvent(t, command.ApplicationID.String()))
	}, time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, time.Minute)
	return env, command, record
}

func TestReviewUpdateCompletesBothHumanDecisionsAfterPersistence(t *testing.T) {
	for _, decision := range []domain.HumanReviewDecision{domain.HumanReviewApproved, domain.HumanReviewRejected} {
		t.Run(string(decision), func(t *testing.T) {
			env, command, record := reviewWorkflowEnvironment(t)
			command.Decision, record.Command.Decision = decision, decision
			if decision == domain.HumanReviewRejected {
				record.Result.Status = domain.ApplicationStatusRejected
			}
			accepted, completed := false, false
			env.OnActivity(activities.RecordReviewName, mock.Anything, command).After(5*time.Second).Return(record, nil).Once()
			env.RegisterDelayedCallback(func() {
				env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
					OnAccept: func() { accepted = true },
					OnReject: func(err error) { t.Errorf("eligible review rejected: %v", err) },
					OnComplete: func(value any, err error) {
						require.NoError(t, err)
						require.Equal(t, record.Result, value)
						completed = true
					},
				}, command)
			}, 2*time.Second)
			env.RegisterDelayedCallback(func() {
				require.True(t, accepted)
				require.False(t, completed, "acceptance alone is not durable confirmation")
				require.False(t, env.IsWorkflowCompleted(), "closure must not interrupt an accepted handler")
			}, 3*time.Second)

			env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

			require.True(t, completed)
			require.NoError(t, env.GetWorkflowError())
			env.AssertExpectations(t)
		})
	}
}

func TestReviewUpdateRejectsEarlyInputWithoutReservingDecision(t *testing.T) {
	env, command, record := reviewWorkflowEnvironment(t)
	earlyRejected, completed := false, false
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnReject:   func(err error) { require.Error(t, err); earlyRejected = true },
			OnAccept:   func() { t.Error("early review must not be accepted") },
			OnComplete: func(any, error) { t.Error("early review must be rejected before execution") },
		}, command)
	}, 0)
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).Return(record, nil).Once()
	env.RegisterDelayedCallback(func() {
		// SDK v1.51's suite retains rejected IDs without completing them. Use a
		// fresh delivery ID to exercise retry of the identical business command.
		// Actual same-ID server deduplication is covered by the live test.
		env.UpdateWorkflow("ReviewApplication", "retry-delivery", &testsuite.TestUpdateCallback{
			OnReject:   func(err error) { t.Errorf("retry after phase became eligible was rejected: %v", err) },
			OnComplete: func(_ any, err error) { require.NoError(t, err); completed = true },
		}, command)
	}, 2*time.Second)

	env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

	require.True(t, earlyRejected)
	require.True(t, completed)
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestReviewUpdateReservationRejectsCompetingBankersDuringPersistence(t *testing.T) {
	env, command, record := reviewWorkflowEnvironment(t)
	competing := command
	competing.ReviewRequestID, competing.Decision = uuid.New(), domain.HumanReviewRejected
	completed, rejected := 0, false
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).After(5*time.Second).Return(record, nil).Once()
	callback := func() *testsuite.TestUpdateCallback {
		return &testsuite.TestUpdateCallback{
			OnReject: func(err error) { t.Errorf("winning request rejected: %v", err) },
			OnComplete: func(value any, err error) {
				require.NoError(t, err)
				require.Equal(t, record.Result, value)
				completed++
			},
		}
	}
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), callback(), command)
	}, 2*time.Second)
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", competing.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnReject:   func(err error) { require.Error(t, err); rejected = true },
			OnComplete: func(_ any, err error) { require.Error(t, err); rejected = true },
		}, competing)
		// Bypass the suite's transport deduplication so this delivery exercises
		// the handler's own shared-reservation branch with the same request ID.
		env.UpdateWorkflow("ReviewApplication", "duplicate-delivery", callback(), command)
	}, 3*time.Second)

	env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

	require.True(t, rejected)
	require.Equal(t, 2, completed, "exact duplicate shares the winning result")
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestReviewUpdatePersistenceExhaustionNeverReleasesReservation(t *testing.T) {
	env, command, _ := reviewWorkflowEnvironment(t)
	completed, competingRejected := false, false
	env.SetWorkerOptions(worker.Options{Interceptors: []interceptor.WorkerInterceptor{&schedulingObserver{check: func(options temporalworkflow.ActivityOptions) {
		require.Equal(t, 10*time.Second, options.StartToCloseTimeout)
		require.Equal(t, 60*time.Second, options.ScheduleToCloseTimeout)
		require.NotNil(t, options.RetryPolicy)
		require.EqualValues(t, 3, options.RetryPolicy.MaximumAttempts)
		require.Equal(t, time.Second, options.RetryPolicy.InitialInterval)
		require.Equal(t, 2.0, options.RetryPolicy.BackoffCoefficient)
		require.Equal(t, 10*time.Second, options.RetryPolicy.MaximumInterval)
	}}}})
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).
		Return(domain.ApplicationReview{}, temporal.NewApplicationError("persistence response lost", "RPCDeadlineExceeded")).Times(3)
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnReject: func(err error) { t.Errorf("eligible review rejected: %v", err) },
			OnComplete: func(value any, err error) {
				require.Error(t, err)
				require.Empty(t, value)
				completed = true
			},
		}, command)
	}, 2*time.Second)
	env.RegisterDelayedCallback(func() {
		competing := command
		competing.ReviewRequestID, competing.Decision = uuid.New(), domain.HumanReviewRejected
		env.UpdateWorkflow("ReviewApplication", competing.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnReject:   func(err error) { require.Error(t, err); competingRejected = true },
			OnComplete: func(_ any, err error) { require.Error(t, err); competingRejected = true },
		}, competing)
	}, 2500*time.Millisecond)

	env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

	require.True(t, completed, "accepted handler must finish before controlled Workflow failure")
	require.True(t, competingRejected, "uncertain persistence must not release the winning reservation")
	var failure *temporal.ApplicationError
	require.ErrorAs(t, env.GetWorkflowError(), &failure)
	require.Equal(t, "ReviewPersistenceUnresolved", failure.Type())
	require.True(t, failure.NonRetryable())
	env.AssertExpectations(t)
}

func TestReviewUpdateRetriesTheIdenticalPersistenceCommand(t *testing.T) {
	env, command, record := reviewWorkflowEnvironment(t)
	completed := false
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).
		Return(domain.ApplicationReview{}, temporal.NewApplicationError("response lost", "RPCDeadlineExceeded")).Once()
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).Return(record, nil).Once()
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnReject: func(err error) { t.Errorf("eligible review rejected: %v", err) },
			OnComplete: func(value any, err error) {
				require.NoError(t, err)
				require.Equal(t, record.Result, value)
				completed = true
			},
		}, command)
	}, 2*time.Second)

	env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

	require.True(t, completed)
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

func TestReviewUpdateCancellationDoesNotClassifyBusinessOutcome(t *testing.T) {
	env, command, record := reviewWorkflowEnvironment(t)
	accepted := false
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).After(time.Hour).Return(record, nil).Once()
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnAccept:   func() { accepted = true },
			OnReject:   func(err error) { t.Errorf("eligible review rejected: %v", err) },
			OnComplete: func(_ any, err error) { require.Error(t, err, "canceled persistence must not confirm a decision") },
		}, command)
	}, 2*time.Second)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 3*time.Second)

	env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

	require.True(t, accepted)
	require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
	env.AssertExpectations(t)
}

func TestReviewUpdateRejectsInconsistentPersistenceAcknowledgment(t *testing.T) {
	env, command, record := reviewWorkflowEnvironment(t)
	record.Command.Reason = new("different payload")
	completed := false
	env.OnActivity(activities.RecordReviewName, mock.Anything, command).Return(record, nil).Once()
	env.RegisterDelayedCallback(func() {
		env.UpdateWorkflow("ReviewApplication", command.ReviewRequestID.String(), &testsuite.TestUpdateCallback{
			OnReject: func(err error) { t.Errorf("eligible review rejected: %v", err) },
			OnComplete: func(value any, err error) {
				require.Error(t, err, "a successful Activity with the wrong durable payload is not confirmation")
				require.Empty(t, value)
				completed = true
			},
		}, command)
	}, 2*time.Second)

	env.ExecuteWorkflow(OnboardingWorkflow, command.ApplicationID.String())

	require.True(t, completed)
	var failure *temporal.ApplicationError
	require.ErrorAs(t, env.GetWorkflowError(), &failure)
	require.Equal(t, "ReviewPersistenceUnresolved", failure.Type())
	env.AssertExpectations(t)
}
