package chatbi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"

	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
)

// Only the server's delegated gateway may attest to a resource. Never persist
// the returned short-lived token, or use a browser table ID as its identity.
type enterpriseResolver interface {
	resolve(context.Context, Principal, Binding) (resolvedBinding, error)
}
type enterpriseTarget struct {
	Binding, Agent, Datasource, Schema string
	Revision                           int64
}

func (r resolvedBinding) enterpriseTarget() enterpriseTarget {
	return enterpriseTarget{r.ID, r.Agent, r.Datasource, r.Schema, r.Revision}
}

type enterpriseTargetKey struct{}
type enterprisePin struct {
	User, Source    ID
	Identity, Local [32]byte
	Target          enterpriseTarget
}
type enterpriseState struct {
	Revision int64
	Policy   enterprisePolicy
	Pins     []enterprisePin
	Rules    []enterpriseRule
}
type accessSnapshot struct {
	rules      []DataPermissionRule
	enterprise *enterpriseState
}

// Preserve v7 fingerprints exactly until enrollment. A new revision changes
// history eligibility even when a revoked grant is subsequently recreated.
func (s *accessSnapshot) fingerprint() ([]byte, error) {
	if s == nil {
		return nil, ErrGateway
	}
	if s.enterprise == nil {
		return json.Marshal(s.rules)
	}
	return json.Marshal([]any{"enterprise-access-v1", s.rules, s.enterprise})
}

func (s *Service) enterpriseBinding(ctx context.Context, p Principal, b Binding) (enterprisePin, error) {
	if p.EmbeddedApp != "" || p.VisitorScope != "" || b.Dialect != "pg" || !databaseBinding(b) {
		return enterprisePin{}, ErrGateway
	}
	current, _, digest, err := s.enrollmentBinding(ctx, p, b.Datasource)
	if err != nil || current != b {
		return enterprisePin{}, ErrGateway
	}
	var user User
	_, identity, err := s.Store.getWithDigest(ctx, userKey(p.User.ID), &user)
	if err != nil || user.ID != p.User.ID || !user.canUse(p.Workspace) || user.AuthRevision != p.User.AuthRevision {
		return enterprisePin{}, ErrGateway
	}
	gateway, ok := s.Gateway.(enterpriseResolver)
	if !ok {
		return enterprisePin{}, ErrGateway
	}
	resolved, err := gateway.resolve(ctx, p, b)
	if err != nil || resolved.ID != b.BindingID || resolved.Dialect != "pg" || resolved.Agent == "" || resolved.Schema == "" || resolved.Datasource == "" || resolved.Revision < 1 {
		return enterprisePin{}, ErrGateway
	}
	return enterprisePin{User: p.User.ID, Source: b.Datasource, Identity: identity, Local: digest, Target: resolved.enterpriseTarget()}, nil
}

func (s *Service) enterpriseAuthorize(ctx context.Context, p Principal, b Binding, state *enterpriseState) (context.Context, []enterpriseRule, error) {
	if state == nil {
		return ctx, nil, nil
	}
	var applicable []enterpriseRule
	for _, rule := range state.Rules {
		if rule.Decision.User == p.User.ID && rule.Resource.Source == b.Datasource {
			applicable = append(applicable, rule)
		}
	}
	if len(applicable) == 0 {
		return ctx, nil, ErrGateway
	}
	pin, err := s.enterpriseBinding(ctx, p, b)
	if err != nil || !slices.Contains(state.Pins, pin) {
		return ctx, nil, ErrGateway
	}
	return context.WithValue(ctx, enterpriseTargetKey{}, pin.Target), applicable, nil
}

func enterpriseSchema(columns []Column, rules []enterpriseRule) ([]Column, error) {
	if rules == nil {
		return columns, nil
	}
	permitted := map[databaseTableChoice]bool{}
	for _, rule := range rules {
		actual, err := rule.shape(columns)
		if err != nil || rule.Shape != actual {
			return nil, ErrGateway
		}
		permitted[databaseTableChoice{rule.Resource.Schema, rule.Resource.Table}] = true
	}
	visible := make([]Column, 0, len(columns))
	for _, c := range columns {
		if permitted[databaseTableChoice{c.Schema, c.Table}] {
			visible = append(visible, c)
		}
	}
	if len(visible) == 0 {
		return nil, ErrGateway
	}
	return visible, nil
}

