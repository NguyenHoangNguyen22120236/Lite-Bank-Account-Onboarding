package workflow

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	temporalworkflow "go.temporal.io/sdk/workflow"
)

// The test server omits RetryPolicy from Activity Info. Observe the actual
// scheduling context instead, without changing the workflow's options.
type schedulingObserver struct {
	interceptor.WorkerInterceptorBase
	check func(temporalworkflow.ActivityOptions)
}

func (o *schedulingObserver) InterceptWorkflow(_ temporalworkflow.Context, next interceptor.WorkflowInboundInterceptor) interceptor.WorkflowInboundInterceptor {
	return &schedulingInbound{WorkflowInboundInterceptorBase: interceptor.WorkflowInboundInterceptorBase{Next: next}, check: o.check}
}

type schedulingInbound struct {
	interceptor.WorkflowInboundInterceptorBase
	check func(temporalworkflow.ActivityOptions)
}

func (o *schedulingInbound) Init(next interceptor.WorkflowOutboundInterceptor) error {
	return o.Next.Init(&schedulingOutbound{WorkflowOutboundInterceptorBase: interceptor.WorkflowOutboundInterceptorBase{Next: next}, check: o.check})
}

type schedulingOutbound struct {
	interceptor.WorkflowOutboundInterceptorBase
	check func(temporalworkflow.ActivityOptions)
}

func (o *schedulingOutbound) ExecuteActivity(ctx temporalworkflow.Context, name string, args ...interface{}) temporalworkflow.Future {
	o.check(temporalworkflow.GetActivityOptions(ctx))
	return o.Next.ExecuteActivity(ctx, name, args...)
}

func termsEvent(t *testing.T, id, term string) map[string]interface{} {
	t.Helper()
	identity, err := json.Marshal([]string{"lite-bank/onboarding/TermsAccepted/v1", id, term})
	require.NoError(t, err)
	return map[string]interface{}{
		"application_id": id, "event_id": uuid.NewSHA1(uuid.NameSpaceURL, identity).String(),
		"version": 1, "term_id": term,
	}
}

// Exercise the terms gate independently of later workflow stages.
func termsGateWorkflow(ctx temporalworkflow.Context, applicationID string) error {
	return awaitTermsAccepted(ctx, applicationID)
}

func identityEvent(t *testing.T, id string) map[string]interface{} {
	t.Helper()
	identity, err := json.Marshal([]string{"lite-bank/onboarding/IdentitySubmitted/v1", id})
	require.NoError(t, err)
	return map[string]interface{}{
		"application_id": id, "event_id": uuid.NewSHA1(uuid.NameSpaceURL, identity).String(), "version": 1,
	}
}

// Completion makes consumption observable independently of the production
// workflow's intentional indefinite wait after both customer actions.
func identityGateWorkflow(ctx temporalworkflow.Context, applicationID string) error {
	return awaitIdentitySubmitted(ctx, applicationID)
}

func customerActionsGateWorkflow(ctx temporalworkflow.Context, applicationID string) error {
	if err := awaitTermsAccepted(ctx, applicationID); err != nil {
		return err
	}
	return awaitIdentitySubmitted(ctx, applicationID)
}

func TestIdentityGateEarlyAndDelayedSignal(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Hour} {
		t.Run(delay.String(), func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted())
				env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id))
			}, delay)
			env.ExecuteWorkflow(identityGateWorkflow, id)
			require.True(t, env.IsWorkflowCompleted())
			require.NoError(t, env.GetWorkflowError())
		})
	}
}

func TestIdentityGateIgnoresInvalidSignal(t *testing.T) {
	for _, invalid := range []string{"application", "version", "event ID", "empty", "malformed"} {
		t.Run(invalid, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			event := identityEvent(t, id)
			switch invalid {
			case "application":
				event = identityEvent(t, uuid.NewString())
			case "version":
				event["version"] = 2
			case "event ID":
				event["event_id"] = uuid.NewString()
			case "empty":
				event = map[string]interface{}{}
			case "malformed":
				event["version"] = "not an integer"
			}
			env.RegisterDelayedCallback(func() { env.SignalWorkflow("IdentitySubmitted", event) }, 0)
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted(), "invalid event must not establish the identity fact")
				env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id))
			}, time.Hour)
			env.ExecuteWorkflow(identityGateWorkflow, id)
			require.NoError(t, env.GetWorkflowError())
		})
	}
}

