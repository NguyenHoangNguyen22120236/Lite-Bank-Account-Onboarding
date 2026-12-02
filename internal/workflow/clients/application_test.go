package clients

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"
	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// An in-memory transport exercises the generated gRPC client without a server or handler.
type rpcTransport func(*http.Request) (*http.Response, error)

func (f rpcTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func readRPC(t *testing.T, r *http.Request, message proto.Message) {
	t.Helper()
	require.Contains(t, r.Header.Get("Content-Type"), "application/grpc")
	require.Equal(t, http.MethodPost, r.Method)
	body, err := io.ReadAll(r.Body)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(body), 5)
	require.Zero(t, body[0], "test requests are uncompressed")
	require.Equal(t, int(binary.BigEndian.Uint32(body[1:5])), len(body)-5)
	require.NoError(t, proto.Unmarshal(body[5:], message))
}

func rpcResponse(t *testing.T, message proto.Message, code connect.Code) *http.Response {
	t.Helper()
	var body []byte
	if message != nil {
		payload, err := proto.Marshal(message)
		require.NoError(t, err)
		body = make([]byte, 5+len(payload))
		binary.BigEndian.PutUint32(body[1:5], uint32(len(payload)))
		copy(body[5:], payload)
	}
	return &http.Response{StatusCode: http.StatusOK, ProtoMajor: 2, ProtoMinor: 0,
		Header:  http.Header{"Content-Type": {"application/grpc"}},
		Trailer: http.Header{"Grpc-Status": {strconv.Itoa(int(code))}, "Grpc-Message": {"synthetic-private-id"}},
		Body:    io.NopCloser(bytes.NewReader(body))}
}

func TestApplicationClientGetIdentityUsesGRPCAndReusesHTTPClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id", FullName: "Synthetic Person",
		DateOfBirth: "1990-01-01", IdExpiryDate: "2040-01-01", PhoneNumber: "0900000000", Email: new("")}
	calls := 0
	httpClient := &http.Client{Transport: rpcTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "application.test:8080", r.URL.Host)
		require.Equal(t, onboardingv1connect.ApplicationServiceGetApplicationIdentityProcedure, r.URL.Path)
		deadline, ok := r.Context().Deadline()
		require.True(t, ok)
		expected, _ := ctx.Deadline()
		require.Equal(t, expected, deadline)
		input := new(onboardingv1.GetApplicationIdentityRequest)
		readRPC(t, r, input)
		require.Equal(t, "application", input.ApplicationId)
		return rpcResponse(t, &onboardingv1.GetApplicationIdentityResponse{Identity: identity}, 0), nil
	})}
	client := NewApplication(httpClient, "http://application.test:8080")

	for range 2 {
		got, err := client.GetApplicationIdentity(ctx, "application")
		require.NoError(t, err)
		require.True(t, proto.Equal(identity, got), "preserve identity and optional email presence")
	}
	require.Equal(t, 2, calls, "one RPC per call; no client retry loop")
}

func TestApplicationClientUpdateStatusMapsCommandAndChecksAcknowledgment(t *testing.T) {
	for _, tc := range []struct {
		name        string
		rejected    bool
		wrongID     bool
		wrongStatus bool
	}{
		{name: "screening"}, {name: "rejection", rejected: true},
		{name: "wrong application", wrongID: true}, {name: "wrong status", wrongStatus: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := &onboardingv1.UpdateApplicationStatusRequest{ApplicationId: "application",
				ExpectedStatus: onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_IDENTITY_VERIFICATION,
				NewStatus:      onboardingv1.ApplicationStatus_APPLICATION_STATUS_PENDING_SANCTIONS_SCREENING}
			if tc.rejected {
				command.NewStatus = onboardingv1.ApplicationStatus_APPLICATION_STATUS_REJECTED
				command.RejectedAtStep = onboardingv1.RejectedAtStep_REJECTED_AT_STEP_IDENTITY_VERIFICATION.Enum()
			}
			transport := rpcTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, onboardingv1connect.ApplicationServiceUpdateApplicationStatusProcedure, r.URL.Path)
				input := new(onboardingv1.UpdateApplicationStatusRequest)
				readRPC(t, r, input)
				require.True(t, proto.Equal(command, input))
				ack := &onboardingv1.UpdateApplicationStatusResponse{ApplicationId: command.ApplicationId, Status: command.NewStatus}
				if tc.wrongID {
					ack.ApplicationId = "other"
				}
				if tc.wrongStatus {
					ack.Status = command.ExpectedStatus
				}
				return rpcResponse(t, ack, 0), nil
			})

			err := NewApplication(&http.Client{Transport: transport}, "http://application.test").UpdateApplicationStatus(context.Background(), command)

			if tc.wrongID || tc.wrongStatus {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestClientsPreserveSafeErrorCodes(t *testing.T) {
	for _, operation := range []string{"identity read", "verification", "status update"} {
		for _, code := range []connect.Code{connect.CodeCanceled, connect.CodeDeadlineExceeded, connect.CodeUnavailable,
			connect.CodeResourceExhausted, connect.CodeInternal, connect.CodeUnknown, connect.CodeInvalidArgument,
			connect.CodeNotFound, connect.CodeAlreadyExists, connect.CodeFailedPrecondition,
			connect.CodeUnauthenticated, connect.CodePermissionDenied, connect.CodeUnimplemented} {
			t.Run(operation+"/"+code.String(), func(t *testing.T) {
				calls := 0
				httpClient := &http.Client{Transport: rpcTransport(func(*http.Request) (*http.Response, error) {
					calls++
					return rpcResponse(t, nil, code), nil
				})}
				var err error
				switch operation {
				case "identity read":
					_, err = NewApplication(httpClient, "http://application.test").GetApplicationIdentity(context.Background(), "application")
				case "verification":
					_, err = NewThirdParty(httpClient, "http://thirdparty.test").VerifyIdentity(context.Background(), &onboardingv1.IdentityInfo{})
				case "status update":
					err = NewApplication(httpClient, "http://application.test").UpdateApplicationStatus(context.Background(), &onboardingv1.UpdateApplicationStatusRequest{})
				}

				require.Error(t, err)
				require.Equal(t, code, connect.CodeOf(err))
				require.NotContains(t, err.Error(), "synthetic-private-id")
				var rpcErr *connect.Error
				if errors.As(err, &rpcErr) {
					require.Empty(t, rpcErr.Details())
					require.NotContains(t, rpcErr.Unwrap().Error(), "synthetic-private-id")
				}
				require.Equal(t, 1, calls)
			})
		}
	}
}

func TestApplicationClientRejectsMissingIdentity(t *testing.T) {
	transport := rpcTransport(func(*http.Request) (*http.Response, error) {
		return rpcResponse(t, &onboardingv1.GetApplicationIdentityResponse{}, 0), nil
	})

	got, err := NewApplication(&http.Client{Transport: transport}, "http://application.test").GetApplicationIdentity(context.Background(), "application")

	require.Nil(t, got)
	require.Error(t, err)
}

func TestClientsPropagateContextCancellation(t *testing.T) {
	for _, operation := range []string{"identity read", "verification", "status update"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			httpClient := &http.Client{Transport: rpcTransport(func(r *http.Request) (*http.Response, error) {
				cancel()
				<-r.Context().Done()
				return nil, r.Context().Err()
			})}
			var err error
			switch operation {
			case "identity read":
				_, err = NewApplication(httpClient, "http://application.test").GetApplicationIdentity(ctx, "application")
			case "verification":
				_, err = NewThirdParty(httpClient, "http://thirdparty.test").VerifyIdentity(ctx, &onboardingv1.IdentityInfo{})
			case "status update":
				err = NewApplication(httpClient, "http://application.test").UpdateApplicationStatus(ctx, &onboardingv1.UpdateApplicationStatusRequest{})
			}
			require.Error(t, err)
			require.Equal(t, connect.CodeCanceled, connect.CodeOf(err))
		})
	}
}

