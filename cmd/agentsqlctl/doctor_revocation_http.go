package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

const revocationProtocol = "2025-06-18"

type revocationSession struct {
	client *http.Client
	base   url.URL
	key    string
	id     string
	next   int
}

func revocationRequest(ctx context.Context, client *http.Client, base url.URL, method, path, query, token, session string, payload []byte) (int, http.Header, []byte) {
	base.Path, base.RawQuery = path, query
	request, err := http.NewRequestWithContext(ctx, method, base.String(), bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-cache")
	if path == "/mcp" {
		request.Header.Set("Accept", "application/json, text/event-stream")
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("MCP-Protocol-Version", revocationProtocol)
		if session != "" {
			request.Header.Set("Mcp-Session-Id", session)
		}
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, nil
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxHealthBodySize+1))
	if err != nil || len(body) > maxHealthBodySize {
		return 0, nil, nil
	}
	return response.StatusCode, response.Header, body
}

func revocationAdminRead(ctx context.Context, client *http.Client, base url.URL, path, query, token string, destination any) bool {
	code, _, body := revocationRequest(ctx, client, base, http.MethodGet, path, query, token, "", nil)
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	return code == http.StatusOK && json.Unmarshal(body, &response) == nil &&
		len(response.Data) > 0 && !bytes.Equal(response.Data, []byte("null")) && json.Unmarshal(response.Data, destination) == nil
}

func revocationScope(ctx context.Context, client *http.Client, base url.URL, selection revocationSelection, token, status string, revoked bool, remainingUses int) bool {
	if _, err := checkDoctorLiveTarget(ctx, client, doctorLiveTarget{base: base, path: "/healthz", status: "ok", version: selection.release}); err != nil {
		return false
	}
	var identity struct {
		Workspace string `json:"tenant_id"`
	}
	var agent struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Level  string `json:"level"`
	}
	var datasource struct {
		ID     string `json:"id"`
		DBType string `json:"db_type"`
	}
	var grant struct {
		ID         string     `json:"id"`
		Workspace  string     `json:"tenant_id"`
		Agent      string     `json:"agent_id"`
		Datasource string     `json:"datasource_id"`
		Issuer     string     `json:"issuer_user_id"`
		RevokedAt  *time.Time `json:"revoked_at"`
		ExpiresAt  time.Time  `json:"expires_at"`
		MaxUses    *int64     `json:"max_uses"`
		Used       int64      `json:"used_count"`
	}
	if !revocationAdminRead(ctx, client, base, "/api/v1/auth/me", "", token, &identity) || identity.Workspace != selection.workspace ||
		!revocationAdminRead(ctx, client, base, "/api/v1/agents/"+selection.agent, "", token, &agent) ||
		agent.ID != selection.agent || agent.Status != status || agent.Level != "readonly" ||
		!revocationAdminRead(ctx, client, base, "/api/v1/datasources/"+selection.datasource, "", token, &datasource) ||
		datasource.ID != selection.datasource || datasource.DBType != "postgres" ||
		!revocationAdminRead(ctx, client, base, "/api/v1/task-read-grants/"+selection.grant, "", token, &grant) ||
		grant.ID != selection.grant || grant.Workspace != selection.workspace || grant.Agent != selection.agent ||
		grant.Datasource != selection.datasource || grant.Issuer == "" || (grant.RevokedAt != nil) != revoked || !grant.ExpiresAt.After(time.Now()) {
		return false
	}
	if revoked {
		// Expiration or exhaustion would mask a failure to enforce revocation.
		return grant.MaxUses != nil && grant.Used >= 0 && grant.Used < *grant.MaxUses
	}
	return grant.MaxUses != nil && grant.Used == 0 && *grant.MaxUses >= int64(remainingUses)
}

type revocationAudit struct {
	ID         int64  `json:"id"`
	Agent      string `json:"agent_id"`
	Datasource string `json:"datasource_id"`
	Tool       string `json:"mcp_tool"`
	Decision   string `json:"decision"`
	Action     string `json:"action"`
	ActorType  string `json:"actor_type"`
	ActorID    string `json:"actor_id"`
	Details    string `json:"details_json"`
}

func readRevocationAudit(ctx context.Context, client *http.Client, base url.URL, selection revocationSelection, token, action, grant string) []revocationAudit {
	query := url.Values{"page_size": {"100"}, "agent_id": {selection.agent}, "datasource_id": {selection.datasource}}
	if grant != "" {
		query.Set("task_grant_id", grant)
	}
	if action == "" {
		query.Set("mcp_tool", "query")
	} else {
		query.Set("action", action)
	}
	var page struct {
		List []revocationAudit `json:"list"`
	}
	if !revocationAdminRead(ctx, client, base, "/api/v1/audit", query.Encode(), token, &page) {
		return nil
	}
	return page.List
}

func revocationQueryAudit(ctx context.Context, client *http.Client, base url.URL, selection revocationSelection, token string, id int64, grant string) bool {
	for _, audit := range readRevocationAudit(ctx, client, base, selection, token, "", grant) {
		if audit.ID != id || audit.Agent != selection.agent || audit.Datasource != selection.datasource || audit.Tool != "query" || audit.Decision != "allow" {
			continue
		}
		var detail struct {
			Grant  string `json:"task_grant_id"`
			Issuer string `json:"task_grant_issuer_id"`
		}
		if audit.Details != "" && json.Unmarshal([]byte(audit.Details), &detail) != nil {
			return false
		}
		return detail.Grant == grant && (grant == "" || detail.Issuer != "")
	}
	return false
}

