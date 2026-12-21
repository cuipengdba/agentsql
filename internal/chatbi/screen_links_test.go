package chatbi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type screenLinkModel struct{}

func (screenLinkModel) Generate(context.Context, ModelConfig, string, string, []Column) (SQLGeneration, error) {
	return SQLGeneration{SQL: "SELECT employee, amount FROM public.sales LIMIT 10"}, nil
}

func (f knowledgeFixture) linkFixture(t *testing.T) (Dashboard, screenLinkView) {
	t.Helper()
	f.service.Model = screenLinkModel{}
	chat := f.start(t, "")
	record, err := f.ask(t.Context(), chat)
	require.NoError(t, err)
	board := f.firstScreen(t, record.ID)
	data := f.screenCall(t, f.member, "POST", "dashboards/"+board.ID+"/link", map[string]any{"revision": 0, "dashboard_revision": 1, "viewers": []string{"1"}, "ttl_hours": 1}, 200)
	var link screenLinkView
	require.NoError(t, json.Unmarshal(data, &link))
	require.True(t, link.Active)
	require.Len(t, link.LinkID, 64)
	require.True(t, strings.HasPrefix(link.LinkID, board.ID))
	require.EqualValues(t, 1, link.Revision)
	return board, link
}

func TestScreenLinkRevocationAndRotation(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	d, link := f.linkFixture(t)
	path := "dashboards/" + d.ID + "/link"
	f.screenCall(t, f.admin, "GET", path, nil, 404)
	f.screenCall(t, f.member, "GET", "shared-links/"+link.LinkID, nil, 404)
	available := f.screenCall(t, f.member, "GET", "appendable-dashboards", nil, 200)
	require.NotContains(t, string(available), d.ID)
	_, _, view, owner, err := f.service.resolveScreenLink(ctx, mustScreenAdmin(t, f), link.LinkID)
	require.NoError(t, err)
	require.Equal(t, d.ID, view.ID)
	require.Equal(t, f.p.User.ID, owner.User.ID)
	input := map[string]any{"revision": 1, "dashboard_revision": 1, "viewers": []string{"1"}, "ttl_hours": 169}
	f.screenCall(t, f.member, "POST", path, input, 422)
	input["ttl_hours"] = 2
	input["viewers"] = []string{"2"}
	f.screenCall(t, f.member, "POST", path, input, 422)
	input["viewers"] = []string{"1"}
	newData := f.screenCall(t, f.member, "POST", path, input, 200)
	var rotated screenLinkView
	require.NoError(t, json.Unmarshal(newData, &rotated))
	require.NotEqual(t, link.LinkID, rotated.LinkID)
	require.EqualValues(t, 2, rotated.Revision)
	f.screenCall(t, f.member, "POST", path, input, 409)
	_, _, _, _, err = f.service.resolveScreenLink(ctx, mustScreenAdmin(t, f), link.LinkID)
	require.ErrorIs(t, err, ErrNotFound)
	f.screenCall(t, f.member, "DELETE", path+"?revision=1", nil, 409)
	f.screenCall(t, f.member, "DELETE", path+"?revision=2", nil, 200)
	_, _, _, _, err = f.service.resolveScreenLink(ctx, mustScreenAdmin(t, f), rotated.LinkID)
	require.ErrorIs(t, err, ErrNotFound)
	available = f.screenCall(t, f.member, "GET", "appendable-dashboards", nil, 200)
	require.Contains(t, string(available), d.ID)
}

func mustScreenAdmin(t *testing.T, f knowledgeFixture) Principal {
	p, err := f.service.Identity.Verify(t.Context(), f.admin)
	require.NoError(t, err)
	return p
}

func TestScreenLinkExpiresOnClockEditAndRecipientReplacement(t *testing.T) {
	for _, step := range []string{"expiry", "edited", "member"} {
		t.Run(step, func(t *testing.T) {
			f := newKnowledgeFixture(t)
			ctx := t.Context()
			board, link := f.linkFixture(t)
			p := mustScreenAdmin(t, f)
			switch step {
			case "expiry":
				old, _, err := f.service.Store.readScreenLink(ctx, "1", board.ID)
				require.NoError(t, err)
				expired := time.Now().Add(-time.Minute)
				old.View.Revision++
				old.View.ExpiresAt = &expired
				require.NoError(t, f.service.Store.put(ctx, screenLinkKey("1", board.ID), old, 1))
			case "edited":
				board.Name = "different"
				_, err := f.service.SaveDashboard(ctx, f.p, board)
				require.NoError(t, err)
			case "member":
				b, rev, _, err := f.service.bindingSnapshot(ctx, p, "10")
				require.NoError(t, err)
				require.NoError(t, f.service.Store.put(ctx, bindingKey(p, "10"), b, rev))
			}
			f.screenCall(t, f.admin, "GET", "shared-links/"+link.LinkID, nil, 404)
			if step != "member" {
				_, _, _, _, err := f.service.resolveScreenLink(ctx, p, link.LinkID)
				require.ErrorIs(t, err, ErrNotFound)
			} else {
				grant, _, err := f.service.Store.readScreenLink(ctx, "1", board.ID)
				require.NoError(t, err)
				require.False(t, f.service.screenPinsCurrent(ctx, "1", grant.Pins))
			}
		})
	}
}

func TestScreenLinkRejectsLibraryRecords(t *testing.T) {
	f := newKnowledgeFixture(t)
	f.configure(t, 0, knowledgeLibraries(), 200)
	f.service.Model = screenLinkModel{}
	chat := f.start(t, "red")
	record, err := f.ask(t.Context(), chat)
	require.NoError(t, err)
	d := f.firstScreen(t, record.ID)
	f.screenCall(t, f.member, "POST", "dashboards/"+d.ID+"/link", map[string]any{"revision": 0, "dashboard_revision": 1, "viewers": []string{"1"}, "ttl_hours": 2}, 404)
}
