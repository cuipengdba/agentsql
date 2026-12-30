package chatbi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/cuipengdba/agentsql/internal/model"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const gatewayQueryShapeCode = "query_shape_unsupported"

const gatewayQueryShapeMessage = "The current PostgreSQL column authorization mode does not support this query shape."

var ErrGateway = errors.New("controlled gateway rejected or could not complete this operation")
var errGatewayQueryShape = errors.Join(ErrGateway, errors.New(gatewayQueryShapeMessage))
var ErrGatewaySourceDenied = errors.Join(ErrGateway, errors.New("datasource mapping is not authorized"))
var ErrGatewayIdentityUnavailable = errors.Join(ErrGateway, errors.New("identity issuance is unavailable"))

// Binding is server-owned and encrypted at rest. External datasource IDs are
// never accepted as gateway datasource IDs, and browser requests never set keys.
type Binding struct {
	Datasource     ID        `json:"datasource"`
	Workspace      ID        `json:"workspace"`
	User           ID        `json:"user"`
	Name           string    `json:"name"`
	ResolveName    string    `json:"resolve_name,omitempty"`
	Type           string    `json:"type,omitempty"`
	Description    string    `json:"description,omitempty"`
	Configuration  string    `json:"configuration,omitempty"`
	ManagedFileID  string    `json:"managed_file_id,omitempty"`
	SelectedTables string    `json:"selected_tables,omitempty"`
	TableComments  string    `json:"table_comments,omitempty"`
	FieldComments  string    `json:"field_comments,omitempty"`
	DisabledFields string    `json:"disabled_fields,omitempty"`
	DisabledTables string    `json:"disabled_tables,omitempty"`
	TableRelations string    `json:"table_relations,omitempty"`
	Created        time.Time `json:"created,omitempty"`
	Dialect        string    `json:"dialect"`
	BindingID      string    `json:"binding_id"`
	ConnectorToken string    `json:"connector_token"`
	AgentKey       string    `json:"agent_key"`
}

type QueryData struct {
	Fields         []string         `json:"fields"`
	Data           []map[string]any `json:"data"`
	FieldsInfo     []FieldInfo      `json:"fields_info"`
	AuditID        int64            `json:"audit_id"`
	AuditReference int64            `json:"audit_reference,omitempty,string"`
	Truncated      bool             `json:"truncated"`
}
type FieldInfo struct {
	Name    string `json:"name"`
	Numeric bool   `json:"is_numeric"`
}

type Gateway interface {
	Schema(context.Context, Principal, Binding) ([]Column, error)
	Query(context.Context, Principal, Binding, string) (QueryData, error)
}

type ControlledGateway struct {
	Endpoint  string
	AllowHTTP bool
	Transport http.RoundTripper
	mu        sync.Mutex
	next      time.Time
}

type resolvedBinding struct {
	WebProof       string    `json:"web_oidc_proof,omitempty"`
	MobileProof    string    `json:"mobile_oidc_proof,omitempty"`
	ID             string    `json:"binding_id"`
	Revision       int64     `json:"revision"`
	Agent          string    `json:"agent_id"`
	Datasource     string    `json:"datasource_id"`
	Schema         string    `json:"schema"`
	Dialect        string    `json:"dialect"`
	Token          string    `json:"user_token"`
	Expires        time.Time `json:"expires_at"`
	NumericColumns []string  `json:"numeric_columns"`
}

