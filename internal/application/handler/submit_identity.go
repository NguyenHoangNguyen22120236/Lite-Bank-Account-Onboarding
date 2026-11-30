package handler

import (
	"context"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/interceptors"

	"connectrpc.com/connect"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
)

type SubmitIdentityService interface {
	SubmitIdentity(context.Context, string, *domain.Identity) (domain.Application, error)
}

func (h *Handler) SubmitIdentity(ctx context.Context, req *connect.Request[onboardingv1.SubmitIdentityRequest]) (*connect.Response[onboardingv1.SubmitIdentityResponse], error) {
	var identity *domain.Identity
	if input := req.Msg.GetIdentity(); input != nil {
		identity = &domain.Identity{IDNumber: input.GetIdNumber(), FullName: input.GetFullName(),
			DateOfBirth: input.GetDateOfBirth(), IDExpiryDate: input.GetIdExpiryDate(),
			PhoneNumber: input.GetPhoneNumber(), Email: input.Email}
	}
	app, err := h.submitIdentity.SubmitIdentity(ctx, req.Msg.GetApplicationId(), identity)
	if err != nil {
		return nil, err
	}
	status, ok := onboardingv1.ApplicationStatus_value[string(app.Status)]
	if !app.Status.Valid() || !ok {
		return nil, interceptors.NewResponseMappingError(app.ApplicationID.String())
	}
	return connect.NewResponse(&onboardingv1.SubmitIdentityResponse{
		ApplicationId: app.ApplicationID.String(), Status: onboardingv1.ApplicationStatus(status),
	}), nil
}
