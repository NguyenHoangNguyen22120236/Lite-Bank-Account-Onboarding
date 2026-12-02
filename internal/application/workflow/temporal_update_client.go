package workflow

import (
	"context"
	"errors"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
)

type UpdateClient interface {
	UpdateWorkflow(context.Context, client.UpdateWorkflowOptions) (client.WorkflowUpdateHandle, error)
}

type Updater struct {
	client UpdateClient
}

var _ service.ReviewUpdater = (*Updater)(nil)

func NewUpdater(c UpdateClient) *Updater { return &Updater{client: c} }

func (c *Updater) UpdateReview(ctx context.Context, command domain.ReviewCommand) (domain.ReviewResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	handle, err := c.client.UpdateWorkflow(ctx, client.UpdateWorkflowOptions{
		WorkflowID: command.ApplicationID.String(), UpdateID: command.ReviewRequestID.String(),
		UpdateName: "ReviewApplication", Args: []any{command}, WaitForStage: client.WorkflowUpdateStageCompleted,
	})
	var result domain.ReviewResult
	if err == nil {
		if handle == nil {
			return result, service.ErrReviewUpdate
		}
		err = handle.Get(ctx, &result)
	}
	if err == nil {
		return result, nil
	}
	if ctx.Err() != nil {
		return domain.ReviewResult{}, ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return domain.ReviewResult{}, err
	}
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		switch appErr.Type() {
		case "ReviewConflict":
			return domain.ReviewResult{}, domain.ErrConflictingReview
		case "ReviewInvalidInput":
			return domain.ReviewResult{}, domain.ErrInvalidReview
		case "ReviewInvalidState":
			return domain.ReviewResult{}, domain.ErrInvalidReviewState
		case "ReviewPersistenceUnresolved":
			return domain.ReviewResult{}, service.ErrReviewReconciliation
		}
	}
	var canceled *serviceerror.Canceled
	var deadline *serviceerror.DeadlineExceeded
	var missing *serviceerror.NotFound
	var precondition *serviceerror.FailedPrecondition
	var unavailable *serviceerror.Unavailable
	var exhausted *serviceerror.ResourceExhausted
	var internal *serviceerror.Internal
	switch {
	case errors.As(err, &canceled):
		return domain.ReviewResult{}, context.Canceled
	case errors.As(err, &deadline):
		return domain.ReviewResult{}, context.DeadlineExceeded
	case errors.As(err, &missing), errors.As(err, &precondition):
		return domain.ReviewResult{}, service.ErrReviewReconciliation
	case errors.As(err, &unavailable), errors.As(err, &exhausted), errors.As(err, &internal):
		return domain.ReviewResult{}, service.ErrReviewUnavailable
	default:
		return domain.ReviewResult{}, service.ErrReviewUpdate
	}
}
