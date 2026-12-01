package clients

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestThirdPartyClientScreenSanctionsUsesExistingGRPCTransport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	identity := &onboardingv1.IdentityInfo{IdNumber: "synthetic-private-id", FullName: "Synthetic Person",
		DateOfBirth: "1990-01-01", IdExpiryDate: "2040-01-01", PhoneNumber: "0900000000", Email: new("")}
	calls := 0
	client := NewThirdParty(&http.Client{Transport: rpcTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "thirdparty.test", r.URL.Host)
		require.Equal(t, onboardingv1connect.ThirdPartyServiceScreenSanctionsProcedure, r.URL.Path)
		deadline, ok := r.Context().Deadline()
		require.True(t, ok)
		wantDeadline, _ := ctx.Deadline()
		require.Equal(t, wantDeadline, deadline)
		input := new(onboardingv1.ScreenSanctionsRequest)
		readRPC(t, r, input)
		require.True(t, proto.Equal(identity, input.Identity))
		return rpcResponse(t, &onboardingv1.ScreenSanctionsResponse{Clear: calls == 2}, 0), nil
	})}, "http://thirdparty.test")

	for _, clear := range []bool{false, true} {
		got, err := client.ScreenSanctions(ctx, identity)
		require.NoError(t, err)
		require.Equal(t, clear, got)
	}
	require.Equal(t, 2, calls, "one RPC per call through the reused HTTP client")
}

func TestThirdPartyClientScreenSanctionsRejectsFailures(t *testing.T) {
	for _, tc := range []struct {
		name             string
		code             connect.Code
		transportFailure bool
	}{
		{name: "missing response"},
		{name: "unavailable", code: connect.CodeUnavailable},
		{name: "transport failure", transportFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := NewThirdParty(&http.Client{Transport: rpcTransport(func(*http.Request) (*http.Response, error) {
				calls++
				if tc.transportFailure {
					return nil, errors.New("synthetic-private-id")
				}
				return rpcResponse(t, nil, tc.code), nil
			})}, "http://thirdparty.test")

			clear, err := client.ScreenSanctions(context.Background(), &onboardingv1.IdentityInfo{})

			require.False(t, clear)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "synthetic-private-id")
			if tc.code != 0 {
				require.Equal(t, tc.code, connect.CodeOf(err))
			}
			require.Equal(t, 1, calls)
		})
	}
}

func TestThirdPartyClientReturnsVerificationResult(t *testing.T) {
	for _, verified := range []bool{false, true} {
		t.Run(map[bool]string{false: "not verified", true: "verified"}[verified], func(t *testing.T) {
			transport := rpcTransport(func(*http.Request) (*http.Response, error) {
				return rpcResponse(t, &onboardingv1.VerifyIdentityResponse{Verified: verified}, 0), nil
			})

			got, err := NewThirdParty(&http.Client{Transport: transport}, "http://thirdparty.test").VerifyIdentity(context.Background(), &onboardingv1.IdentityInfo{})

			require.NoError(t, err)
			require.Equal(t, verified, got)
		})
	}
}

func TestThirdPartyClientSanitizesTransportFailure(t *testing.T) {
	transport := rpcTransport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic-private-id")
	})

	got, err := NewThirdParty(&http.Client{Transport: transport}, "http://thirdparty.test").VerifyIdentity(context.Background(), &onboardingv1.IdentityInfo{})

	require.False(t, got)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "synthetic-private-id")
}

func TestThirdPartyClientRejectsMissingResponse(t *testing.T) {
	transport := rpcTransport(func(*http.Request) (*http.Response, error) {
		return rpcResponse(t, nil, 0), nil
	})

	got, err := NewThirdParty(&http.Client{Transport: transport}, "http://thirdparty.test").VerifyIdentity(context.Background(), &onboardingv1.IdentityInfo{})

	require.False(t, got)
	require.Error(t, err, "missing protobuf response must not become verified=false")
	require.NotEqual(t, connect.CodeCanceled, connect.CodeOf(err))
}
