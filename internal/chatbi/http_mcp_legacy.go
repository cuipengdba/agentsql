package chatbi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// These request shapes are compatible with SQLBot's MCP HTTP helper. Authority
// always comes from AgentSQL's live token and membership, never an input oid.
func (h *Handler) mcpAccessToken(w http.ResponseWriter, r *http.Request) {
	if !h.loginLimit.Allow() {
		writeJSON(w, http.StatusTooManyRequests, "Too many login requests")
		return
	}
	var input mcpAccessTokenInput
	if !readMCPAccessTokenInput(w, r, &input) {
		return
	}
	_, token, needChange, err := h.loginIdentity(r.Context(), input.Username, input.Password)
	if err != nil && !errors.Is(err, ErrUnauthenticated) {
		failure(w, err)
		return
	}
	if err != nil || needChange {
		writeJSON(w, http.StatusBadRequest, "Incorrect account or password")
		return
	}
	okay(w, map[string]string{"access_token": token})
}

type mcpAccessTokenInput struct {
	Username string
	Password string
}

// Preserve SQLBot's field-level validation response without reflecting a
// supplied password in the response body.
func readMCPAccessTokenInput(w http.ResponseWriter, r *http.Request, input *mcpAccessTokenInput) bool {
	var fields map[string]json.RawMessage
	if !readBody(w, r, &fields) {
		return false
	}
	if fields == nil {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid request body")
		return false
	}
	var details []map[string]any
	for _, entry := range []struct {
		name   string
		target *string
	}{
		{"username", &input.Username},
		{"password", &input.Password},
	} {
		raw, present := fields[entry.name]
		if !present {
			details = append(details, map[string]any{
				"type": "missing", "loc": []string{"body", entry.name}, "msg": "Field required",
			})
			continue
		}
		if string(raw) != "null" && json.Unmarshal(raw, entry.target) == nil {
			continue
		}
		detail := map[string]any{
			"type": "string_type", "loc": []string{"body", entry.name}, "msg": "Input should be a valid string",
		}
		if entry.name == "username" {
			var supplied any
			_ = json.Unmarshal(raw, &supplied)
			detail["input"] = supplied
		}
		details = append(details, detail)
	}
	if len(details) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": details})
		return false
	}
	return true
}

func (h *Handler) mcpStart(w http.ResponseWriter, r *http.Request) {
	var input mcpStartInput
	if !readMCPStartInput(w, r, &input) {
		return
	}
	token := input.Token
	if token == "" {
		if !h.loginLimit.Allow() {
			writeJSON(w, http.StatusTooManyRequests, "Too many login requests")
			return
		}
		_, issued, needChange, err := h.loginIdentity(r.Context(), input.Username, input.Password)
		if err != nil && !errors.Is(err, ErrUnauthenticated) {
			failure(w, err)
			return
		}
		if err != nil || needChange {
			writeJSON(w, http.StatusBadRequest, "Incorrect account or password")
			return
		}
		token = issued
	} else if input.Username != "" || input.Password != "" {
		failure(w, ErrUnauthenticated)
		return
	}
	p, ok := h.mcpBodyPrincipal(w, r, token, input.OID)
	if !ok {
		return
	}
	chat, err := h.service.StartMCP(r.Context(), p)
	if err != nil {
		failure(w, err)
		return
	}
	if _, err := h.service.Identity.Verify(r.Context(), token); err != nil {
		failure(w, err)
		return
	}
	okay(w, map[string]any{"access_token": token, "chat_id": json.Number(chat.ID)})
}

type mcpStartInput struct {
	Username string
	Password string
	Token    string
	OID      *ID
}

