package workflow

import (
	"context"
	"errors"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	workflowdefinition "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow"
	"go.temporal.io/api/serviceerror"
)

// SignalClient is the SDK subset needed for direct post-commit delivery.
type SignalClient interface {
	SignalWorkflow(context.Context, string, string, string, interface{}) error
}

type Signaler struct {
	client SignalClient
}

var _ service.TermsAcceptedSignaler = (*Signaler)(nil)

func NewSignaler(c SignalClient) *Signaler { return &Signaler{client: c} }

func (s *Signaler) SignalTermsAccepted(ctx context.Context, applicationID, termID string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	event := workflowdefinition.NewTermsAcceptedSignal(applicationID, termID)
	err := s.client.SignalWorkflow(ctx, applicationID, "", workflowdefinition.TermsAccepted, event)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var canceled *serviceerror.Canceled
	var deadline *serviceerror.DeadlineExceeded
	var unavailable *serviceerror.Unavailable
	var internal *serviceerror.Internal
	var exhausted *serviceerror.ResourceExhausted
	var notFound *serviceerror.NotFound
	var precondition *serviceerror.FailedPrecondition
	switch {
	case errors.As(err, &canceled):
		return context.Canceled
	case errors.As(err, &deadline):
		return context.DeadlineExceeded
	case errors.As(err, &notFound), errors.As(err, &precondition):
		return service.ErrTermsSignalReconciliation
	case errors.As(err, &unavailable), errors.As(err, &internal), errors.As(err, &exhausted):
		return service.ErrTermsSignalUnavailable
	default:
		return service.ErrTermsSignalDelivery
	}
}
