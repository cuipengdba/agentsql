package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/policy"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// KeyMetric is a server-owned approval for one existing gateway datasource.
// No browser, model prompt, chat or mobile payload supplies a key or command.
type KeyMetric struct {
	ID           string    `yaml:"id"`
	Name         string    `yaml:"name"`
	UserID       ID        `yaml:"user_id"`
	WorkspaceID  ID        `yaml:"workspace_id"`
	DatasourceID string    `yaml:"datasource_id"`
	KeyEnv       string    `yaml:"key_env"`
	AgentEnv     string    `yaml:"agent_key_env"`
	ExpiresAt    time.Time `yaml:"expires_at"`
}
type metricView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expires_at"`
}

var (
	metricID          = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
	metricSource      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	metricEnv         = regexp.MustCompile(`^AGENTSQL_METRIC_[A-Z0-9_]{1,64}$`)
	metricAgent       = regexp.MustCompile(`^asql_[A-Za-z0-9_-]{43}$`)
	metricName        = regexp.MustCompile(`^[^\x00-\x1f\x7f<>]{1,80}$`)
	metricEmptyObject = regexp.MustCompile(`^[ \t\r\n]*\{[ \t\r\n]*\}[ \t\r\n]*$`)
	errMetricConfig   = errors.New("key_metrics requires bounded user/workspace approvals and an HTTPS MCP endpoint")
)

func (cfg Config) validateKeyMetrics() error {
	if len(cfg.KeyMetrics) == 0 {
		return nil
	}
	u, err := validateEndpoint(cfg.Gateway, false)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, "/mcp") || cfg.AllowGatewayHTTP || len(cfg.KeyMetrics) > 64 {
		return errMetricConfig
	}
	seen := map[[3]string]bool{}
	for _, m := range cfg.KeyMetrics {
		k := [3]string{string(m.WorkspaceID), string(m.UserID), m.ID}
		if !m.UserID.Valid() || !m.WorkspaceID.Valid() || !metricID.MatchString(m.ID) || !metricSource.MatchString(m.DatasourceID) ||
			!metricName.MatchString(m.Name) || m.Name != strings.TrimSpace(m.Name) || m.ExpiresAt.IsZero() ||
			!metricEnv.MatchString(m.KeyEnv) || !strings.HasSuffix(m.KeyEnv, "_KEY") ||
			!metricEnv.MatchString(m.AgentEnv) || !strings.HasSuffix(m.AgentEnv, "_AGENT") || seen[k] {
			return errMetricConfig
		}
		seen[k] = true
	}
	return nil
}

type metricApproval struct {
	metric          KeyMetric
	key, credential string
}

func (m KeyMetric) approve(p Principal) (metricApproval, bool) {
	if p.EmbeddedApp != "" || p.mobileProof != "" || p.CatalogBridgeKey != "" || p.VisitorScope != "" || m.UserID != p.User.ID || m.WorkspaceID != p.Workspace || !time.Now().Before(m.ExpiresAt) {
		return metricApproval{}, false
	}
	key, agent := os.Getenv(m.KeyEnv), os.Getenv(m.AgentEnv)
	if !policy.ValidExactKey(key) || !metricAgent.MatchString(agent) {
		return metricApproval{}, false
	}
	return metricApproval{m, key, agent}, true
}

func (h *Handler) approvedMetric(p Principal, id string) (metricApproval, bool) {
	for _, m := range h.service.keyMetrics {
		if m.ID == id {
			if a, ok := m.approve(p); ok {
				return a, true
			}
		}
	}
	return metricApproval{}, false
}

func (h *Handler) keyMetricList(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "no-store")
	list := make([]metricView, 0)
	for _, m := range h.service.keyMetrics {
		if _, ok := m.approve(p); ok {
			list = append(list, metricView{m.ID, m.Name, m.ExpiresAt})
		}
	}
	if h.currentIdentity(r.Context(), p, token) != nil || h.service.live(r.Context(), p) != nil {
		failure(w, ErrUnauthenticated)
		return
	}
	// The enterprise policy language currently covers bound SQL tables.
	// Its default-deny boundary must also cover unbound metric aliases.
	if len(list) > 0 && !h.service.keyMetricWorkspaceAllowed(r.Context(), p.Workspace) {
		list = []metricView{}
	}
	okay(w, list)
}

func (s *Service) keyMetricWorkspaceAllowed(ctx context.Context, workspace ID) bool {
	state, err := s.Store.enterpriseRead(ctx, workspace)
	return err == nil && state == nil
}

