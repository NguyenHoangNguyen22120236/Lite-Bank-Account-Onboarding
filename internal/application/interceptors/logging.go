package interceptors

import (
	"context"
	"errors"
	"log/slog"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	"github.com/google/uuid"
)

type Logger interface {
	Log(context.Context, slog.Level, string, ...any)
}

// failureDetails classifies failures without emitting a log. The logging interceptor logs before
// RPC mapping so the internal operation chain survives sanitized client responses.
// Repository and Temporal adapters must sanitize external errors before wrapping.
func failureDetails(operation, applicationID string, err error) (slog.Level, []any) {
	level, kind := slog.LevelError, "unexpected"
	switch {
	case errors.Is(err, context.Canceled):
		level, kind = slog.LevelDebug, "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		level, kind = slog.LevelDebug, "deadline_exceeded"
	case errors.Is(err, service.ErrWorkflowUnavailable), errors.Is(err, service.ErrTermsSignalUnavailable), errors.Is(err, service.ErrIdentitySignalUnavailable), errors.Is(err, service.ErrReviewUnavailable):
		level, kind = slog.LevelWarn, "temporal_unavailable"
	case errors.Is(err, service.ErrWorkflowClosed), errors.Is(err, service.ErrWorkflowStateInconsistent), errors.Is(err, service.ErrTermsSignalReconciliation), errors.Is(err, service.ErrIdentitySignalReconciliation), errors.Is(err, service.ErrReviewReconciliation):
		kind = "reconciliation_required"
	case errors.Is(err, repository.ErrDatabase):
		kind = "database"
	case errors.Is(err, repository.ErrNotFound):
		level, kind = slog.LevelDebug, "not_found"
	case errors.Is(err, domain.ErrConflictingIdentity), errors.Is(err, domain.ErrConflictingTerms), errors.Is(err, domain.ErrConflictingReview):
		level, kind = slog.LevelDebug, "conflict"
	case errors.Is(err, domain.ErrInvalidIdentityState), errors.Is(err, domain.ErrInvalidTermsState), errors.Is(err, domain.ErrInvalidStatusTransition), errors.Is(err, domain.ErrInvalidReviewState):
		level, kind = slog.LevelDebug, "invalid_state"
	case errors.Is(err, service.ErrInvalidRequestID), errors.Is(err, service.ErrInvalidApplicationID), errors.Is(err, service.ErrInvalidTermID), errors.Is(err, domain.ErrInvalidIdentity), errors.Is(err, domain.ErrInvalidStatusUpdate), errors.Is(err, domain.ErrInvalidReview):
		level, kind = slog.LevelDebug, "invalid_input"
	}
	attrs := []any{"operation", operation, "error", err, "error_kind", kind}
	if id, parseErr := uuid.Parse(applicationID); parseErr == nil && id != uuid.Nil {
		attrs = append(attrs, "application_id", id.String())
	}
	return level, attrs
}
