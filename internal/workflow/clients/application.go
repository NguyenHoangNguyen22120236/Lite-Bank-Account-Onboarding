package clients

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
)

type Application struct {
	rpc onboardingv1connect.ApplicationServiceClient
}

func NewApplication(httpClient connect.HTTPClient, address string) *Application {
	return &Application{rpc: onboardingv1connect.NewApplicationServiceClient(httpClient, address, connect.WithGRPC())}
}

func (c *Application) GetApplicationIdentity(ctx context.Context, id string) (*pb.IdentityInfo, error) {
	response, err := c.rpc.GetApplicationIdentity(ctx, connect.NewRequest(&pb.GetApplicationIdentityRequest{ApplicationId: id}))
	if err != nil {
		return nil, sanitizeRPCError(err)
	}
	if response == nil || response.Msg == nil || response.Msg.Identity == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("identity response missing"))
	}
	return response.Msg.Identity, nil
}

func (c *Application) UpdateApplicationStatus(ctx context.Context, command *pb.UpdateApplicationStatusRequest) error {
	if command == nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("status command missing"))
	}
	response, err := c.rpc.UpdateApplicationStatus(ctx, connect.NewRequest(command))
	if err != nil {
		return sanitizeRPCError(err)
	}
	if response == nil || response.Msg == nil || response.Msg.ApplicationId != command.ApplicationId || response.Msg.Status != command.NewStatus {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("status acknowledgment inconsistent; reconciliation required"))
	}
	return nil
}
