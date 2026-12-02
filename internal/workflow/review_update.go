package workflow

import (
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow/activities"
	"go.temporal.io/sdk/temporal"
	tw "go.temporal.io/sdk/workflow"
)

// reviewState is durable Workflow state reconstructed by deterministic replay.
type reviewState struct {
	eligible bool
	reserved *domain.ReviewCommand
	finished bool
	record   domain.ApplicationReview
	failure  error
}

func (s *reviewState) validate(applicationID string, command domain.ReviewCommand) error {
	if err := domain.ValidateReviewCommand(command); err != nil {
		return temporal.NewNonRetryableApplicationError("review fields are invalid", "ReviewInvalidInput", nil)
	}
	if command.ApplicationID.String() != applicationID {
		return temporal.NewNonRetryableApplicationError("review application mismatch", "ReviewInvalidInput", nil)
	}
	if s.reserved != nil {
		if !domain.SameReviewCommand(*s.reserved, command) {
			return temporal.NewNonRetryableApplicationError("review conflicts with reserved decision", "ReviewConflict", nil)
		}
		return nil
	}
	if !s.eligible {
		return temporal.NewNonRetryableApplicationError("application is not awaiting review", "ReviewInvalidState", nil)
	}
	return nil
}

func registerReviewUpdate(ctx tw.Context, applicationID string) (*reviewState, error) {
	s := &reviewState{}
	err := tw.SetUpdateHandlerWithOptions(ctx, "ReviewApplication", func(ctx tw.Context, command domain.ReviewCommand) (domain.ReviewResult, error) {
		// Idempotent retry: wait for the in-flight request with the same command to finish.
		if s.reserved != nil {
			if err := tw.Await(ctx, func() bool { return s.finished }); err != nil {
				return domain.ReviewResult{}, err
			}
			return s.record.Result, s.failure
		}

		// Reserve synchronously before yielding on the Activity so subsequent
		// Update validators see the in-flight reservation immediately.
		s.reserved = &command

		activityCtx := tw.WithActivityOptions(ctx, defaultActivityOptions())
		var record domain.ApplicationReview
		err := tw.ExecuteActivity(activityCtx, activities.RecordReviewName, command).Get(activityCtx, &record)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err == nil {
			err = domain.ValidateReviewResult(command, record)
		}
		if err != nil {
			if temporal.IsCanceledError(err) || ctx.Err() != nil {
				s.failure = err
			} else {
				s.failure = temporal.NewNonRetryableApplicationError("review persistence unresolved; reconciliation required", "ReviewPersistenceUnresolved", nil)
			}
		} else {
			s.record = record
			tw.GetLogger(ctx).Info("Review terminal persistence confirmed", "application_id", applicationID, "status", string(record.Result.Status))
		}
		s.finished = true
		return s.record.Result, s.failure
	}, tw.UpdateHandlerOptions{
		Validator: func(command domain.ReviewCommand) error {
			return s.validate(applicationID, command)
		},
	})
	return s, err
}
