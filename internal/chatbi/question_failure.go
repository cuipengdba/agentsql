package chatbi

import (
	"context"
	"errors"
)

var errPendingApproval = errors.Join(ErrGateway, errors.New("approval required"))
var errQueryDenied = errors.Join(ErrGateway, errors.New("query denied"))

// Only fixed categories cross the stream or persist with a failed turn.
// A transport failure is not evidence of a particular authorization decision.
func questionFailureCode(err error) string {
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return "session_expired"
	case errors.Is(err, errManagedCountIncomplete):
		return managedCountIncompleteCode
	case errors.Is(err, errGatewayQueryShape):
		return gatewayQueryShapeCode
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, errPendingApproval):
		return "pending_approval"
	case errors.Is(err, errQueryDenied), errors.Is(err, ErrGatewaySourceDenied):
		return "access_denied"
	case errors.Is(err, ErrGateway):
		return "gateway_unconfirmed"
	case errors.Is(err, ErrModel):
		return "model_failed"
	case errors.Is(err, ErrBusy), errors.Is(err, ErrConflict):
		return "conversation_changed"
	case errors.Is(err, ErrNotFound):
		return "resource_unavailable"
	case errors.Is(err, ErrUnavailable):
		return "service_unavailable"
	default:
		return ""
	}
}
