package chatbi

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cuipengdba/agentsql/internal/rowfilter"
)

// A dedicated workspace is the protection boundary. Membership of the
// workspace (including administration) never implies data access. Keep the
// subject selecting users distinct from the scope selecting rows.
type enterprisePolicy struct {
	Templates   []enterpriseTemplate   `json:"templates,omitempty"`
	Departments []enterpriseDepartment `json:"departments"`
	Roles       []enterpriseRole       `json:"roles"`
	Members     []enterpriseMember     `json:"members"`
	Resources   []enterpriseResource   `json:"resources"`
	Grants      []enterpriseGrant      `json:"grants"`
}

type enterpriseDepartment struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent_id"`
}
type enterpriseRole struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type enterpriseMember struct {
	User       ID       `json:"user_id"`
	Department string   `json:"department_id"`
	Person     string   `json:"person_key"`
	Roles      []string `json:"role_ids"`
}
type enterpriseResource struct {
	ID         string `json:"id"`
	Source     ID     `json:"datasource_id"`
	Schema     string `json:"schema"`
	Table      string `json:"table"`
	Owner      string `json:"owner_column"`
	Department string `json:"department_column"`
}
type enterpriseGrant struct {
	SubjectType string   `json:"subject_type"`
	SubjectID   string   `json:"subject_id"`
	Scope       string   `json:"scope,omitempty"`
	Resources   []string `json:"resource_ids,omitempty"`
	Template    string   `json:"template_id,omitempty"`
}
type enterpriseDecision struct {
	User     ID     `json:"user_id"`
	Resource string `json:"resource_id"`
	Scope    string `json:"scope"`
	Count    int    `json:"value_count"`
}
type enterpriseRule struct {
	Decision  enterpriseDecision
	Resource  enterpriseResource
	Predicate string
	Shape     [32]byte
}

