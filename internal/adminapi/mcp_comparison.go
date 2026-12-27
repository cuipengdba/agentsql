package adminapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/cuipengdba/agentsql/internal/rbac"
	"github.com/cuipengdba/agentsql/internal/store"
)

type mcpComparisonOption struct {
	AgentID      string   `json:"agent_id"`
	Name         string   `json:"name"`
	DatasourceID string   `json:"datasource_id"`
	Enabled      bool     `json:"enabled"`
	Groups       []string `json:"groups"`
}
type mcpComparisonOptionsResult struct {
	AgentID  string                `json:"agent_id"`
	Services []mcpComparisonOption `json:"services"`
}
type mcpComparisonReview struct {
	Digest    string `json:"digest"`
	ExpiresAt string `json:"expires_at"`
}
type mcpComparisonInput struct {
	DatasourceID string               `json:"datasource_id"`
	OtherAgentID string               `json:"other_agent_id"`
	Groups       []string             `json:"groups"`
	OtherGroups  []string             `json:"other_groups"`
	Review       *mcpComparisonReview `json:"review,omitempty"`
}

var errInvalidComparison = errors.New("invalid comparison")

func comparisonFields(raw []byte, fields map[string]any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return errInvalidComparison
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil || d.Decode(fields[name]) != nil {
			return errInvalidComparison
		}
		delete(fields, name)
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return errInvalidComparison
	}
	return nil
}

func (in *mcpComparisonInput) UnmarshalJSON(raw []byte) error {
	var next mcpComparisonInput
	var proof json.RawMessage
	if len(raw) > 16384 || comparisonFields(raw, map[string]any{"datasource_id": &next.DatasourceID, "other_agent_id": &next.OtherAgentID,
		"groups": &next.Groups, "other_groups": &next.OtherGroups, "review": &proof}) != nil ||
		!hubBindingID.MatchString(next.DatasourceID) || !hubBindingID.MatchString(next.OtherAgentID) {
		return errInvalidComparison
	}
	for _, list := range [][]string{next.Groups, next.OtherGroups} {
		if len(list) == 0 || len(list) > 32 {
			return errInvalidComparison
		}
		slices.Sort(list)
		for i, group := range list {
			if !hubBindingID.MatchString(group) || i > 0 && group == list[i-1] {
				return errInvalidComparison
			}
		}
	}
	if proof != nil {
		var r mcpComparisonReview
		if comparisonFields(proof, map[string]any{"digest": &r.Digest, "expires_at": &r.ExpiresAt}) != nil || len(r.Digest) != 64 || len(r.ExpiresAt) != 20 {
			return errInvalidComparison
		}
		next.Review = &r
	}
	*in = next
	return nil
}

func canCompareMCP(p rbac.Principal) bool {
	return canMigrate(p) && p.Has(rbac.PermissionDatasourceManage)
}

func (h *Handler) comparisonActor(w http.ResponseWriter, r *http.Request) (rbac.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := requestPrincipal(r)
	if !ok || !canCompareMCP(actor) || h.deps.Config.DemoEnabled() {
		h.fail(w, http.StatusForbidden, "forbidden")
		return rbac.Principal{}, false
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || !hubBindingID.MatchString(r.PathValue("id")) {
		h.fail(w, http.StatusBadRequest, "invalid comparison")
		return rbac.Principal{}, false
	}
	return actor, true
}

func (h *Handler) comparisonSnapshot(ctx context.Context, w http.ResponseWriter, actor rbac.Principal, apps []config.MCPCASBridgeConfig, options bool) (store.MCPComparisonSnapshot, bool) {
	targets := make([]store.MCPComparisonTarget, 0, len(apps))
	for _, app := range apps {
		if actor.TenantID != app.TenantID {
			h.notFound(w)
			return store.MCPComparisonSnapshot{}, false
		}
		targets = append(targets, store.MCPComparisonTarget{AgentID: app.AgentID, DatasourceID: app.DatasourceID})
	}
	s, err := h.deps.Runtime.Store.ReadMCPComparison(ctx, actor.UserID, targets, options)
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		h.fail(w, 504, "comparison timeout")
	case errors.Is(err, store.ErrNotFound):
		h.notFound(w)
	case errors.Is(err, store.ErrAgentAccessSnapshotLimit):
		h.fail(w, 422, "comparison limit exceeded")
	case err != nil:
		h.fail(w, 503, "comparison unavailable")
	default:
		p, err := rbac.SnapshotPrincipal(s.Operator, s.Roles, s.Assigned)
		if err == nil && p.UserID == actor.UserID && p.TenantID == actor.TenantID && canCompareMCP(p) {
			return s, true
		}
		h.fail(w, 403, "forbidden")
	}
	return store.MCPComparisonSnapshot{}, false
}

