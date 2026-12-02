package workflow

import (
	"encoding/json"
	"errors"
	"strings"

	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow/activities"
	"github.com/google/uuid"
	"go.temporal.io/sdk/temporal"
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

// OnboardingWorkflow verifies identity and screens sanctions after customer actions.
// PR 17 supports fresh executions only; PR 16 histories cannot be replayed/reset.
func OnboardingWorkflow(ctx temporalworkflow.Context, applicationID string) error {
	logger := temporalworkflow.GetLogger(ctx)
	review, err := registerReviewUpdate(ctx, applicationID)
	if err != nil {
		return err
	}
	logger.Info("Onboarding workflow started; waiting for terms", "application_id", applicationID)
	if err := awaitTermsAccepted(ctx, applicationID); err != nil {
		return err
	}
	logger.Info("Terms signal consumed; waiting for identity", "application_id", applicationID)
	if err := awaitIdentitySubmitted(ctx, applicationID); err != nil {
		return err
	}
	activityCtx := temporalworkflow.WithActivityOptions(ctx, defaultActivityOptions())
	verified, err := verifyAndPersistIdentity(activityCtx, applicationID)
	if err != nil {
		return err
	}
	if !verified {
		return temporalworkflow.Await(ctx, func() bool { return temporalworkflow.AllHandlersFinished(ctx) })
	}
	clear, err := screenAndPersistSanctions(activityCtx, applicationID)
	if err != nil {
		return err
	}
	if clear {
		logger.Info("Terminal approval persisted", "application_id", applicationID)
		return temporalworkflow.Await(ctx, func() bool { return temporalworkflow.AllHandlersFinished(ctx) })
	}
	logger.Info("Sanctions match persisted; waiting for human review", "application_id", applicationID)
	review.eligible = true
	if err := temporalworkflow.Await(ctx, func() bool { return review.finished }); err != nil {
		return err
	}
	if err := temporalworkflow.Await(ctx, func() bool { return temporalworkflow.AllHandlersFinished(ctx) }); err != nil {
		return err
	}
	return review.failure
}

// Verification and persistence remain separate Activities so a persistence
// retry cannot repeat completed verification.
func verifyAndPersistIdentity(ctx temporalworkflow.Context, applicationID string) (bool, error) {
	temporalworkflow.GetLogger(ctx).Info("Verifying committed identity", "application_id", applicationID)
	var verified bool
	verificationErr := temporalworkflow.ExecuteActivity(ctx, activities.VerifyIdentityName, applicationID).Get(ctx, &verified)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if temporal.IsCanceledError(verificationErr) {
		return false, verificationErr
	}
	command := &pb.UpdateApplicationStatusRequest{
		ApplicationId:  applicationID,
		ExpectedStatus: pb.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION,
		NewStatus:      pb.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING,
	}
	if verificationErr != nil {
		if !processingRetriesExhausted(verificationErr) {
			return false, temporal.NewNonRetryableApplicationError("identity verification requires reconciliation", "VerificationReconciliation", nil)
		}
		// Verification is read-only; no downstream side effect needs reconciliation.
		// Main BE still rejects this write if authoritative state has progressed.
		command.NewStatus = pb.ApplicationStatus_APPLICATION_STATUS_FAILED_TECHNICAL
	} else if !verified {
		command.NewStatus = pb.ApplicationStatus_APPLICATION_STATUS_REJECTED
		command.RejectedAtStep = pb.RejectedAtStep_REJECTED_AT_STEP_IDENTITY_VERIFICATION.Enum()
	}
	if err := persistApplicationStatus(ctx, command); err != nil {
		return false, err
	}
	if verificationErr != nil {
		return false, temporal.NewNonRetryableApplicationError("identity verification retries exhausted; technical failure persisted", "VerificationFailedTechnical", nil)
	}
	return verified, nil
}

// Screening and status persistence are separate so a write retry never rescreens.
func screenAndPersistSanctions(ctx temporalworkflow.Context, applicationID string) (bool, error) {
	var clear bool
	screeningErr := temporalworkflow.ExecuteActivity(ctx, activities.ScreenSanctionsName, applicationID).Get(ctx, &clear)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if temporal.IsCanceledError(screeningErr) {
		return false, screeningErr
	}
	command := &pb.UpdateApplicationStatusRequest{
		ApplicationId:  applicationID,
		ExpectedStatus: pb.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING,
		NewStatus:      pb.ApplicationStatus_APPLICATION_STATUS_APPROVED,
	}
	if screeningErr != nil {
		if !processingRetriesExhausted(screeningErr) {
			return false, temporal.NewNonRetryableApplicationError("sanctions screening requires reconciliation", "SanctionsReconciliation", nil)
		}
		// Screening is read-only. Main BE rejects a stale expected status.
		command.NewStatus = pb.ApplicationStatus_APPLICATION_STATUS_FAILED_TECHNICAL
	} else if !clear {
		command.NewStatus = pb.ApplicationStatus_APPLICATION_STATUS_PENDING_HUMAN_REVIEW
	}
	if err := persistApplicationStatus(ctx, command); err != nil {
		return false, err
	}
	if screeningErr != nil {
		return false, temporal.NewNonRetryableApplicationError("sanctions screening retries exhausted; technical failure persisted", "SanctionsFailedTechnical", nil)
	}
	return clear, nil
}

func persistApplicationStatus(ctx temporalworkflow.Context, command *pb.UpdateApplicationStatusRequest) error {
	persistenceErr := temporalworkflow.ExecuteActivity(ctx, activities.UpdateApplicationStatusName, command).Get(ctx, nil)
	if err := ctx.Err(); err != nil {
		return err
	}
	if temporal.IsCanceledError(persistenceErr) {
		return persistenceErr
	}
	if persistenceErr != nil {
		// The write may have committed. Never switch targets or repeat processing.
		return temporal.NewNonRetryableApplicationError("application status persistence unresolved; reconciliation required", "StatusPersistenceUnresolved", nil)
	}
	return nil
}

func processingRetriesExhausted(err error) bool {
	var timeout *temporal.TimeoutError
	if errors.As(err, &timeout) {
		return true
	}
	var failure *temporal.ApplicationError
	if !errors.As(err, &failure) || failure.NonRetryable() {
		return false
	}
	switch failure.Type() {
	case "RPCUnavailable", "RPCResourceExhausted", "RPCDeadlineExceeded", "RPCInternal", "RPCUnknown":
		return true
	default:
		return false
	}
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
