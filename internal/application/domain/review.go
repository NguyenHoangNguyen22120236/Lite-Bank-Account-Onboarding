package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

type HumanReviewDecision string

const (
	HumanReviewApproved HumanReviewDecision = "HUMAN_REVIEW_DECISION_APPROVED"
	HumanReviewRejected HumanReviewDecision = "HUMAN_REVIEW_DECISION_REJECTED"
)

var (
	ErrInvalidReview      = errors.New("review fields are invalid")
	ErrConflictingReview  = errors.New("review request conflicts with a reserved or recorded decision")
	ErrInvalidReviewState = errors.New("application is not eligible for human review")
)

// ReviewCommand preserves optional reason presence as part of request identity.
type ReviewCommand struct {
	ApplicationID   uuid.UUID
	ReviewRequestID uuid.UUID
	Decision        HumanReviewDecision
	Reason          *string
}

type ReviewResult struct {
	ApplicationID    uuid.UUID
	DecisionAccepted bool
	Status           ApplicationStatus
}

// ApplicationReview is the immutable audit, request identity, and original result.
type ApplicationReview struct {
	Command    ReviewCommand
	ReviewedAt time.Time
	Result     ReviewResult
}

func NewReviewCommand(applicationID, requestID string, decision HumanReviewDecision, reason *string) (ReviewCommand, error) {
	appID, err := uuid.Parse(applicationID)
	if err != nil {
		return ReviewCommand{}, ErrInvalidReview
	}
	reviewID, err := uuid.Parse(requestID)
	if err != nil {
		return ReviewCommand{}, ErrInvalidReview
	}
	command := ReviewCommand{ApplicationID: appID, ReviewRequestID: reviewID, Decision: decision, Reason: reason}
	if err := ValidateReviewCommand(command); err != nil {
		return ReviewCommand{}, err
	}
	return command, nil
}

func ValidateReviewCommand(command ReviewCommand) error {
	if command.ApplicationID == uuid.Nil || command.ReviewRequestID == uuid.Nil ||
		(command.Decision != HumanReviewApproved && command.Decision != HumanReviewRejected) ||
		(command.Reason != nil && (!utf8.ValidString(*command.Reason) || strings.ContainsRune(*command.Reason, '\x00'))) {
		return ErrInvalidReview
	}
	return nil
}

func SameReviewCommand(left, right ReviewCommand) bool {
	return left.ApplicationID == right.ApplicationID && left.ReviewRequestID == right.ReviewRequestID &&
		left.Decision == right.Decision && ((left.Reason == nil && right.Reason == nil) ||
		(left.Reason != nil && right.Reason != nil && *left.Reason == *right.Reason))
}

func ApplyReview(app Application, command ReviewCommand, now time.Time) (Application, ApplicationReview, error) {
	if err := ValidateReviewCommand(command); err != nil {
		return Application{}, ApplicationReview{}, err
	}
	if app.ApplicationID != command.ApplicationID || app.Status != ApplicationStatusPendingHumanReview ||
		app.CompletedAt != nil || app.RejectedAtStep != nil || now.IsZero() {
		return Application{}, ApplicationReview{}, ErrInvalidReviewState
	}
	at := now.UTC().Truncate(time.Microsecond)
	app.Status, app.UpdatedAt, app.CompletedAt = ApplicationStatusApproved, at, &at
	if command.Decision == HumanReviewRejected {
		step := RejectedAtStepHumanReview
		app.Status, app.RejectedAtStep = ApplicationStatusRejected, &step
	}
	record := ApplicationReview{Command: command, ReviewedAt: at,
		Result: ReviewResult{ApplicationID: app.ApplicationID, DecisionAccepted: true, Status: app.Status}}
	return app, record, nil
}

func ValidateReviewResult(command ReviewCommand, record ApplicationReview) error {
	if err := ValidateReviewCommand(command); err != nil {
		return err
	}
	if !SameReviewCommand(command, record.Command) {
		return ErrConflictingReview
	}
	expected := ApplicationStatusApproved
	if command.Decision == HumanReviewRejected {
		expected = ApplicationStatusRejected
	}
	if record.ReviewedAt.IsZero() || record.Result.ApplicationID != command.ApplicationID ||
		!record.Result.DecisionAccepted || record.Result.Status != expected {
		return ErrInvalidReviewState
	}
	return nil
}
