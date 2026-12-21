package chatbi

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func screenChoice(action string, revision int) map[string]any {
	body := map[string]any{"action": action, "revision": revision, "reason": "Quarterly analysis"}
	if action == "submit" {
		body["dashboard_revision"] = 1
		body["link_revision"] = 1
	}
	return body
}

func TestScreenPublicationLifecycle(t *testing.T) {
	f := newKnowledgeFixture(t)
	d, link := f.linkFixture(t)
	path := "dashboards/" + d.ID + "/publication"
	decision := "screen-reviews/" + d.ID
	none := f.screenCall(t, f.member, "GET", path, nil, 200)
	require.JSONEq(t, `{"dashboard_id":"`+d.ID+`","status":"none","revision":0,"events":[]}`, string(none))
	f.screenCall(t, f.member, "GET", "screen-reviews", nil, 404)
	f.screenCall(t, f.admin, "GET", path, nil, 404)
	for _, bad := range []string{" \n ", strings.Repeat("文", 201), "Bad\u202eReason"} {
		body := screenChoice("submit", 0)
		body["reason"] = bad
		f.screenCall(t, f.member, "POST", path, body, 422)
	}
	input := screenChoice("submit", 0)
	input["reason"] = strings.Repeat("文", 200)
	pending := f.screenCall(t, f.member, "POST", path, input, 200)
	require.Contains(t, string(pending), `"status":"pending"`)
	reviews := f.screenCall(t, f.admin, "GET", "screen-reviews", nil, 200)
	require.Contains(t, string(reviews), d.ID)
	require.NotContains(t, string(reviews), link.LinkID)
	require.NotContains(t, string(reviews), "SELECT")
	f.screenCall(t, f.member, "POST", path, screenChoice("approve", 1), 409)
	f.screenCall(t, f.member, "POST", decision, screenChoice("approve", 1), 404)
	f.screenCall(t, f.admin, "POST", decision, screenChoice("approve", 0), 409)
	require.JSONEq(t, "[]", string(f.screenCall(t, f.admin, "GET", "screen-menu", nil, 200)))
	approved := f.screenCall(t, f.admin, "POST", decision, screenChoice("approve", 1), 200)
	require.Contains(t, string(approved), `"status":"published"`)
	menu := f.screenCall(t, f.admin, "GET", "screen-menu", nil, 200)
	require.Contains(t, string(menu), d.ID)
	for _, bad := range []string{link.LinkID, "reason", "employee", "SELECT", "owner_id", "viewer"} {
		require.NotContains(t, string(menu), bad)
	}
	require.JSONEq(t, "[]", string(f.screenCall(t, f.member, "GET", "screen-menu", nil, 200)))
	f.screenCall(t, f.member, "GET", "screen-menu/"+d.ID, nil, 404)
	f.screenCall(t, f.admin, "POST", decision, screenChoice("offline", 1), 409)
	off := f.screenCall(t, f.admin, "POST", decision, screenChoice("offline", 2), 200)
	var pub screenPublication
	require.NoError(t, json.Unmarshal(off, &pub))
	require.Equal(t, "offline", pub.Status)
	require.Len(t, pub.Events, 3)
	require.Equal(t, ID("2"), pub.Events[0].Actor)
	require.Equal(t, ID("1"), pub.Events[1].Actor)
	require.JSONEq(t, "[]", string(f.screenCall(t, f.admin, "GET", "screen-menu", nil, 200)))
	_, _, _, _, err := f.service.resolveScreenLink(t.Context(), mustScreenAdmin(t, f), link.LinkID)
	require.ErrorIs(t, err, ErrNotFound)
	f.screenCall(t, f.admin, "GET", "screen-menu/"+d.ID, nil, 404)
	journal, err := f.service.Store.list(t.Context(), "management-audit", "system", "system")
	require.NoError(t, err)
	actions := map[string]int{}
	for _, item := range journal {
		var event struct {
			Action string `json:"action"`
			Reason string `json:"reason"`
		}
		require.NoError(t, json.Unmarshal(item, &event))
		if strings.HasPrefix(event.Action, "screen.publication.") {
			require.NotEmpty(t, event.Reason)
			require.NotContains(t, string(item), link.LinkID)
			actions[event.Action]++
		}
	}
	require.Equal(t, map[string]int{"screen.publication.submit": 1, "screen.publication.approve": 1, "screen.publication.offline": 1}, actions)
}

