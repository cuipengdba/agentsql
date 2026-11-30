package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestWorkspaceModelSettingsImpactAndReplacement(t *testing.T) {
	service, handler, adminToken, memberToken := adminUsersFixture(t)
	store, ctx := service.Store, context.Background()
	global := ModelConfig{ID: "30", Name: "Global", Model: "global", Endpoint: "https://example.invalid/v1"}
	activateModelCatalogFixture(t, store, global)
	for _, id := range []ID{"1", "2"} {
		if err := store.put(ctx, objectKey{"workspace", "system", "system", string(id)}, workspaceOption{ID: id, Name: "Workspace " + string(id)}, 0); err != nil {
			t.Fatal(err)
		}
	}
	first := ModelConfig{ID: "31", Name: "First", Model: "first", Endpoint: "https://example.invalid/v1", APIKey: "synthetic-secret"}
	second := ModelConfig{ID: "32", Name: "Replacement", Model: "replacement", Endpoint: "https://example.invalid/v1"}
	for _, model := range []ModelConfig{first, second} {
		if err := store.put(ctx, modelCatalogKey(model.ID), model, 0); err != nil {
			t.Fatal(err)
		}
		if err := store.put(ctx, modelMappingKey(model.ID, "1"), catalogModelMapping{model.ID, "1"}, 0); err != nil {
			t.Fatal(err)
		}
	}
	app := AssistantApplication{ID: "101", Workspace: "1", Name: "Orders assistant", UseCustomModel: true, CustomModel: &first.ID}
	if err := store.put(ctx, assistantKey(app.Workspace, app.ID), app, 0); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/system/workspace/1/model"
	response := accountRequest(t, handler, http.MethodGet, path, "", memberToken)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("ordinary member can read model administration: %d", response.Code)
	}
	initial, inheritedLease, err := store.modelForWorkspace(ctx, "1")
	if err != nil || initial.ID != global.ID {
		t.Fatalf("new settings changed inherited behavior: %v", err)
	}
	update := `{"enable_custom_model":true,"custom_model":"31"}`
	response = accountRequest(t, handler, http.MethodPut, "/api/v1/system/workspace/2/model", update, adminToken)
	if response.Code != http.StatusConflict {
		t.Fatalf("unmapped model accepted for another workspace: %d %s", response.Code, response.Body)
	}
	response = accountRequest(t, handler, http.MethodPut, path, update, adminToken)
	if response.Code != http.StatusOK {
		t.Fatalf("eligible model rejected: %d %s", response.Code, response.Body)
	}
	selected, firstLease, err := store.modelForWorkspace(ctx, "1")
	if err != nil || selected.ID != first.ID || !errors.Is(store.modelLeaseUnchanged(ctx, "1", initial, inheritedLease), ErrModel) {
		t.Fatalf("workspace preference did not invalidate inherited request: %v", err)
	}
	other, _, err := store.modelForWorkspace(ctx, "2")
	if err != nil || other.ID != global.ID {
		t.Fatalf("workspace preference leaked to another tenant: %v", err)
	}

	impact := accountRequest(t, handler, http.MethodPost, "/api/v1/system/aimodel/31/workspace_impact", `["1"]`, adminToken)
	preview := impact.Body.String()
	if impact.Code != http.StatusOK || !strings.Contains(preview, `"workspace_id":"1"`) ||
		!strings.Contains(preview, `"uses_default":true`) || !strings.Contains(preview, "Orders assistant") ||
		!strings.Contains(preview, `"id":"32"`) || strings.Contains(preview, "synthetic-secret") {
		t.Fatalf("incomplete or unsafe impact preview: %d %s", impact.Code, preview)
	}
	mappingPath := "/api/v1/system/aimodel/31/ws_mapping"
	response = accountRequest(t, handler, http.MethodDelete, mappingPath, `["1"]`, adminToken)
	if response.Code != http.StatusConflict || store.modelLeaseUnchanged(ctx, "1", selected, firstLease) != nil {
		t.Fatalf("unconfirmed impact modified the workspace: %d", response.Code)
	}
	response = accountRequest(t, handler, http.MethodDelete, mappingPath,
		`{"ws_ids":["1"],"resolutions":[{"workspace_id":1,"custom_model":"30"}]}`, adminToken)
	if response.Code != http.StatusConflict {
		t.Fatalf("unmapped implicit default accepted as a replacement: %d", response.Code)
	}
	response = accountRequest(t, handler, http.MethodDelete, mappingPath,
		`{"ws_ids":["1"],"resolutions":[{"workspace_id":1,"custom_model":"32"}]}`, adminToken)
	if response.Code != http.StatusOK {
		t.Fatalf("confirmed workspace replacement failed: %d %s", response.Code, response.Body)
	}
	replacement, replacementLease, err := store.modelForWorkspace(ctx, "1")
	if err != nil || replacement.ID != second.ID || !errors.Is(store.modelLeaseUnchanged(ctx, "1", selected, firstLease), ErrModel) {
		t.Fatalf("confirmed replacement left the old request authorized: %v", err)
	}
	if _, _, err := store.modelForWorkspaceSelection(ctx, "1", &first.ID); !errors.Is(err, ErrModel) {
		t.Fatalf("removed model remains selectable through assistant or MCP: %v", err)
	}
	response = accountRequest(t, handler, http.MethodPut, path, `{"enable_custom_model":true,"custom_model":null}`, adminToken)
	if response.Code != http.StatusOK {
		t.Fatalf("workspace pause failed: %d %s", response.Code, response.Body)
	}
	if _, _, err := store.modelForWorkspaceSelection(ctx, "1", &second.ID); !errors.Is(err, ErrModel) ||
		!errors.Is(store.modelLeaseUnchanged(ctx, "1", replacement, replacementLease), ErrModel) {
		t.Fatalf("paused workspace could run an explicitly selected model: %v", err)
	}
	response = accountRequest(t, handler, http.MethodPut, path, `{"enable_custom_model":false,"custom_model":""}`, adminToken)
	if response.Code != http.StatusOK {
		t.Fatalf("workspace inherit failed: %d %s", response.Code, response.Body)
	}
	inherited, _, err := store.modelForWorkspace(ctx, "1")
	if err != nil || inherited.ID != global.ID {
		t.Fatalf("workspace did not return to global default: %v", err)
	}
}