// The original MCP start endpoint validates optional JSON fields before
// attempting authentication. Preserve field-level errors for malformed types
// without echoing the complete body, which may contain a bearer token.
func readMCPStartInput(w http.ResponseWriter, r *http.Request, input *mcpStartInput) bool {
	var fields map[string]json.RawMessage
	if !readBody(w, r, &fields) {
		return false
	}
	if fields == nil {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid request body")
		return false
	}
	fieldTypeError := func(field string, raw json.RawMessage) {
		var supplied any
		_ = json.Unmarshal(raw, &supplied)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []map[string]any{{
			"type": "string_type", "loc": []string{"body", field},
			"msg": "Input should be a valid string", "input": supplied,
		}}})
	}
	for _, entry := range []struct {
		name   string
		target *string
	}{
		{"username", &input.Username},
		{"password", &input.Password},
		{"token", &input.Token},
	} {
		if raw, present := fields[entry.name]; present {
			if string(raw) == "null" || json.Unmarshal(raw, entry.target) != nil {
				fieldTypeError(entry.name, raw)
				return false
			}
		}
	}
	if raw, present := fields["oid"]; present && string(raw) != "null" {
		var supplied string
		if json.Unmarshal(raw, &supplied) != nil {
			fieldTypeError("oid", raw)
			return false
		}
		selected := ID(supplied)
		input.OID = &selected
	}
	return true
}

func (h *Handler) mcpBodyPrincipal(w http.ResponseWriter, r *http.Request, token string, selected *ID) (Principal, bool) {
	// Body-token routes must not silently choose between two credentials.
	if token == "" || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("X-SQLBOT-TOKEN")) != 0 || len(r.Header.Values("X-SQLBOT-ASSISTANT-TOKEN")) != 0 || len(r.Header.Values("X-SQLBOT-ASK-TOKEN")) != 0 {
		failure(w, ErrUnauthenticated)
		return Principal{}, false
	}
	return h.mcpVerifiedPrincipal(w, r, token, selected)
}

func (h *Handler) mcpVerifiedPrincipal(w http.ResponseWriter, r *http.Request, token string, selected *ID) (Principal, bool) {
	p, err := h.service.Identity.Verify(r.Context(), token)
	if err != nil || p.EmbeddedApp != "" || p.webProof != "" {
		failure(w, ErrUnauthenticated)
		return Principal{}, false
	}
	if selected != nil {
		if !selected.Valid() || !p.User.canUse(*selected) {
			failure(w, ErrUnauthenticated)
			return Principal{}, false
		}
		p.Workspace = *selected
	}
	if err := h.service.live(r.Context(), p); err != nil {
		failure(w, err)
		return Principal{}, false
	}
	return p, true
}

// SQLBot's MCP question endpoint uses a forbidden response for an invalid
// body token. Keep that wire contract on this route without changing the
// other MCP routes' authentication policy or accepting competing credentials.
func (h *Handler) mcpQuestionPrincipal(w http.ResponseWriter, r *http.Request, token string) (Principal, bool) {
	forbidden := func() (Principal, bool) {
		writeJSON(w, http.StatusForbidden, "Could not validate credentials")
		return Principal{}, false
	}
	if token == "" || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("X-SQLBOT-TOKEN")) != 0 ||
		len(r.Header.Values("X-SQLBOT-ASSISTANT-TOKEN")) != 0 || len(r.Header.Values("X-SQLBOT-ASK-TOKEN")) != 0 {
		return forbidden()
	}
	p, err := h.service.Identity.Verify(r.Context(), token)
	if err != nil || p.EmbeddedApp != "" || p.webProof != "" {
		return forbidden()
	}
	if err := h.service.live(r.Context(), p); err != nil {
		failure(w, err)
		return Principal{}, false
	}
	return p, true
}

func (h *Handler) mcpWorkspaceList(w http.ResponseWriter, r *http.Request) {
	var token string
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid MCP token query")
		return
	}
	if values, present := query["token"]; present {
		// SQLBot v1.10.3 declares this token as a FastAPI query parameter.
		// Reject any body or competing credential rather than choosing one.
		if len(query) != 1 || len(values) != 1 || values[0] == "" {
			writeJSON(w, http.StatusUnprocessableEntity, "Invalid MCP token query")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.TrimSpace(string(body)) != "" && strings.TrimSpace(string(body)) != "null" {
			writeJSON(w, http.StatusUnprocessableEntity, "Conflicting MCP token body")
			return
		}
		token = values[0]
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
	} else {
		if len(query) != 0 || !readBody(w, r, &token) {
			return
		}
	}
	p, ok := h.mcpBodyPrincipal(w, r, token, nil)
	if !ok {
		return
	}
	result := make([]map[string]any, 0, len(p.User.Memberships))
	for _, member := range p.User.Memberships {
		id, err := strconv.ParseInt(string(member.Workspace), 10, 64)
		if err != nil || id < 1 || id > maxSQLBotBrowserID {
			failure(w, ErrUnavailable)
			return
		}
		name := member.Name
		if name == "" {
			name = "Workspace " + string(member.Workspace)
		}
		result = append(result, map[string]any{"id": id, "name": name})
	}
	if _, err := h.service.Identity.Verify(r.Context(), token); err != nil {
		failure(w, err)
		return
	}
	okay(w, result)
}

