package domain

import (
	"errors"
	"time"
)

var (
	ErrInvalidStatusUpdate     = errors.New("status update fields are invalid")
	ErrInvalidStatusTransition = errors.New("application status transition is not allowed")
)

// ValidateStatusTransition checks request fields and the generic API's allowed edge.
func ValidateStatusTransition(expected, target ApplicationStatus, step *RejectedAtStep) error {
	if !expected.Valid() || !target.Valid() || (step != nil && !step.Valid()) ||
		(target == ApplicationStatusRejected && step == nil) || (target != ApplicationStatusRejected && step != nil) {
		return ErrInvalidStatusUpdate
	}
	allowed := false
	switch expected {
	case ApplicationStatusPendingIdentityVerification:
		allowed = target == ApplicationStatusPendingSanctionsScreening || target == ApplicationStatusFailedTechnical ||
			(target == ApplicationStatusRejected && *step == RejectedAtStepIdentityVerification)
	case ApplicationStatusPendingSanctionsScreening:
		allowed = target == ApplicationStatusApproved || target == ApplicationStatusPendingHumanReview || target == ApplicationStatusFailedTechnical
	case ApplicationStatusApproved:
		allowed = target == ApplicationStatusPendingAccountCreation
	}
	if !allowed {
		return ErrInvalidStatusTransition
	}
	return nil
}

// ApplyStatusTransition returns the proposed state and whether this is a read-only replay.
// Time is an explicit input; this function performs no I/O.
func ApplyStatusTransition(app Application, expected, target ApplicationStatus, step *RejectedAtStep, now time.Time) (Application, bool, error) {
	if err := ValidateStatusTransition(expected, target, step); err != nil {
		return Application{}, false, err
	}
	if !app.Status.Valid() || app.Status.Terminal() != (app.CompletedAt != nil) ||
		(app.CompletedAt != nil && app.CompletedAt.IsZero()) ||
		(app.Status == ApplicationStatusRejected && (app.RejectedAtStep == nil || !app.RejectedAtStep.Valid())) ||
		(app.Status != ApplicationStatusRejected && app.RejectedAtStep != nil) {
		return Application{}, false, ErrInvalidStatusTransition
	}
	if app.Status == target {
		if step != nil && (app.RejectedAtStep == nil || *app.RejectedAtStep != *step) {
			return Application{}, false, ErrInvalidStatusTransition
		}
		return app, true, nil
	}
	if app.Status != expected || app.Status.Terminal() || now.IsZero() {
		return Application{}, false, ErrInvalidStatusTransition
	}
	app.Status, app.UpdatedAt, app.CompletedAt, app.RejectedAtStep = target, now.UTC(), nil, nil
	if target.Terminal() {
		completed := now.UTC()
		app.CompletedAt = &completed
	}
	if step != nil {
		rejected := *step
		app.RejectedAtStep = &rejected
	}
	return app, false, nil
}
