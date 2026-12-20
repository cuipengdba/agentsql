package chatbi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDashboardRequeriesAndFailsClosedAfterRevocation(t *testing.T) {
	ctx := context.Background()
	service, principal, gateway, _, token := serviceFixture(t)
	chat, err := service.Start(ctx, principal, "10", "sales", 0)
	if err != nil {
		t.Fatal(err)
	}
	check := func(ctx context.Context) error { _, err := service.Identity.Verify(ctx, token); return err }
	record, err := service.Ask(ctx, principal, chat.ID, "show sales", check, nil)
	if err != nil {
		t.Fatal(err)
	}
	card := DashboardCard{ID: "11111111111111111111111111111111", Kind: "bar", Title: "Sales", RecordID: record.ID}
	tab := DashboardTab{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "Regional results"}
	card.TabID, card.Span = tab.ID, 2
	item, err := service.SaveDashboard(ctx, principal, Dashboard{Name: "Regional sales", Tabs: []DashboardTab{tab}, Cards: []DashboardCard{card}})
	if err != nil {
		t.Fatal(err)
	}
	if item.Revision != 1 {
		t.Fatalf("revision = %d", item.Revision)
	}
	handler, err := NewHandler(service, "test")
	require.NoError(t, err)
	configPath := "/api/v1/agentsql/dashboards/" + item.ID + "?check_configuration=true"
	before := gateway.queries
	checked := accountRequest(t, handler, http.MethodGet, configPath, "", token)
	require.Equal(t, http.StatusOK, checked.Code)
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(checked.Body.Bytes(), &envelope))
	require.Equal(t, map[string]any{"id": item.ID, "revision": float64(item.Revision)}, envelope.Data)
	require.Equal(t, before, gateway.queries)
	view, err := service.Dashboard(ctx, principal, item.ID, true)
	if err != nil || gateway.queries != before+1 || view.Results[card.ID].AuditID != gateway.audit || len(view.Tabs) != 1 || view.Cards[0].Span != 2 || view.Cards[0].TabID != tab.ID {
		t.Fatalf("dashboard did not requery with audit: view=%#v, err=%v", view, err)
	}
	items, err := service.Dashboards(ctx, principal)
	if err != nil || len(items) != 1 || len(items[0].Cards) != 0 {
		t.Fatalf("metadata list: %#v, %v", items, err)
	}
	gateway.schemaErr = ErrGateway
	if _, err := service.Record(ctx, principal, record.ID, false); !errors.Is(err, ErrGateway) {
		t.Fatalf("record metadata survived gateway outage: %v", err)
	}
	if _, err := service.Dashboard(ctx, principal, item.ID, false); !errors.Is(err, ErrGateway) {
		t.Fatalf("dashboard card metadata survived gateway outage: %v", err)
	}
	gateway.schemaErr = nil
	if _, err := service.SaveDashboard(ctx, principal, Dashboard{ID: item.ID, Name: "stale", Revision: 2}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write: %v", err)
	}
	other := principal
	other.User.ID = "999"
	if _, err := service.Dashboard(ctx, other, item.ID, true); err == nil {
		t.Fatal("other user read dashboard")
	}
	revision, err := service.Store.get(ctx, bindingKey(principal, "10"), new(Binding))
	if err != nil || service.Store.delete(ctx, bindingKey(principal, "10"), revision) != nil {
		t.Fatal("could not revoke source")
	}
	before = gateway.queries
	denied := accountRequest(t, handler, http.MethodGet, configPath, "", token)
	require.NotEqual(t, http.StatusOK, denied.Code)
	require.NotContains(t, denied.Body.String(), item.Name)
	require.NotContains(t, denied.Body.String(), item.ID)
	require.Equal(t, before, gateway.queries)
	if _, err := service.Dashboard(ctx, principal, item.ID, true); err == nil || gateway.queries != before {
		t.Fatalf("revoked dashboard returned data or reached gateway: %v", err)
	}
	if _, err := service.Dashboard(ctx, principal, item.ID, false); err == nil {
		t.Fatalf("revoked dashboard returned card metadata: %v", err)
	}
	if _, err := service.Record(ctx, principal, record.ID, false); err == nil {
		t.Fatalf("revoked record returned saved SQL metadata: %v", err)
	}
	if err := service.DeleteDashboard(ctx, principal, item.ID, item.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Dashboard(ctx, principal, item.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted dashboard: %v", err)
	}
}