func (h *Handler) mcpDatasourceList(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token string `json:"token"`
		OID   *ID    `json:"oid"`
	}
	if !readBody(w, r, &input) {
		return
	}
	p, ok := h.mcpBodyPrincipal(w, r, input.Token, input.OID)
	if !ok {
		return
	}
	items, err := h.service.Store.list(r.Context(), "binding", string(p.Workspace), string(p.User.ID))
	if err != nil {
		failure(w, err)
		return
	}
	result := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		var b Binding
		if json.Unmarshal(raw, &b) != nil || b.Workspace != p.Workspace || b.User != p.User.ID {
			failure(w, ErrUnavailable)
			return
		}
		if err := h.service.embeddedSourceAllowed(r.Context(), p, b.Datasource); err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			failure(w, err)
			return
		}
		kind := b.Type
		if kind == "" {
			kind = b.Dialect
		}
		// Only public metadata. In particular, configuration may contain database
		// credentials and must never be exposed through the MCP listing route.
		result = append(result, map[string]any{"id": b.Datasource, "oid": b.Workspace,
			"name": b.Name, "type": kind, "description": b.Description, "status": "Success"})
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["name"].(string) < result[j]["name"].(string) })
	if _, err := h.service.Identity.Verify(r.Context(), input.Token); err != nil {
		failure(w, err)
		return
	}
	if err := h.service.live(r.Context(), p); err != nil {
		failure(w, err)
		return
	}
	okay(w, result)
}

// SQLBot's model-list body may contain only an oid. AgentSQL accepts that
// shape only with its existing X-SQLBOT-TOKEN header; a body token remains
// supported for MCP helpers. Neither form permits anonymous enumeration.
// The response exposes display metadata only, never endpoint or API key.
func (h *Handler) mcpModelList(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token string `json:"token"`
		OID   *ID    `json:"oid"`
	}
	if !readBody(w, r, &input) {
		return
	}
	var p Principal
	var ok bool
	if input.Token == "" {
		if len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("X-SQLBOT-ASSISTANT-TOKEN")) != 0 || len(r.Header.Values("X-SQLBOT-ASK-TOKEN")) != 0 {
			failure(w, ErrUnauthenticated)
			return
		}
		var err error
		input.Token, err = requestToken(r)
		if err != nil {
			failure(w, err)
			return
		}
		p, ok = h.mcpVerifiedPrincipal(w, r, input.Token, input.OID)
	} else {
		p, ok = h.mcpBodyPrincipal(w, r, input.Token, input.OID)
	}
	if !ok {
		return
	}
	active, err := h.service.Store.modelCatalogIsActive(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	if active {
		views, err := h.service.Store.catalogWorkspaceModels(r.Context(), p)
		if err != nil {
			failure(w, err)
			return
		}
		if err := h.mcpCurrentIdentity(r.Context(), p, input.Token); err != nil {
			failure(w, err)
			return
		}
		models := make([]map[string]any, 0, len(views))
		for _, view := range views {
			name := view.Model.Name
			if name == "" {
				name = view.Model.Model
			}
			models = append(models, map[string]any{"id": legacyBrowserID(view.Model.ID),
				"name": name, "default_model": view.Default, "supplier": modelSupplier(view.Model)})
		}
		okay(w, models)
		return
	}
	var model ModelConfig
	_, err = h.service.Store.get(r.Context(), objectKey{"model", string(p.Workspace), "workspace", "default"}, &model)
	if errors.Is(err, ErrNotFound) {
		if err := h.mcpCurrentIdentity(r.Context(), p, input.Token); err != nil {
			failure(w, err)
			return
		}
		okay(w, []any{})
		return
	}
	if err != nil || validateModelConfig(model) != nil {
		failure(w, ErrUnavailable)
		return
	}
	if err := h.mcpCurrentIdentity(r.Context(), p, input.Token); err != nil {
		failure(w, err)
		return
	}
	additional, err := h.service.Store.AdditionalWorkspaceModels(r.Context(), p.Workspace)
	if err != nil {
		failure(w, err)
		return
	}
	models := make([]map[string]any, 0, len(additional)+1)
	for index, item := range append([]ModelConfig{model}, additional...) {
		name := item.Name
		if name == "" {
			name = item.Model
		}
		models = append(models, map[string]any{"id": legacyBrowserID(item.ID),
			"name": name, "default_model": index == 0, "supplier": modelSupplier(item)})
	}
	okay(w, models)
}

