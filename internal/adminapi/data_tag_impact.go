package adminapi

import (
	"errors"
	"net/http"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

func (handler *Handler) dataTagImpact(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Add("Vary", "Authorization")
	principal, ok := handler.dataTagPermission(writer, request)
	if !ok {
		return
	}
	if !principal.Has(rbac.PermissionStrategyManage) {
		handler.fail(writer, http.StatusForbidden, "strategy management permission is required")
		return
	}
	if request.URL.RawQuery != "" {
		handler.fail(writer, http.StatusBadRequest, "tag impact does not accept query parameters")
		return
	}
	impact, err := handler.deps.Runtime.Store.DataTagImpact(request.Context(), request.PathValue("key"))
	switch {
	case errors.Is(err, store.ErrDataTagImpactLimit):
		handler.fail(writer, http.StatusUnprocessableEntity, "tag impact exceeds 256 column associations")
	case errors.Is(err, store.ErrNotFound):
		handler.fail(writer, http.StatusNotFound, "data tag not found")
	case errors.Is(err, store.ErrInvalidDataTag):
		handler.fail(writer, http.StatusBadRequest, "invalid data tag key")
	case err != nil:
		handler.internal(writer, err)
	default:
		handler.ok(writer, impact)
	}
}
