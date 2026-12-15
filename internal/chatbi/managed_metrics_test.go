package chatbi

import (
	"context"
	"errors"
	"testing"
)

func TestManagedMetricVersionsTraceQuestionAndDashboard(t *testing.T) {
	ctx := context.Background()
	service, principal, gateway, model, token := serviceFixture(t)
	user, userRevision, err := service.Store.User(ctx, principal.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	user.Admin = true
	if err := service.Store.put(ctx, userKey(user.ID), user, userRevision); err != nil {
		t.Fatal(err)
	}
	principal.User = user
	definition := MetricDefinition{Name: "Sales volume", Schema: "public", Table: "sales", Column: "amount", Aggregate: "sum"}
	draft, revision, err := service.saveMetricDraft(ctx, principal, "", "10", 0, definition)
	if err != nil || revision != 1 || draft.Active != 0 {
		t.Fatalf("draft: active=%d revision=%d, %v", draft.Active, revision, err)
	}
	first, revision, err := service.activateMetric(ctx, principal, draft.ID, revision, 0)
	if err != nil || revision != 2 || first.Active != 1 || first.Draft != nil {
		t.Fatalf("initial publish: active=%d revision=%d, %v", first.Active, revision, err)
	}
	chat, err := service.Start(ctx, principal, "10", "Sales volume", 0)
	if err != nil {
		t.Fatal(err)
	}
	check := func(ctx context.Context) error {
		_, err := service.Identity.Verify(ctx, token)
		return err
	}
	selection := metricSelection{ID: draft.ID, Version: 1}
	record, err := service.ask(ctx, principal, chat.ID, "Calculate sales volume", nil, &selection, check, nil)
	if err != nil || record.Metric == nil || record.Metric.Version != 1 || record.Data == nil ||
		record.Data.AuditID <= 0 || model.calls != 0 || gateway.lastQuery != `SELECT pg_catalog.sum("amount") AS "value" FROM "public"."sales"` {
		t.Fatalf("managed question did not execute controlled definition and record its version: %#v, %v", record, err)
	}
	card := DashboardCard{ID: "22222222222222222222222222222222", Kind: "table", Title: "Sales volume", RecordID: record.ID}
	dashboard, err := service.SaveDashboard(ctx, principal, Dashboard{Name: "Sales", Cards: []DashboardCard{card}})
	if err != nil {
		t.Fatal(err)
	}
	definition.Aggregate = "avg"
	_, revision, err = service.saveMetricDraft(ctx, principal, draft.ID, "10", revision, definition)
	if err != nil {
		t.Fatal(err)
	}
	second, revision, err := service.activateMetric(ctx, principal, draft.ID, revision, 0)
	if err != nil || second.Active != 2 {
		t.Fatalf("second publish: active=%d, %v", second.Active, err)
	}
	before := gateway.queries
	if _, err := service.ask(ctx, principal, chat.ID, "Old selection", nil, &selection, check, nil); !errors.Is(err, ErrConflict) || gateway.queries != before {
		t.Fatalf("stale selection reached query: %v", err)
	}
	view, err := service.Dashboard(ctx, principal, dashboard.ID, true)
	if err != nil || view.Metrics[card.ID].Version != 1 || view.Results[card.ID].AuditID <= 0 {
		t.Fatalf("existing dashboard did not trace version one: %v", err)
	}
	if _, _, err := service.activateMetric(ctx, principal, draft.ID, revision-1, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale management revision accepted: %v", err)
	}
	restored, _, err := service.activateMetric(ctx, principal, draft.ID, revision, 1)
	if err != nil || restored.Active != 1 || len(restored.Versions) != 2 || restored.Versions[0].Definition.Aggregate != "sum" {
		t.Fatalf("historical version was not restored unchanged: %#v, %v", restored, err)
	}
}

func TestManagedMetricUsesOnlyCurrentlyAuthorizedPostgresColumns(t *testing.T) {
	definition := MetricDefinition{Name: "Net amount", Schema: "Sales", Table: "Orders", Column: `Net"Amount`, Aggregate: "sum"}
	binding := Binding{Dialect: "pg"}
	visible := []Column{{Schema: "Sales", Table: "Orders", Name: `Net"Amount`, DataType: "numeric"}}

	sql, err := definition.authorizedSQL(binding, visible)
	if err != nil || sql != `SELECT pg_catalog.sum("Net""Amount") AS "value" FROM "Sales"."Orders"` {
		t.Fatalf("expected qualified aggregate over the visible field, got %q, %v", sql, err)
	}
	if sql, err := definition.authorizedSQL(binding, nil); sql != "" || !errors.Is(err, ErrGateway) {
		t.Fatalf("omitted field must not produce a query, got %q, %v", sql, err)
	}
	visible[0].DataType = "text"
	if sql, err := definition.authorizedSQL(binding, visible); sql != "" || !errors.Is(err, ErrInvalidMetric) {
		t.Fatalf("incompatible aggregate must not produce a query, got %q, %v", sql, err)
	}
	definition.Aggregate = "count"
	definition.Column = ""
	if _, err := definition.authorizedSQL(Binding{Dialect: "unknown"}, visible); !errors.Is(err, ErrGateway) {
		t.Fatalf("expected unsupported dialect to close, got %v", err)
	}
	definition.Aggregate = "sum(amount)"
	if sql, err := definition.authorizedSQL(binding, visible); sql != "" || !errors.Is(err, ErrInvalidMetric) {
		t.Fatalf("unrecognized operation must not produce a query, got %q, %v", sql, err)
	}
}

func TestManagedMetricJoinUsesRegisteredAndAuthorizedColumns(t *testing.T) {
	definition := MetricDefinition{
		Name: "Sales by priority", Schema: "public", Table: "sales", Column: "amount", Aggregate: "sum",
		Join:              &MetricJoin{FactColumn: "region", LookupKey: MetricColumn{Schema: "public", Table: "orders", Name: "sales_region"}},
		Dimension:         &MetricColumn{Schema: "public", Table: "orders", Name: "priority"},
		VerifiedQuestions: []string{"What are sales by priority?"},
	}
	binding := Binding{Datasource: "10", Dialect: "pg", TableRelations: relationTestGraph("10")}
	visible := []Column{
		{Schema: "public", Table: "sales", Name: "region", DataType: "text"},
		{Schema: "public", Table: "sales", Name: "amount", DataType: "numeric"},
		{Schema: "public", Table: "orders", Name: "sales_region", DataType: "text"},
		{Schema: "public", Table: "orders", Name: "priority", DataType: "text"},
	}
	sql, err := definition.authorizedSQL(binding, visible)
	want := `SELECT "lookup"."priority" AS "dimension", pg_catalog.sum("fact"."amount") AS "value" FROM "public"."sales" AS "fact" INNER JOIN "public"."orders" AS "lookup" ON "fact"."region" = "lookup"."sales_region" GROUP BY "lookup"."priority" ORDER BY "lookup"."priority"`
	if err != nil || sql != want {
		t.Fatalf("expected registered grouped metric, got %q, %v", sql, err)
	}
	if sql, err := definition.authorizedSQL(binding, visible[:3]); sql != "" || !errors.Is(err, ErrGateway) {
		t.Fatalf("removed dimension must not produce a query: %q, %v", sql, err)
	}
	binding.TableRelations = "[]"
	if sql, err := definition.authorizedSQL(binding, visible); sql != "" || !errors.Is(err, ErrGateway) {
		t.Fatalf("unregistered join must not produce a query: %q, %v", sql, err)
	}
	definition.VerifiedQuestions = append(definition.VerifiedQuestions, "what are sales by priority?")
	if definition.valid() {
		t.Fatal("case-folded duplicate question accepted")
	}
}

func TestMySQLMetricHonorsCurrentFieldVisibilityAndDialect(t *testing.T) {
	d := MetricDefinition{Name: "Sales", Schema: "shop", Table: "orders", Column: "net`amount", Aggregate: "sum"}
	b := Binding{Dialect: "mysql"}
	cols := []Column{{Schema: "shop", Table: "orders", Name: d.Column, DataType: "decimal/decimal(12,2)"}}
	sql, err := d.authorizedSQL(b, cols)
	if err != nil || sql != "SELECT SUM(`net``amount`) AS `value` FROM `shop`.`orders`" {
		t.Fatalf("unexpected statement %q: %v", sql, err)
	}
	deny := func() {
		t.Helper()
		if sql, err := d.authorizedSQL(b, cols); sql != "" || err == nil {
			t.Fatalf("unexpected SQL %q", sql)
		}
	}
	cols[0].Name = "other"
	deny()
	cols[0].Name = d.Column
	cols[0].DataType = "varchar"
	deny()
	d.Aggregate = "count"
	d.Column = ""
	sql, err = d.authorizedSQL(b, cols)
	if err != nil || sql != "SELECT COUNT(*) AS `value` FROM `shop`.`orders`" {
		t.Fatalf("unexpected count %q: %v", sql, err)
	}
	b.ManagedFileID = "1"
	deny()
	b.ManagedFileID = ""
	d.Dimension = &MetricColumn{Schema: "shop", Table: "orders", Name: d.Column + "region"}
	deny()
	d.Dimension = nil
	cols[0].Schema = "Shop"
	deny()
	cols = nil
	deny()
}

func TestMySQLMetricNumericMetadata(t *testing.T) {
	for _, kind := range []string{"int", "bigint/bigint unsigned", "decimal/decimal(12,2)", "int/int(11) unsigned zerofill", "double"} {
		if !mysqlNumericMetricType(kind) {
			t.Errorf("unexpected rejection: %s", kind)
		}
	}
	for _, kind := range []string{"varchar/varchar(20)", "decimal/", "decimal/varchar(2)", "int/int(11)/int", "int/int(foo)", "decimal/decimal(10,2) text"} {
		if mysqlNumericMetricType(kind) {
			t.Errorf("unexpected numeric type: %s", kind)
		}
	}
}