func (h *Handler) mcpCurrentIdentity(ctx context.Context, p Principal, token string) error {
	current, err := h.service.Identity.Verify(ctx, token)
	if err != nil || current.EmbeddedApp != "" || current.User.ID != p.User.ID ||
		current.User.AuthRevision != p.User.AuthRevision || !current.User.canUse(p.Workspace) {
		return ErrUnauthenticated
	}
	return nil
}

// SQLBot's MCP get_user resets the transient session language to zh-CN before
// mcp_question applies a recognized override. Never persist this setting.
func mcpQuestionLanguage(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "zh-CN", nil
	}
	var requested *string
	if err := json.Unmarshal(raw, &requested); err != nil {
		return "", err
	}
	if requested != nil {
		switch *requested {
		case "zh-CN", "zh-TW", "en", "ko-KR", "th-TH":
			return *requested, nil
		}
	}
	return "zh-CN", nil
}

type mcpQuestionInput struct {
	Token      string
	Chat       json.RawMessage
	Question   string
	Datasource json.RawMessage
	Custom     json.RawMessage
	Stream     *bool
	ReturnImg  *bool
	Lang       json.RawMessage
}

// SQLBot's MCP client receives FastAPI validation details for malformed field
// types. Decode the envelope first so Go's struct decoder cannot replace those
// details with a generic error. Never echo the complete body: it may contain a
// bearer token.
func readMCPQuestionInput(w http.ResponseWriter, r *http.Request, input *mcpQuestionInput) bool {
	var fields map[string]json.RawMessage
	if !readBody(w, r, &fields) {
		return false
	}
	if fields == nil {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid request body")
		return false
	}
	fieldTypeError := func(field, kind, message string, raw json.RawMessage) {
		var supplied any
		_ = json.Unmarshal(raw, &supplied)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []map[string]any{{
			"type": kind, "loc": []string{"body", field}, "msg": message, "input": supplied,
		}}})
	}
	if raw, present := fields["token"]; present {
		if string(raw) == "null" || json.Unmarshal(raw, &input.Token) != nil {
			fieldTypeError("token", "string_type", "Input should be a valid string", raw)
			return false
		}
	}
	input.Chat = fields["chat_id"]
	raw, present := fields["question"]
	if !present {
		// FastAPI includes the entire request body here; that would disclose the
		// bearer token, so preserve its error location without its input value.
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []map[string]any{{
			"type": "missing", "loc": []string{"body", "question"}, "msg": "Field required",
		}}})
		return false
	}
	if string(raw) == "null" || json.Unmarshal(raw, &input.Question) != nil {
		fieldTypeError("question", "string_type", "Input should be a valid string", raw)
		return false
	}
	input.Datasource = fields["datasource_id"]
	input.Custom = fields["custom_model"]
	input.Lang = fields["lang"]
	if raw, present := fields["stream"]; present {
		if json.Unmarshal(raw, &input.Stream) != nil {
			fieldTypeError("stream", "bool_type", "Input should be a valid boolean", raw)
			return false
		}
	}
	if raw, present := fields["return_img"]; present {
		if json.Unmarshal(raw, &input.ReturnImg) != nil {
			fieldTypeError("return_img", "bool_type", "Input should be a valid boolean", raw)
			return false
		}
	}
	return true
}

