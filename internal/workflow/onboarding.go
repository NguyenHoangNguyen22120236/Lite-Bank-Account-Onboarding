package workflow

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	temporalworkflow "go.temporal.io/sdk/workflow"
)

const Name = "OnboardingWorkflow"

const TermsAccepted = "TermsAccepted"
const IdentitySubmitted = "IdentitySubmitted"

// IdentitySubmittedSignal references the single immutable identity by application.
// It carries no identity details, business status, or sensitive identity hash.
type IdentitySubmittedSignal struct {
	ApplicationID string `json:"application_id"`
	EventID       string `json:"event_id"`
	Version       int    `json:"version"`
}

func NewIdentitySubmittedSignal(applicationID string) IdentitySubmittedSignal {
	// Freeze this deterministic JSON tuple and UUIDv5 namespace for v1.
	// A fixed-order slice of strings always marshals successfully.
	//workflowcheck:ignore
	identity, _ := json.Marshal([]string{"lite-bank/onboarding/IdentitySubmitted/v1", applicationID})
	return IdentitySubmittedSignal{
		ApplicationID: applicationID, Version: 1,
		EventID: uuid.NewSHA1(uuid.NameSpaceURL, identity).String(),
	}
}

// TermsAcceptedSignal references the immutable committed acceptance by its
// application/term key. It intentionally carries no business status or PII.
type TermsAcceptedSignal struct {
	ApplicationID string `json:"application_id"`
	EventID       string `json:"event_id"`
	Version       int    `json:"version"`
	TermID        string `json:"term_id"`
}

func NewTermsAcceptedSignal(applicationID, termID string) TermsAcceptedSignal {
	// A slice of strings always marshals successfully. Freeze this encoding and
	// namespace for v1: changing them would change replay/redelivery identity.
	// JSON serialization of this fixed-order string slice is deterministic.
	//workflowcheck:ignore
	identity, _ := json.Marshal([]string{"lite-bank/onboarding/TermsAccepted/v1", applicationID, termID})
	return TermsAcceptedSignal{
		ApplicationID: applicationID, TermID: termID, Version: 1,
		EventID: uuid.NewSHA1(uuid.NameSpaceURL, identity).String(),
	}
}

// OnboardingWorkflow records terms and identity, then waits for future business Activities.
func OnboardingWorkflow(ctx temporalworkflow.Context, applicationID string) error {
	logger := temporalworkflow.GetLogger(ctx)
	logger.Info("Onboarding workflow started; waiting for terms", "application_id", applicationID)
	if err := awaitTermsAccepted(ctx, applicationID); err != nil {
		return err
	}
	logger.Info("Terms signal consumed; waiting for identity", "application_id", applicationID)
	if err := awaitIdentitySubmitted(ctx, applicationID); err != nil {
		return err
	}
	logger.Info("Identity signal consumed; waiting for future processing", "application_id", applicationID)
	return temporalworkflow.Await(ctx, func() bool { return false })
}

func awaitIdentitySubmitted(ctx temporalworkflow.Context, applicationID string) error {
	signals := temporalworkflow.GetSignalChannel(ctx, IdentitySubmitted)
	for {
		var event IdentitySubmittedSignal
		temporalworkflow.NewSelector(ctx).
			AddReceive(signals, func(channel temporalworkflow.ReceiveChannel, _ bool) {
				// ReceiveAsync lets the SDK drop corrupt payloads without blocking
				// inside this callback and preventing cancellation selection.
				channel.ReceiveAsync(&event)
			}).
			AddReceive(ctx.Done(), func(temporalworkflow.ReceiveChannel, bool) {}).
			Select(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if event.ApplicationID == applicationID && event.Version == 1 &&
			event.EventID == NewIdentitySubmittedSignal(applicationID).EventID {
			return nil
		}
	}
}

func awaitTermsAccepted(ctx temporalworkflow.Context, applicationID string) error {
	signals := temporalworkflow.GetSignalChannel(ctx, TermsAccepted)
	for {
		var event TermsAcceptedSignal
		// Receive alone does not unblock on cancellation, so wait for either.
		temporalworkflow.NewSelector(ctx).
			AddReceive(signals, func(channel temporalworkflow.ReceiveChannel, _ bool) {
				channel.Receive(ctx, &event)
			}).
			AddReceive(ctx.Done(), func(temporalworkflow.ReceiveChannel, bool) {}).
			Select(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if event.ApplicationID != applicationID || event.Version != 1 ||
			strings.TrimSpace(event.TermID) == "" || strings.ContainsRune(event.TermID, '\x00') {
			continue
		}
		if event.EventID == NewTermsAcceptedSignal(applicationID, event.TermID).EventID {
			// Later duplicates remain buffered and cannot repeat this completed step.
			return nil
		}
	}
}