func TestDashboardRejectsInvalidAndForeignRecords(t *testing.T) {
	ctx := context.Background()
	service, principal, _, _, _ := serviceFixture(t)
	cases := []Dashboard{
		{Name: "empty card ID", Cards: []DashboardCard{{Kind: "text", Text: "hello"}}},
		{Name: "HTML reference", Cards: []DashboardCard{{ID: "22222222222222222222222222222222", Kind: "bar", RecordID: "999"}}},
		{Name: "raw SQL", Cards: []DashboardCard{{ID: "33333333333333333333333333333333", Kind: "sql", Text: "select *"}}},
		{Name: "unknown tab", Cards: []DashboardCard{{ID: "44444444444444444444444444444444", Kind: "text", TabID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}},
		{Name: "invalid span", Cards: []DashboardCard{{ID: "55555555555555555555555555555555", Kind: "text", Span: 3}}},
		{Name: "duplicate tab", Tabs: []DashboardTab{{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "One"}, {ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "Two"}}},
	}
	for _, item := range cases {
		if _, err := service.SaveDashboard(ctx, principal, item); err == nil {
			t.Fatalf("accepted %s", item.Name)
		}
	}
}

func TestDashboardSixCardsSaveOnlyReferencesAndRefreshEveryCard(t *testing.T) {
	ctx := context.Background()
	s, p, gateway, _, token := serviceFixture(t)
	chat, err := s.Start(ctx, p, "10", "sales", 0)
	require.NoError(t, err)
	record, err := s.Ask(ctx, p, chat.ID, "show sales", func(ctx context.Context) error { return s.live(ctx, p) }, nil)
	require.NoError(t, err)
	handler, err := NewHandler(s, "test")
	require.NoError(t, err)
	// Reusing one answer in several different visualizations is supported.
	var cards []map[string]any
	for index, kind := range []string{"line", "table", "bar", "line", "bar", "table"} {
		cards = append(cards, map[string]any{
			"id": strconv.Itoa(index + 1), "kind": kind, "title": "Sales", "record_id": record.ID,
			"sql": "UNTRUSTED_QUERY", "data": []string{"UNTRUSTED_ROW"},
		})
	}
	body, err := json.Marshal(map[string]any{"name": "Sales", "cards": cards, "results": "UNTRUSTED_RESULTS"})
	require.NoError(t, err)
	const path = "/api/v1/agentsql/dashboards"
	before := gateway.queries
	saved := accountRequest(t, handler, http.MethodPost, path, string(body), token)
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	require.Equal(t, before, gateway.queries, "saving references should not query rows")
	var response struct{ Data Dashboard }
	require.NoError(t, json.Unmarshal(saved.Body.Bytes(), &response))
	require.Len(t, response.Data.Cards, len(cards))
	var persisted json.RawMessage
	_, err = s.Store.get(ctx, dashboardKey(p, response.Data.ID), &persisted)
	require.NoError(t, err)
	for _, raw := range []string{saved.Body.String(), string(persisted)} {
		for _, forbidden := range []string{"UNTRUSTED_", "SELECT amount", `"data":[`, `"results"`, `"chart_selection"`, `"audit_id"`} {
			require.NotContains(t, raw, forbidden)
		}
	}
	gateway.afterQuery = func() {
		gateway.queryData = &QueryData{Fields: []string{"amount"}, Data: []map[string]any{{"amount": "fresh"}}, AuditID: int64(gateway.queries)}
	}
	read := accountRequest(t, handler, http.MethodGet, path+"/"+response.Data.ID, "", token)
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	require.Equal(t, before+len(cards), gateway.queries)
	require.NotContains(t, read.Body.String(), "UNTRUSTED_")
	require.Equal(t, record.SQL, gateway.lastQuery)
	var view struct{ Data DashboardView }
	require.NoError(t, json.Unmarshal(read.Body.Bytes(), &view))
	require.Len(t, view.Data.Results, len(cards))
	for index, card := range response.Data.Cards {
		result := view.Data.Results[card.ID]
		require.Equal(t, int64(before+index+1), result.AuditID)
		require.Equal(t, "fresh", result.Data[0]["amount"])
	}
	// A concurrent save must not expose even the first card or its metadata.
	before = gateway.queries
	gateway.afterQuery = func() {
		if gateway.queries == before+len(cards) {
			_, err := s.SaveDashboard(ctx, p, Dashboard{ID: response.Data.ID, Name: "Updated", Revision: response.Data.Revision})
			require.NoError(t, err)
		}
	}
	stale := accountRequest(t, handler, http.MethodGet, path+"/"+response.Data.ID, "", token)
	require.Equal(t, http.StatusConflict, stale.Code)
	for _, forbidden := range []string{"fresh", "Sales", "audit_id", "record_id"} {
		require.NotContains(t, stale.Body.String(), forbidden)
	}
}

func TestDashboardRechecksEarlierCardsAfterLastQuery(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		change string
		want   error
	}{
		{"binding replaced", ErrGateway},
		{"conversation deleted", ErrNotFound},
		{"row variable changed", ErrGateway},
		{"row rule changed", ErrGateway},
		{"column rule changed", ErrGateway},
		{"dashboard deleted", ErrNotFound},
		{"dashboard recreated", ErrConflict},
		{"missing final audit", ErrGateway},
	} {
		t.Run(tc.change, func(t *testing.T) {
			definition := SystemVariable{ID: 1000000000003, Name: "region", VarType: "text", Type: "custom", Value: json.RawMessage(`["east","west"]`)}
			s, p, gateway, binding := variableRowFixture(t, definition, json.RawMessage(`"east"`))
			// Only the first source uses the row variable. Rechecking the final
			// card alone cannot detect a change to that earlier filter.
			second := binding
			second.Datasource = "11"
			require.NoError(t, s.Store.put(ctx, bindingKey(p, "11"), second, 0))
			var firstChat ID
			var cards []DashboardCard
			for _, source := range []ID{"10", "11"} {
				chat, err := s.Start(ctx, p, source, "sales", 0)
				require.NoError(t, err)
				if source == "10" {
					firstChat = chat.ID
				}
				record, err := s.Ask(ctx, p, chat.ID, "show sales", func(ctx context.Context) error { return s.live(ctx, p) }, nil)
				require.NoError(t, err)
				cards = append(cards, DashboardCard{ID: string(source), Kind: "table", Title: "Sales", RecordID: record.ID})
			}
			item, err := s.SaveDashboard(ctx, p, Dashboard{Name: "Sales", Cards: cards})
			require.NoError(t, err)
			before := gateway.queries
			gateway.afterQuery = func() {
				if gateway.queries != before+2 {
					return
				}
				switch tc.change {
				case "binding replaced":
					key := bindingKey(p, "10")
					require.NoError(t, s.Store.delete(ctx, key, 1))
					require.NoError(t, s.Store.put(ctx, key, binding, 0))
				case "conversation deleted":
					require.NoError(t, s.Delete(ctx, p, firstChat))
				case "row variable changed":
					key := systemVariableKey(p.Workspace, definition.ID)
					rev, err := s.Store.get(ctx, key, &definition)
					require.NoError(t, err)
					definition.Value = json.RawMessage(`["west"]`)
					require.NoError(t, s.Store.put(ctx, key, definition, rev))
				case "row rule changed", "column rule changed":
					rule := testActiveRowPermission(t, "west")
					if tc.change == "column rule changed" {
						table := browserTableID("10", "public", "sales")
						fields, err := json.Marshal([]map[string]any{{"field_id": browserFieldID(table, "amount"), "enable": false}})
						require.NoError(t, err)
						permission, err := json.Marshal(map[string]any{"id": 201, "type": "column", "ds_id": 10, "table_id": table, "permissions": string(fields)})
						require.NoError(t, err)
						rule.Permissions = []json.RawMessage{permission}
					}
					require.NoError(t, s.Store.put(ctx, permissionRuleKey(p.Workspace, rule.ID), rule, 1))
				case "dashboard deleted", "dashboard recreated":
					require.NoError(t, s.DeleteDashboard(ctx, p, item.ID, item.Revision))
					if tc.change == "dashboard recreated" {
						require.NoError(t, s.Store.put(ctx, dashboardKey(p, item.ID), item, 0))
					}
				case "missing final audit":
					gateway.audit = 0
				}
			}
			view, err := s.Dashboard(ctx, p, item.ID, true)
			require.Equal(t, before+2, gateway.queries)
			require.ErrorIs(t, err, tc.want)
			require.Empty(t, view, "never expose partial data or stale card titles on failure")
		})
	}
}
