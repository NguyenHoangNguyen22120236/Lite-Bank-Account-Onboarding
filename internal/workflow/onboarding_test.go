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
	enumspb "go.temporal.io/api/enums/v1"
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
		{name: "waiting for human review", termsAccepted: true, identitySubmitted: true},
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
				env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) { return true, nil }, activity.RegisterOptions{Name: "ScreenSanctionsActivity"})
				env.OnActivity("VerifyIdentityActivity", mock.Anything, id).Return(true, nil).Once()
				env.OnActivity("UpdateApplicationStatusActivity", mock.Anything, mock.Anything).Return(nil).Twice()
				env.OnActivity("ScreenSanctionsActivity", mock.Anything, id).Return(false, nil).Once()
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
		{name: "verified completes after sanctions clearance", verified: true, target: screening, verifyCalls: 1, statusCalls: 1, wait: true},
		{name: "business rejection completes", target: rejected, verifyCalls: 1, statusCalls: 1},
		{name: "transient verification recovers", verificationFailures: 2, verificationError: transient, target: rejected, verifyCalls: 3, statusCalls: 1},
		{name: "provider rate limiting recovers", verified: true, verificationFailures: 2, verificationError: temporal.NewApplicationError("provider throttled", "RPCResourceExhausted"), target: screening, verifyCalls: 3, statusCalls: 1, wait: true},
		{name: "provider rate limiting exhausts bounded retries", verificationFailures: 3, verificationError: temporal.NewApplicationError("provider throttled", "RPCResourceExhausted"), target: failed, verifyCalls: 3, statusCalls: 1, wantError: true},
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
			var verificationCalls, statusCalls, screeningCalls, outcomeCalls int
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
				if input.ExpectedStatus == screening {
					outcomeCalls++
					assert.Equal(t, id, input.ApplicationId)
					assert.Equal(t, onboardingv1.ApplicationStatus_APPLICATION_STATUS_APPROVED, input.NewStatus)
					assert.Nil(t, input.RejectedAtStep)
					return nil
				}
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
			env.RegisterActivityWithOptions(func(_ context.Context, input string) (bool, error) {
				screeningCalls++
				assert.Equal(t, id, input)
				assert.True(t, tc.wait, "identity failure or rejection must not screen sanctions")
				assert.Equal(t, tc.statusCalls, statusCalls, "pending sanctions must be confirmed first")
				return true, nil
			}, activity.RegisterOptions{Name: "ScreenSanctionsActivity"})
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
			// Bound any unexpected durable wait.
			env.RegisterDelayedCallback(func() {
				env.CancelWorkflow()
			}, time.Minute)

			env.ExecuteWorkflow(OnboardingWorkflow, id)

			require.Equal(t, tc.verifyCalls, verificationCalls)
			if tc.wait {
				require.Equal(t, 1, screeningCalls)
				require.Equal(t, 1, outcomeCalls)
			} else {
				require.Zero(t, screeningCalls)
				require.Zero(t, outcomeCalls)
			}
			require.Equal(t, tc.statusCalls, statusCalls)
			if tc.wait {
				require.NoError(t, env.GetWorkflowError())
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

func TestOnboardingSanctionsOutcomesAndFailures(t *testing.T) {
	screening := onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING
	approved := onboardingv1.ApplicationStatus_APPLICATION_STATUS_APPROVED
	review := onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_HUMAN_REVIEW
	failed := onboardingv1.ApplicationStatus_APPLICATION_STATUS_FAILED_TECHNICAL
	transient := temporal.NewApplicationError("screening unavailable", "RPCUnavailable")
	conflict := temporal.NewNonRetryableApplicationError("newer state", "RPCFailedPrecondition", nil)
	for _, tc := range []struct {
		name           string
		clear          bool
		screenFailures int
		screenError    error
		statusFailures int
		statusError    error
		target         onboardingv1.ApplicationStatus
		screenCalls    int
		statusCalls    int
		failureType    string
		canceled       bool
	}{
		{name: "clear persists approval and completes", clear: true, target: approved, screenCalls: 1, statusCalls: 1},
		{name: "match persists review and waits", target: review, screenCalls: 1, statusCalls: 1},
		{name: "transient screening recovers", clear: true, screenFailures: 1, screenError: transient, target: approved, screenCalls: 2, statusCalls: 1},
		{name: "provider rate limiting recovers", clear: true, screenFailures: 2, screenError: temporal.NewApplicationError("provider throttled", "RPCResourceExhausted"), target: approved, screenCalls: 3, statusCalls: 1},
		{name: "provider rate limiting exhausts bounded retries", screenFailures: 3, screenError: temporal.NewApplicationError("provider throttled", "RPCResourceExhausted"), target: failed, screenCalls: 3, statusCalls: 1, failureType: "SanctionsFailedTechnical"},
		{name: "screening exhausted persists technical failure", screenFailures: 3, screenError: transient, target: failed, screenCalls: 3, statusCalls: 1, failureType: "SanctionsFailedTechnical"},
		{name: "screening timeout persists technical failure", screenFailures: 3, screenError: temporal.NewTimeoutError(enumspb.TIMEOUT_TYPE_START_TO_CLOSE, nil), target: failed, screenCalls: 3, statusCalls: 1, failureType: "SanctionsFailedTechnical"},
		{name: "nonretryable screening requires reconciliation", screenFailures: 1, screenError: conflict, screenCalls: 1, failureType: "SanctionsReconciliation"},
		{name: "canceled screening does not write", screenFailures: 1, screenError: temporal.NewCanceledError(), screenCalls: 1, canceled: true},
		{name: "lost approval response retries same command", clear: true, statusFailures: 1, statusError: transient, target: approved, screenCalls: 1, statusCalls: 2},
		{name: "lost review response retries same command", statusFailures: 1, statusError: transient, target: review, screenCalls: 1, statusCalls: 2},
		{name: "status exhaustion never switches target", clear: true, statusFailures: 3, statusError: transient, target: approved, screenCalls: 1, statusCalls: 3, failureType: "StatusPersistenceUnresolved"},
		{name: "newer state is preserved", statusFailures: 1, statusError: conflict, target: review, screenCalls: 1, statusCalls: 1, failureType: "StatusPersistenceUnresolved"},
		{name: "technical failure persistence unresolved", screenFailures: 3, screenError: transient, statusFailures: 3, statusError: transient, target: failed, screenCalls: 3, statusCalls: 3, failureType: "StatusPersistenceUnresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.SetTestTimeout(5 * time.Second)
			id := uuid.NewString()
			var verifyCalls, gateCalls, screenCalls, statusCalls int
			env.SetWorkerOptions(worker.Options{Interceptors: []interceptor.WorkerInterceptor{&schedulingObserver{check: func(options temporalworkflow.ActivityOptions) {
				assert.Equal(t, 10*time.Second, options.StartToCloseTimeout)
				assert.Equal(t, 60*time.Second, options.ScheduleToCloseTimeout)
				if assert.NotNil(t, options.RetryPolicy) {
					assert.EqualValues(t, 3, options.RetryPolicy.MaximumAttempts)
					assert.Equal(t, time.Second, options.RetryPolicy.InitialInterval)
					assert.Equal(t, 2.0, options.RetryPolicy.BackoffCoefficient)
					assert.Equal(t, 10*time.Second, options.RetryPolicy.MaximumInterval)
				}
			}}}})
			env.RegisterActivityWithOptions(func(_ context.Context, input string) (bool, error) {
				verifyCalls++
				assert.Equal(t, id, input)
				return true, nil
			}, activity.RegisterOptions{Name: "VerifyIdentityActivity"})
			env.RegisterActivityWithOptions(func(_ context.Context, input string) (bool, error) {
				screenCalls++
				assert.Equal(t, 1, gateCalls, "screen only after confirmed pending-sanctions persistence")
				assert.Equal(t, id, input)
				if screenCalls <= tc.screenFailures {
					return false, tc.screenError
				}
				return tc.clear, nil
			}, activity.RegisterOptions{Name: "ScreenSanctionsActivity"})
			env.RegisterActivityWithOptions(func(_ context.Context, command *onboardingv1.UpdateApplicationStatusRequest) error {
				assert.Equal(t, id, command.ApplicationId)
				assert.Nil(t, command.RejectedAtStep)
				if command.ExpectedStatus == onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION {
					gateCalls++
					assert.Zero(t, screenCalls)
					assert.Equal(t, screening, command.NewStatus)
					return nil
				}
				statusCalls++
				assert.Equal(t, screening, command.ExpectedStatus)
				assert.Equal(t, tc.target, command.NewStatus, "retry the original command; never substitute technical failure")
				if statusCalls <= tc.statusFailures {
					return tc.statusError
				}
				return nil
			}, activity.RegisterOptions{Name: "UpdateApplicationStatusActivity"})
			env.RegisterDelayedCallback(func() {
				env.SignalWorkflow(TermsAccepted, termsEvent(t, id, "v1"))
				env.SignalWorkflow(IdentitySubmitted, identityEvent(t, id))
			}, 0)
			env.RegisterDelayedCallback(func() {
				if tc.failureType == "" && !tc.canceled && !tc.clear {
					require.False(t, env.IsWorkflowCompleted(), "successful processing must wait durably")
				}
				env.CancelWorkflow()
			}, time.Minute)

			env.ExecuteWorkflow(OnboardingWorkflow, id)

			require.Equal(t, 1, verifyCalls)
			require.Equal(t, 1, gateCalls)
			require.Equal(t, tc.screenCalls, screenCalls)
			require.Equal(t, tc.statusCalls, statusCalls)
			if tc.failureType != "" {
				var failure *temporal.ApplicationError
				require.ErrorAs(t, env.GetWorkflowError(), &failure)
				require.Equal(t, tc.failureType, failure.Type())
				require.True(t, failure.NonRetryable())
			} else if tc.clear {
				require.NoError(t, env.GetWorkflowError())
			} else {
				require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
			}
		})
	}
}

