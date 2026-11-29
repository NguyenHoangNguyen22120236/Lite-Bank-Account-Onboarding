package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	for _, identity := range []bool{false, true} {
		for _, tc := range []struct {
			name          string
			callerTimeout time.Duration
		}{
			{name: "no caller deadline"},
			{name: "earlier caller deadline", callerTimeout: time.Second},
		} {
			signalName := "TermsAccepted"
			if identity {
				signalName = "IdentitySubmitted"
			}
			t.Run(signalName+"/"+tc.name, func(t *testing.T) {
				ctx := context.Background()
				if tc.callerTimeout > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.callerTimeout)
					defer cancel()
				}
				id := uuid.NewString()
				c := NewMockSignalClient(t)
				c.EXPECT().SignalWorkflow(mock.Anything, id, "", signalName, mock.Anything).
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
				if identity {
					require.NoError(t, signaler.SignalIdentitySubmitted(ctx, id))
				} else {
					require.NoError(t, signaler.SignalTermsAccepted(ctx, id, " V1 "))
				}
			})
		}
	}
}

func TestTermsSignalErrorClassification(t *testing.T) {
	for _, identity := range []bool{false, true} {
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
			{"wrapped unavailable", fmt.Errorf("SDK: %w", serviceerror.NewUnavailable("synthetic-sensitive-detail")), service.ErrTermsSignalUnavailable},
		} {
			signalName := "TermsAccepted"
			want := tc.want
			if identity {
				signalName = "IdentitySubmitted"
				switch want {
				case service.ErrTermsSignalUnavailable:
					want = service.ErrIdentitySignalUnavailable
				case service.ErrTermsSignalReconciliation:
					want = service.ErrIdentitySignalReconciliation
				case service.ErrTermsSignalDelivery:
					want = service.ErrIdentitySignalDelivery
				}
			}
			t.Run(signalName+"/"+tc.name, func(t *testing.T) {
				c := NewMockSignalClient(t)
				c.EXPECT().SignalWorkflow(mock.Anything, mock.Anything, "", signalName, mock.Anything).Return(tc.cause).Once()
				var err error
				if identity {
					err = NewSignaler(c).SignalIdentitySubmitted(context.Background(), uuid.NewString())
				} else {
					err = NewSignaler(c).SignalTermsAccepted(context.Background(), uuid.NewString(), "v1")
				}
				require.ErrorIs(t, err, want)
				require.NotContains(t, err.Error(), "synthetic-sensitive-detail")
			})
		}
	}
}

func TestTermsSignalCallerCancellation(t *testing.T) {
	for _, signalName := range []string{"TermsAccepted", "IdentitySubmitted"} {
		t.Run(signalName, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			c := NewMockSignalClient(t)
			c.EXPECT().SignalWorkflow(mock.Anything, mock.Anything, "", signalName, mock.Anything).
				RunAndReturn(func(gotCtx context.Context, _, _, _ string, _ interface{}) error {
					cancel()
					require.ErrorIs(t, gotCtx.Err(), context.Canceled)
					return serviceerror.NewUnavailable("synthetic-sensitive-detail")
				}).Once()
			var err error
			if signalName == "IdentitySubmitted" {
				err = NewSignaler(c).SignalIdentitySubmitted(ctx, uuid.NewString())
			} else {
				err = NewSignaler(c).SignalTermsAccepted(ctx, uuid.NewString(), "v1")
			}
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestIdentitySignalContractAndIdentity(t *testing.T) {
	id, otherID := uuid.NewString(), uuid.NewString()
	c := NewMockSignalClient(t)
	var payloads []map[string]interface{}
	c.EXPECT().SignalWorkflow(mock.Anything, mock.Anything, "", "IdentitySubmitted", mock.Anything).
		RunAndReturn(func(_ context.Context, workflowID, _, _ string, payload interface{}) error {
			encoded, err := json.Marshal(payload)
			require.NoError(t, err)
			var got map[string]interface{}
			require.NoError(t, json.Unmarshal(encoded, &got))
			identity, err := json.Marshal([]string{"lite-bank/onboarding/IdentitySubmitted/v1", workflowID})
			require.NoError(t, err)
			require.Equal(t, map[string]interface{}{
				"application_id": workflowID,
				"event_id":       uuid.NewSHA1(uuid.NameSpaceURL, identity).String(),
				"version":        float64(1),
			}, got, "the complete envelope must contain no identity fields or hashes")
			payloads = append(payloads, got)
			return nil
		}).Times(3)
	signaler := NewSignaler(c)
	for _, applicationID := range []string{id, id, otherID} {
		require.NoError(t, signaler.SignalIdentitySubmitted(context.Background(), applicationID))
	}
	require.Equal(t, payloads[0], payloads[1])
	require.NotEqual(t, payloads[0]["event_id"], payloads[2]["event_id"])
}
