package chatbi

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMobileConfirmedMetricNoFallback(t *testing.T) {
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
	h, err := NewHandler(service, "test")
	if err != nil {
		t.Fatal(err)
	}
	const path = "agentsql/mobile/questions"
	const nonce = "0123456789abcdeffedcba9876543210"
	body := `{"chat_id":"` + string(chat.ID) + `","request_id":"` + nonce + `","question":"Sales volume","metric":{"id":"` + string(draft.ID) + `","version":1,"time_scope":"all_authorized"}}`
	before := gateway.queries
	options := deviceRequest(t, h, token, "GET", "agentsql/metrics/available/10", "", 200)
	if !strings.Contains(options, `"time_scope":"all_authorized"`) {
		t.Fatal("missing time scope")
	}
	deviceRequest(t, h, token, "POST", path, strings.Replace(body, "all_authorized", "past_month", 1), 422)
	deviceRequest(t, h, token, "POST", path, strings.Replace(body, `"version":1`, `"version":2`, 1), 409)
	if gateway.queries != before || model.calls != 0 {
		t.Fatal("unexpected query before confirmation")
	}
	raw := deviceRequest(t, h, token, "POST", path, body, 200)
	if !strings.Contains(raw, `"version":1`) || !strings.Contains(raw, `"name":"Sales volume"`) || strings.Contains(raw, "SELECT") || gateway.lastQuery != `SELECT pg_catalog.sum("amount") AS "value" FROM "public"."sales"` {
		t.Fatal("wrong metric response")
	}
	deviceRequest(t, h, token, "POST", path, body, 409)
	definition.Aggregate = "avg"
	_, revision, err = service.saveMetricDraft(ctx, principal, draft.ID, "10", revision, definition)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.activateMetric(ctx, principal, draft.ID, revision, 0); err != nil {
		t.Fatal(err)
	}
	deviceRequest(t, h, token, "POST", path, strings.Replace(body, nonce, "1123456789abcdeffedcba9876543210", 1), 409)
	if gateway.queries != before+1 || model.calls != 0 {
		t.Fatal("duplicate or obsolete metric executed")
	}
}

func TestMobileQuestionReceiptAndDuplicate(t *testing.T) {
	ctx := context.Background()
	s, p, g, m, tok := serviceFixture(t)
	h, err := NewHandler(s, "test")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := s.Start(ctx, p, "10", "销售金额", 0)
	if err != nil {
		t.Fatal(err)
	}
	id := string(chat.ID)
	const path = "agentsql/mobile/questions"
	const nonce = "0123456789abcdeffedcba9876543210"
	body := `{"chat_id":"` + id + `","question":"销售金额","request_id":"` + nonce + `"}`
	receipt := path + "/" + id + "/" + nonce
	status := func(want string) {
		raw := deviceRequest(t, h, tok, "GET", receipt, "", 200)
		if !strings.Contains(raw, `"state":"`+want+`"`) || strings.Contains(raw, "销售金额") || strings.Contains(raw, "amount") || strings.Contains(raw, "audit_id") {
			t.Fatalf("wrong receipt, expected %s", want)
		}
	}
	status("missing")
	deviceRequest(t, h, tok, "POST", path, strings.Replace(body, nonce, "bad", 1), 422)
	m.after = func() {
		status("running")
		deviceRequest(t, h, tok, "POST", path, body, 409)
	}
	raw := deviceRequest(t, h, tok, "POST", path, body, 200)
	if !strings.Contains(raw, nonce) || !strings.Contains(raw, `"audit_id":1`) || strings.Contains(raw, "SELECT") {
		t.Fatal("wrong mobile answer")
	}
	status("completed")
	deviceRequest(t, h, tok, "POST", path, strings.Replace(body, "销售金额", "other", 1), 409)
	if err := s.Store.CreateUser(ctx, testUser(t, "2", "bob")); err != nil {
		t.Fatal(err)
	}
	_, other, err := s.Identity.Login(ctx, "bob", "Synthetic-password-1")
	if err != nil {
		t.Fatal(err)
	}
	deviceRequest(t, h, other, "GET", receipt, "", 404)
	deviceRequest(t, h, "", "GET", receipt, "", 401)
	rev, err := s.Store.get(ctx, bindingKey(p, "10"), new(Binding))
	if err != nil || s.Store.delete(ctx, bindingKey(p, "10"), rev) != nil {
		t.Fatal("revoke")
	}
	deviceRequest(t, h, tok, "GET", receipt, "", 404)
	if g.queries != 1 || m.calls != 1 {
		t.Fatalf("gateway %d model %d", g.queries, m.calls)
	}
}

func TestMobileQuestionFailureIsNotRetried(t *testing.T) {
	s, p, g, m, tok := serviceFixture(t)
	h, err := NewHandler(s, "test")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := s.Start(context.Background(), p, "10", "销售金额", 0)
	if err != nil {
		t.Fatal(err)
	}
	const path = "agentsql/mobile/questions"
	const nonce = "ab0123456789abcdef0123456789abcd"
	body := `{"chat_id":"` + string(chat.ID) + `","question":"销售金额","request_id":"` + nonce + `"}`
	m.err = errors.Join(ErrModel, errors.New("private model diagnostic"))
	deviceRequest(t, h, tok, "POST", path, body, 502)
	raw := deviceRequest(t, h, tok, "GET", path+"/"+string(chat.ID)+"/"+nonce, "", 200)
	if !strings.Contains(raw, `"state":"failed"`) || strings.Contains(raw, "private") {
		t.Fatal("invalid failure status")
	}
	deviceRequest(t, h, tok, "POST", path, body, 409)
	if g.queries != 0 || m.calls != 1 {
		t.Fatal("failed request replay")
	}
}