func (gateway *ControlledGateway) resolve(ctx context.Context, p Principal, b Binding) (resolvedBinding, error) {
	return gateway.resolveFor(ctx, p, b, "", p.mobileProof)
}
func (gateway *ControlledGateway) resolveFor(ctx context.Context, p Principal, b Binding, code, proof string) (resolvedBinding, error) {
	return gateway.resolveIdentity(ctx, p, b, code, proof, "")
}
func (gateway *ControlledGateway) resolveIdentity(ctx context.Context, p Principal, b Binding, code, proof, ticket string) (resolvedBinding, error) {
	if b.User != p.User.ID || b.Workspace != p.Workspace || !b.Datasource.Valid() || b.Name == "" || b.BindingID == "" || b.ConnectorToken == "" || b.AgentKey == "" || (b.Dialect != "pg" && b.Dialect != "mysql") {
		return resolvedBinding{}, ErrGateway
	}
	u, err := validateEndpoint(gateway.Endpoint, gateway.AllowHTTP)
	if err != nil || !strings.HasSuffix(u.Path, "/mcp") {
		return resolvedBinding{}, ErrGateway
	}
	resolveName := b.Name
	if b.ResolveName != "" {
		resolveName = b.ResolveName
	}
	values := map[string]string{"binding_id": b.BindingID, "workspace_id": string(p.Workspace), "sqlbot_user_id": string(p.User.ID), "datasource_name": resolveName}
	if link := p.User.GatewayIdentity; link != nil {
		if !validDirectorySubject(link.Subject) {
			return resolvedBinding{}, ErrGateway
		}
		values["expected_subject"] = link.Subject
	}
	if code != "" {
		values["mobile_oidc_code"] = code
	}
	if proof != "" {
		values["mobile_oidc_proof"] = proof
	}
	web := ticket != "" || p.webProof != "" || p.webSession.Kind != ""
	if web {
		if code != "" || proof != "" || u.Scheme != "https" || !webReviewedBinding(p, b) {
			return resolvedBinding{}, ErrGatewaySourceDenied
		}
		if ticket != "" {
			if p.webProof != "" || p.webSession.Kind != "" || !validBrowserValue(ticket) {
				return resolvedBinding{}, ErrGatewaySourceDenied
			}
			values["web_oidc_ticket"] = ticket
		} else {
			if !validWebProof(p.webProof) || !p.webSession.valid() || p.webEndpoint != gateway.Endpoint {
				return resolvedBinding{}, ErrGatewaySourceDenied
			}
			values["web_oidc_proof"] = p.webProof
		}
	}
	payload, _ := json.Marshal(values)
	u.Path = strings.TrimSuffix(u.Path, "/mcp") + "/api/v1/integrations/sqlbot/resolve"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return resolvedBinding{}, ErrGateway
	}
	req.Header.Set("Authorization", "Bearer "+b.ConnectorToken)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: gateway.Transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return resolvedBinding{}, ErrGateway
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return resolvedBinding{}, ErrGatewaySourceDenied
	}
	if response.StatusCode == http.StatusServiceUnavailable {
		return resolvedBinding{}, ErrGatewayIdentityUnavailable
	}
	if response.StatusCode != http.StatusOK {
		return resolvedBinding{}, ErrGateway
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(raw) > 65536 {
		return resolvedBinding{}, ErrGateway
	}
	var envelope struct {
		Code *int            `json:"code"`
		Data resolvedBinding `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code == nil || *envelope.Code != 0 {
		return resolvedBinding{}, ErrGateway
	}
	r := envelope.Data
	if web && (r.MobileProof != "" || !validWebProof(r.WebProof) || p.webProof != "" && r.WebProof != p.webProof) || !web && r.WebProof != "" {
		return resolvedBinding{}, ErrGatewaySourceDenied
	}
	if (code != "" || proof != "") && (r.MobileProof == "" || len(r.MobileProof) > 3072 || (proof != "" && proof != r.MobileProof)) {
		return resolvedBinding{}, ErrGatewaySourceDenied
	}
	if r.ID != b.BindingID || r.Revision < 1 || r.Agent == "" || r.Datasource == "" || r.Schema == "" || r.Dialect != b.Dialect || len(r.Token) > 16384 || !strings.HasPrefix(r.Token, "SQB1.") || !r.Expires.After(time.Now()) {
		return resolvedBinding{}, ErrGateway
	}
	return r, nil
}

type previewKey struct{}
type managedPreview struct {
	scope string
	info  *model.PreviewCacheInfo
}

func previewContext(ctx context.Context, p Principal, b Binding) (context.Context, *managedPreview) {
	if b.Type != "excel" || b.ManagedFileID == "" || b.Dialect != "pg" || p.EmbeddedApp != "" || p.mobileProof != "" || p.webProof != "" || p.CatalogBridgeKey != "" {
		return ctx, nil
	}
	buf, err := json.Marshal([]any{p.User.ID, p.User.AuthRevision, p.Workspace, b.Datasource, b.User, b.Workspace, b.BindingID, b.ManagedFileID, b.Configuration, b.SelectedTables, b.DisabledFields, b.DisabledTables, b.Created})
	if err != nil {
		return ctx, nil
	}
	sum := sha256.Sum256(buf)
	out := &managedPreview{scope: hex.EncodeToString(sum[:])}
	return context.WithValue(ctx, previewKey{}, out), out
}

type fixtureCardKey struct{}
type gatewayTransport struct {
	fixture         string
	previewScope    string
	gateway         *ControlledGateway
	endpoint        *url.URL
	agentKey, token string
}

func (transport gatewayTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != transport.endpoint.Scheme || request.URL.Host != transport.endpoint.Host || request.URL.Path != transport.endpoint.Path {
		return nil, ErrGateway
	}
	// Reuse the gateway's bounded rate budget across sessions. Respect cancellation
	// during pacing; never retry a database operation after a network failure.
	transport.gateway.mu.Lock()
	wait := time.Until(transport.gateway.next)
	if wait < 0 {
		wait = 0
	}
	transport.gateway.next = time.Now().Add(wait + 600*time.Millisecond)
	transport.gateway.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-request.Context().Done():
		return nil, request.Context().Err()
	case <-timer.C:
	}
	clone := request.Clone(request.Context())
	clone.Header = request.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+transport.agentKey)
	clone.Header.Set("X-AgentSQL-User-Authorization", "Bearer "+transport.token)
	if transport.fixture != "" {
		clone.Header.Set(accessreport.ChannelHeader, transport.fixture)
	}
	if transport.previewScope != "" {
		clone.Header.Set("X-AgentSQL-Managed-Preview", transport.previewScope)
	}
	base := transport.gateway.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func (gateway *ControlledGateway) call(ctx context.Context, p Principal, b Binding, name string, arguments func(resolvedBinding) map[string]any) (json.RawMessage, resolvedBinding, error) {
	r, err := gateway.resolve(ctx, p, b)
	if err != nil {
		return nil, r, err
	}
	if observed, ok := ctx.Value(executionObservationKey{}).(*enterpriseTarget); ok {
		if observed.Binding != "" && *observed != r.enterpriseTarget() {
			return nil, r, ErrGatewaySourceDenied
		}
		*observed = r.enterpriseTarget()
	}
	if sel, ok := ctx.Value(knowledgeContextKey{}).(knowledgeSelection); ok && (sel.Source != b.Datasource || sel.Target != r.enterpriseTarget()) {
		return nil, r, ErrGatewaySourceDenied
	}
	if expected, pinned := ctx.Value(enterpriseTargetKey{}).(enterpriseTarget); pinned && expected != r.enterpriseTarget() {
		return nil, r, ErrGatewaySourceDenied
	}
	if expected, pinned := ctx.Value(sharedGatewayScopeKey{}).(sharedGatewayScope); pinned && expected != r.sharedScope() {
		return nil, r, ErrGatewaySourceDenied
	}
	u, _ := url.Parse(gateway.Endpoint)
	client := mcp.NewClient(&mcp.Implementation{Name: "agentsql-chatbi", Version: "1"}, nil)
	transport := gatewayTransport{gateway: gateway, endpoint: u, agentKey: b.AgentKey, token: r.Token}
	if os.Getenv("AGENTSQL_SYNTHETIC_REVIEW") != "" && name == "query" {
		transport.fixture = "qa"
		if ctx.Value(fixtureCardKey{}) == true {
			transport.fixture = "bi"
		}
	}
	if opt, ok := ctx.Value(previewKey{}).(*managedPreview); ok && opt != nil && name == "query" {
		transport.previewScope = opt.scope
	}
	httpClient := &http.Client{Transport: transport, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: gateway.Endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: 8 << 20}, nil)
	if err != nil {
		return nil, r, ErrGateway
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments(r)})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, r, errors.Join(ErrGateway, context.DeadlineExceeded)
	}
	if err != nil || result == nil || result.IsError || len(result.Content) != 1 {
		return nil, r, ErrGateway
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok || len(content.Text) > 8<<20 {
		return nil, r, ErrGateway
	}
	var envelope struct {
		Decision  string          `json:"decision"`
		ErrorCode string          `json:"error_code"`
		Data      json.RawMessage `json:"data"`
	}
	if json.Unmarshal([]byte(content.Text), &envelope) != nil {
		return nil, r, ErrGateway
	}
	if name == "query" && r.Dialect == "pg" && envelope.Decision == "deny" && envelope.ErrorCode == "AUTH_BINDER_MODE_REQUIRED" {
		return nil, r, errGatewayQueryShape
	}
	if name == "query" && envelope.Decision == "approve" {
		return nil, r, errPendingApproval
	}
	if name == "query" && envelope.Decision == "deny" {
		return nil, r, errQueryDenied
	}
	if (envelope.Decision != "allow" && !(name == "query" && envelope.Decision == "warn")) || len(envelope.Data) == 0 {
		return nil, r, ErrGateway
	}
	return envelope.Data, r, nil
}

func (gateway *ControlledGateway) Schema(ctx context.Context, p Principal, b Binding) ([]Column, error) {
	raw, r, err := gateway.call(ctx, p, b, "list_schema", func(r resolvedBinding) map[string]any { return map[string]any{"datasource_id": r.Datasource} })
	if err != nil {
		return nil, err
	}
	var columns []Column
	if json.Unmarshal(raw, &columns) != nil || len(columns) > 5000 {
		return nil, ErrGateway
	}
	visible := make([]Column, 0, len(columns))
	for _, column := range columns {
		if column.Schema == r.Schema && column.Table != "" && column.Name != "" && column.DataType != "" {
			visible = append(visible, column)
		}
	}
	if len(visible) == 0 {
		return nil, ErrGateway
	}
	visible, err = filterManagedFileSchema(b, visible)
	if err != nil {
		return nil, err
	}
	return filterDatabaseSchema(b, visible)
}

func (gateway *ControlledGateway) Query(ctx context.Context, p Principal, b Binding, query string) (QueryData, error) {
	if len(strings.TrimSpace(query)) == 0 || len(query) > 65536 {
		return QueryData{}, ErrGateway
	}
	if err := authorizeManagedFileSQL(b, query); err != nil {
		return QueryData{}, err
	}
	if err := authorizeDatabaseSelectedSQL(b, query); err != nil {
		return QueryData{}, err
	}
	raw, resolved, err := gateway.call(ctx, p, b, "query", func(r resolvedBinding) map[string]any {
		return map[string]any{"datasource_id": r.Datasource, "sql": query}
	})
	if err != nil {
		return QueryData{}, err
	}
	var result struct {
		PreviewCache       *model.PreviewCacheInfo `json:"preview_cache,omitempty"`
		AuditID            int64                   `json:"audit_id"`
		NullBitmap         []byte                  `json:"null_bitmap"`
		ExactNumericBitmap []byte                  `json:"exact_numeric_bitmap"`
		Result             *struct {
			Columns   []string
			Rows      [][]string
			Truncated *bool
			RowCount  *int
			// Never derive database duration by subtracting wall-clock times.
			LatencyMS *int64
		} `json:"result"`
	}
	if json.Unmarshal(raw, &result) != nil || result.AuditID <= 0 || result.Result == nil || len(result.Result.Columns) == 0 {
		return QueryData{}, ErrGateway
	}
	width := len(result.Result.Columns)
	if b.Type == "excel" && width == 1 && result.Result.Columns[0] == managedCountMarker {
		// A missing truncation bit or row-count field cannot prove completeness.
		if result.Result.Truncated == nil || result.Result.RowCount == nil || *result.Result.RowCount != len(result.Result.Rows) || result.Result.Rows == nil {
			return QueryData{}, ErrGateway
		}
	}
	cells := len(result.Result.Rows) * width
	if len(result.ExactNumericBitmap) > (width+7)/8 {
		return QueryData{}, ErrGateway
	}
	if tail := width % 8; tail != 0 && len(result.ExactNumericBitmap) == (width+7)/8 &&
		result.ExactNumericBitmap[len(result.ExactNumericBitmap)-1]>>tail != 0 {
		return QueryData{}, ErrGateway
	}
	if len(result.NullBitmap) != 0 {
		managed := b.ManagedFileID != ""
		typedPostgreSQL := b.Dialect == "pg" && len(result.ExactNumericBitmap) != 0
		if (!managed && !typedPostgreSQL) || len(result.NullBitmap) > (cells+7)/8 {
			return QueryData{}, ErrGateway
		}
		if tail := cells % 8; tail != 0 && len(result.NullBitmap) == (cells+7)/8 && result.NullBitmap[len(result.NullBitmap)-1]>>tail != 0 {
			return QueryData{}, ErrGateway
		}
	}
	data := QueryData{Fields: result.Result.Columns, Data: make([]map[string]any, 0, len(result.Result.Rows)), FieldsInfo: make([]FieldInfo, 0, len(result.Result.Columns)), AuditID: result.AuditID, AuditReference: result.AuditID, Truncated: result.Result.Truncated != nil && *result.Result.Truncated}
	seen := map[string]bool{}
	for index, name := range data.Fields {
		if name == "" || seen[name] {
			return QueryData{}, ErrGateway
		}
		seen[name] = true
		data.FieldsInfo = append(data.FieldsInfo, FieldInfo{Name: name,
			Numeric: index/8 < len(result.ExactNumericBitmap) && result.ExactNumericBitmap[index/8]&(1<<(index%8)) != 0})
	}
	for rowIndex, row := range result.Result.Rows {
		if len(row) != len(data.Fields) {
			return QueryData{}, ErrGateway
		}
		item := map[string]any{}
		for i, name := range data.Fields {
			cell := rowIndex*width + i
			if offset := cell / 8; offset < len(result.NullBitmap) && result.NullBitmap[offset]&(1<<(cell%8)) != 0 {
				if row[i] != "" {
					return QueryData{}, ErrGateway
				}
				item[name] = nil
			} else {
				item[name] = row[i]
			}
		}
		data.Data = append(data.Data, item)
	}
	if trace := supportFrom(ctx); trace != nil && result.PreviewCache == nil && result.Result.LatencyMS != nil && *result.Result.LatencyMS >= 0 {
		trace.DatabaseMS = result.Result.LatencyMS
	}
	if receipt, ok := ctx.Value(executionReceiptKey{}).(*executionSubmission); ok {
		receipt.actual, receipt.target, receipt.audit = query, resolved.enterpriseTarget(), data.AuditID
	}
	if info := result.PreviewCache; info != nil {
		opt, ok := ctx.Value(previewKey{}).(*managedPreview)
		if !ok || opt == nil || info.TTLSeconds < 1 || info.TTLSeconds > 60 || info.AgeMS < 0 || info.AgeMS >= int64(info.TTLSeconds)*1000 || info.StoredAt.IsZero() || (info.State != "hit" && info.State != "miss") {
			return QueryData{}, ErrGateway
		}
		current, err := gateway.resolve(ctx, p, b)
		if err != nil || current.ID != resolved.ID || current.Revision != resolved.Revision || current.sharedScope() != resolved.sharedScope() {
			return QueryData{}, ErrGateway
		}
		opt.info = info
	}
	return data, nil
}
