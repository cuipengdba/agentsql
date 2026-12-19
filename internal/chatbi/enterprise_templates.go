package chatbi

// Templates are workspace-local definitions. They carry only the data scope,
// never a principal, a connection, or executable SQL. Every save re-expands
// every reference under the current member, including previously saved ones.
type enterpriseTemplate struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Scope     string   `json:"scope"`
	Resources []string `json:"resource_ids"`
}

func (p enterprisePolicy) templatesByID(resources map[string]enterpriseResource) (map[string]enterpriseTemplate, error) {
	if len(p.Templates) > 128 {
		return nil, ErrInvalidDataPermission
	}
	result := make(map[string]enterpriseTemplate, len(p.Templates))
	for _, tpl := range p.Templates {
		if !enterpriseKey.MatchString(tpl.ID) || result[tpl.ID].ID != "" || !enterpriseName(tpl.Name) || len(tpl.Resources) == 0 || len(tpl.Resources) > 128 {
			return nil, ErrInvalidDataPermission
		}
		seen := map[string]bool{}
		for _, id := range tpl.Resources {
			r, ok := resources[id]
			if !ok || seen[id] {
				return nil, ErrInvalidDataPermission
			}
			switch tpl.Scope {
			case "self":
				if r.Owner == "" {
					return nil, ErrInvalidDataPermission
				}
			case "department", "subtree":
				if r.Department == "" {
					return nil, ErrInvalidDataPermission
				}
			default:
				return nil, ErrInvalidDataPermission
			}
			seen[id] = true
		}
		result[tpl.ID] = tpl
	}
	return result, nil
}

type enterpriseChange struct {
	User        ID     `json:"user_id"`
	Resource    string `json:"resource_id"`
	Change      string `json:"change"`
	Before      string `json:"before_scope"`
	After       string `json:"after_scope"`
	BeforeCount int    `json:"before_count"`
	AfterCount  int    `json:"after_count"`
}

// Compare effective rules, including predicate values (a lateral transfer
// can leave both the scope name and row-key count unchanged). Never return
// the compiled predicate, the keys, or the signed binding to the browser.
func enterpriseChanges(prior, next *enterpriseState) ([]enterpriseChange, int) {
	type pair struct {
		user     ID
		resource string
	}
	type effective struct {
		rule enterpriseRule
		pin  enterprisePin
	}
	collect := func(state *enterpriseState) map[pair]effective {
		result := map[pair]effective{}
		if state == nil {
			return result
		}
		pins := map[[2]ID]enterprisePin{}
		for _, pin := range state.Pins {
			pins[[2]ID{pin.User, pin.Source}] = pin
		}
		for _, rule := range state.Rules {
			d := rule.Decision
			result[pair{d.User, d.Resource}] = effective{rule, pins[[2]ID{d.User, rule.Resource.Source}]}
		}
		return result
	}
	current := collect(prior)
	target := collect(next)
	result := []enterpriseChange{}
	users := map[ID]bool{}
	for _, rule := range next.Rules {
		d := rule.Decision
		key := pair{d.User, d.Resource}
		before, ok := current[key]
		if ok && before == target[key] {
			continue
		}
		kind := "added"
		if ok {
			kind = "changed"
		}
		users[d.User] = true
		result = append(result, enterpriseChange{d.User, d.Resource, kind, before.rule.Decision.Scope, d.Scope, before.rule.Decision.Count, d.Count})
	}
	if prior != nil {
		for _, rule := range prior.Rules {
			d := rule.Decision
			if _, ok := target[pair{d.User, d.Resource}]; ok {
				continue
			}
			users[d.User] = true
			result = append(result, enterpriseChange{d.User, d.Resource, "removed", d.Scope, "", d.Count, 0})
		}
	}
	return result, len(users)
}
