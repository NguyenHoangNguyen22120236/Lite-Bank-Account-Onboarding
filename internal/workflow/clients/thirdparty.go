package clients

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
)

type ThirdParty struct {
	rpc onboardingv1connect.ThirdPartyServiceClient
}

func (c *ThirdParty) ScreenSanctions(ctx context.Context, identity *pb.IdentityInfo) (bool, error) {
	response, err := c.rpc.ScreenSanctions(ctx, connect.NewRequest(&pb.ScreenSanctionsRequest{Identity: identity}))
	if err != nil {
		return false, sanitizeRPCError(err)
	}
	if response == nil || response.Msg == nil {
		return false, connect.NewError(connect.CodeFailedPrecondition, errors.New("screening response missing"))
	}
	return response.Msg.Clear, nil
}

func NewThirdParty(httpClient connect.HTTPClient, address string) *ThirdParty {
	return &ThirdParty{rpc: onboardingv1connect.NewThirdPartyServiceClient(httpClient, address, connect.WithGRPC())}
}

func (c *ThirdParty) VerifyIdentity(ctx context.Context, identity *pb.IdentityInfo) (bool, error) {
	response, err := c.rpc.VerifyIdentity(ctx, connect.NewRequest(&pb.VerifyIdentityRequest{Identity: identity}))
	if err != nil {
		return false, sanitizeRPCError(err)
	}
	if response == nil || response.Msg == nil {
		return false, connect.NewError(connect.CodeFailedPrecondition, errors.New("verification response missing"))
	}
	return response.Msg.Verified, nil
}
