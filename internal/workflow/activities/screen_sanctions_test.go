package activities

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
)

func TestScreenSanctionsActivityReturnsOnlyScreeningResult(t *testing.T) {
	for _, clear := range []bool{true, false} {
		t.Run(map[bool]string{true: "clear", false: "requires human review"}[clear], func(t *testing.T) {
			reader, screener := NewMockIdentityReader(t), NewMockSanctionsScreener(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			identity := &pb.IdentityInfo{IdNumber: "synthetic-private-id", Email: new("")}
			read := reader.EXPECT().GetApplicationIdentity(ctx, "application").Return(identity, nil).Once()
			screen := screener.EXPECT().ScreenSanctions(ctx, identity).Return(clear, nil).Once()
			mock.InOrder(read, screen)

			got, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t)).ScreenSanctionsActivity(ctx, "application")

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
			identity := &pb.IdentityInfo{IdNumber: "synthetic-private-id"}
			cause := connect.NewError(tc.code, errors.New("synthetic-private-id"))
			if tc.readFailure {
				reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(nil, cause).Once()
			} else {
				reader.EXPECT().GetApplicationIdentity(mock.Anything, "application").Return(identity, nil).Once()
				screener.EXPECT().ScreenSanctions(mock.Anything, identity).Return(true, cause).Once()
			}

			clear, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t)).ScreenSanctionsActivity(context.Background(), "application")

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

	clear, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t)).ScreenSanctionsActivity(context.Background(), "application")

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
			identity := &pb.IdentityInfo{IdNumber: "synthetic-private-id"}
			switch stage {
			case "before lookup":
				cancel()
			case "after lookup":
				reader.EXPECT().GetApplicationIdentity(ctx, "application").RunAndReturn(func(context.Context, string) (*pb.IdentityInfo, error) {
					cancel()
					return identity, nil
				}).Once()
			case "during screening":
				reader.EXPECT().GetApplicationIdentity(ctx, "application").Return(identity, nil).Once()
				screener.EXPECT().ScreenSanctions(ctx, identity).RunAndReturn(func(context.Context, *pb.IdentityInfo) (bool, error) {
					cancel()
					return true, context.Canceled
				}).Once()
			}

			clear, err := New(reader, NewMockIdentityVerifier(t), screener, NewMockStatusUpdater(t)).ScreenSanctionsActivity(ctx, "application")

			require.False(t, clear)
			require.True(t, errors.Is(err, context.Canceled) || temporal.IsCanceledError(err))
		})
	}
}
