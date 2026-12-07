package adminapi

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

func (handler *Handler) queryAdmissionSummary(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	query := request.URL.Query()
	hours := 1
	if values, present := query["hours"]; present {
		if len(values) != 1 {
			handler.fail(writer, http.StatusBadRequest, "hours must be one integer from 1 to 24")
			return
		}
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 || parsed > 24 {
			handler.fail(writer, http.StatusBadRequest, "hours must be one integer from 1 to 24")
			return
		}
		hours = parsed
	}
	if !handler.deps.Config.Store.SharedQueryBudget {
		handler.fail(writer, http.StatusServiceUnavailable, "PostgreSQL shared query admission is disabled")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
	defer cancel()
	summary, err := handler.deps.Runtime.Store.SharedGatewayRateBudget().Summary(ctx, hours)
	if err != nil {
		handler.fail(writer, http.StatusServiceUnavailable, "shared query admission summary unavailable")
		return
	}
	handler.ok(writer, summary)
}
