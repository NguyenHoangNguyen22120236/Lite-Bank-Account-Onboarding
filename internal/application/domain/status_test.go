package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rejectionStep(value RejectedAtStep) *RejectedAtStep { return &value }

func TestValidateStatusTransitionMatrix(t *testing.T) {
	statuses := []ApplicationStatus{
		ApplicationStatusPendingTermsAcceptance, ApplicationStatusPendingIdentitySubmission,
		ApplicationStatusPendingIdentityVerification, ApplicationStatusPendingSanctionsScreening,
		ApplicationStatusPendingHumanReview, ApplicationStatusApproved, ApplicationStatusRejected,
		ApplicationStatusCompleted, ApplicationStatusPendingWorkflowStart,
		ApplicationStatusPendingAccountCreation, ApplicationStatusFailedTechnical,
	}
	allowed := map[[2]ApplicationStatus]bool{
		{ApplicationStatusPendingIdentityVerification, ApplicationStatusPendingSanctionsScreening}: true,
		{ApplicationStatusPendingIdentityVerification, ApplicationStatusRejected}:                  true,
		{ApplicationStatusPendingIdentityVerification, ApplicationStatusFailedTechnical}:           true,
		{ApplicationStatusPendingSanctionsScreening, ApplicationStatusApproved}:                    true,
		{ApplicationStatusPendingSanctionsScreening, ApplicationStatusPendingHumanReview}:          true,
		{ApplicationStatusPendingSanctionsScreening, ApplicationStatusFailedTechnical}:             true,
	}
	for _, from := range statuses {
		for _, to := range statuses {
			t.Run(string(from)+"/"+string(to), func(t *testing.T) {
				var step *RejectedAtStep
				if to == ApplicationStatusRejected {
					step = rejectionStep(RejectedAtStepIdentityVerification)
				}
				err := ValidateStatusTransition(from, to, step)
				if allowed[[2]ApplicationStatus{from, to}] {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, ErrInvalidStatusTransition)
				}
			})
		}
	}
}

func TestValidateStatusTransitionFields(t *testing.T) {
	for _, tc := range []struct {
		name             string
		expected, target ApplicationStatus
		step             *RejectedAtStep
	}{
		{"unspecified expected", "", ApplicationStatusPendingSanctionsScreening, nil},
		{"unknown expected", "unknown", ApplicationStatusPendingSanctionsScreening, nil},
		{"unspecified target", ApplicationStatusPendingIdentityVerification, "", nil},
		{"unknown target", ApplicationStatusPendingIdentityVerification, "unknown", nil},
		{"missing rejection step", ApplicationStatusPendingIdentityVerification, ApplicationStatusRejected, nil},
		{"unspecified rejection step", ApplicationStatusPendingIdentityVerification, ApplicationStatusRejected, rejectionStep("")},
		{"unknown rejection step", ApplicationStatusPendingIdentityVerification, ApplicationStatusRejected, rejectionStep("unknown")},
		{"step on nonrejection", ApplicationStatusPendingIdentityVerification, ApplicationStatusPendingSanctionsScreening, rejectionStep(RejectedAtStepIdentityVerification)},
		{"step on technical failure", ApplicationStatusPendingIdentityVerification, ApplicationStatusFailedTechnical, rejectionStep(RejectedAtStepIdentityVerification)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorIs(t, ValidateStatusTransition(tc.expected, tc.target, tc.step), ErrInvalidStatusUpdate)
		})
	}
	// A valid enum with the wrong business meaning is an invalid transition.
	require.ErrorIs(t, ValidateStatusTransition(ApplicationStatusPendingIdentityVerification, ApplicationStatusRejected, rejectionStep(RejectedAtStepHumanReview)), ErrInvalidStatusTransition)
}

func TestApplyStatusTransitionLifecycleAndReplay(t *testing.T) {
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := created.Add(24 * time.Hour).In(time.FixedZone("caller", 7*3600))
	for _, tc := range []struct {
		name             string
		expected, target ApplicationStatus
		step             *RejectedAtStep
	}{
		{"progress", ApplicationStatusPendingIdentityVerification, ApplicationStatusPendingSanctionsScreening, nil},
		{"rejection", ApplicationStatusPendingIdentityVerification, ApplicationStatusRejected, rejectionStep(RejectedAtStepIdentityVerification)},
		{"technical failure", ApplicationStatusPendingSanctionsScreening, ApplicationStatusFailedTechnical, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := Application{ApplicationID: uuid.New(), RequestID: uuid.New(), TemporalWorkflowID: "unchanged", Status: tc.expected, CreatedAt: created, UpdatedAt: created}
			got, replay, err := ApplyStatusTransition(original, tc.expected, tc.target, tc.step, now)
			require.NoError(t, err)
			require.False(t, replay)
			want := original
			want.Status, want.UpdatedAt, want.RejectedAtStep = tc.target, now.UTC(), tc.step
			if tc.target.Terminal() {
				completed := now.UTC()
				want.CompletedAt = &completed
			}
			require.Equal(t, want, got)
			require.Equal(t, tc.expected, original.Status, "domain decision must not mutate input")
			again, replay, err := ApplyStatusTransition(got, tc.expected, tc.target, tc.step, now.Add(time.Hour))
			require.NoError(t, err)
			require.True(t, replay)
			require.Equal(t, got, again, "replay must preserve all fields and timestamps")
		})
	}
}