func (h *Handler) mcpComparisonOptions(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.comparisonActor(w, r)
	if !ok {
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		h.fail(w, 400, "invalid comparison")
		return
	}
	var apps []config.MCPCASBridgeConfig
	for _, app := range h.deps.Config.EffectiveMCP().CASBindings() {
		if app.TenantID == actor.TenantID {
			apps = append(apps, app)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s, ok := h.comparisonSnapshot(ctx, w, actor, apps, true)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if _, ok := s.Names[id]; !ok {
		h.notFound(w)
		return
	}
	out := mcpComparisonOptionsResult{AgentID: id, Services: []mcpComparisonOption{}}
	for _, app := range apps {
		if name, ok := s.Names[app.AgentID]; ok {
			out.Services = append(out.Services, mcpComparisonOption{AgentID: app.AgentID, Name: name, DatasourceID: app.DatasourceID, Enabled: app.Enabled, Groups: slices.Sorted(maps.Keys(app.GroupRoleMap))})
		}
	}
	slices.SortFunc(out.Services, func(a, b mcpComparisonOption) int { return strings.Compare(a.AgentID, b.AgentID) })
	h.ok(w, out)
}

// The review is a short-lived equality check only. It is domain-separated
// from migration proofs, never authorizes a write, and cannot extend itself.
func (h *Handler) comparisonDigest(s store.MCPComparisonSnapshot, apps []config.MCPCASBridgeConfig, view mcpComparisonResult, expires string) string {
	m := h.deps.Config.EffectiveMCP()
	j := m.Delegation.JWT
	c := h.deps.Config.ColumnAuthorization
	facts := []any{expires, s.Operator, s.Assigned, s.Roles, s.AccessRevision, apps, h.deps.Config.Server.ConsoleEnabled, m.Delegation.RequireHumanToken,
		j.Enabled, j.Issuer, j.Audience, j.KeyID, j.VerificationKeys, c.Enabled, c.DryRun, c.MySQLSingleTableEnabled, c.MySQLTwoTableEnabled}
	for i, side := range s.Sides {
		a, d := side.Agent, side.Datasource
		current := evaluateAgentAccess(policy.NewResolver(), side, a, nil, false)
		start, end, _ := apps[i].RotationWindow()
		facts = append(facts, a.ID, a.TenantID, a.Name, a.Status, a.Level, a.ExpiresAt, a.Credential, a.AccessCeiling, a.UpdatedAt, a.APIKeyHash != "",
			current.KeyState, s.ReadAt.Before(start), s.ReadAt.Before(end),
			d.ID, d.TenantID, d.DBType, d.UpdatedAt, d.Database, d.Host, d.Port, d.Username, d.TLSMode, d.ReadControlJSON, c.MySQLMetadataAccounts[d.ID], side.Policies, side.MaskRules)
	}
	view.ReadAt = ""
	view.Review = mcpComparisonReview{}
	return h.migrationProof("compare-v1", append(facts, view)...)
}

const comparisonTTL = 5 * time.Minute

func (h *Handler) mcpComparison(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.comparisonActor(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var in mcpComparisonInput
	if decodeJSON(w, r, &in) != nil || in.OtherAgentID == id {
		h.fail(w, 400, "invalid comparison")
		return
	}
	m := h.deps.Config.EffectiveMCP()
	l, okLeft := m.CASBindingForAgent(id)
	right, okRight := m.CASBindingForAgent(in.OtherAgentID)
	if !okLeft || !okRight || l.DatasourceID != in.DatasourceID {
		h.notFound(w)
		return
	}
	apps := []config.MCPCASBridgeConfig{l, right}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s, ok := h.comparisonSnapshot(ctx, w, actor, apps, false)
	if !ok {
		return
	}
	stale := func() { h.fail(w, 409, "comparison changed") }
	until := s.ReadAt.Add(comparisonTTL).Truncate(time.Second)
	if in.Review != nil {
		deadline, err := time.Parse(time.RFC3339, in.Review.ExpiresAt)
		if err != nil || deadline.UTC().Format(time.RFC3339) != in.Review.ExpiresAt || !s.ReadAt.Before(deadline) || deadline.After(until) {
			stale()
			return
		}
		until = deadline
	}
	verify := h.deps.Runtime.VerifyMCPScopeColumns
	a := compareMCPService(ctx, h.deps, l, s.Sides[0], s.Roles, in.Groups, verify)
	b := compareMCPService(ctx, h.deps, right, s.Sides[1], s.Roles, in.OtherGroups, verify)
	out := compareMCPProjections(a, b)
	out.ReadAt = s.ReadAt.Format(time.RFC3339Nano)
	expiry := until.UTC().Format(time.RFC3339)
	digest := h.comparisonDigest(s, apps, out, expiry)
	if digest == "" {
		h.fail(w, 503, "comparison unavailable")
		return
	}
	if in.Review != nil && !hmac.Equal([]byte(in.Review.Digest), []byte(digest)) {
		stale()
		return
	}
	// Catalog verification may block. Re-read the control-plane snapshot
	// before delivery, including the current reviewer's role membership.
	fresh, ok := h.comparisonSnapshot(ctx, w, actor, apps, false)
	if !ok {
		return
	}
	if !hmac.Equal([]byte(digest), []byte(h.comparisonDigest(fresh, apps, out, expiry))) || !time.Now().Before(until) {
		stale()
		return
	}
	out.Review = mcpComparisonReview{Digest: digest, ExpiresAt: expiry}
	h.ok(w, out)
}
