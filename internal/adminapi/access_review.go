package adminapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"

	"github.com/cuipengdba/agentsql/internal/accessreport"
)

// The browser must not round an int64 audit reference. The CLI keeps its
// numeric schema; only the management API represents the ID as decimal text.
type reviewRow struct {
	accessreport.Check
	AuditID int64 `json:"audit_id,omitempty,string"`
}

// Compare supplied synthetic evidence only. Never run queries, resolve
// employees or treat an imported audit number as proof of an audit event.
func (h *Handler) accessReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := requestPrincipal(r)
	if !ok || !canCompareMCP(actor) || h.deps.Config.DemoEnabled() {
		h.fail(w, http.StatusForbidden, "forbidden")
		return
	}
	mode := r.PathValue("mode")
	bad := func() { h.fail(w, http.StatusBadRequest, "invalid synthetic access records") }
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		bad()
		return
	}
	limit := int64(accessreport.MaxBytes)
	if mode == "batch" {
		limit = accessreport.BatchMaxBytes
	}
	if mode == "compare" {
		limit = 2*limit + 3
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		bad()
		return
	}
	switch mode {
	case "capture":
		h.captureReview(w, r, actor, raw)
	case "batch":
		h.batchReview(w, r, actor, raw)
	case "evidence":
		// Narrow the candidate set using the same tenant-scoped reader as Audit.
		// Matching a reference is necessary, never sufficient for human review.
		if !actor.Has(rbac.PermissionAuditView) {
			h.fail(w, http.StatusForbidden, "forbidden")
			return
		}
		db, items, e := accessreport.Decode(raw, true)
		if e != nil || len(items) != 1 || items[0].AuditID <= 0 || items[0].Outcome == "error" {
			bad()
			return
		}
		row := items[0]
		page, e := h.deps.Runtime.Store.AuditLogs().FindReviewReferences(r.Context(), []int64{row.AuditID})
		if e != nil {
			h.internal(w, e)
			return
		}
		found := false
		for _, entry := range page {
			if reviewCandidate(entry, actor.TenantID, db, row) {
				found = true
				break
			}
		}
		h.ok(w, map[string]bool{"candidate": found})
	case "plan", "observations":
		db, records, err := accessreport.Decode(raw, mode == "observations")
		if err != nil {
			bad()
			return
		}
		rows := make([]reviewRow, len(records))
		for i, item := range records {
			rows[i] = reviewRow{accessreport.Check{Record: item}, item.AuditID}
		}
		reply := map[string]any{"database": db, "records": rows}
		if mode == "plan" {
			reply["plan_sha256"] = accessreport.PlanDigest(db, records)
		}
		h.ok(w, reply)
	case "compare":
		var files []json.RawMessage
		if json.Unmarshal(raw, &files) != nil || len(files) != 2 {
			bad()
			return
		}
		db, plan, err := accessreport.Decode(files[0], false)
		if err != nil {
			bad()
			return
		}
		other, actual, err := accessreport.Decode(files[1], true)
		if err != nil || other != db {
			bad()
			return
		}
		report, err := accessreport.Compare(db, plan, actual)
		if err != nil {
			bad()
			return
		}
		rows := make([]reviewRow, len(report.Checks))
		for i, item := range report.Checks {
			rows[i] = reviewRow{item, item.AuditID}
		}
		h.ok(w, map[string]any{"database": db, "records": rows, "passed": report.Passed, "cases": report.Cases, "anomalies": report.Anomalies, "expected_differences": report.ExpectedDifferences})
	default:
		h.notFound(w)
	}
}

func reviewCandidate(entry model.AuditLog, tenant, db string, r accessreport.Record) bool {
	if tenant == "" || entry.TenantID != tenant || entry.ID != r.AuditID || entry.DBType == nil || entry.MCPTool == nil || *entry.MCPTool != "query" || entry.AgentID == nil || entry.DatasourceID == nil {
		return false
	}
	if entry.TS.Before(r.At.Add(-time.Minute)) || entry.TS.After(r.At.Add(time.Minute)) {
		return false
	}
	if *entry.DBType != db && !(db == "postgres" && *entry.DBType == "pg") {
		return false
	}
	return (r.Outcome == "deny" && entry.Decision == "deny") || (r.Outcome == "allow" && (entry.Decision == "allow" || entry.Decision == "warn"))
}
