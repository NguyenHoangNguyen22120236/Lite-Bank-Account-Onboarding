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

// Exercise the terms gate independently of PR 11's deliberately absent identity
// consumer. Returning here means the committed terms fact was established.
func termsGateWorkflow(ctx temporalworkflow.Context, applicationID string) error {
	return awaitTermsAccepted(ctx, applicationID)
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
	for _, accept := range []bool{false, true} {
		name := "waiting for terms"
		if accept {
			name = "waiting for identity after duplicate terms"
		}
		t.Run(name, func(t *testing.T) {
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			id := uuid.NewString()
			if accept {
				env.RegisterDelayedCallback(func() { env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1")) }, 0)
				env.RegisterDelayedCallback(func() {
					env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
					env.SignalWorkflow("TermsAccepted", termsEvent(t, id, "v1"))
				}, time.Hour)
			}
			env.RegisterDelayedCallback(func() {
				require.False(t, env.IsWorkflowCompleted(), "PR 10 must not complete onboarding")
				env.CancelWorkflow()
			}, 2*time.Hour)
			// No Activities are registered: scheduling business work fails the test.
			env.ExecuteWorkflow(OnboardingWorkflow, id)
			require.True(t, temporal.IsCanceledError(env.GetWorkflowError()))
		})
	}
}
