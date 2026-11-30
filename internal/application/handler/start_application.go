package handler

import (
	"context"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/interceptors"

	"connectrpc.com/connect"

	onboardingv1 "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/domain"
)

type StartApplicationService interface {
	StartApplication(context.Context, string) (domain.Application, error)
}

func (h *Handler) StartApplication(ctx context.Context, req *connect.Request[onboardingv1.StartApplicationRequest]) (*connect.Response[onboardingv1.StartApplicationResponse], error) {
	app, err := h.startApplication.StartApplication(ctx, req.Msg.GetRequestId())
	if err != nil {
		return nil, err
	}
	status, ok := onboardingv1.ApplicationStatus_value[string(app.Status)]
	if !app.Status.Valid() || !ok {
		return nil, interceptors.NewResponseMappingError(app.ApplicationID.String())
	}
	return connect.NewResponse(&onboardingv1.StartApplicationResponse{
		ApplicationId: app.ApplicationID.String(),
		Status:        onboardingv1.ApplicationStatus(status),
	}), nil
}