func TestOnboardingSanctionsClearanceCompletesAfterPersistence(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	id := uuid.NewString()
	approvalPersisted := false
	env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) {
		return true, nil
	}, activity.RegisterOptions{Name: "VerifyIdentityActivity"})
	env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) {
		return true, nil
	}, activity.RegisterOptions{Name: "ScreenSanctionsActivity"})
	env.RegisterActivityWithOptions(func(_ context.Context, command *onboardingv1.UpdateApplicationStatusRequest) error {
		assert.Equal(t, id, command.ApplicationId)
		if command.ExpectedStatus == onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING {
			assert.Equal(t, onboardingv1.ApplicationStatus_APPLICATION_STATUS_APPROVED, command.NewStatus)
			approvalPersisted = true
		}
		return nil
	}, activity.RegisterOptions{Name: "UpdateApplicationStatusActivity"})
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(TermsAccepted, termsEvent(t, id, "v1"))
		env.SignalWorkflow(IdentitySubmitted, identityEvent(t, id))
	}, 0)
	// Bound PR 16's indefinite wait so Red reports a behavior failure.
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, time.Minute)

	env.ExecuteWorkflow(OnboardingWorkflow, id)

	require.True(t, approvalPersisted)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError(), "confirmed sanctions approval must close successfully")
}

