package activities

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"go.temporal.io/sdk/temporal"
)

// No raw dependency error or details may be serialized into Temporal failures.
func activityError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) || connect.CodeOf(err) == connect.CodeCanceled {
		return temporal.NewCanceledError()
	}
	code := connect.CodeOf(err)
	kind := "RPCUnknown"
	switch code {
	case connect.CodeUnavailable:
		kind = "RPCUnavailable"
	case connect.CodeResourceExhausted:
		kind = "RPCResourceExhausted"
	case connect.CodeDeadlineExceeded:
		kind = "RPCDeadlineExceeded"
	case connect.CodeInternal:
		kind = "RPCInternal"
	case connect.CodeInvalidArgument, connect.CodeNotFound, connect.CodeAlreadyExists,
		connect.CodeFailedPrecondition, connect.CodeUnauthenticated, connect.CodePermissionDenied, connect.CodeUnimplemented:
		return temporal.NewNonRetryableApplicationError("internal service request requires reconciliation", "RPC"+code.String(), nil)
	}
	return temporal.NewApplicationError("internal service request failed", kind)
}
