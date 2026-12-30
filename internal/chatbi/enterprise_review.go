package chatbi

import (
	"context"
	"encoding/json"
	"slices"
)

// Impact is configuration evidence only. Do not materialize predicates,
// external identifiers, business keys or values from the matching records.
type transferEffect struct {
	User     ID       `json:"user_id"`
	Resource string   `json:"resource_id"`
	Source   ID       `json:"datasource_id"`
	State    string   `json:"state"`
	Removed  int      `json:"lost"`
	Added    int      `json:"gained"`
	Bound    bool     `json:"binding_confirmed"`
	Cards    []string `json:"own_cards,omitempty"`
}

func departmentSet(policy enterprisePolicy, d enterpriseDecision) map[string]bool {
	ids := map[string]bool{}
	for _, m := range policy.Members {
		if m.User == d.User {
			ids[m.Department] = true
			break
		}
	}
	if d.Scope == "subtree" {
		for i := 0; i < 16; i++ {
			before := len(ids)
			for _, dept := range policy.Departments {
				if ids[dept.Parent] {
					ids[dept.ID] = true
				}
			}
			if before == len(ids) {
				break
			}
		}
	}
	return ids
}

type transferPair struct {
	user     ID
	resource string
}

func transferEffects(before, after *enterpriseState) []transferEffect {
	old, latest := map[transferPair]enterpriseRule{}, map[transferPair]enterpriseRule{}
	pin := func(s *enterpriseState, r enterpriseRule) enterprisePin {
		for _, p := range s.Pins {
			if p.User == r.Decision.User && p.Source == r.Resource.Source {
				return p
			}
		}
		return enterprisePin{}
	}
	var keys []transferPair
	if before != nil {
		for _, r := range before.Rules {
			k := transferPair{r.Decision.User, r.Decision.Resource}
			keys = append(keys, k)
			old[k] = r
		}
	}
	for _, r := range after.Rules {
		k := transferPair{r.Decision.User, r.Decision.Resource}
		if _, exists := old[k]; !exists {
			keys = append(keys, k)
		}
		latest[k] = r
	}
	effects := make([]transferEffect, 0, len(keys))
	for _, key := range keys {
		a, had := old[key]
		b, has := latest[key]
		row := transferEffect{User: key.user, Resource: key.resource, Source: b.Resource.Source, State: "review"}
		if !has {
			row.Source = a.Resource.Source
		}
		p := pin(after, b)
		row.Bound = has && p.Target.Binding != ""
		switch {
		case !has:
			row.State = "revoked"
			row.Removed = a.Decision.Count
		case !had:
			row.State = "added"
			row.Added = b.Decision.Count
		case p != pin(before, a) || !row.Bound || a.Shape != b.Shape || a.Resource != b.Resource:
		case a == b:
			row.State = "same"
		case a.Decision.Scope != "self" && b.Decision.Scope != "self":
			x, y := departmentSet(before.Policy, a.Decision), departmentSet(after.Policy, b.Decision)
			if len(x) != a.Decision.Count || len(y) != b.Decision.Count {
				break
			}
			for id := range x {
				if !y[id] {
					row.Removed++
				}
			}
			for id := range y {
				if !x[id] {
					row.Added++
				}
			}
			switch {
			case row.Added > 0 && row.Removed > 0:
				row.State = "transfer"
			case row.Added > 0:
				row.State = "expanded"
			case row.Removed > 0:
				row.State = "narrowed"
			}
		}
		effects = append(effects, row)
	}
	return effects
}

// Only list possible references on the reviewing operator's own boards.
// Other users' boards, shares and independent MCP integrations are unknown.
func (s *Service) attachOwnedCards(ctx context.Context, p Principal, rows []transferEffect) {
	needed := map[ID]bool{}
	for _, row := range rows {
		if row.User == p.User.ID && row.State != "same" {
			needed[row.Source] = true
		}
	}
	if len(needed) == 0 {
		return
	}
	raw, err := s.Store.list(ctx, "dashboard", string(p.Workspace), string(p.User.ID))
	if err != nil {
		return
	}
	bySource := map[ID][]string{}
	inspected := 0
	for _, doc := range raw {
		var b Dashboard
		if json.Unmarshal(doc, &b) != nil || !validDashboardID(b.ID) {
			continue
		}
		cards, e := dashboardAllCards(b.Cards)
		if e != nil {
			continue
		}
		for _, card := range cards {
			if !card.RecordID.Valid() || !validDashboardID(card.ID) {
				continue
			}
			inspected++
			if inspected > 128 {
				break
			}
			var id ID
			if _, e = s.Store.get(ctx, recordKey(p, card.RecordID), &id); e != nil {
				continue
			}
			chat, _, err := s.chat(ctx, p, id)
			if err != nil || !needed[chat.Datasource] || !slices.ContainsFunc(chat.Records, func(r Record) bool { return r.ID == card.RecordID }) {
				continue
			}
			bySource[chat.Datasource] = append(bySource[chat.Datasource], b.ID+"/"+card.ID)
		}
		if inspected > 128 {
			break
		}
	}
	for i, row := range rows {
		if row.User == p.User.ID && row.State != "same" {
			rows[i].Cards = bySource[row.Source]
		}
	}
}
