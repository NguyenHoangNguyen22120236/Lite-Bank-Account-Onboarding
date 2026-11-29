package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
)

// Version 1 event identity is UUIDv5 in NameSpaceURL over this JSON tuple.
// The discriminator separates this event from other action identities; the JSON
// tuple preserves term whitespace and cannot collide through concatenation.
func expectedTermsEvent(t *testing.T, id, term string) map[string]interface{} {
	t.Helper()
	identity, err := json.Marshal([]string{"lite-bank/onboarding/TermsAccepted/v1", id, term})
	require.NoError(t, err)
	return map[string]interface{}{
		"application_id": id, "event_id": uuid.NewSHA1(uuid.NameSpaceURL, identity).String(),
		"version": float64(1), "term_id": term,
	}
}

func TestTermsSignalContractAndIdentity(t *testing.T) {
	ctx := context.Background()
	id := uuid.NewString()
	otherID := uuid.NewString()
	c := NewMockSignalClient(t)
	var payloads []map[string]interface{}
	c.EXPECT().SignalWorkflow(mock.Anything, mock.Anything, "", "TermsAccepted", mock.Anything).
		RunAndReturn(func(_ context.Context, workflowID, _, _ string, payload interface{}) error {
			encoded, err := json.Marshal(payload)
			require.NoError(t, err)
			var got map[string]interface{}
			require.NoError(t, json.Unmarshal(encoded, &got))
			require.Equal(t, workflowID, got["application_id"])
			payloads = append(payloads, got)
			return nil
		}).Times(4)
	signaler := NewSignaler(c)
	require.NoError(t, signaler.SignalTermsAccepted(ctx, id, " V1 "))
	require.NoError(t, signaler.SignalTermsAccepted(ctx, id, " V1 "))
	require.NoError(t, signaler.SignalTermsAccepted(ctx, id, "V1"))
	require.NoError(t, signaler.SignalTermsAccepted(ctx, otherID, " V1 "))
	require.Len(t, payloads, 4)
	require.Equal(t, expectedTermsEvent(t, id, " V1 "), payloads[0])
	require.Equal(t, payloads[0], payloads[1], "retry must redeliver identical payload")
	require.Equal(t, expectedTermsEvent(t, id, "V1"), payloads[2])
	require.Equal(t, expectedTermsEvent(t, otherID, " V1 "), payloads[3])
	require.NotEqual(t, payloads[0]["event_id"], payloads[2]["event_id"])
	require.NotEqual(t, payloads[0]["event_id"], payloads[3]["event_id"])
}

func TestTermsSignalDeadline(t *testing.T) {
	for _, tc := range []struct {
		name          string
		callerTimeout time.Duration
	}{
		{name: "no caller deadline"},
		{name: "earlier caller deadline", callerTimeout: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.callerTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.callerTimeout)
				defer cancel()
			}
			id := uuid.NewString()
			c := NewMockSignalClient(t)
			c.EXPECT().SignalWorkflow(mock.Anything, id, "", "TermsAccepted", mock.Anything).
				RunAndReturn(func(gotCtx context.Context, _, _, _ string, _ interface{}) error {
					deadline, ok := gotCtx.Deadline()
					require.True(t, ok)
					if callerDeadline, ok := ctx.Deadline(); ok {
						require.Equal(t, callerDeadline, deadline)
					} else {
						require.WithinDuration(t, time.Now().Add(3*time.Second), deadline, 250*time.Millisecond)
					}
					return nil
				}).Once()
			signaler := NewSignaler(c)
			require.NoError(t, signaler.SignalTermsAccepted(ctx, id, " V1 "))
		})
	}
}

func TestTermsSignalErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cause, want error
	}{
		{"unavailable", serviceerror.NewUnavailable("synthetic-sensitive-detail"), service.ErrTermsSignalUnavailable},
		{"internal", serviceerror.NewInternal("synthetic-sensitive-detail"), service.ErrTermsSignalUnavailable},
		{"exhausted", serviceerror.NewResourceExhausted(enumspb.RESOURCE_EXHAUSTED_CAUSE_UNSPECIFIED, "synthetic-sensitive-detail"), service.ErrTermsSignalUnavailable},
		{"missing or closed", serviceerror.NewNotFound("synthetic-sensitive-detail"), service.ErrTermsSignalReconciliation},
		{"failed precondition", serviceerror.NewFailedPrecondition("synthetic-sensitive-detail"), service.ErrTermsSignalReconciliation},
		{"SDK canceled", serviceerror.NewCanceled("synthetic-sensitive-detail"), context.Canceled},
		{"SDK deadline", serviceerror.NewDeadlineExceeded("synthetic-sensitive-detail"), context.DeadlineExceeded},
		{"context canceled", context.Canceled, context.Canceled},
		{"context deadline", context.DeadlineExceeded, context.DeadlineExceeded},
		{"unknown", errors.New("synthetic-sensitive-detail"), service.ErrTermsSignalDelivery},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewMockSignalClient(t)
			c.EXPECT().SignalWorkflow(mock.Anything, mock.Anything, "", "TermsAccepted", mock.Anything).Return(tc.cause).Once()
			err := NewSignaler(c).SignalTermsAccepted(context.Background(), uuid.NewString(), "v1")
			require.ErrorIs(t, err, tc.want)
			require.NotContains(t, err.Error(), "synthetic-sensitive-detail")
		})
	}
}

func TestTermsSignalCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := NewMockSignalClient(t)
	c.EXPECT().SignalWorkflow(mock.Anything, mock.Anything, "", "TermsAccepted", mock.Anything).
		RunAndReturn(func(gotCtx context.Context, _, _, _ string, _ interface{}) error {
			cancel()
			require.ErrorIs(t, gotCtx.Err(), context.Canceled)
			return serviceerror.NewUnavailable("synthetic-sensitive-detail")
		}).Once()
	require.ErrorIs(t, NewSignaler(c).SignalTermsAccepted(ctx, uuid.NewString(), "v1"), context.Canceled)
}
