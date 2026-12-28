package chatbi

import (
	"context"
	"errors"
	"net"
	"net/http"
)

// Only administrator probes receive a fixed diagnostic. Normal questions retain
// ErrModel and never include upstream responses, transport errors or addresses.
type modelProbeKey struct{}
type modelProbeIssue string

func (e modelProbeIssue) Error() string { return ErrModel.Error() }
func (e modelProbeIssue) Unwrap() error { return ErrModel }

func modelFailure(ctx context.Context, issue modelProbeIssue) error {
	if ctx.Value(modelProbeKey{}) == true {
		return issue
	}
	return ErrModel
}

func modelTransportFailure(ctx context.Context, err error) error {
	var n net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &n) && n.Timeout()) {
		if ctx.Value(modelProbeKey{}) != true {
			return errors.Join(ErrModel, context.DeadlineExceeded)
		}
		return modelFailure(ctx, "timeout")
	}
	return modelFailure(ctx, "network")
}

func modelStatusFailure(ctx context.Context, status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return modelFailure(ctx, "credentials")
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return modelFailure(ctx, "endpoint")
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return modelFailure(ctx, "timeout")
	case http.StatusTooManyRequests:
		return modelFailure(ctx, "quota")
	default:
		return ErrModel
	}
}

func failModelProbe(w http.ResponseWriter, err error) {
	var issue modelProbeIssue
	if errors.As(err, &issue) {
		switch issue {
		case "credentials", "endpoint", "network", "timeout", "quota", "format":
			w.Header().Set("X-AgentSQL-Model-Issue", string(issue))
		}
	}
	failure(w, ErrModel)
}