func TestApplicationClientRecordReviewPreservesPayloadAndChecksResult(t *testing.T) {
	for _, responseKind := range []string{"exact", "absent reason", "wrong request", "wrong result", "missing timestamp", "transport failure"} {
		t.Run(responseKind, func(t *testing.T) {
			command := domain.ReviewCommand{ApplicationID: uuid.New(), ReviewRequestID: uuid.New(), Decision: domain.HumanReviewRejected, Reason: new("")}
			now := time.Date(2026, 12, 1, 0, 0, 0, 123456000, time.UTC)
			calls := 0
			transport := rpcTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, onboardingv1connect.ApplicationServiceRecordApplicationReviewProcedure, r.URL.Path)
				var input onboardingv1.RecordApplicationReviewRequest
				readRPC(t, r, &input)
				require.Equal(t, command.ApplicationID.String(), input.ApplicationId)
				require.Equal(t, command.ReviewRequestID.String(), input.ReviewRequestId)
				require.Equal(t, onboardingv1.HumanReviewDecision_HUMAN_REVIEW_DECISION_REJECTED, input.Decision)
				require.Equal(t, command.Reason, input.Reason)
				response := &onboardingv1.RecordApplicationReviewResponse{
					OriginalRequest: &onboardingv1.ReviewApplicationRequest{ApplicationId: input.ApplicationId, ReviewRequestId: input.ReviewRequestId, Decision: input.Decision, Reason: input.Reason},
					OriginalResult:  &onboardingv1.ReviewApplicationResponse{ApplicationId: input.ApplicationId, DecisionAccepted: true, Status: onboardingv1.ApplicationStatus_APPLICATION_STATUS_REJECTED},
					ReviewedAt:      timestamppb.New(now),
				}
				switch responseKind {
				case "absent reason":
					response.OriginalRequest.Reason = nil
				case "wrong request":
					response.OriginalRequest.ReviewRequestId = uuid.NewString()
				case "wrong result":
					response.OriginalResult.Status = onboardingv1.ApplicationStatus_APPLICATION_STATUS_APPROVED
				case "missing timestamp":
					response.ReviewedAt = nil
				case "transport failure":
					return rpcResponse(t, nil, connect.CodeUnavailable), nil
				}
				return rpcResponse(t, response, 0), nil
			})

			got, err := NewApplication(&http.Client{Transport: transport}, "http://application.test").RecordApplicationReview(context.Background(), command)

			require.Equal(t, 1, calls)
			if responseKind == "exact" {
				require.NoError(t, err)
				require.Equal(t, command, got.Command)
				require.Equal(t, now, got.ReviewedAt)
				require.Equal(t, domain.ApplicationStatusRejected, got.Result.Status)
				require.True(t, got.Result.DecisionAccepted)
			} else {
				require.Empty(t, got)
				want := connect.CodeFailedPrecondition
				if responseKind == "transport failure" {
					want = connect.CodeUnavailable
				}
				require.Equal(t, want, connect.CodeOf(err))
				require.NotContains(t, err.Error(), "synthetic-private-id")
			}
		})
	}
}
