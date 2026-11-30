package clients

import (
	"errors"

	"connectrpc.com/connect"
)

// Discard messages, details, metadata and raw causes received from RPC peers.
func sanitizeRPCError(err error) error {
	return connect.NewError(connect.CodeOf(err), errors.New("internal service RPC failed"))
}
