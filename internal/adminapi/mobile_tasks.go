package adminapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/google/uuid"
)

type phoneTask struct {
	Template string `json:"template"`
	Purpose  string `json:"purpose"`
	Ticket   string `json:"ticket"`
	Minutes  int64  `json:"minutes"`
	Issued   int64  `json:"issued"`
	Proof    string `json:"proof"`
}

var mobileTicket = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,29}-[1-9][0-9]{0,11}$`)
var mobileIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

func (h *Handler) mobileTaskScope(ctx context.Context, p rbac.Principal, t config.MobilePresenceTemplate, until time.Time) (string, []byte, bool) {
	if t.TenantID != p.TenantID || t.UserID != p.UserID || !mobileIdentifier.MatchString(t.ID) || !mobileIdentifier.MatchString(t.AgentID) || !mobileIdentifier.MatchString(t.DatasourceID) || !(accessTableTarget{Schema: t.Schema, Table: t.Table}).valid() {
		return "", nil, false
	}
	s, err := h.deps.Runtime.Store.ReadAgentAccessSnapshot(ctx, t.AgentID, t.DatasourceID, false)
	if err != nil || s.Agent.TenantID != p.TenantID || s.Datasource.TenantID != p.TenantID || s.Datasource.DBType != "postgres" {
		return "", nil, false
	}
	sql := "SELECT 1 FROM " + t.Schema + "." + t.Table + " LIMIT 1"
	pg, err := parser.NewParser(model.DBDialect(s.Datasource.DBType))
	if err != nil {
		return "", nil, false
	}
	ast, err := pg.Parse(sql)
	if err != nil || !model.TaskReadOnlySelect(sql, ast) {
		return "", nil, false
	}
	v := evaluateAgentAccess(policy.NewResolver(), s, s.Agent, ast, true)
	if v.SQLState != "table_candidate" || len(v.SQLObjects) != 1 || (v.KeyExpiresAt != nil && until.After(*v.KeyExpiresAt)) {
		return "", nil, false
	}
	// Bind confirmation to access inputs only. Never include the wall clock or connection credentials.
	summary, err := json.Marshal([]any{t, v, s.Policies, s.MaskRules})
	return sql, summary, err == nil
}

func (h *Handler) mobileTasks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := h.taskReadGrantRequestPrincipal(w, r)
	if !ok {
		return
	}
	if r.URL.RawQuery != "" || h.deps.Config.DemoEnabled() {
		h.fail(w, 403, "forbidden")
		return
	}
	now := time.Now().UTC()
	if r.Method == http.MethodGet {
		items := []map[string]string{}
		for _, t := range h.deps.Config.MobilePresenceTemplates {
			if _, _, ok := h.mobileTaskScope(r.Context(), p, t, now); ok {
				items = append(items, map[string]string{"template": t.ID, "agent": t.AgentID, "source": t.DatasourceID, "table": t.Schema + "." + t.Table})
			}
		}
		h.ok(w, map[string]any{"items": items})
		return
	}
	var x phoneTask
	if decodeJSON(w, r, &x) != nil || !mobileTicket.MatchString(x.Ticket) || (x.Purpose != "check" && x.Purpose != "reconcile" && x.Purpose != "audit") || (x.Minutes != 5 && x.Minutes != 15 && x.Minutes != 30) {
		h.fail(w, 422, "invalid task")
		return
	}
	preview := r.URL.Path == "/api/v1/mobile/tasks/preview"
	if preview && x.Issued == 0 && x.Proof == "" {
		x.Issued = now.Unix()
	} else if preview || x.Issued > now.Unix() || x.Issued < now.Unix()-60 || len(x.Proof) != 64 {
		h.fail(w, 409, "preview expired")
		return
	}
	var t config.MobilePresenceTemplate
	for _, item := range h.deps.Config.MobilePresenceTemplates {
		if item.ID == x.Template {
			t = item
			break
		}
	}
	expiry := time.Unix(x.Issued, 0).UTC().Add(time.Duration(x.Minutes) * time.Minute)
	sql, summary, allowed := h.mobileTaskScope(r.Context(), p, t, expiry)
	if !allowed {
		h.fail(w, 403, "unavailable task")
		return
	}
	repo := h.deps.Runtime.Store.TaskReadGrantRequests()
	rules, err := repo.ReviewPolicy(r.Context(), t.DatasourceID)
	if err != nil || x.Minutes*60 > rules.MaxValiditySeconds {
		h.fail(w, 403, "unavailable validity")
		return
	}
	proof := x.Proof
	x.Proof = ""
	mac := hmac.New(sha256.New, h.tokenKey)
	if json.NewEncoder(mac).Encode([]any{"mobile-task-v1", x, summary, rules}) != nil {
		h.fail(w, 503, "unavailable")
		return
	}
	expected := hex.EncodeToString(mac.Sum(nil))
	if preview {
		x.Proof = expected
		h.ok(w, map[string]any{"input": x, "agent": t.AgentID, "source": t.DatasourceID, "table": t.Schema + "." + t.Table, "expires": expiry.Unix(), "max_uses": 1, "risk": rules.RiskLevel, "approvals": rules.RequiredApprovals})
		return
	}
	if !hmac.Equal([]byte(expected), []byte(proof)) {
		h.fail(w, 409, "preview changed")
		return
	}
	sealed, err := sealTaskGrantSQL(h.tokenKey, sql)
	if err != nil {
		h.internal(w, err)
		return
	}
	digest := sha256.Sum256([]byte(sql))
	uses := int64(1)
	row, err := repo.Create(r.Context(), model.TaskReadGrantRequest{
		ID: uuid.NewString(), TenantID: p.TenantID, RequesterUserID: p.UserID, AgentID: t.AgentID, DatasourceID: t.DatasourceID,
		SQLSHA256: hex.EncodeToString(digest[:]), SQLCiphertext: sealed, IdempotencyKey: "phone." + x.Purpose + "." + expected,
		ExpiresAt: expiry, MaxUses: &uses, TicketReference: x.Ticket,
	})
	if err != nil {
		h.fail(w, 409, "confirm task status")
		return
	}
	h.ok(w, map[string]any{"id": row.ID, "status": taskGrantRequestState(row, now), "ticket": row.TicketReference})
}
