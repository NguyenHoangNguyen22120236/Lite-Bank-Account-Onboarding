package activities

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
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

			got, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t)).VerifyIdentityActivity(ctx, "application")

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

			got, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t)).VerifyIdentityActivity(context.Background(), "application")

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

	got, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t)).VerifyIdentityActivity(context.Background(), "application")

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

	_, err := New(reader, verifier, NewMockSanctionsScreener(t), NewMockStatusUpdater(t)).VerifyIdentityActivity(ctx, "application")

	require.True(t, errors.Is(err, context.Canceled) || temporal.IsCanceledError(err))
}
