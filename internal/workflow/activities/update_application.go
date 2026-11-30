package activities

import (
	"context"
	pb "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1"
)

func (a *Activities) UpdateApplicationStatusActivity(ctx context.Context, command *pb.UpdateApplicationStatusRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.updater.UpdateApplicationStatus(ctx, command); err != nil {
		return activityError(ctx, err)
	}
	return nil
}
