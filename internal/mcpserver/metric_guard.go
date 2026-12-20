package mcpserver

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/cuipengdba/agentsql/internal/auth"
	"github.com/cuipengdba/agentsql/internal/model"
)

// Metric reads are a narrower mode of read_key. The caller can only add
// restrictions; the normal policy decision, deny precedence and TLS checks
// have already been applied. A prefix grant alone is insufficient.
type metricGrant struct {
	until    time.Time
	agent    model.Agent
	source   model.Datasource
	policies []model.Policy
	rules    []model.MaskRule
}

func (handlers *toolHandlers) metricGrant(ctx context.Context, input keyReadInput,
	agent model.Agent, source model.Datasource, database int, policies []model.Policy, allowed []string) (*metricGrant, bool) {
	if input.MetricUntil == "" {
		return nil, true
	}
	until, err := time.Parse(time.RFC3339Nano, input.MetricUntil)
	if err != nil || !time.Now().Before(until) || agent.Level != "readonly" || handlers.agent.Level != "readonly" ||
		agent.TaskGrantID != "" || !slices.Contains(allowed, "db"+strconv.Itoa(database)+":"+input.Key) {
		return nil, false
	}
	rules, err := handlers.runtime.Store.MaskRules().ListEnabledByDatasource(ctx, source.ID)
	if err != nil {
		return nil, false
	}
	return &metricGrant{until, agent, source, policies, rules}, true
}

func (grant *metricGrant) live(ctx context.Context, handlers *toolHandlers) bool {
	if grant == nil {
		return true
	}
	if ctx.Err() != nil || !time.Now().Before(grant.until) {
		return false
	}
	db := handlers.runtime.Store
	agent, err := auth.NewAuthenticator(db.Agents()).Authenticate(ctx, handlers.apiKey)
	if err != nil || !reflect.DeepEqual(grant.agent, agent) {
		return false
	}
	source, denied := handlers.authorizedDatasource(ctx, grant.source.ID)
	if denied != nil || !reflect.DeepEqual(grant.source, source) {
		return false
	}
	policies, err := db.Policies().ListByAgentAndDatasource(ctx, grant.agent.ID, grant.source.ID)
	if err != nil || !reflect.DeepEqual(grant.policies, policies) {
		return false
	}
	rules, err := db.MaskRules().ListEnabledByDatasource(ctx, grant.source.ID)
	return err == nil && reflect.DeepEqual(grant.rules, rules) && ctx.Err() == nil && time.Now().Before(grant.until)
}
