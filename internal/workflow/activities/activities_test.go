package activities

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

func TestVerifyIdentityActivityReturnsOnlyVerificationResult(t *testing.T) {
	for _, verified := range []bool{true, false} {
		t.Run(map[bool]string{true: "verified", false: "business rejection"}[verified], func(t *testing.T) {
			reader, verifier := NewMockIdentityReader(t), NewMockIdentityVerifier(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id", Email: new("synthetic@example.test")}
			read := reader.EXPECT().GetApplicationIdentity(ctx, "application").Return(identity, nil).Once()
			verify := verifier.EXPECT().VerifyIdentity(ctx, identity).Return(verified, nil).Once()
			mock.InOrder(read, verify)

			got, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t), NewMockReviewRecorder(t)).VerifyIdentityActivity(ctx, "application")

			require.NoError(t, err)
			require.Equal(t, verified, got)
		})
	}
}

func TestVerifyIdentityActivitySanitizesFailures(t *testing.T) {
	for _, tc := range []struct {
		name         string
		readFailure  bool
		cause        error
		nonRetryable bool
	}{
		{"read unavailable", true, connect.NewError(connect.CodeUnavailable, errors.New("synthetic-private-id")), false},
		{"read missing", true, connect.NewError(connect.CodeNotFound, errors.New("synthetic-private-id")), true},
		{"verification deadline", false, connect.NewError(connect.CodeDeadlineExceeded, errors.New("synthetic-private-id")), false},
		{"verification invalid", false, connect.NewError(connect.CodeInvalidArgument, errors.New("synthetic-private-id")), true},
		{"verification unauthorized", false, connect.NewError(connect.CodeUnauthenticated, errors.New("synthetic-private-id")), true},
		{"verification forbidden", false, connect.NewError(connect.CodePermissionDenied, errors.New("synthetic-private-id")), true},
		{"verification conflict", false, connect.NewError(connect.CodeAlreadyExists, errors.New("synthetic-private-id")), true},
		{"verification precondition", false, connect.NewError(connect.CodeFailedPrecondition, errors.New("synthetic-private-id")), true},
		{"verification unimplemented", false, connect.NewError(connect.CodeUnimplemented, errors.New("synthetic-private-id")), true},
		{"verification exhausted resources", false, connect.NewError(connect.CodeResourceExhausted, errors.New("synthetic-private-id")), false},
		{"verification internal", false, connect.NewError(connect.CodeInternal, errors.New("synthetic-private-id")), false},
		{"unexpected verifier error", false, errors.New("synthetic-private-id"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, verifier := NewMockIdentityReader(t), NewMockIdentityVerifier(t)
			identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id"}
			if tc.readFailure {
				reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(nil, tc.cause).Once()
			} else {
				reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(identity, nil).Once()
				verifier.EXPECT().VerifyIdentity(mock.Anything, identity).Return(true, tc.cause).Once()
			}

			got, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t), NewMockReviewRecorder(t)).VerifyIdentityActivity(context.Background(), "application")

			require.False(t, got, "a failed RPC must never become a business result")
			var appErr *temporal.ApplicationError
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, tc.nonRetryable, appErr.NonRetryable())
			require.NotContains(t, err.Error(), "synthetic-private-id")
			require.Nil(t, errors.Unwrap(appErr), "raw dependency errors must not enter history as causes")
		})
	}
}

func TestVerifyIdentityActivityRejectsMissingIdentity(t *testing.T) {
	reader, verifier := NewMockIdentityReader(t), NewMockIdentityVerifier(t)
	reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(nil, nil).Once()

	got, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t), NewMockReviewRecorder(t)).VerifyIdentityActivity(context.Background(), "application")

	require.False(t, got)
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	require.True(t, appErr.NonRetryable())
}

func TestVerifyIdentityActivityPropagatesCancellation(t *testing.T) {
	reader, verifier := NewMockIdentityReader(t), NewMockIdentityVerifier(t)
	ctx, cancel := context.WithCancel(context.Background())
	reader.EXPECT().GetApplicationIdentity(ctx, "application").RunAndReturn(func(context.Context, string) (*onboardingv1.IdentityInfo, error) {
		cancel()
		return nil, context.Canceled
	}).Once()

	_, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t), NewMockReviewRecorder(t)).VerifyIdentityActivity(ctx, "application")

	require.True(t, errors.Is(err, context.Canceled) || temporal.IsCanceledError(err))
}

