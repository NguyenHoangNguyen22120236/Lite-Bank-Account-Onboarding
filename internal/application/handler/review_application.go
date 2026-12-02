package handler

import (
	"connectrpc.com/connect"
	"context"
	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/interceptors"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type ReviewApplicationService interface {
	ReviewApplication(context.Context, string, string, domain.HumanReviewDecision, *string) (domain.ReviewResult, error)
}

type RecordApplicationReviewService interface {
	RecordApplicationReview(context.Context, string, string, domain.HumanReviewDecision, *string) (domain.ApplicationReview, error)
}

func reviewResponse(result domain.ReviewResult) (*pb.ReviewApplicationResponse, error) {
	status, ok := pb.ApplicationStatus_value[string(result.Status)]
	if !ok || (result.Status != domain.ApplicationStatusApproved && result.Status != domain.ApplicationStatusRejected) || !result.DecisionAccepted {
		return nil, interceptors.NewResponseMappingError(result.ApplicationID.String())
	}
	return &pb.ReviewApplicationResponse{ApplicationId: result.ApplicationID.String(), DecisionAccepted: result.DecisionAccepted, Status: pb.ApplicationStatus(status)}, nil
}

func (h *Handler) ReviewApplication(ctx context.Context, req *connect.Request[pb.ReviewApplicationRequest]) (*connect.Response[pb.ReviewApplicationResponse], error) {
	result, err := h.review.ReviewApplication(ctx, req.Msg.ApplicationId, req.Msg.ReviewRequestId, domain.HumanReviewDecision(req.Msg.Decision.String()), req.Msg.Reason)
	if err != nil {
		return nil, err
	}
	response, err := reviewResponse(result)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (h *Handler) RecordApplicationReview(ctx context.Context, req *connect.Request[pb.RecordApplicationReviewRequest]) (*connect.Response[pb.RecordApplicationReviewResponse], error) {
	record, err := h.recordReview.RecordApplicationReview(ctx, req.Msg.ApplicationId, req.Msg.ReviewRequestId, domain.HumanReviewDecision(req.Msg.Decision.String()), req.Msg.Reason)
	if err != nil {
		return nil, err
	}
	result, err := reviewResponse(record.Result)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.RecordApplicationReviewResponse{
		OriginalRequest: &pb.ReviewApplicationRequest{ApplicationId: record.Command.ApplicationID.String(), ReviewRequestId: record.Command.ReviewRequestID.String(), Decision: pb.HumanReviewDecision(pb.HumanReviewDecision_value[string(record.Command.Decision)]), Reason: record.Command.Reason},
		OriginalResult:  result, ReviewedAt: timestamppb.New(record.ReviewedAt),
	}), nil
}