func TestApplyStatusTransitionApprovalCompletesAndReplaysWithoutWrites(t *testing.T) {
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now := created.Add(time.Hour)
	app := Application{ApplicationID: uuid.New(), Status: ApplicationStatusPendingSanctionsScreening, CreatedAt: created, UpdatedAt: created}

	approved, replay, err := ApplyStatusTransition(app, app.Status, ApplicationStatusApproved, nil, now)

	require.NoError(t, err)
	require.False(t, replay)
	require.Equal(t, ApplicationStatusApproved, approved.Status)
	require.Equal(t, now, approved.UpdatedAt)
	require.NotNil(t, approved.CompletedAt)
	require.Equal(t, approved.UpdatedAt, *approved.CompletedAt)
	require.Nil(t, approved.RejectedAtStep)

	again, replay, err := ApplyStatusTransition(approved, app.Status, ApplicationStatusApproved, nil, now.Add(time.Hour))

	require.NoError(t, err)
	require.True(t, replay)
	require.Equal(t, approved, again)
}

func TestApplyStatusTransitionLegacyApprovalRequiresReconciliation(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	app := Application{Status: ApplicationStatusApproved, CreatedAt: now, UpdatedAt: now}

	_, replay, err := ApplyStatusTransition(app, ApplicationStatusPendingSanctionsScreening, ApplicationStatusApproved, nil, now.Add(time.Hour))

	require.ErrorIs(t, err, ErrInvalidStatusTransition)
	require.False(t, replay)
	require.Nil(t, app.CompletedAt, "ordinary replay must not backfill legacy approval")
}

func TestApplyStatusTransitionRejectsStaleAndInconsistentState(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	base := Application{Status: ApplicationStatusPendingIdentityVerification, CreatedAt: now, UpdatedAt: now}
	for _, tc := range []struct {
		name      string
		current   ApplicationStatus
		completed bool
		step      *RejectedAtStep
	}{
		{"newer status", ApplicationStatusApproved, false, nil},
		{"terminal completed", ApplicationStatusCompleted, true, nil},
		{"terminal rejection", ApplicationStatusRejected, true, rejectionStep(RejectedAtStepIdentityVerification)},
		{"terminal failure", ApplicationStatusFailedTechnical, true, nil},
		{"completion on nonterminal", ApplicationStatusPendingIdentityVerification, true, nil},
		{"rejection metadata on nonterminal", ApplicationStatusPendingIdentityVerification, false, rejectionStep(RejectedAtStepIdentityVerification)},
		{"inconsistent replay", ApplicationStatusPendingSanctionsScreening, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := base
			app.Status, app.RejectedAtStep = tc.current, tc.step
			if tc.completed {
				app.CompletedAt = &now
			}
			before := app
			_, replay, err := ApplyStatusTransition(app, base.Status, ApplicationStatusPendingSanctionsScreening, nil, now.Add(time.Hour))
			require.ErrorIs(t, err, ErrInvalidStatusTransition)
			assert.False(t, replay)
			assert.Equal(t, before, app)
		})
	}
	for _, tc := range []struct {
		name      string
		completed *time.Time
		step      *RejectedAtStep
	}{
		{"missing terminal completion", nil, rejectionStep(RejectedAtStepIdentityVerification)},
		{"missing terminal rejection step", &now, nil},
		{"conflicting rejection step", &now, rejectionStep(RejectedAtStepHumanReview)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := base
			app.Status, app.CompletedAt, app.RejectedAtStep = ApplicationStatusRejected, tc.completed, tc.step
			_, replay, err := ApplyStatusTransition(app, base.Status, ApplicationStatusRejected, rejectionStep(RejectedAtStepIdentityVerification), now.Add(time.Hour))
			require.ErrorIs(t, err, ErrInvalidStatusTransition)
			require.False(t, replay)
		})
	}
	// An already matching target must not turn a forbidden edge into a replay.
	app := base
	app.Status = ApplicationStatusApproved
	_, replay, err := ApplyStatusTransition(app, ApplicationStatusPendingHumanReview, ApplicationStatusApproved, nil, now)
	require.ErrorIs(t, err, ErrInvalidStatusTransition)
	require.False(t, replay)
}
