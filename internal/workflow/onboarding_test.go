package workflow

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	temporalworkflow "go.temporal.io/sdk/workflow"
)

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
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("IdentitySubmitted", identityEvent(t, id)) }, time.Hour)
			}
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted(), "onboarding must remain waiting without business Activities")
				env.CancelWorkflow()
			}, 2*time.Hour)
			// No Activities are registered: scheduling business work fails the test.
			env.ExecuteWorkflow(OnboardingWorkflow, id)
			require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
		})
	}
}
