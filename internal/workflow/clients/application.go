package clients

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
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

func (c *Application) RecordApplicationReview(ctx context.Context, command domain.ReviewCommand) (domain.ApplicationReview, error) {
	response, err := c.rpc.RecordApplicationReview(ctx, connect.NewRequest(&pb.RecordApplicationReviewRequest{
		ApplicationId: command.ApplicationID.String(), ReviewRequestId: command.ReviewRequestID.String(),
		Decision: pb.HumanReviewDecision(pb.HumanReviewDecision_value[string(command.Decision)]), Reason: command.Reason,
	}))
	if err != nil {
		return domain.ApplicationReview{}, sanitizeRPCError(err)
	}
	invalid := func() (domain.ApplicationReview, error) {
		return domain.ApplicationReview{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("review acknowledgment inconsistent; reconciliation required"))
	}
	if response == nil || response.Msg == nil || response.Msg.OriginalRequest == nil || response.Msg.OriginalResult == nil ||
		response.Msg.ReviewedAt == nil || response.Msg.ReviewedAt.CheckValid() != nil {
		return invalid()
	}
	stored := response.Msg.OriginalRequest
	original, err := domain.NewReviewCommand(stored.ApplicationId, stored.ReviewRequestId, domain.HumanReviewDecision(stored.Decision.String()), stored.Reason)
	if err != nil {
		return invalid()
	}
	result := response.Msg.OriginalResult
	if result.ApplicationId != command.ApplicationID.String() {
		return invalid()
	}
	record := domain.ApplicationReview{Command: original, ReviewedAt: response.Msg.ReviewedAt.AsTime(),
		Result: domain.ReviewResult{ApplicationID: original.ApplicationID, DecisionAccepted: result.DecisionAccepted, Status: domain.ApplicationStatus(result.Status.String())}}
	if domain.ValidateReviewResult(command, record) != nil {
		return invalid()
	}
	return record, nil
}