func TestCustomerActionsGateReorderedAndDuplicateSignals(t *testing.T) {
	for _, identityFirst := range []bool{false, true} {
		name := "terms first"
		if identityFirst {
			name = "identity first"
		}
		t.Run(name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			env.RegisterDelayedCallback(func() {
				if identityFirst {
					env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id))
					env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id))
				} else {
					env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
					env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
				}
			}, 0)
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted(), "neither action alone may bypass the other prerequisite")
				if identityFirst {
					env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
				} else {
					env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id))
				}
			}, time.Hour)
			env.ExecuteWorkflow(customerActionsGateWorkflow, id)
			require.NoError(t, env.GetWorkflowError())
		})
	}
}

func TestOnboardingMalformedIdentityDoesNotPreventCancellation(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	id := uuid.NewString()
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
		env.SignalWorkflow("IdentitySubmitted", map[string]interface{}{"version": "invalid"})
	}, 0)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, time.Hour)
	env.ExecuteWorkflow(OnboardingWorkflow, id)
	require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
}

func TestTermsGateEarlyAndDelayedSignal(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Hour} {
		t.Run(delay.String(), func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted())
				env.SignalWorkflow("TermsAccepted", termsEvent(t, id, " V1 "))
			}, delay)
			env.ExecuteWorkflow(termsGateWorkflow, id)
			require.True(t, env.IsWorkflowCompleted())
			require.NoError(t, env.GetWorkflowError())
		})
	}
}

func TestTermsGateIgnoresInvalidSignal(t *testing.T) {
	for _, invalid := range []string{"application", "version", "identity", "blank term", "NUL term"} {
		t.Run(invalid, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			event := termsEvent(t, id, "v1")
			switch invalid {
			case "application":
				event = termsEvent(t, uuid.NewString(), "v1")
			case "version":
				event["version"] = 2
			case "identity":
				event["event_id"] = uuid.NewString()
			case "blank term":
				event = termsEvent(t, id, " \t")
			case "NUL term":
				event = termsEvent(t, id, "v1\x00")
			}
			env.RegisterDelayedCallback(func() { env.SignalWorkflow("TermsAccepted", event) }, 0)
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted(), "invalid event unblocked the terms gate")
				env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
			}, time.Hour)
			env.ExecuteWorkflow(termsGateWorkflow, id)
			require.NoError(t, env.GetWorkflowError())
		})
	}
}

func TestOnboardingRemainsWaitingAndSupportsCancellation(t *testing.T) {
	for _, tc := range []struct {
		name              string
		termsAccepted     bool
		identitySubmitted bool
	}{
		{name: "waiting for terms"},
		{name: "waiting for identity", termsAccepted: true},
		{name: "waiting after identity", termsAccepted: true, identitySubmitted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			if tc.termsAccepted {
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1")) }, 0)
			}
			if tc.identitySubmitted {
				env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) { return true, nil }, activity.RegisterOptions{Name: "VerifyIdentityActivity"})
				env.RegisterActivityWithOptions(func(context.Context, *onboardingv1.UpdateApplicationStatusRequest) error { return nil }, activity.RegisterOptions{Name: "UpdateApplicationStatusActivity"})
				env.OnActivity("VerifyIdentityActivity", mock.Anything, id).Return(true, nil).Once()
				env.OnActivity("UpdateApplicationStatusActivity", mock.Anything, mock.Anything).Return(nil).Once()
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id)) }, time.Hour)
			}
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted(), "onboarding must wait for the next processing stage")
				env.CancelWorkflow()
			}, 2*time.Hour)
			// Before identity, no business Activities are registered or expected.
			env.ExecuteWorkflow(OnboardingWorkflow, id)
			require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
			env.AssertExpectations(t)
		})
	}
}