func enterpriseRewrite(raw string, rules []enterpriseRule) (string, error) {
	parsed, err := parser.ParsePostgresClosedSelect(raw)
	if err != nil || len(parsed.Relations) != 1 {
		return "", ErrGateway
	}
	for _, relation := range parsed.Relations {
		for _, r := range rules {
			if relation.Schema == r.Resource.Schema && relation.Name == r.Resource.Table {
				sql, _, err := rowfilter.RewriteSingleTable(raw, relation.Schema, relation.Name, []string{r.Predicate})
				if err != nil {
					return "", ErrGateway
				}
				return sql, nil
			}
		}
	}
	return "", ErrGateway
}

// Resolve every grant under its own effective member. Never infer one
// member's table visibility from an administrator's metadata.
func (s *Service) enterprisePrepare(ctx context.Context, p Principal, policy enterprisePolicy, revision int64) (*enterpriseState, error) {
	rules, err := policy.compile()
	if err != nil {
		return nil, err
	}
	state := &enterpriseState{Policy: policy, Revision: revision, Rules: rules}
	type source struct{ user, ds ID }
	type attested struct {
		pin     enterprisePin
		columns []Column
	}
	cache := map[source]attested{}
	principals := map[ID]Principal{}
	for _, m := range policy.Members {
		user, _, err := s.Store.User(ctx, m.User)
		if err != nil || user.ID != m.User || !user.canUse(p.Workspace) {
			return nil, ErrInvalidDataPermission
		}
		principals[m.User] = Principal{User: user, Workspace: p.Workspace}
	}
	// A source ID may be per user. Require every mapped binding for that ID
	// to name the same gateway database and schema. Reject duplicate aliases.
	targets := map[ID]sharedGatewayScope{}
	for i := range state.Rules {
		r := &state.Rules[i]
		who := principals[r.Decision.User]
		ds := r.Resource.Source
		key := source{who.User.ID, ds}
		check, ok := cache[key]
		if !ok {
			if len(cache) >= 100 {
				return nil, ErrInvalidDataPermission
			}
			b, _, _, err := s.enrollmentBinding(ctx, who, ds)
			if err != nil {
				return nil, ErrGateway
			}
			pin, err := s.enterpriseBinding(ctx, who, b)
			if err != nil {
				return nil, err
			}
			target := sharedGatewayScope{pin.Target.Datasource, pin.Target.Schema, "pg"}
			for id, prev := range targets {
				if (id == ds) != (prev == target) {
					return nil, ErrInvalidDataPermission
				}
			}
			targets[ds] = target
			scoped := context.WithValue(ctx, enterpriseTargetKey{}, pin.Target)
			// The admin sees only decision counts, never raw user metadata.
			columns, err := s.Gateway.Schema(scoped, who, b)
			if err != nil {
				return nil, ErrGateway
			}
			if columns, err = filterDatabaseSchema(b, columns); err != nil {
				return nil, ErrGateway
			}
			if columns, err = filterDisabledTables(b, columns); err != nil {
				return nil, ErrGateway
			}
			if columns, err = filterDisabledFields(b, columns); err != nil {
				return nil, ErrGateway
			}
			check = attested{pin, columns}
			cache[key] = check
			state.Pins = append(state.Pins, pin)
		}
		if check.pin.Target.Schema != r.Resource.Schema {
			return nil, ErrInvalidDataPermission
		}
		r.Shape, err = r.shape(check.columns)
		if err != nil {
			return nil, err
		}
	}
	return state, nil
}

func enterpriseDigest(state *enterpriseState) ([32]byte, error) {
	b, err := json.Marshal(state)
	if err != nil {
		return [32]byte{}, ErrUnavailable
	}
	return sha256.Sum256(b), nil
}
