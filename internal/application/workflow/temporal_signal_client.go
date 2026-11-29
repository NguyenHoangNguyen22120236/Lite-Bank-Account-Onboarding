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
var _ service.IdentitySubmittedSignaler = (*Signaler)(nil)

func NewSignaler(c SignalClient) *Signaler { return &Signaler{client: c} }

func (s *Signaler) SignalTermsAccepted(ctx context.Context, applicationID, termID string) error {
	return s.signal(ctx, applicationID, workflowdefinition.TermsAccepted,
		workflowdefinition.NewTermsAcceptedSignal(applicationID, termID),
		service.ErrTermsSignalUnavailable, service.ErrTermsSignalReconciliation, service.ErrTermsSignalDelivery)
}

func (s *Signaler) SignalIdentitySubmitted(ctx context.Context, applicationID string) error {
	return s.signal(ctx, applicationID, workflowdefinition.IdentitySubmitted,
		workflowdefinition.NewIdentitySubmittedSignal(applicationID),
		service.ErrIdentitySignalUnavailable, service.ErrIdentitySignalReconciliation, service.ErrIdentitySignalDelivery)
}

func (s *Signaler) signal(ctx context.Context, applicationID, name string, event interface{}, unavailableError, reconciliationError, deliveryError error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := s.client.SignalWorkflow(ctx, applicationID, "", name, event)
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
		return reconciliationError
	case errors.As(err, &unavailable), errors.As(err, &internal), errors.As(err, &exhausted):
		return unavailableError
	default:
		return deliveryError
	}
}
