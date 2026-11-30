package handler

import (
	"context"

	"connectrpc.com/connect"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
)

type AcceptTermsService interface {
	AcceptTerms(context.Context, string, string) error
}

func (h *Handler) AcceptTerms(ctx context.Context, req *connect.Request[onboardingv1.AcceptTermsRequest]) (*connect.Response[onboardingv1.AcceptTermsResponse], error) {
	if err := h.acceptTerms.AcceptTerms(ctx, req.Msg.GetApplicationId(), req.Msg.GetTermId()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&onboardingv1.AcceptTermsResponse{Accepted: true}), nil
}
