package interceptors

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
)

type errorMapping struct {
	target error
	code   connect.Code
	public error
}

// responseMappingError retains the application ID when no response can be built.
type responseMappingError struct {
	applicationID string
}

// NewResponseMappingError retains the application ID for logging when a handler
// cannot map the application status to an RPC response.
func NewResponseMappingError(applicationID string) error {
	return &responseMappingError{applicationID: applicationID}
}

func (*responseMappingError) Error() string {
	return "map application response: invalid application status"
}

// Rules are scoped to each RPC to preserve existing mapping precedence.
var procedureErrorMappings = map[string][]errorMapping{
	onboardingv1connect.ApplicationServiceReviewApplicationProcedure:       reviewErrorMappings(),
	onboardingv1connect.ApplicationServiceRecordApplicationReviewProcedure: reviewErrorMappings(),
	onboardingv1connect.ApplicationServiceUpdateApplicationStatusProcedure: {
		{service.ErrInvalidApplicationID, connect.CodeInvalidArgument, service.ErrInvalidApplicationID},
		{domain.ErrInvalidStatusUpdate, connect.CodeInvalidArgument, domain.ErrInvalidStatusUpdate},
		{domain.ErrInvalidStatusTransition, connect.CodeFailedPrecondition, domain.ErrInvalidStatusTransition},
		{repository.ErrNotFound, connect.CodeNotFound, repository.ErrNotFound},
	},
	onboardingv1connect.ApplicationServiceGetApplicationIdentityProcedure: {
		{service.ErrInvalidApplicationID, connect.CodeInvalidArgument, service.ErrInvalidApplicationID},
		{repository.ErrNotFound, connect.CodeNotFound, repository.ErrNotFound},
	},
	onboardingv1connect.ApplicationServiceStartApplicationProcedure: {
		{service.ErrWorkflowClosed, connect.CodeFailedPrecondition, errors.New("workflow requires operational reconciliation")},
		{service.ErrWorkflowStateInconsistent, connect.CodeFailedPrecondition, errors.New("workflow requires operational reconciliation")},
		{service.ErrWorkflowUnavailable, connect.CodeUnavailable, service.ErrWorkflowUnavailable},
		{service.ErrInvalidRequestID, connect.CodeInvalidArgument, service.ErrInvalidRequestID},
	},
	onboardingv1connect.ApplicationServiceAcceptTermsProcedure: {
		{service.ErrInvalidApplicationID, connect.CodeInvalidArgument, service.ErrInvalidApplicationID},
		{service.ErrInvalidTermID, connect.CodeInvalidArgument, service.ErrInvalidTermID},
		{repository.ErrNotFound, connect.CodeNotFound, repository.ErrNotFound},
		{domain.ErrConflictingTerms, connect.CodeAlreadyExists, domain.ErrConflictingTerms},
		{domain.ErrInvalidTermsState, connect.CodeFailedPrecondition, domain.ErrInvalidTermsState},
		{service.ErrTermsSignalUnavailable, connect.CodeUnavailable, service.ErrTermsSignalUnavailable},
		{service.ErrTermsSignalReconciliation, connect.CodeFailedPrecondition, service.ErrTermsSignalReconciliation},
		{service.ErrTermsSignalDelivery, connect.CodeInternal, service.ErrTermsSignalDelivery},
	},
	onboardingv1connect.ApplicationServiceSubmitIdentityProcedure: {
		{service.ErrInvalidApplicationID, connect.CodeInvalidArgument, service.ErrInvalidApplicationID},
		{domain.ErrInvalidIdentity, connect.CodeInvalidArgument, domain.ErrInvalidIdentity},
		{repository.ErrNotFound, connect.CodeNotFound, repository.ErrNotFound},
		{domain.ErrConflictingIdentity, connect.CodeAlreadyExists, domain.ErrConflictingIdentity},
		{domain.ErrInvalidIdentityState, connect.CodeFailedPrecondition, domain.ErrInvalidIdentityState},
		{service.ErrIdentitySignalUnavailable, connect.CodeUnavailable, service.ErrIdentitySignalUnavailable},
		{service.ErrIdentitySignalReconciliation, connect.CodeFailedPrecondition, service.ErrIdentitySignalReconciliation},
		{service.ErrIdentitySignalDelivery, connect.CodeInternal, service.ErrIdentitySignalDelivery},
	},
}

func reviewErrorMappings() []errorMapping {
	return []errorMapping{
		{domain.ErrInvalidReview, connect.CodeInvalidArgument, domain.ErrInvalidReview},
		{domain.ErrConflictingReview, connect.CodeAlreadyExists, domain.ErrConflictingReview},
		{domain.ErrInvalidReviewState, connect.CodeFailedPrecondition, domain.ErrInvalidReviewState},
		{repository.ErrNotFound, connect.CodeNotFound, repository.ErrNotFound},
		{service.ErrReviewReconciliation, connect.CodeFailedPrecondition, service.ErrReviewReconciliation},
		{service.ErrReviewUnavailable, connect.CodeUnavailable, service.ErrReviewUnavailable},
	}
}

// ErrorInterceptor translates application failures into safe RPC responses.
func ErrorInterceptor() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			response, err := next(ctx, req)
			if err != nil {
				return nil, rpcError(req.Spec().Procedure, err)
			}
			return response, nil
		}
	})
}

func rpcError(procedure string, err error) error {
	var mappingErr *responseMappingError
	if errors.As(err, &mappingErr) {
		return connect.NewError(connect.CodeInternal, errors.New("invalid application status"))
	}
	var rpcErr *connect.Error
	if errors.As(err, &rpcErr) {
		return rpcErr
	}
	for _, rule := range procedureErrorMappings[procedure] {
		if errors.Is(err, rule.target) {
			return connect.NewError(rule.code, rule.public)
		}
	}
	switch {
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, errors.New("request canceled"))
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New("request deadline exceeded"))
	}
	message := "could not process request"
	switch procedure {
	case onboardingv1connect.ApplicationServiceStartApplicationProcedure:
		message = "could not start application"
	case onboardingv1connect.ApplicationServiceAcceptTermsProcedure:
		message = "could not accept terms"
	case onboardingv1connect.ApplicationServiceSubmitIdentityProcedure:
		message = "could not submit identity"
	case onboardingv1connect.ApplicationServiceUpdateApplicationStatusProcedure:
		message = "could not update application status"
	case onboardingv1connect.ApplicationServiceGetApplicationIdentityProcedure:
		message = "could not get application identity"
	}
	return connect.NewError(connect.CodeInternal, errors.New(message))
}