func TestScreenSanctionsActivityReturnsOnlyScreeningResult(t *testing.T) {
	for _, clear := range []bool{true, false} {
		t.Run(map[bool]string{true: "clear", false: "requires human review"}[clear], func(t *testing.T) {
			reader, screener := NewMockIdentityReader(t), NewMockSanctionsScreener(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id", Email: new("")}
			read := reader.EXPECT().GetApplicationIdentity(ctx, "application").Return(identity, nil).Once()
			screen := screener.EXPECT().ScreenSanctions(ctx, identity).Return(clear, nil).Once()
			mock.InOrder(read, screen)

			got, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t), NewMockReviewRecorder(t)).ScreenSanctionsActivity(ctx, "application")

			require.NoError(t, err)
			require.Equal(t, clear, got)
		})
	}
}

func TestScreenSanctionsActivitySanitizesDependencyFailures(t *testing.T) {
	for _, tc := range []struct {
		name         string
		readFailure  bool
		code         connect.Code
		kind         string
		nonRetryable bool
	}{
		{"reader unavailable", true, connect.CodeUnavailable, "RPCUnavailable", false},
		{"screener deadline", false, connect.CodeDeadlineExceeded, "RPCDeadlineExceeded", false},
		{"screener invalid", false, connect.CodeInvalidArgument, "RPCinvalid_argument", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, screener := NewMockIdentityReader(t), NewMockSanctionsScreener(t)
			identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id"}
			cause := connect.NewError(tc.code, errors.New("synthetic-private-id"))
			if tc.readFailure {
				reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(nil, cause).Once()
			} else {
				reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(identity, nil).Once()
				screener.EXPECT().ScreenSanctions(mock.Anything, identity).Return(true, cause).Once()
			}

			clear, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t), NewMockReviewRecorder(t)).ScreenSanctionsActivity(context.Background(), "application")

			require.False(t, clear, "errors override provider booleans")
			var failure *temporal.ApplicationError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, tc.kind, failure.Type())
			require.Equal(t, tc.nonRetryable, failure.NonRetryable())
			require.Nil(t, errors.Unwrap(failure))
			require.NotContains(t, err.Error(), "synthetic-private-id")
		})
	}
}

func TestScreenSanctionsActivityRejectsMissingIdentity(t *testing.T) {
	reader, screener := NewMockIdentityReader(t), NewMockSanctionsScreener(t)
	reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(nil, nil).Once()

	clear, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t), NewMockReviewRecorder(t)).ScreenSanctionsActivity(context.Background(), "application")

	require.False(t, clear)
	var failure *temporal.ApplicationError
	require.ErrorAs(t, err, &failure)
	require.True(t, failure.NonRetryable())
	require.Equal(t, "RPCFailedPrecondition", failure.Type())
}

func TestScreenSanctionsActivityHonorsCancellation(t *testing.T) {
	for _, stage := range []string{"before lookup", "after lookup", "during screening"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reader, screener := NewMockIdentityReader(t), NewMockSanctionsScreener(t)
			identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id"}
			switch stage {
			case "before lookup":
				cancel()
			case "after lookup":
				reader.EXPECT().GetApplicationIdentity(ctx, "application").RunAndReturn(func(context.Context, string) (*onboardingv1.IdentityInfo, error) {
					cancel()
					return identity, nil
				}).Once()
			case "during screening":
				reader.EXPECT().GetApplicationIdentity(ctx, "application").Return(identity, nil).Once()
				screener.EXPECT().ScreenSanctions(ctx, identity).RunAndReturn(func(context.Context, *onboardingv1.IdentityInfo) (bool, error) {
					cancel()
					return true, context.Canceled
				}).Once()
			}

			clear, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t), NewMockReviewRecorder(t)).ScreenSanctionsActivity(ctx, "application")

			require.False(t, clear)
			require.True(t, errors.Is(err, context.Canceled) || temporal.IsCanceledError(err))
		})
	}
}

func TestUpdateApplicationStatusActivityForwardsExactCommand(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(map[bool]string{false: "screening", true: "rejection"}[rejected], func(t *testing.T) {
			updater := NewMockStatusUpdater(t)
			ctx := context.Background()
			command := &onboardingv1.UpdateApplicationStatusRequest{ApplicationId: "application",
				ExpectedStatus: onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION,
				NewStatus:      onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING}
			if rejected {
				command.NewStatus = onboardingv1.ApplicationStatus_APPLICATION_STATUS_REJECTED
				command.RejectedAtStep = onboardingv1.RejectedAtStep_REJECTED_AT_STEP_IDENTITY_VERIFICATION.Enum()
			}
			updater.EXPECT().UpdateApplicationStatus(ctx, command).Return(nil).Once()

			err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), updater, NewMockReviewRecorder(t)).UpdateApplicationStatusActivity(ctx, command)

			require.NoError(t, err)
		})
	}
}

