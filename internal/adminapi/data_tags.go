package adminapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

func (handler *Handler) dataTagPermission(writer http.ResponseWriter, request *http.Request) (rbac.Principal, bool) {
	principal, ok := requestPrincipal(request)
	if !ok || !principal.Has(rbac.PermissionDatasourceManage) {
		handler.fail(writer, http.StatusForbidden, "datasource management permission is required to inspect tagged columns")
		return rbac.Principal{}, false
	}
	return principal, true
}

func (handler *Handler) dataTagsList(writer http.ResponseWriter, request *http.Request) {
	if _, ok := handler.dataTagPermission(writer, request); !ok {
		return
	}
	query := request.URL.Query()
	limit := 100
	if query.Has("limit") {
		var err error
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil {
			handler.fail(writer, http.StatusBadRequest, "invalid tag page limit")
			return
		}
	}
	tags, err := handler.deps.Runtime.Store.ListDataTags(request.Context(), query.Get("after"), limit)
	if err != nil {
		handler.dataTagFailure(writer, err)
		return
	}
	handler.ok(writer, tags)
}

func (handler *Handler) dataTagCreate(writer http.ResponseWriter, request *http.Request) {
	principal, ok := handler.dataTagPermission(writer, request)
	if !ok {
		return
	}
	var input struct {
		Key         string `json:"key"`
		DisplayName string `json:"display_name"`
	}
	if decodeJSON(writer, request, &input) != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid data tag request")
		return
	}
	tag, err := handler.deps.Runtime.Store.CreateDataTag(request.Context(), principal.UserID, input.Key, input.DisplayName)
	if err != nil {
		handler.dataTagFailure(writer, err)
		return
	}
	handler.ok(writer, tag)
}

func (handler *Handler) dataTagColumns(writer http.ResponseWriter, request *http.Request) {
	if _, ok := handler.dataTagPermission(writer, request); !ok {
		return
	}
	const limit = 256
	columns, err := handler.deps.Runtime.Store.ListTaggedPolicyColumns(request.Context(), request.PathValue("key"), request.URL.Query().Get("policy_id"), limit+1)
	if err != nil {
		handler.dataTagFailure(writer, err)
		return
	}
	if len(columns) > limit {
		handler.fail(writer, http.StatusUnprocessableEntity, "tag scope exceeds the review limit")
		return
	}
	handler.ok(writer, columns)
}

func (handler *Handler) dataTagAttach(writer http.ResponseWriter, request *http.Request) {
	principal, ok := handler.dataTagPermission(writer, request)
	if !ok {
		return
	}
	var input struct {
		PolicyID       string `json:"policy_id"`
		ColumnOrdinal  int    `json:"column_ordinal"`
		PolicyRevision int64  `json:"policy_revision"`
	}
	if decodeJSON(writer, request, &input) != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid tagged column request")
		return
	}
	column, err := handler.deps.Runtime.Store.AttachDataTagColumn(request.Context(), principal.UserID,
		request.PathValue("key"), input.PolicyID, input.ColumnOrdinal, input.PolicyRevision)
	if err != nil {
		handler.dataTagFailure(writer, err)
		return
	}
	handler.ok(writer, column)
}

func (handler *Handler) dataTagFailure(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidDataTag):
		handler.fail(writer, http.StatusUnprocessableEntity, "invalid data tag or column")
	case errors.Is(err, store.ErrNotFound):
		handler.fail(writer, http.StatusNotFound, "policy not found")
	case errors.Is(err, store.ErrDataTagConflict):
		handler.fail(writer, http.StatusConflict, "data tag already exists")
	case errors.Is(err, store.ErrTaggedColumnRevision):
		handler.fail(writer, http.StatusConflict, "tag or enrolled column state changed")
	default:
		handler.internal(writer, err)
	}
}

func (handler *Handler) dataTagRestrictionPreview(writer http.ResponseWriter, request *http.Request) {
	if _, ok := handler.dataTagPermission(writer, request); !ok {
		return
	}
	plan, err := handler.deps.Runtime.Store.PreviewTaggedPolicyRestriction(request.Context(), request.PathValue("key"), request.PathValue("policy"))
	if err != nil {
		handler.dataTagFailure(writer, err)
		return
	}
	handler.ok(writer, plan)
}

func (handler *Handler) dataTagRestrictionApply(writer http.ResponseWriter, request *http.Request) {
	principal, ok := handler.dataTagPermission(writer, request)
	if !ok {
		return
	}
	var input struct {
		Digest string `json:"digest"`
	}
	if decodeJSON(writer, request, &input) != nil {
		handler.fail(writer, http.StatusBadRequest, "invalid tag restriction request")
		return
	}
	plan, err := handler.deps.Runtime.RestrictTaggedPolicy(request.Context(), principal.UserID, request.PathValue("key"),
		request.PathValue("policy"), input.Digest)
	if err != nil {
		handler.dataTagFailure(writer, err)
		return
	}
	handler.ok(writer, plan)
}
