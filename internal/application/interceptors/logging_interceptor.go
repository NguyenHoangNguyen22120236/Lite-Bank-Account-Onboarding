package interceptors

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/google/uuid"
)

// LoggingInterceptor logs original failures when registered inside ErrorInterceptor.
func LoggingInterceptor(logger Logger) connect.Interceptor {
	if logger == nil {
		logger = slog.Default()
	}
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			started := time.Now()
			response, err := next(ctx, req)
			applicationID := applicationIDFrom(req.Any())
			if response != nil {
				if id := applicationIDFrom(response.Any()); id != "" {
					applicationID = id
				}
			}
			var mappingErr *responseMappingError
			if errors.As(err, &mappingErr) {
				applicationID = mappingErr.applicationID
			}
			level, message := slog.LevelInfo, "RPC completed"
			attrs := []any{}
			if err != nil {
				level, attrs = failureDetails(rpcOperation(req.Spec().Procedure), applicationID, err)
				message = "RPC failed"
			} else if applicationID != "" {
				attrs = append(attrs, "application_id", applicationID)
			}
			attrs = append(attrs, "procedure", req.Spec().Procedure, "duration", time.Since(started))
			logger.Log(ctx, level, message, attrs...)
			return response, err
		}
	})
}

// Inspect only the application identifier, never customer identity or request bodies.
func applicationIDFrom(message any) string {
	getter, ok := message.(interface{ GetApplicationId() string })
	if !ok {
		return ""
	}
	id, err := uuid.Parse(getter.GetApplicationId())
	if err != nil || id == uuid.Nil {
		return ""
	}
	return id.String()
}

func rpcOperation(procedure string) string {
	switch procedure {
	case onboardingv1connect.ApplicationServiceStartApplicationProcedure:
		return "start_application"
	case onboardingv1connect.ApplicationServiceAcceptTermsProcedure:
		return "accept_terms"
	case onboardingv1connect.ApplicationServiceSubmitIdentityProcedure:
		return "submit_identity"
	case onboardingv1connect.ApplicationServiceUpdateApplicationStatusProcedure:
		return "update_application_status"
	case onboardingv1connect.ApplicationServiceGetApplicationIdentityProcedure:
		return "get_application_identity"
	case onboardingv1connect.ApplicationServiceReviewApplicationProcedure:
		return "review_application"
	case onboardingv1connect.ApplicationServiceRecordApplicationReviewProcedure:
		return "record_application_review"
	default:
		return procedure
	}
}