func TestUpdateApplicationStatusActivitySanitizesFailures(t *testing.T) {
	for _, tc := range []struct {
		code         connect.Code
		nonRetryable bool
	}{
		{connect.CodeInternal, false},
		{connect.CodeDeadlineExceeded, false},
		{connect.CodeFailedPrecondition, true},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			updater := NewMockStatusUpdater(t)
			updater.EXPECT().UpdateApplicationStatus(mock.Anything, mock.Anything).
				Return(connect.NewError(tc.code, errors.New("synthetic-private-id"))).Once()

			err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), updater, NewMockReviewRecorder(t)).
				UpdateApplicationStatusActivity(context.Background(), &onboardingv1.UpdateApplicationStatusRequest{})

			var appErr *temporal.ApplicationError
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, tc.nonRetryable, appErr.NonRetryable())
			require.NotContains(t, err.Error(), "synthetic-private-id")
			require.Nil(t, errors.Unwrap(appErr))
		})
	}
}

func TestUpdateApplicationStatusActivityPropagatesCancellation(t *testing.T) {
	updater := NewMockStatusUpdater(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updater.EXPECT().UpdateApplicationStatus(ctx, mock.Anything).RunAndReturn(func(context.Context, *onboardingv1.UpdateApplicationStatusRequest) error {
		cancel()
		return context.Canceled
	}).Once()

	err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), updater, NewMockReviewRecorder(t)).
		UpdateApplicationStatusActivity(ctx, &onboardingv1.UpdateApplicationStatusRequest{})

	require.True(t, errors.Is(err, context.Canceled) || temporal.IsCanceledError(err))
}

func TestRecordReviewActivityConfirmsOnlyMatchingDurableResult(t *testing.T) {
	for _, mismatch := range []string{"none", "payload", "status", "acceptance", "timestamp"} {
		t.Run(mismatch, func(t *testing.T) {
			command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved, Reason: new("")}
			record := domain.ApplicationReview{Command: command, ReviewedAt: time.Now().UTC(), Result: domain.ReviewResult{ApplicationID: command.ApplicationID, DecisionAccepted: true, Status: domain.ApplicationStatusApproved}}
			switch mismatch {
			case "payload":
				record.Command.Reason = nil
			case "status":
				record.Result.Status = domain.ApplicationStatusRejected
			case "acceptance":
				record.Result.DecisionAccepted = false
			case "timestamp":
				record.ReviewedAt = time.Time{}
			}
			recorder := NewMockReviewRecorder(t)
			recorder.EXPECT().RecordApplicationReview(mock.Anything, command).Return(record, nil).Once()

			got, err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), NewMockStatusUpdater(t), recorder).RecordReviewActivity(context.Background(), command)

			if mismatch == "none" {
				require.NoError(t, err)
				require.Equal(t, record, got)
			} else {
				require.Empty(t, got)
				var failure *temporal.ApplicationError
				require.ErrorAs(t, err, &failure)
				require.True(t, failure.NonRetryable())
			}
		})
	}
}

func TestRecordReviewActivityUsesExistingSanitizedRetryClassification(t *testing.T) {
	for _, tc := range []struct {
		code         connect.Code
		nonretryable bool
	}{
		{connect.CodeUnavailable, false}, {connect.CodeDeadlineExceeded, false},
		{connect.CodeInternal, false}, {connect.CodeAlreadyExists, true},
		{connect.CodeFailedPrecondition, true},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}
			recorder := NewMockReviewRecorder(t)
			recorder.EXPECT().RecordApplicationReview(mock.Anything, mock.Anything).Return(domain.ApplicationReview{}, connect.NewError(tc.code, errors.New("private review reason"))).Once()

			_, err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), NewMockStatusUpdater(t), recorder).RecordReviewActivity(context.Background(), command)

			var failure *temporal.ApplicationError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, tc.nonretryable, failure.NonRetryable())
			require.Nil(t, errors.Unwrap(failure))
			require.NotContains(t, err.Error(), "private review reason")
		})
	}
}

func TestRecordReviewActivityPropagatesCancellation(t *testing.T) {
	command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewApproved}
	recorder := NewMockReviewRecorder(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorder.EXPECT().RecordApplicationReview(ctx, mock.Anything).RunAndReturn(func(context.Context, domain.ReviewCommand) (domain.ApplicationReview, error) {
		cancel()
		return domain.ApplicationReview{}, context.Canceled
	}).Once()

	_, err := New(NewMockIdentityReader(t), NewMockIdentityVerifier(t), NewMockSanctionsScreener(t), NewMockStatusUpdater(t), recorder).RecordReviewActivity(ctx, command)

	require.True(t, temporal.IsCanceledError(err) || errors.Is(err, context.Canceled))
}
