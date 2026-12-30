package adminapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

// Confirmation is deliberately short lived and node local. On failover the
// administrator reviews a fresh snapshot. Only the hash of a ticket is kept.
type bindingReview struct {
	tenant, operator string
	input            store.SQLBotBinding
	scope            [32]byte
	until            time.Time
}
type bindingReviewCache struct {
	mu      sync.Mutex
	pending map[[32]byte]bindingReview
}

func (c *bindingReviewCache) add(r bindingReview) (string, bool) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false
	}
	token := hex.EncodeToString(raw[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = make(map[[32]byte]bindingReview)
	}
	now := time.Now()
	n := 0
	for k, v := range c.pending {
		if !now.Before(v.until) {
			delete(c.pending, k)
			continue
		}
		if v.tenant == r.tenant && v.operator == r.operator {
			n++
		}
	}
	if len(c.pending) >= 512 || n >= 12 {
		return "", false
	}
	c.pending[sha256.Sum256([]byte(token))] = r
	return token, true
}

func (c *bindingReviewCache) take(t string, p rbac.Principal) (bindingReview, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := sha256.Sum256([]byte(t))
	r, ok := c.pending[key]
	if !ok || p.UserID != r.operator || p.TenantID != r.tenant {
		return bindingReview{}, false
	}
	delete(c.pending, key)
	return r, time.Now().Before(r.until)
}

func bindingPolicyView(snapshot store.AgentAccessSnapshot) []agentAccessInventoryPolicy {
	result := agentAccessInventory{Policies: make([]agentAccessInventoryPolicy, 0, len(snapshot.Policies))}
	for _, row := range snapshot.Policies {
		item := agentAccessInventoryPolicy{Revision: row.Revision, ID: row.ID, ObjectType: row.ObjectType, ObjectName: row.ObjectName, Action: row.Action, RowFilter: row.RowFilter != nil}
		if row.Columns != nil || row.ObjectType == "column" {
			item.ColumnScope = "configured"
			switch {
			case row.Columns != nil:
				for _, column := range strings.Split(*row.Columns, ",") {
					if column = strings.TrimSpace(column); column != "" {
						item.OutputColumns = append(item.OutputColumns, column)
					}
				}
			case row.RelationBinding != nil:
				for _, column := range row.ColumnPermissions {
					if column.Usage == "output" && column.RelationEnrollmentID == row.RelationBinding.ID {
						item.OutputColumns = append(item.OutputColumns, column.ColumnName)
					}
				}
			}
		}
		if row.RelationBinding != nil {
			item.BindingStatus = row.RelationBinding.Status
		}
		result.Policies = append(result.Policies, item)
	}
	return result.Policies
}

// Fingerprint internal metadata, never serialize it to the client. A change in
// policy, mask, identity, connection or credential requires a new review.
func qaScope(snapshot store.AgentAccessSnapshot, b store.SQLBotBinding) ([32]byte, bool) {
	agent, source := snapshot.Agent, snapshot.Datasource
	state := evaluateAgentAccess(nil, snapshot, agent, nil, false)
	if agent.ID != b.AgentID || source.ID != b.DatasourceID || agent.TenantID != b.TenantID || source.TenantID != b.TenantID ||
		agent.TaskGrantID != "" || agent.Level != "readonly" || state.EffectiveLevel != "readonly" || state.KeyState != "conditions_met" ||
		(source.DBType != "postgres" && (source.DBType != "mysql" || b.SchemaName != source.Database)) {
		return [32]byte{}, false
	}
	hasAllow := false
	for _, row := range snapshot.Policies {
		if row.AgentID != agent.ID || row.DatasourceID != source.ID || row.TenantID != b.TenantID || row.LegacyUnrepresentable {
			return [32]byte{}, false
		}
		if row.Action == "allow" {
			hasAllow = true
		}
	}
	if !hasAllow {
		return [32]byte{}, false
	}
	snapshot.ReadAt = time.Time{}
	wire, err := json.Marshal(snapshot)
	if err != nil {
		return [32]byte{}, false
	}
	return sha256.Sum256(wire), true
}

func (h *Handler) reviewOperator(w http.ResponseWriter, r *http.Request) (rbac.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := h.sqlbotBindingOperator(w, r)
	if ok && !p.Has(rbac.PermissionStrategyManage) {
		h.fail(w, 403, "policy review required")
		return p, false
	}
	return p, ok
}

func (h *Handler) previewQABinding(w http.ResponseWriter, r *http.Request) {
	p, ok := h.reviewOperator(w, r)
	if !ok {
		return
	}
	var input store.SQLBotBinding
	if decodeJSON(w, r, &input) != nil || !input.Enabled || input.ID != "" || input.Revision != 0 ||
		input.TenantID != "" && input.TenantID != p.TenantID || !input.UpdatedAt.IsZero() || !input.CreatedAt.IsZero() {
		h.fail(w, 422, "invalid active mapping")
		return
	}
	input.TenantID = p.TenantID
	if !store.ValidNewQABinding(input) {
		h.fail(w, 422, "invalid mapping fields")
		return
	}
	if !h.sqlbotBindingReferences(w, r, input) {
		return
	}
	snapshot, err := h.deps.Runtime.Store.ReadAgentAccessSnapshot(r.Context(), input.AgentID, input.DatasourceID, false)
	if err != nil {
		h.fail(w, 422, "scope unavailable")
		return
	}
	scope, ok := qaScope(snapshot, input)
	if !ok {
		h.fail(w, 422, "review requires a current read-only agent with configured access")
		return
	}
	until := time.Now().UTC().Add(3 * time.Minute)
	token, ok := h.bindingReviews.add(bindingReview{tenant: p.TenantID, operator: p.UserID, input: input, scope: scope, until: until})
	if !ok {
		h.fail(w, 429, "review capacity reached")
		return
	}
	h.ok(w, map[string]any{"ticket": token, "expires_at": until, "agent_id": input.AgentID,
		"workspace_id": input.WorkspaceID, "sqlbot_user_id": input.SQLBotUserID, "agentsql_user_id": input.AgentSQLUserID,
		"datasource_id": input.DatasourceID, "schema_name": input.SchemaName, "policies": bindingPolicyView(snapshot),
		"assessment": evaluateAgentAccess(nil, snapshot, snapshot.Agent, nil, false), "mask_count": len(snapshot.MaskRules)})
}

func (h *Handler) confirmQABinding(w http.ResponseWriter, r *http.Request) {
	p, ok := h.reviewOperator(w, r)
	if !ok {
		return
	}
	var confirm struct {
		Ticket string `json:"ticket"`
	}
	if decodeJSON(w, r, &confirm) != nil || len(confirm.Ticket) != 64 {
		h.fail(w, 422, "confirmation required")
		return
	}
	review, ok := h.bindingReviews.take(confirm.Ticket, p)
	if !ok {
		h.fail(w, 412, "preview expired or unavailable")
		return
	}
	if !h.sqlbotBindingReferences(w, r, review.input) {
		return
	}
	bound, credential, err := h.deps.Runtime.Store.CreateReviewedBinding(r.Context(), review.input, p.UserID, func(current store.AgentAccessSnapshot) bool {
		scope, valid := qaScope(current, review.input)
		return valid && scope == review.scope && time.Now().Before(review.until)
	})
	if err != nil {
		h.sqlbotBindingError(w, err)
		return
	}
	h.ok(w, map[string]any{"binding": bound, "connector_token": credential})
}