var enterpriseKey = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
var enterpriseIdentifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]{0,62}$`)

func enterpriseName(name string) bool {
	return name != "" && len(name) <= 128 && utf8.ValidString(name) && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "\x00\r\n")
}

func (p enterprisePolicy) compile() ([]enterpriseRule, error) {
	if p.Departments == nil || p.Roles == nil || p.Members == nil || p.Resources == nil || p.Grants == nil ||
		len(p.Departments) > 100 || len(p.Roles) > 100 || len(p.Members) > 100 || len(p.Resources) > 128 || len(p.Grants) > 256 {
		return nil, ErrInvalidDataPermission
	}
	parents := make(map[string]string)
	for _, d := range p.Departments {
		if _, ok := parents[d.ID]; ok || !enterpriseKey.MatchString(d.ID) || !enterpriseName(d.Name) {
			return nil, ErrInvalidDataPermission
		}
		parents[d.ID] = d.Parent
	}
	// A sorted closure makes a preview deterministic and catches disconnected cycles.
	tree := map[string][]string{}
	for _, d := range p.Departments {
		for id, depth := d.ID, 0; id != ""; depth++ {
			parent, exists := parents[id]
			if !exists || depth >= 16 {
				return nil, ErrInvalidDataPermission
			}
			tree[id] = append(tree[id], d.ID)
			id = parent
		}
	}
	for _, values := range tree {
		slices.Sort(values)
	}
	roles := map[string]bool{}
	for _, r := range p.Roles {
		if !enterpriseKey.MatchString(r.ID) || !enterpriseName(r.Name) || roles[r.ID] {
			return nil, ErrInvalidDataPermission
		}
		roles[r.ID] = true
	}
	users := map[ID]bool{}
	people := map[string]bool{}
	for _, m := range p.Members {
		if !m.User.Valid() || users[m.User] || !enterpriseKey.MatchString(m.Person) || people[m.Person] || len(tree[m.Department]) == 0 || len(m.Roles) > 100 {
			return nil, ErrInvalidDataPermission
		}
		users[m.User], people[m.Person] = true, true
		for i, role := range m.Roles {
			if !roles[role] || slices.Contains(m.Roles[:i], role) {
				return nil, ErrInvalidDataPermission
			}
		}
	}
	resources := map[string]enterpriseResource{}
	names := map[string]bool{}
	for _, r := range p.Resources {
		key := string(r.Source) + "." + r.Schema + "." + r.Table
		if !enterpriseKey.MatchString(r.ID) || resources[r.ID].ID != "" || !r.Source.Valid() || names[key] ||
			!enterpriseIdentifier.MatchString(r.Schema) || !enterpriseIdentifier.MatchString(r.Table) ||
			r.Owner == r.Department || (r.Owner != "" && !enterpriseIdentifier.MatchString(r.Owner)) ||
			(r.Department != "" && !enterpriseIdentifier.MatchString(r.Department)) {
			return nil, ErrInvalidDataPermission
		}
		resources[r.ID], names[key] = r, true
	}
	rules := make([]enterpriseRule, 0)
	seen := map[[2]string]string{}
	templates, err := p.templatesByID(resources)
	if err != nil {
		return nil, err
	}
	for _, g := range p.Grants {
		if g.Template != "" {
			tpl, ok := templates[g.Template]
			if !ok || g.Scope != "" || g.Resources != nil {
				return nil, ErrInvalidDataPermission
			}
			g.Scope, g.Resources = tpl.Scope, tpl.Resources
		}
		if len(g.Resources) == 0 || len(g.Resources) > 128 {
			return nil, ErrInvalidDataPermission
		}
		matched := false
		for _, m := range p.Members {
			match := false
			switch g.SubjectType {
			case "user":
				match = string(m.User) == g.SubjectID
			case "role":
				match = slices.Contains(m.Roles, g.SubjectID)
			case "department":
				match = m.Department == g.SubjectID
			case "subtree":
				match = slices.Contains(tree[g.SubjectID], m.Department)
			}
			if !match {
				continue
			}
			matched = true
			for _, id := range g.Resources {
				r, ok := resources[id]
				if !ok {
					return nil, ErrInvalidDataPermission
				}
				pair := [2]string{string(m.User), id}
				if prev := seen[pair]; prev != "" {
					if prev != g.Scope {
						return nil, ErrInvalidDataPermission
					}
					continue
				}
				if len(rules) >= 1024 {
					return nil, ErrInvalidDataPermission
				}
				field := r.Department
				var values []string
				switch g.Scope {
				case "self":
					field = r.Owner
					values = []string{m.Person}
				case "department":
					values = []string{m.Department}
				case "subtree":
					values = tree[m.Department]
				default:
					return nil, ErrInvalidDataPermission
				}
				if field == "" || len(values) == 0 {
					return nil, ErrInvalidDataPermission
				}
				terms := make([]string, len(values))
				// Both identifiers and text keys have closed alphabets above. No
				// caller-provided predicate or raw SQL is accepted in the policy.
				for i, v := range values {
					terms[i] = "\"" + field + "\" = '" + v + "'"
				}
				predicate := strings.Join(terms, " OR ")
				if _, err := rowfilter.CompilePredicate(predicate); err != nil {
					return nil, ErrInvalidDataPermission
				}
				seen[pair] = g.Scope
				rules = append(rules, enterpriseRule{Decision: enterpriseDecision{m.User, id, g.Scope, len(values)}, Resource: r, Predicate: predicate})
			}
		}
		if !matched {
			return nil, ErrInvalidDataPermission
		}
	}
	return rules, nil
}

// Authorize the exact visible table shape, including both the isolation
// column and output columns. Added/removed/retyped columns require review.
func (r enterpriseRule) shape(columns []Column) ([32]byte, error) {
	field := r.Resource.Department
	if r.Decision.Scope == "self" {
		field = r.Resource.Owner
	}
	fields := map[string]string{}
	for _, c := range columns {
		if c.Schema != r.Resource.Schema || c.Table != r.Resource.Table {
			continue
		}
		if c.Name == "" || c.DataType == "" || fields[c.Name] != "" {
			return [32]byte{}, ErrGateway
		}
		fields[c.Name] = c.DataType
	}
	switch strings.ToLower(fields[field]) {
	case "text", "varchar", "character varying":
	default:
		return [32]byte{}, ErrGateway
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return [32]byte{}, ErrGateway
	}
	return sha256.Sum256(body), nil
}
