package handler

import (
	"context"

	"connectrpc.com/connect"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/interceptors"
)

type UpdateApplicationStatusService interface {
	UpdateApplicationStatus(context.Context, string, domain.ApplicationStatus, domain.ApplicationStatus, *domain.RejectedAtStep) (domain.Application, error)
}

func (h *Handler) UpdateApplicationStatus(ctx context.Context, req *connect.Request[onboardingv1.UpdateApplicationStatusRequest]) (*connect.Response[onboardingv1.UpdateApplicationStatusResponse], error) {
	var step *domain.RejectedAtStep
	if req.Msg.RejectedAtStep != nil {
		value := domain.RejectedAtStep(req.Msg.RejectedAtStep.String())
		step = &value
	}
	app, err := h.updateStatus.UpdateApplicationStatus(ctx, req.Msg.GetApplicationId(), domain.ApplicationStatus(req.Msg.GetExpectedStatus().String()), domain.ApplicationStatus(req.Msg.GetNewStatus().String()), step)
	if err != nil {
		return nil, err
	}
	status, ok := onboardingv1.ApplicationStatus_value[string(app.Status)]
	if !app.Status.Valid() || !ok {
		return nil, interceptors.NewResponseMappingError(app.ApplicationID.String())
	}
	return connect.NewResponse(&onboardingv1.UpdateApplicationStatusResponse{ApplicationId: app.ApplicationID.String(), Status: onboardingv1.ApplicationStatus(status)}), nil
}