// auditKeyMetric records no key material, raw key, prompt, or result value.
func (s *Store) auditKeyMetric(ctx context.Context, p Principal, alias, phase string, gatewayID int64) error {
	id, err := newID()
	if err != nil {
		return ErrUnavailable
	}
	return s.put(ctx, objectKey{"management-audit", "system", "system", string(id)}, map[string]any{
		"action": "key-metric." + phase, "actor": p.User.ID, "workspace": p.Workspace, "metric": alias,
		"gateway_audit_id": gatewayID, "time": time.Now().UTC(),
	}, 0)
}
func (h *Handler) keyMetricQuery(w http.ResponseWriter, r *http.Request, p Principal, token string) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	id := r.PathValue("id")
	approval, ok := h.approvedMetric(p, id)
	if !ok {
		id = ""
	}
	deny := func(err error) {
		if h.service.Store.auditKeyMetric(ctx, p, id, "denied", 0) != nil {
			failure(w, ErrUnavailable)
			return
		}
		failure(w, err)
	}
	if !ok {
		deny(ErrNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
	if err != nil || !metricEmptyObject.Match(raw) || r.URL.RawQuery != "" {
		deny(ErrInvalidMetric)
		return
	}
	current := func() bool {
		if ctx.Err() != nil || h.currentIdentity(ctx, p, token) != nil || h.service.live(ctx, p) != nil {
			return false
		}
		now, ok := h.approvedMetric(p, id)
		return ok && approval == now && h.service.keyMetricWorkspaceAllowed(ctx, p.Workspace)
	}
	gw, ok := h.service.Gateway.(*ControlledGateway)
	if !ok || gw == nil || !current() {
		deny(ErrGateway)
		return
	}
	if h.service.Store.auditKeyMetric(ctx, p, id, "requested", 0) != nil {
		failure(w, ErrUnavailable)
		return
	}
	value, audit, started, err := gw.readMetric(ctx, approval, current)
	if err != nil || !current() {
		deny(ErrGateway)
		return
	}
	if h.service.Store.auditKeyMetric(ctx, p, id, "completed", audit) != nil {
		failure(w, ErrUnavailable)
		return
	}
	if !current() {
		deny(ErrGateway)
		return
	}
	m := approval.metric
	okay(w, map[string]any{"id": id, "name": m.Name, "read_at": started, "expires_at": m.ExpiresAt.UTC(), "value": value, "audit_id": audit})
}

type metricTransport struct {
	endpoint   *url.URL
	transport  http.RoundTripper
	credential string
}

func (m metricTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL == nil || request.URL.Scheme != "https" || request.URL.Host != m.endpoint.Host || request.URL.EscapedPath() != m.endpoint.EscapedPath() || request.URL.User != nil || request.URL.RawQuery != "" || m.transport == nil {
		return nil, ErrGateway
	}
	req := request.Clone(request.Context())
	req.Header.Set("Authorization", "Bearer "+m.credential)
	return m.transport.RoundTrip(req)
}
func (gw *ControlledGateway) readMetric(ctx context.Context, a metricApproval, current func() bool) (string, int64, time.Time, error) {
	var started time.Time
	u, err := validateEndpoint(gw.Endpoint, false)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, "/mcp") || gw.AllowHTTP {
		return "", 0, started, ErrGateway
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "agentsql-chatbi-metric", Version: "1"}, nil)
	httpClient := &http.Client{Transport: metricTransport{u, gw.Transport, a.credential}, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: gw.Endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: 128 << 10}, nil)
	if err != nil {
		return "", 0, started, ErrGateway
	}
	defer session.Close()
	if !current() {
		return "", 0, started, ErrGateway
	}
	started = time.Now().UTC()
	reply, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read_key", Arguments: map[string]any{
		"datasource_id": a.metric.DatasourceID, "key": a.key, "metric_until": a.metric.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}})
	if err != nil || reply == nil || reply.IsError || len(reply.Content) != 1 {
		return "", 0, started, ErrGateway
	}
	item, ok := reply.Content[0].(*mcp.TextContent)
	var response struct {
		Decision string `json:"decision"`
		Data     struct {
			Status  string            `json:"status"`
			AuditID int64             `json:"audit_id"`
			Result  model.QueryResult `json:"result"`
		} `json:"data"`
	}
	if !ok || len(item.Text) > 16<<10 || json.Unmarshal([]byte(item.Text), &response) != nil || response.Decision != "allow" || response.Data.Status != "key_metric_verified" || response.Data.AuditID <= 0 {
		return "", 0, started, ErrGateway
	}
	value, ok := model.KeyMetricValue(response.Data.Result)
	if !ok {
		return "", 0, started, ErrGateway
	}
	return value, response.Data.AuditID, started, nil
}
