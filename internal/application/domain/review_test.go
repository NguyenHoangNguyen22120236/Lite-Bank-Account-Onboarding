package domain

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestNewReviewCommandValidatesAndPreservesPayload(t *testing.T) {
	appID, requestID := uuid.New(), uuid.New()
	empty, reason, invalidUTF8, nul := "", "  manual review ✓  ", string([]byte{0xff}), "bad\x00reason"
	for _, tc := range []struct {
		name                     string
		applicationID, requestID string
		decision                 HumanReviewDecision
		reason                   *string
		valid                    bool
	}{
		{"approval without reason", appID.String(), requestID.String(), HumanReviewApproved, nil, true},
		{"rejection without reason", appID.String(), requestID.String(), HumanReviewRejected, nil, true},
		{"present empty", appID.String(), requestID.String(), HumanReviewApproved, &empty, true},
		{"preserved reason and UUID case", strings.ToUpper(appID.String()), strings.ToUpper(requestID.String()), HumanReviewRejected, &reason, true},
		{"malformed application", "bad", requestID.String(), HumanReviewApproved, nil, false},
		{"nil application", uuid.Nil.String(), requestID.String(), HumanReviewApproved, nil, false},
		{"malformed request", appID.String(), "bad", HumanReviewApproved, nil, false},
		{"nil request", appID.String(), uuid.Nil.String(), HumanReviewApproved, nil, false},
		{"pending decision", appID.String(), requestID.String(), "HUMAN_REVIEW_DECISION_PENDING", nil, false},
		{"unknown decision", appID.String(), requestID.String(), "unknown", nil, false},
		{"invalid UTF8", appID.String(), requestID.String(), HumanReviewRejected, &invalidUTF8, false},
		{"NUL reason", appID.String(), requestID.String(), HumanReviewRejected, &nul, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewReviewCommand(tc.applicationID, tc.requestID, tc.decision, tc.reason)
			if !tc.valid {
				require.ErrorIs(t, err, ErrInvalidReview)
				require.Empty(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, ReviewCommand{ApplicationID: appID, ReviewRequestID: requestID, Decision: tc.decision, Reason: tc.reason}, got)
		})
	}
}

func TestSameReviewCommandIncludesEveryPayloadField(t *testing.T) {
	empty, text := "", "reason"
	base := ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: HumanReviewApproved}
	for _, field := range []string{"exact", "application", "request", "decision", "reason presence", "reason content"} {
		t.Run(field, func(t *testing.T) {
			left, right := base, base
			switch field {
			case "application":
				right.ApplicationID = uuid.New()
			case "request":
				right.ReviewRequestID = uuid.New()
			case "decision":
				right.Decision = HumanReviewRejected
			case "reason presence":
				right.Reason = &empty
			case "reason content":
				left.Reason, right.Reason = &empty, &text
			}
			require.Equal(t, field == "exact", SameReviewCommand(left, right))
		})
	}
	copyOfText := text
	base.Reason = &text
	other := base
	other.Reason = &copyOfText
	require.True(t, SameReviewCommand(base, other), "compare reason values, not pointer addresses")
}

func TestApplyReviewSetsAtomicTerminalFields(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.FixedZone("caller", 7*3600))
	for _, decision := range []HumanReviewDecision{HumanReviewApproved, HumanReviewRejected} {
		t.Run(string(decision), func(t *testing.T) {
			app := Application{ApplicationID: uuid.New(), Status: ApplicationStatusPendingHumanReview, CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute)}
			command := ReviewCommand{ApplicationID: app.ApplicationID, ReviewRequestID: uuid.New(), Decision: decision}
			before := app

			next, record, err := ApplyReview(app, command, now)

			require.NoError(t, err)
			require.Equal(t, before, app)
			require.Equal(t, command, record.Command)
			require.NoError(t, ValidateReviewResult(command, record))
			require.Equal(t, now.UTC().Truncate(time.Microsecond), record.ReviewedAt)
			require.Equal(t, record.ReviewedAt, next.UpdatedAt)
			require.Equal(t, &next.UpdatedAt, next.CompletedAt)
			require.Equal(t, app.CreatedAt, next.CreatedAt)
			require.Equal(t, ReviewResult{ApplicationID: app.ApplicationID, DecisionAccepted: true, Status: next.Status}, record.Result)
			if decision == HumanReviewApproved {
				require.Equal(t, ApplicationStatusApproved, next.Status)
				require.Nil(t, next.RejectedAtStep)
			} else {
				require.Equal(t, ApplicationStatusRejected, next.Status)
				require.Equal(t, rejectionStep(RejectedAtStepHumanReview), next.RejectedAtStep)
			}
		})
	}
}

func TestApplyReviewRejectsIneligibleOrInconsistentApplication(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, state := range []string{"verification", "approved", "legacy completed", "completion metadata", "rejection metadata", "wrong application", "zero time"} {
		t.Run(state, func(t *testing.T) {
			app := Application{ApplicationID: uuid.New(), Status: ApplicationStatusPendingHumanReview}
			command := ReviewCommand{ApplicationID: app.ApplicationID, ReviewRequestID: uuid.New(), Decision: HumanReviewApproved}
			at := now
			switch state {
			case "verification":
				app.Status = ApplicationStatusPendingIdentityVerification
			case "approved":
				app.Status = ApplicationStatusApproved
			case "legacy completed":
				app.Status = ApplicationStatusCompleted
			case "completion metadata":
				app.CompletedAt = &now
			case "rejection metadata":
				app.RejectedAtStep = rejectionStep(RejectedAtStepHumanReview)
			case "wrong application":
				command.ApplicationID = uuid.New()
			case "zero time":
				at = time.Time{}
			}
			_, _, err := ApplyReview(app, command, at)
			require.ErrorIs(t, err, ErrInvalidReviewState)
		})
	}
}

func TestReviewOperationsRejectMalformedCommandBeforeUsingState(t *testing.T) {
	_, _, err := ApplyReview(Application{}, ReviewCommand{}, time.Now())
	require.ErrorIs(t, err, ErrInvalidReview)
	require.ErrorIs(t, ValidateReviewResult(ReviewCommand{}, ApplicationReview{}), ErrInvalidReview)
}

func TestValidateReviewResultRequiresOriginalPayloadAndConsistentResult(t *testing.T) {
	command := ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: HumanReviewApproved}
	base := ApplicationReview{Command: command, ReviewedAt: time.Now().UTC(), Result: ReviewResult{ApplicationID: command.ApplicationID, DecisionAccepted: true, Status: ApplicationStatusApproved}}
	for _, mutation := range []string{"exact", "changed payload", "wrong result application", "not accepted", "wrong status", "missing timestamp"} {
		t.Run(mutation, func(t *testing.T) {
			record := base
			want := error(nil)
			switch mutation {
			case "changed payload":
				record.Command.Decision = HumanReviewRejected
				want = ErrConflictingReview
			case "wrong result application":
				record.Result.ApplicationID = uuid.New()
				want = ErrInvalidReviewState
			case "not accepted":
				record.Result.DecisionAccepted = false
				want = ErrInvalidReviewState
			case "wrong status":
				record.Result.Status = ApplicationStatusRejected
				want = ErrInvalidReviewState
			case "missing timestamp":
				record.ReviewedAt = time.Time{}
				want = ErrInvalidReviewState
			}
			require.ErrorIs(t, ValidateReviewResult(command, record), want)
		})
	}
}
