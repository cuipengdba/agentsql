package chatbi

import "errors"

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
