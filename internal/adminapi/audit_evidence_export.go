package adminapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/audit"
	"github.com/cuipengdba/agentsql/internal/compliance"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
)

func (handler *Handler) auditEvidenceExport(writer http.ResponseWriter, request *http.Request) {
	principal, ok := requestPrincipal(request)
	if !ok {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !principal.Has(rbac.PermissionAuditView) {
		handler.fail(writer, http.StatusForbidden, "forbidden")
		return
	}
	query := request.URL.Query()
	if len(query) != 2 || len(query["from"]) != 1 || len(query["until"]) != 1 {
		handler.fail(writer, http.StatusBadRequest, "exactly one from and until are required")
		return
	}
	from, fromErr := time.Parse(time.RFC3339Nano, query.Get("from"))
	until, untilErr := time.Parse(time.RFC3339Nano, query.Get("until"))
	generated := time.Now().UTC()
	if fromErr != nil || untilErr != nil || until.After(generated) ||
		compliance.VerifyEvidenceWindow(principal.TenantID, from, until) != nil {
		handler.fail(writer, http.StatusBadRequest, "a completed time window of up to 24 hours is required")
		return
	}
	ctx := request.Context()
	logs, err := handler.deps.Runtime.Store.AuditLogs().EvidenceWindow(ctx, from, until, compliance.MaximumEvidenceEvents+1)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	if len(logs) > compliance.MaximumEvidenceEvents {
		handler.fail(writer, http.StatusUnprocessableEntity, "too many audit events. Choose a shorter time window")
		return
	}
	archive, scope, err := compliance.BuildAuditEvidence(principal.TenantID, from, until, generated, logs)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	payload, err := json.Marshal(scope)
	if err != nil {
		handler.internal(writer, err)
		return
	}
	recorder := handler.deps.Runtime.ManagementAudit
	if recorder == nil {
		handler.internal(writer, errors.New("audit evidence export recorder unavailable"))
		return
	}
	action, actorType, actorID, details := audit.ActionAuditExport, "admin", principal.UserID, string(payload)
	if _, err := recorder.Record(ctx, model.AuditLog{
		TenantID: principal.TenantID, Decision: "allow", Action: &action, ActorType: &actorType,
		ActorID: &actorID, DetailsJSON: &details,
	}); err != nil {
		handler.internal(writer, err)
		return
	}
	// A slow snapshot or audit write can span a token or permission change.
	// Recheck the same session and effective role before streaming any bytes.
	token, ok := requestTokenPayload(request)
	now := time.Now()
	if !ok || token.Expires <= now.Unix() {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	active, err := handler.deps.Runtime.Store.AdminSessions().ValidateAccessToken(ctx, token.JTI, token.SessionID, now)
	if err != nil || !active {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	current, err := handler.rbac.Principal(ctx, principal.TenantID, principal.UserID)
	if err != nil || current.Username != principal.Username {
		handler.fail(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !current.Has(rbac.PermissionAuditView) {
		handler.fail(writer, http.StatusForbidden, "forbidden")
		return
	}
	writer.Header().Set("Content-Type", "application/zip")
	writer.Header().Set("Content-Disposition", "attachment; filename=agentsql-audit-evidence.zip")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = writer.Write(archive)
}