func (h *Handler) mcpQuestion(w http.ResponseWriter, r *http.Request) {
	var input mcpQuestionInput
	if !readMCPQuestionInput(w, r, &input) {
		return
	}
	var chatID ID
	if err := json.Unmarshal(input.Chat, &chatID); err != nil {
		var supplied string
		if len(input.Chat) > 0 && input.Chat[0] == '"' && json.Unmarshal(input.Chat, &supplied) == nil {
			if _, numericErr := strconv.ParseInt(supplied, 10, 64); numericErr == nil {
				writeJSON(w, http.StatusUnprocessableEntity, "Invalid MCP question")
				return
			}
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []map[string]any{{
				"type": "int_parsing", "loc": []string{"body", "chat_id"},
				"msg": "Input should be a valid integer, unable to parse string as an integer", "input": supplied,
			}}})
			return
		}
		if string(input.Chat) == "null" || (len(input.Chat) > 0 && (input.Chat[0] == '[' || input.Chat[0] == '{')) {
			var supplied any
			_ = json.Unmarshal(input.Chat, &supplied)
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []map[string]any{{
				"type": "int_type", "loc": []string{"body", "chat_id"},
				"msg": "Input should be a valid integer", "input": supplied,
			}}})
			return
		}
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid MCP question")
		return
	}
	if !chatID.Valid() || strings.TrimSpace(input.Question) == "" || len(input.Question) > 16000 {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid MCP question")
		return
	}
	selectedModel, err := optionalQuestionModelID(input.Custom)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid model ID")
		return
	}
	p, ok := h.mcpQuestionPrincipal(w, r, input.Token)
	if !ok {
		return
	}
	language, err := mcpQuestionLanguage(input.Lang)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, "Invalid language")
		return
	}
	// A started MCP session may have chosen a different member workspace. Find
	// it only in the authenticated user's current memberships; the original
	// token remains the revocable parent of the session.
	var chat Chat
	found := false
	for _, member := range p.User.Memberships {
		candidate := p
		candidate.Workspace = member.Workspace
		current, _, err := h.service.chat(r.Context(), candidate, chatID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			failure(w, err)
			return
		}
		p, chat, found = candidate, current, true
		break
	}
	if !found {
		// Match the original MCP reference for any inaccessible chat without
		// revealing whether another user owns the supplied ID.
		writeJSON(w, http.StatusBadRequest, "Chat ID is not exist")
		return
	}
	if err := h.mcpCurrentIdentity(r.Context(), p, input.Token); err != nil {
		failure(w, err)
		return
	}
	if chat.Origin != 1 {
		failure(w, ErrUnauthenticated)
		return
	}
	selected := chat.Datasource
	if len(input.Datasource) != 0 && string(input.Datasource) != "null" && string(input.Datasource) != `""` {
		var requested ID
		if json.Unmarshal(input.Datasource, &requested) != nil {
			status := http.StatusUnprocessableEntity
			if input.Datasource[0] == '"' {
				status = http.StatusBadRequest
			}
			if input.Datasource[0] == '[' || input.Datasource[0] == '{' {
				var supplied any
				if json.Unmarshal(input.Datasource, &supplied) == nil {
					writeJSON(w, status, map[string]any{"detail": []map[string]any{
						{"type": "string_type", "loc": []string{"body", "datasource_id", "str"}, "msg": "Input should be a valid string", "input": supplied},
						{"type": "int_type", "loc": []string{"body", "datasource_id", "int"}, "msg": "Input should be a valid integer", "input": supplied},
					}})
					return
				}
			}
			writeJSON(w, status, "Invalid datasource ID")
			return
		}
		if selected != "" && selected != requested {
			failure(w, ErrConflict)
			return
		}
		selected = requested
	}
	if selected == "" {
		items, err := h.service.Store.list(r.Context(), "binding", string(p.Workspace), string(p.User.ID))
		if err != nil {
			failure(w, err)
			return
		}
		if len(items) != 1 {
			writeJSON(w, http.StatusUnprocessableEntity, "Select a datasource for this conversation")
			return
		}
		var only Binding
		if json.Unmarshal(items[0], &only) != nil || only.Workspace != p.Workspace || only.User != p.User.ID {
			failure(w, ErrUnavailable)
			return
		}
		selected = only.Datasource
	}
	if chat.Datasource == "" {
		if err := h.service.BindMCPSource(r.Context(), p, chatID, selected); err != nil {
			failure(w, err)
			return
		}
	}
	check := func(ctx context.Context) error { return h.mcpCurrentIdentity(ctx, p, input.Token) }
	record, err := h.service.AskWithModel(withQuestionLanguage(r.Context(), language), p, chatID, input.Question, selectedModel, check, nil)
	if err != nil {
		failure(w, err)
		return
	}
	if err := check(r.Context()); err != nil {
		failure(w, err)
		return
	}
	h.service.applySQLDisplay(r.Context(), &record)
	result := map[string]any{"success": true, "record_id": json.Number(record.ID), "sql": record.SQL}
	if len(chat.Records) == 0 {
		brief := []rune(strings.TrimSpace(input.Question))
		if len(brief) > 20 {
			brief = brief[:20]
		}
		result["title"] = string(brief)
	}
	if record.Data != nil {
		result["data"] = map[string]any{
			"fields": record.Data.Fields, "data": record.Data.Data, "fields_info": record.Data.FieldsInfo,
			"sql":        base64.StdEncoding.EncodeToString([]byte(record.SQL)),
			"datasource": legacyBrowserID(record.Datasource),
		}
	}
	// SQLBot's return_img controls the optional rendered image, not chart JSON.
	if record.Chart != "" {
		var chart any
		if json.Unmarshal([]byte(record.Chart), &chart) == nil {
			result["chart"] = chart
		}
	}
	if input.Stream != nil && !*input.Stream {
		writeJSON(w, http.StatusOK, result)
		return
	}
	// SQLBot's MCP stream is Markdown over text/event-stream. Emit only after
	// the controlled query, audit, local commit and final identity check pass.
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fence := "```"
	for strings.Contains(record.SQL, fence) {
		fence += "`"
	}
	_, _ = fmt.Fprintf(w, "> %s%s\n> %s\n\n%ssql\n%s\n%s\n\n", mcpRecordHeading(language), record.ID, mcpMarkdownCell(input.Question), fence, record.SQL, fence)
	if record.Data != nil {
		_, _ = io.WriteString(w, mcpMarkdownTable(*record.Data))
	}
}

