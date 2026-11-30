package handler

import (
	"context"

	"connectrpc.com/connect"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
)

type GetApplicationIdentityService interface {
	GetApplicationIdentity(context.Context, string) (*domain.Identity, error)
}

func (h *Handler) GetApplicationIdentity(ctx context.Context, req *connect.Request[onboardingv1.GetApplicationIdentityRequest]) (*connect.Response[onboardingv1.GetApplicationIdentityResponse], error) {
	identity, err := h.getIdentity.GetApplicationIdentity(ctx, req.Msg.GetApplicationId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&onboardingv1.GetApplicationIdentityResponse{Identity: &onboardingv1.IdentityInfo{
		IdNumber: identity.IDNumber, FullName: identity.FullName, DateOfBirth: identity.DateOfBirth, IdExpiryDate: identity.IDExpiryDate, PhoneNumber: identity.PhoneNumber, Email: identity.Email,
	}}), nil
}