func revocationManagementAudit(ctx context.Context, client *http.Client, base url.URL, selection revocationSelection, token string) int64 {
	const action = "task_read_grant_revoke"
	for _, audit := range readRevocationAudit(ctx, client, base, selection, token, action, selection.grant) {
		var detail struct {
			Grant       string `json:"grant_id"`
			GrantIssuer string `json:"issuer_user_id"`
		}
		if audit.ID > 0 && audit.Agent == selection.agent && audit.Datasource == selection.datasource && audit.Action == action &&
			audit.Decision == "allow" && audit.ActorType == "user" && audit.ActorID != "" &&
			json.Unmarshal([]byte(audit.Details), &detail) == nil && detail.Grant == selection.grant && detail.GrantIssuer != "" {
			return audit.ID
		}
	}
	return 0
}

func startRevocationSession(ctx context.Context, client *http.Client, base url.URL, key string) revocationSession {
	session := revocationSession{base: base, client: client, key: key, next: 1}
	code, header, result := session.call(ctx, "initialize", map[string]any{
		"protocolVersion": revocationProtocol, "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "agentsqlctl-revocation", "version": "1"},
	})
	var init struct {
		Protocol string `json:"protocolVersion"`
	}
	ids := header.Values("Mcp-Session-Id")
	if code != http.StatusOK || len(ids) != 1 || !revocationID.MatchString(ids[0]) ||
		json.Unmarshal(result, &init) != nil || init.Protocol != revocationProtocol {
		return session
	}
	session.id = ids[0]
	body := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`)
	status, _, _ := revocationRequest(ctx, client, base, http.MethodPost, "/mcp", "", key, session.id, body)
	if status != http.StatusAccepted {
		session.close(ctx)
		session.id = ""
	}
	return session
}

func (session *revocationSession) close(ctx context.Context) {
	session.closeVerified(ctx)
}

func (session *revocationSession) closeVerified(ctx context.Context) bool {
	if session.id == "" {
		return true
	}
	status, _, _ := revocationRequest(ctx, session.client, session.base, http.MethodDelete, "/mcp", "", session.key, session.id, nil)
	return status == http.StatusNoContent || status == http.StatusOK
}

func (session *revocationSession) call(ctx context.Context, method string, params any) (int, http.Header, json.RawMessage) {
	id := session.next
	session.next++
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return 0, nil, nil
	}
	status, header, response := revocationRequest(ctx, session.client, session.base, http.MethodPost, "/mcp", "", session.key, session.id, body)
	if status != http.StatusOK {
		return status, header, nil
	}
	if strings.HasPrefix(header.Get("Content-Type"), "text/event-stream") {
		for _, line := range bytes.Split(response, []byte("\n")) {
			if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				if result := revocationRPCResult(bytes.TrimSpace(data), id); len(result) != 0 {
					return status, header, result
				}
			}
		}
		return status, header, nil
	}
	return status, header, revocationRPCResult(response, id)
}

func revocationRPCResult(body []byte, id int) json.RawMessage {
	var frame struct {
		Version string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &frame) != nil || frame.Version != "2.0" || frame.ID != id || len(frame.Error) != 0 {
		return nil
	}
	return frame.Result
}

func (session *revocationSession) query(ctx context.Context, datasource string) (int, json.RawMessage) {
	if session.id == "" {
		return 0, nil
	}
	status, _, raw := session.call(ctx, "tools/call", map[string]any{
		"name": "query", "arguments": map[string]string{"datasource_id": datasource, "sql": revocationSQL},
	})
	return status, raw
}

func (session *revocationSession) allowed(ctx context.Context, datasource string) int64 {
	status, raw := session.query(ctx, datasource)
	type toolResult struct {
		Decision string `json:"decision"`
		Data     struct {
			AuditID int64             `json:"audit_id"`
			Result  model.QueryResult `json:"result"`
		} `json:"data"`
	}
	var response struct {
		Error      bool        `json:"isError"`
		Structured *toolResult `json:"structuredContent"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &response) != nil || response.Error {
		return 0
	}
	result := response.Structured
	if result == nil && len(response.Content) == 1 && response.Content[0].Type == "text" {
		if json.Unmarshal([]byte(response.Content[0].Text), &result) != nil {
			return 0
		}
	}
	if result == nil || result.Decision != "allow" || result.Data.AuditID < 1 {
		return 0
	}
	data := result.Data.Result
	if data.RowCount != 1 || data.Truncated || len(data.Columns) != 1 || data.Columns[0] != "marker" ||
		len(data.Rows) != 1 || len(data.Rows[0]) != 1 || data.Rows[0][0] != revocationMarker {
		return 0
	}
	return result.Data.AuditID
}

func (session *revocationSession) denied(ctx context.Context, datasource string) bool {
	status, _ := session.query(ctx, datasource)
	return status == http.StatusUnauthorized
}