// Labels are pinned to SQLBot Community v1.10.3 backend/locales. Keeping the
// lookup fixed also prevents a client-supplied locale from injecting Markdown.
func mcpRecordHeading(language string) string {
	switch language {
	case "zh-TW":
		return "響應ID: "
	case "en", "en-US":
		return "Answer ID: "
	case "ko-KR":
		return "응답 ID: "
	case "th-TH":
		return "รหัสการตอบกลับ: "
	default:
		return "响应ID: "
	}
}

// SQLBot's MCP helper emits a Markdown table after the audited SQL. Escape
// gateway values so stored data cannot add links, images or markup to an
// assistant's response while preserving the original column order.
func mcpMarkdownTable(data QueryData) string {
	if len(data.Fields) == 0 || len(data.Data) == 0 {
		return "The SQL execution result is empty.\n\n"
	}
	var out strings.Builder
	writeRow := func(values []string) {
		out.WriteString("| ")
		out.WriteString(strings.Join(values, " | "))
		out.WriteString(" |\n")
	}
	headings := make([]string, len(data.Fields))
	separator := make([]string, len(data.Fields))
	for i, field := range data.Fields {
		headings[i] = mcpMarkdownCell(field)
		separator[i] = "---"
	}
	writeRow(headings)
	writeRow(separator)
	for _, row := range data.Data {
		values := make([]string, len(data.Fields))
		for i, field := range data.Fields {
			if value := row[field]; value != nil {
				values[i] = mcpMarkdownCell(fmt.Sprint(value))
			}
		}
		writeRow(values)
	}
	out.WriteByte('\n')
	return out.String()
}

func mcpMarkdownCell(value string) string {
	value = html.EscapeString(value)
	return strings.NewReplacer("\\", "\\\\", "|", "\\|", "\r", " ", "\n", " ", "\t", " ",
		"[", "\\[", "]", "\\]", "!", "\\!").Replace(value)
}