func TestLegacyModelArgumentsPreserveZeroFalseAndExplicitClear(t *testing.T) {
	items := []json.RawMessage{
		json.RawMessage(`{"key":"temperature","name":"temperature","val":"0"}`),
		json.RawMessage(`{"key":"extra_body","name":"extra_body","val":"{\"enable_thinking\":false}"}`),
	}
	args, err := parseLegacyModelArguments(items, 1)
	if err != nil || args.Temperature == nil || *args.Temperature != 0 || args.EnableThinking == nil || *args.EnableThinking {
		t.Fatalf("zero or false discarded: %v", err)
	}
	items = []json.RawMessage{
		json.RawMessage(`{"key":"temperature","name":"temperature","val":""}`),
		json.RawMessage(`{"key":"extra_body","name":"extra_body","val":null}`),
	}
	args, err = parseLegacyModelArguments(items, 1)
	if err != nil || args.Temperature != nil || args.EnableThinking != nil {
		t.Fatalf("explicit clear rejected: %v", err)
	}
	if _, err := parseLegacyModelArguments(items, 15); !errors.Is(err, ErrInvalidAccountChange) {
		t.Fatalf("unsupported clear admitted: %v", err)
	}
}

func TestNativeModelUpdateDistinguishesExplicitClear(t *testing.T) {
	var update WorkspaceModelUpdate
	if err := json.Unmarshal([]byte(`{"revision":2,"base_model":"deepseek-flash","temperature":0,"enable_thinking":false}`), &update); err != nil ||
		update.Revision != 2 || update.Model != "deepseek-flash" || !update.ReplaceTemperature || update.Temperature == nil ||
		*update.Temperature != 0 || !update.ReplaceThinking || update.EnableThinking == nil || *update.EnableThinking {
		t.Fatalf("explicit zero or false lost: %+v %v", update, err)
	}
	payload := map[string]any{}
	applyModelThinking(payload, ModelConfig{Supplier: 3, EnableThinking: update.EnableThinking})
	if mode, ok := payload["thinking"].(map[string]string); !ok || mode["type"] != "disabled" {
		t.Fatal("DeepSeek did not receive the bounded thinking setting")
	}
	if err := json.Unmarshal([]byte(`{"temperature":null,"enable_thinking":null}`), &update); err != nil ||
		!update.ReplaceTemperature || !update.ReplaceThinking || update.Temperature != nil || update.EnableThinking != nil {
		t.Fatalf("explicit native clear lost: %+v %v", update, err)
	}
	if err := json.Unmarshal([]byte(`{}`), &update); err != nil || update.ReplaceTemperature || update.ReplaceThinking {
		t.Fatalf("an omitted value changed the saved setting: %+v %v", update, err)
	}
}