func TestOnboardingCancellationDuringScreeningDoesNotPersistOutcome(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	id := uuid.NewString()
	started, statusCalls := false, 0
	env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) {
		return true, nil
	}, activity.RegisterOptions{Name: "VerifyIdentityActivity"})
	env.RegisterActivityWithOptions(func(_ context.Context, command *onboardingv1.UpdateApplicationStatusRequest) error {
		statusCalls++
		assert.Equal(t, onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION, command.ExpectedStatus)
		assert.Equal(t, onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING, command.NewStatus)
		return nil
	}, activity.RegisterOptions{Name: "UpdateApplicationStatusActivity"})
	env.RegisterActivityWithOptions(func(ctx context.Context, input string) (bool, error) {
		assert.Equal(t, id, input)
		<-ctx.Done()
		return false, ctx.Err()
	}, activity.RegisterOptions{Name: "ScreenSanctionsActivity"})
	env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, _ converter.EncodedValues) {
		if info.ActivityType.Name == "ScreenSanctionsActivity" {
			started = true
			env.CancelWorkflow()
		}
	})
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(TermsAccepted, termsEvent(t, id, "v1"))
		env.SignalWorkflow(IdentitySubmitted, identityEvent(t, id))
	}, 0)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, time.Minute)

	env.ExecuteWorkflow(OnboardingWorkflow, id)

	require.True(t, started, "exercise cancellation of a scheduled screening Activity")
	require.Equal(t, 1, statusCalls, "cancellation must not request a screening outcome or technical failure")
	require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
}