func TestScreenPublicationReviewRevisionAndWithdrawal(t *testing.T) {
	f := newKnowledgeFixture(t)
	d, link := f.linkFixture(t)
	path := "dashboards/" + d.ID + "/publication"
	decision := "screen-reviews/" + d.ID
	f.screenCall(t, f.member, "POST", path, screenChoice("submit", 0), 200)
	f.screenCall(t, f.admin, "POST", decision, screenChoice("reject", 1), 200)
	f.screenCall(t, f.member, "POST", path, screenChoice("submit", 2), 200)
	f.screenCall(t, f.member, "POST", path, screenChoice("withdraw", 3), 200)
	_, _, _, _, err := f.service.resolveScreenLink(t.Context(), mustScreenAdmin(t, f), link.LinkID)
	require.NoError(t, err)
	f.screenCall(t, f.member, "POST", path, screenChoice("submit", 4), 200)
	grant := map[string]any{"revision": 1, "dashboard_revision": 1, "viewers": []string{"1"}, "ttl_hours": 1}
	f.screenCall(t, f.member, "POST", "dashboards/"+d.ID+"/link", grant, 200)
	f.screenCall(t, f.admin, "POST", decision, screenChoice("approve", 5), 409)
	f.screenCall(t, f.member, "POST", path, screenChoice("withdraw", 5), 200)
	body := screenChoice("submit", 6)
	body["link_revision"] = 2
	f.screenCall(t, f.member, "POST", path, body, 200)
	f.screenCall(t, f.admin, "POST", decision, screenChoice("approve", 7), 200)
	_, check, err := f.service.menuLink(t.Context(), mustScreenAdmin(t, f), d.ID, 0)
	require.NoError(t, err)
	grant["revision"] = 2
	rotated := f.screenCall(t, f.member, "POST", "dashboards/"+d.ID+"/link", grant, 200)
	require.ErrorIs(t, check(), ErrNotFound)
	require.JSONEq(t, "[]", string(f.screenCall(t, f.admin, "GET", "screen-menu", nil, 200)))
	f.screenCall(t, f.member, "POST", path, screenChoice("withdraw", 8), 200)
	var latest screenLinkView
	require.NoError(t, json.Unmarshal(rotated, &latest))
	_, _, _, _, err = f.service.resolveScreenLink(t.Context(), mustScreenAdmin(t, f), latest.LinkID)
	require.NoError(t, err)
	body = screenChoice("submit", 9)
	body["link_revision"] = 3
	f.screenCall(t, f.member, "POST", path, body, 200)
	f.screenCall(t, f.admin, "POST", decision, screenChoice("approve", 10), 200)
	f.screenCall(t, f.member, "POST", path, screenChoice("withdraw", 11), 200)
	_, _, _, _, err = f.service.resolveScreenLink(t.Context(), mustScreenAdmin(t, f), latest.LinkID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestScreenPublicationRechecksViewerWhenListing(t *testing.T) {
	f := newKnowledgeFixture(t)
	d, _ := f.linkFixture(t)
	path := "dashboards/" + d.ID + "/publication"
	f.screenCall(t, f.member, "POST", path, screenChoice("submit", 0), 200)
	f.screenCall(t, f.admin, "POST", "screen-reviews/"+d.ID, screenChoice("approve", 1), 200)
	ctx := t.Context()
	p := mustScreenAdmin(t, f)
	_, check, err := f.service.menuLink(ctx, p, d.ID, 0)
	require.NoError(t, err)
	b, rev, _, err := f.service.bindingSnapshot(ctx, p, "10")
	require.NoError(t, err)
	require.NoError(t, f.service.Store.put(ctx, bindingKey(p, "10"), b, rev))
	require.ErrorIs(t, check(), ErrNotFound)
	require.JSONEq(t, "[]", string(f.screenCall(t, f.admin, "GET", "screen-menu", nil, 200)))
}

func TestScreenPublicationSeparationAndAtomicAudit(t *testing.T) {
	t.Run("no self approval", func(t *testing.T) {
		f := newKnowledgeFixture(t)
		f.p = mustScreenAdmin(t, f)
		f.member = f.admin
		f.service.Model = screenLinkModel{}
		record, err := f.ask(t.Context(), f.start(t, ""))
		require.NoError(t, err)
		d := f.firstScreen(t, record.ID)
		path := "dashboards/" + d.ID
		f.screenCall(t, f.member, "POST", path+"/link", map[string]any{"revision": 0, "dashboard_revision": 1, "viewers": []string{"2"}, "ttl_hours": 1}, 200)
		f.screenCall(t, f.member, "POST", path+"/publication", screenChoice("submit", 0), 200)
		f.screenCall(t, f.admin, "POST", "screen-reviews/"+d.ID, screenChoice("approve", 1), 404)
	})
	t.Run("audit unavailable", func(t *testing.T) {
		f := newKnowledgeFixture(t)
		d, link := f.linkFixture(t)
		path := "dashboards/" + d.ID + "/publication"
		review := "screen-reviews/" + d.ID
		f.screenCall(t, f.member, "POST", path, screenChoice("submit", 0), 200)
		f.screenCall(t, f.admin, "POST", review, screenChoice("approve", 1), 200)
		ctx := t.Context()
		_, err := f.service.Store.db.ExecContext(ctx, `CREATE TRIGGER reject_screen_audit BEFORE INSERT ON chatbi_objects WHEN NEW.kind='management-audit' BEGIN SELECT RAISE(FAIL,'journal unavailable'); END`)
		require.NoError(t, err)
		f.screenCall(t, f.admin, "POST", review, screenChoice("offline", 2), 503)
		status := f.screenCall(t, f.member, "GET", path, nil, 200)
		require.Contains(t, string(status), `"status":"published"`)
		_, _, _, _, err = f.service.resolveScreenLink(ctx, mustScreenAdmin(t, f), link.LinkID)
		require.NoError(t, err)
		_, err = f.service.Store.db.ExecContext(ctx, "DROP TRIGGER reject_screen_audit")
		require.NoError(t, err)
		f.screenCall(t, f.admin, "POST", review, screenChoice("offline", 2), 200)
	})
}
