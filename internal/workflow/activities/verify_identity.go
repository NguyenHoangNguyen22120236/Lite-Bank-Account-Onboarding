package activities

import (
	"context"
	"go.temporal.io/sdk/temporal"
)

// Identity never crosses the Activity boundary into workflow history.
func (a *Activities) VerifyIdentityActivity(ctx context.Context, applicationID string) (bool, error) {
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
	verified, err := a.verifier.VerifyIdentity(ctx, identity)
	if err != nil {
		return false, activityError(ctx, err)
	}
	return verified, nil
}