func TestOnboardingIdentityOutcomesAndRetries(t *testing.T) {
	verification := onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION
	screening := onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING
	rejected := onboardingv1.ApplicationStatus_APPLICATION_STATUS_REJECTED
	failed := onboardingv1.ApplicationStatus_APPLICATION_STATUS_FAILED_TECHNICAL
	transient := temporal.NewApplicationError("verification unavailable", "RPCUnavailable")
	conflict := temporal.NewNonRetryableApplicationError("status conflict", "RPCFailedPrecondition", nil)
	for _, tc := range []struct {
		name                 string
		verified             bool
		verificationFailures int
		verificationError    error
		statusFailures       int
		statusError          error
		target               onboardingv1.ApplicationStatus
		verifyCalls          int
		statusCalls          int
		wait                 bool
		wantError            bool
	}{
		{name: "verified waits after persistence", verified: true, target: screening, verifyCalls: 1, statusCalls: 1, wait: true},
		{name: "business rejection completes", target: rejected, verifyCalls: 1, statusCalls: 1},
		{name: "transient verification recovers", verificationFailures: 2, verificationError: transient, target: rejected, verifyCalls: 3, statusCalls: 1},
		{name: "verification exhausted persists technical failure", verificationFailures: 3, verificationError: transient, target: failed, verifyCalls: 3, statusCalls: 1, wantError: true},
		{name: "missing identity requires reconciliation", verificationFailures: 1, verificationError: temporal.NewNonRetryableApplicationError("identity absent", "RPCNotFound", nil), verifyCalls: 1, wantError: true},
		{name: "canceled verification does not terminalize", verificationFailures: 1, verificationError: temporal.NewCanceledError(), verifyCalls: 1, wantError: true},
		{name: "lost rejection response retries same command", statusFailures: 1, statusError: temporal.NewApplicationError("deadline", "RPCDeadlineExceeded"), target: rejected, verifyCalls: 1, statusCalls: 2},
		{name: "lost screening response retries same command", verified: true, statusFailures: 1, statusError: temporal.NewApplicationError("deadline", "RPCDeadlineExceeded"), target: screening, verifyCalls: 1, statusCalls: 2, wait: true},
		{name: "status exhausted never falls back to terminal write", statusFailures: 3, statusError: transient, target: rejected, verifyCalls: 1, statusCalls: 3, wantError: true},
		{name: "newer status conflicts without overwrite", verified: true, statusFailures: 1, statusError: conflict, target: screening, verifyCalls: 1, statusCalls: 1, wantError: true},
		{name: "technical failure persistence remains unresolved", verificationFailures: 3, verificationError: transient, statusFailures: 3, statusError: transient, target: failed, verifyCalls: 3, statusCalls: 3, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.SetTestTimeout(5 * time.Second)
			id := uuid.NewString()
			var verificationCalls, statusCalls int
			var verificationTimes, statusTimes []time.Time
			checkPolicy := func(info temporalworkflow.ActivityOptions) {
				assert.Equal(t, 10*time.Second, info.StartToCloseTimeout)
				assert.Equal(t, 60*time.Second, info.ScheduleToCloseTimeout)
				if assert.NotNil(t, info.RetryPolicy) {
					assert.Equal(t, time.Second, info.RetryPolicy.InitialInterval)
					assert.Equal(t, 2.0, info.RetryPolicy.BackoffCoefficient)
					assert.Equal(t, 10*time.Second, info.RetryPolicy.MaximumInterval)
					assert.EqualValues(t, 3, info.RetryPolicy.MaximumAttempts)
				}
			}
			env.SetWorkerOptions(worker.Options{Interceptors: []interceptor.WorkerInterceptor{&schedulingObserver{check: checkPolicy}}})
			env.RegisterActivityWithOptions(func(ctx context.Context, input string) (bool, error) {
				assert.Equal(t, id, input)
				verificationCalls++
				verificationTimes = append(verificationTimes, env.Now())
				if verificationCalls <= tc.verificationFailures {
					return false, tc.verificationError
				}
				return tc.verified, nil
			}, activity.RegisterOptions{Name: "VerifyIdentityActivity"})
			env.RegisterActivityWithOptions(func(ctx context.Context, input *onboardingv1.UpdateApplicationStatusRequest) error {
				statusCalls++
				statusTimes = append(statusTimes, env.Now())
				assert.Equal(t, id, input.ApplicationId)
				assert.Equal(t, verification, input.ExpectedStatus)
				assert.Equal(t, tc.target, input.NewStatus, "every persistence attempt must use the original target")
				if tc.target == rejected {
					if assert.NotNil(t, input.RejectedAtStep) {
						assert.Equal(t, onboardingv1.RejectedAtStep_REJECTED_AT_STEP_IDENTITY_VERIFICATION, *input.RejectedAtStep)
					}
				} else {
					assert.Nil(t, input.RejectedAtStep)
				}
				if statusCalls <= tc.statusFailures {
					return tc.statusError
				}
				return nil
			}, activity.RegisterOptions{Name: "UpdateApplicationStatusActivity"})
			// Early identity and duplicates must not bypass terms or repeat processing.
			env.RegisterDelayedCallback(func() {
				env.SignalWorkflow(IdentitySubmitted, identityEvent(t, id))
				env.SignalWorkflow(IdentitySubmitted, identityEvent(t, id))
			}, 0)
			env.RegisterDelayedCallback(func() {
				require.Zero(t, verificationCalls)
				require.Zero(t, statusCalls)
				env.SignalWorkflow(TermsAccepted, termsEvent(t, id, "v1"))
				env.SignalWorkflow(TermsAccepted, termsEvent(t, id, "v1"))
			}, time.Second)
			// Also bounds the legacy implementation's intentional wait during Red.
			env.RegisterDelayedCallback(func() {
				if tc.wait {
					require.False(t, env.IsWorkflowCompleted())
				}
				env.CancelWorkflow()
			}, time.Minute)

			env.ExecuteWorkflow(OnboardingWorkflow, id)

			require.Equal(t, tc.verifyCalls, verificationCalls)
			require.Equal(t, tc.statusCalls, statusCalls)
			if tc.wait {
				require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
			} else if tc.wantError {
				require.Error(t, env.GetWorkflowError())
				if !temporal.IsCanceledError(tc.verificationError) {
					require.False(t, temporal.IsCanceledError(env.GetWorkflowError()), "failure must be observable before test cancellation")
				}
			} else {
				require.NoError(t, env.GetWorkflowError())
			}
			for _, attempts := range [][]time.Time{verificationTimes, statusTimes} {
				if len(attempts) > 1 {
					require.InDelta(t, 1.0, attempts[1].Sub(attempts[0]).Seconds(), 0.1)
				}
				if len(attempts) > 2 {
					require.InDelta(t, 2.0, attempts[2].Sub(attempts[1]).Seconds(), 0.1)
				}
			}
		})
	}
}

func TestOnboardingCancellationDuringVerification(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	id := uuid.NewString()
	started := false
	env.RegisterActivityWithOptions(func(ctx context.Context, _ string) (bool, error) {
		<-ctx.Done()
		return false, ctx.Err()
	}, activity.RegisterOptions{Name: "VerifyIdentityActivity"})
	env.SetOnActivityStartedListener(func(_ *activity.Info, _ context.Context, _ converter.EncodedValues) {
		started = true
		env.CancelWorkflow()
	})
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(TermsAccepted, termsEvent(t, id, "v1"))
		env.SignalWorkflow(IdentitySubmitted, identityEvent(t, id))
	}, 0)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, time.Minute)

	env.ExecuteWorkflow(OnboardingWorkflow, id)

	require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
	require.True(t, started, "cancellation must exercise an executing Activity")
}
