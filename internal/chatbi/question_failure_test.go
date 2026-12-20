package chatbi

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuestionFailureCodeDoesNotForwardDiagnosticText(t *testing.T) {
	for _, check := range []struct {
		err  error
		code string
	}{
		{ErrModel, "model_failed"},
		{ErrGateway, "gateway_unconfirmed"},
		{ErrConflict, "conversation_changed"},
		{ErrBusy, "conversation_changed"},
		{ErrUnauthenticated, "session_expired"},
		{ErrNotFound, "resource_unavailable"},
		{ErrUnavailable, "service_unavailable"},
		{errGatewayQueryShape, gatewayQueryShapeCode},
		{errManagedCountIncomplete, managedCountIncompleteCode},
		{errors.New("private text"), ""},
	} {
		require.Equal(t, check.code, questionFailureCode(fmt.Errorf("private diagnostic: %w", check.err)))
	}
}
