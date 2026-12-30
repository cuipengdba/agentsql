package adminapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
)

func validateReviewEvent(e model.AuditLog, tenant, db string, o accessreport.Observation) string {
	if e.TenantID != tenant || e.ID != o.AuditID || tenant == "" {
		return "missing"
	}
	if !reviewCandidate(e, tenant, db, o.Record()) {
		return "conflict"
	}
	if o.Agent == "" || o.Source == "" {
		return "query_only"
	}
	if o.Agent != *e.AgentID || o.Source != *e.DatasourceID {
		return "conflict"
	}
	var details struct {
		Fixture *accessreport.AuditFixture `json:"fixture_review"`
	}
	if e.DetailsJSON == nil || json.Unmarshal([]byte(*e.DetailsJSON), &details) != nil || details.Fixture == nil {
		return "query_only"
	}
	f := details.Fixture
	if f.Channel != o.Channel {
		return "conflict"
	}
	if o.Outcome == "allow" && f.Scope == "" {
		return "query_only"
	}
	if f.Scope != o.Scope {
		return "conflict"
	}
	return "matched"
}

func (h *Handler) batchReview(w http.ResponseWriter, r *http.Request, actor rbac.Principal, body []byte) {
	batch, err := accessreport.DecodeBatch(body)
	if err != nil {
		h.fail(w, 400, "invalid review batch")
		return
	}
	report, err := batch.Compare(time.Now().UTC())
	if err != nil {
		h.fail(w, 422, "invalid plan, round or authorization baseline")
		return
	}
	canAudit := actor.Has(rbac.PermissionAuditView)
	var refs []int64
	for _, v := range report.Findings {
		if canAudit && v.Sample != nil && v.Sample.AuditID > 0 && v.Sample.Outcome != "error" {
			refs = append(refs, v.Sample.AuditID)
		}
	}
	var events map[int64]model.AuditLog
	if len(refs) > 0 {
		events, err = h.deps.Runtime.Store.AuditLogs().FindReviewReferences(r.Context(), refs)
		if err != nil {
			h.internal(w, err)
			return
		}
	}
	for i := range report.Findings {
		row := &report.Findings[i]
		switch {
		case !canAudit:
			row.Audit = "forbidden"
		case row.Sample == nil || row.Sample.AuditID <= 0 || row.Sample.Outcome == "error":
			row.Audit = "missing"
		default:
			row.Audit = validateReviewEvent(events[row.Sample.AuditID], actor.TenantID, report.Database, *row.Sample)
		}
	}
	h.ok(w, report)
}

// Read a recorded fixture event. The request assigns a case and phase only.
// Its result, target, channel, timestamp and decision come from the audit log.
func (h *Handler) captureReview(w http.ResponseWriter, r *http.Request, actor rbac.Principal, body []byte) {
	if !actor.Has(rbac.PermissionAuditView) {
		h.fail(w, 403, "forbidden")
		return
	}
	var req struct {
		Plan     string `json:"plan_sha256"`
		Round    string `json:"round"`
		Baseline string `json:"baseline"`
		Case     int    `json:"case"`
		Phase    string `json:"phase"`
		Audit    string `json:"audit_id"`
	}
	if len(body) > 2048 || json.Unmarshal(body, &req) != nil {
		h.fail(w, 400, "invalid capture reference")
		return
	}
	id, err := strconv.ParseInt(req.Audit, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != req.Audit {
		h.fail(w, 400, "invalid audit reference")
		return
	}
	events, err := h.deps.Runtime.Store.AuditLogs().FindReviewReferences(r.Context(), []int64{id})
	if err != nil {
		h.internal(w, err)
		return
	}
	entry := events[id]
	if entry.ID != id || entry.TenantID != actor.TenantID || entry.MCPTool == nil || *entry.MCPTool != "query" || entry.AgentID == nil || entry.DatasourceID == nil || entry.DBType == nil ||
		entry.DetailsJSON == nil || !accessreport.FixtureEnabled(actor.TenantID, *entry.AgentID, *entry.DatasourceID) {
		h.notFound(w)
		return
	}
	var details struct {
		Fixture *accessreport.AuditFixture `json:"fixture_review"`
	}
	if json.Unmarshal([]byte(*entry.DetailsJSON), &details) != nil || details.Fixture == nil {
		h.notFound(w)
		return
	}
	db := *entry.DBType
	if db == "pg" {
		db = "postgres"
	}
	f := details.Fixture
	outcome := entry.Decision
	if outcome == "warn" {
		outcome = "allow"
	}
	if f.Detail != "" {
		outcome = "error"
	}
	receipt := accessreport.Receipt{Format: accessreport.ReceiptFormat, Database: db, Plan: req.Plan, Round: req.Round, Baseline: req.Baseline, Records: []accessreport.Observation{{
		Case: req.Case, Channel: f.Channel, Phase: req.Phase, Agent: *entry.AgentID, Source: *entry.DatasourceID, Origin: "entry", At: entry.TS.UTC(), AuditID: id,
		Scope: f.Scope, Detail: f.Detail, Outcome: outcome,
	}}}
	if !receipt.ValidateCapture() {
		h.fail(w, 422, "incomplete fixture evidence")
		return
	}
	h.ok(w, receipt)
}
