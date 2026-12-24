package rowfilter

import (
	"encoding/json"
	"regexp"
	"strings"

	pg "github.com/pganalyze/pg_query_go/v5"
)

const mcpPrefix = "mcp_scope_v1:"

var (
	scopeID     = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,128}$`)
	scopeColumn = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	scopeValue  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type MCPScope struct {
	TenantColumn string `json:"tenant_column"`
	TenantValue  string `json:"tenant_value"`
	OwnerColumn  string `json:"owner_column"`
	Roles        []struct {
		RoleID string `json:"role_id"`
		Scope  string `json:"scope"`
		Column string `json:"column,omitempty"`
		Value  string `json:"value,omitempty"`
	} `json:"roles"`
	Users []struct {
		UserID   string `json:"user_id"`
		Value    string `json:"value"`
		Restrict bool   `json:"restrict,omitempty"`
	} `json:"users"`
}

func IsMCPScope(filter *string) bool {
	return filter != nil && strings.HasPrefix(*filter, mcpPrefix)
}

// Reject duplicate keys, null and case-insensitive aliases before decoding.
// A partial or ambiguous policy must never be interpreted as a broader one.
func checkScopeJSON(d *json.Decoder, depth int) bool {
	if depth > 4 {
		return false
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || name != strings.ToLower(name) || seen[name] {
				return false
			}
			seen[name] = true
			if !checkScopeJSON(d, depth+1) {
				return false
			}
		}
	case json.Delim('['):
		for d.More() {
			if !checkScopeJSON(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

func ParseMCPScope(filter string) (*MCPScope, error) {
	raw, ok := strings.CutPrefix(filter, mcpPrefix)
	if !ok || len(filter) > 16384 || !json.Valid([]byte(raw)) || !checkScopeJSON(json.NewDecoder(strings.NewReader(raw)), 0) {
		return nil, ErrUnsupported
	}
	var c MCPScope
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || !scopeColumn.MatchString(c.TenantColumn) || !scopeColumn.MatchString(c.OwnerColumn) || c.TenantColumn == c.OwnerColumn || !scopeValue.MatchString(c.TenantValue) || c.Roles == nil || c.Users == nil || len(c.Roles) > 32 || len(c.Users) > 128 {
		return nil, ErrUnsupported
	}
	roles, users, values := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range c.Roles {
		if !scopeID.MatchString(r.RoleID) || roles[r.RoleID] {
			return nil, ErrUnsupported
		}
		roles[r.RoleID] = true
		switch r.Scope {
		case "self":
			if r.Column != "" || r.Value != "" {
				return nil, ErrUnsupported
			}
		case "fixed":
			if !scopeColumn.MatchString(r.Column) || r.Column == c.TenantColumn || !scopeValue.MatchString(r.Value) {
				return nil, ErrUnsupported
			}
		default:
			return nil, ErrUnsupported
		}
	}
	for _, u := range c.Users {
		if !scopeID.MatchString(u.UserID) || users[u.UserID] || !scopeValue.MatchString(u.Value) || values[u.Value] {
			return nil, ErrUnsupported
		}
		values[u.Value] = true
		users[u.UserID] = true
	}
	return &c, nil
}

// ScopeTerm is a single equality. Engines must enforce every returned term
// using the bound physical column, never an output alias.
type ScopeTerm struct{ Column, Value string }

// WithVerifiedEmployee returns a per-request mapping. A bridge policy may
// never override an administrator's explicit per-person restrictions.
func (c *MCPScope) WithVerifiedEmployee(userID, employee string) (*MCPScope, error) {
	if c == nil || len(c.Users) != 0 || !scopeID.MatchString(userID) || !scopeValue.MatchString(employee) {
		return nil, ErrUnsupported
	}
	current := *c
	current.Users = append(current.Users, struct {
		UserID   string `json:"user_id"`
		Value    string `json:"value"`
		Restrict bool   `json:"restrict,omitempty"`
	}{userID, employee, false})
	return &current, nil
}

// Terms receives only a verified principal. Equal grants collapse.
// Neither a second role nor an employee mapping can widen the selected scope.
func (c *MCPScope) Terms(userID string, roleIDs []string) ([]ScopeTerm, error) {
	if c == nil || !scopeID.MatchString(userID) {
		return nil, ErrUnsupported
	}
	member := map[string]bool{}
	for _, id := range roleIDs {
		member[id] = true
	}
	var owner string
	var restrict bool
	for _, u := range c.Users {
		if u.UserID == userID {
			owner, restrict = u.Value, u.Restrict
			break
		}
	}
	var col, val string
	for _, r := range c.Roles {
		if !member[r.RoleID] {
			continue
		}
		k, v := r.Column, r.Value
		if r.Scope == "self" {
			k, v = c.OwnerColumn, owner
		}
		if v == "" || col != "" && (col != k || val != v) {
			return nil, ErrUnsupported
		}
		col, val = k, v
	}
	if col == "" || restrict && col == c.OwnerColumn && val != owner {
		return nil, ErrUnsupported
	}
	terms := []ScopeTerm{{c.TenantColumn, c.TenantValue}, {col, val}}
	if restrict && col != c.OwnerColumn {
		terms = append(terms, ScopeTerm{c.OwnerColumn, owner})
	}
	return terms, nil
}

func (c *MCPScope) Predicate(userID string, roleIDs []string) (string, []string, error) {
	terms, err := c.Terms(userID, roleIDs)
	if err != nil {
		return "", nil, err
	}
	stmt, err := pg.Parse("SELECT 1")
	if err != nil {
		return "", nil, ErrUnsupported
	}
	var args []*pg.Node
	var columns []string
	add := func(k, v string) {
		columns = append(columns, k)
		args = append(args, pg.MakeAExprNode(pg.A_Expr_Kind_AEXPR_OP, []*pg.Node{pg.MakeStrNode("=")}, pg.MakeColumnRefNode([]*pg.Node{pg.MakeStrNode(k)}, -1), pg.MakeAConstStrNode(v, -1), -1))
	}
	for _, term := range terms {
		add(term.Column, term.Value)
	}
	stmt.Stmts[0].Stmt.GetSelectStmt().WhereClause = &pg.Node{Node: &pg.Node_BoolExpr{BoolExpr: &pg.BoolExpr{Boolop: pg.BoolExprType_AND_EXPR, Args: args}}}
	out, err := pg.Deparse(stmt)
	_, result, ok := strings.Cut(out, " WHERE ")
	if err != nil || !ok {
		return "", nil, ErrUnsupported
	}
	if _, err := CompilePredicate(result); err != nil {
		return "", nil, ErrUnsupported
	}
	return result, columns, nil
}
