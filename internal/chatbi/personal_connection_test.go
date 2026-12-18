package chatbi

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestConnectPersonal(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"ok", "denied", "other user", "concurrent", "audit failure", "unknown workspace"} {
		t.Run(scenario, func(t *testing.T) {
			s, p, g, _, tok := serviceFixture(t)
			b := Binding{Workspace: p.Workspace, User: p.User.ID, Datasource: "27", Name: "Sales", Dialect: "pg", BindingID: "gateway-id", ConnectorToken: "synthetic-connector", AgentKey: "synthetic-key"}
			switch scenario {
			case "denied":
				g.schemaErr = ErrGatewaySourceDenied
			case "other user":
				b.User = "99"
			case "unknown workspace":
				b.Workspace = "999"
			case "audit failure":
				if _, err := s.Store.db.ExecContext(ctx, `CREATE TRIGGER deny_connect BEFORE INSERT ON chatbi_objects WHEN NEW.kind='management-audit' BEGIN SELECT RAISE(ABORT,'synthetic'); END`); err != nil {
					t.Fatal(err)
				}
			case "concurrent":
				g.afterSchema = func() {
					g.afterSchema = nil
					user, rev, err := s.Store.User(ctx, p.User.ID)
					if err != nil {
						t.Fatal(err)
					}
					user.AuthRevision++
					if err = s.Store.put(ctx, userKey(user.ID), user, rev); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := s.ConnectPersonal(ctx, b)
			if g.queries != 0 {
				t.Fatal("setup executed business query")
			}
			var stored Binding
			_, lookup := s.Store.get(ctx, bindingKey(p, b.Datasource), &stored)
			if scenario != "ok" {
				if err == nil || !errors.Is(lookup, ErrNotFound) {
					t.Fatalf("unsafe connection: %v %v", err, lookup)
				}
				if (scenario == "other user" || scenario == "unknown workspace") && g.schemaCalls != 0 {
					t.Fatal("unknown member reached gateway")
				}
				return
			}
			if err != nil || lookup != nil || stored != b || g.schemaCalls != 1 {
				t.Fatalf("personal binding failed: %v %v %d", err, lookup, g.schemaCalls)
			}
			events, err := s.Store.list(ctx, "management-audit", "system", "system")
			if err != nil || len(events) != 1 || !strings.Contains(string(events[0]), "connections.binding.connect") || strings.Contains(string(events[0]), "synthetic-") {
				t.Fatal("missing or unsafe audit")
			}
			if !errors.Is(s.ConnectPersonal(ctx, b), ErrConflict) || g.schemaCalls != 1 {
				t.Fatal("existing mapping was replaced")
			}
			h, err := NewHandler(s, "test")
			if err != nil {
				t.Fatal(err)
			}
			status := func(token, state string) {
				result := deviceRequest(t, h, token, "GET", "agentsql/access-status/27", "", 200)
				if !strings.Contains(result, `"state":"`+state+`"`) || strings.Contains(result, "synthetic-") {
					t.Fatalf("access state %s unavailable", state)
				}
			}
			status(tok, "ready")
			if err := s.Store.CreateUser(ctx, testUser(t, "2", "bob")); err != nil {
				t.Fatal(err)
			}
			_, other, err := s.Identity.Login(ctx, "bob", "Synthetic-password-1")
			if err != nil {
				t.Fatal(err)
			}
			status(other, "unbound")
			g.schemaErr = ErrGatewaySourceDenied
			status(tok, "denied")
			if err := s.Store.RevokeBinding(ctx, b.Workspace, b.User, b.Datasource, b.BindingID); err != nil {
				t.Fatal(err)
			}
			status(tok, "unbound")
			if g.queries != 0 {
				t.Fatal("status check executed a query")
			}
		})
	}
}
