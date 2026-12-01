package activities

import (
	"context"
	"go.temporal.io/sdk/temporal"
)

// Identity remains inside the Activity; only the screening result enters history.
func (a *Activities) ScreenSanctionsActivity(ctx context.Context, applicationID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	identity, err := a.reader.GetApplicationIdentity(ctx, applicationID)
	if err != nil {
		return false, activityError(ctx, err)
	}
	if identity == nil {
		return false, temporal.NewNonRetryableApplicationError("identity response missing", "RPCFailedPrecondition", nil)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	clear, err := a.screener.ScreenSanctions(ctx, identity)
	if err != nil {
		return false, activityError(ctx, err)
	}
	return clear, nil
}
