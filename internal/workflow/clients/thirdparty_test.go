package clients

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"connectrpc.com/connect"
	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/stretchr/testify/require"
)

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
