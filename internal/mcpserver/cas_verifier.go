package mcpserver

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cuipengdba/agentsql/internal/bootstrap"
	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rbac"
)

var (
	errCASAssertion = errors.New("invalid CAS application assertion")
	casSubject      = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,128}$`)
	exchangeID      = regexp.MustCompile("^[0-9a-f]{32}$")
	casEmployee     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// CASBridgeUserID separates subjects across tenants, issuers and applications.
// The source identity is never persisted as a local user or a raw CAS subject.
func CASBridgeUserID(tenantID, issuer, clientID, subject string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{"agentsql/cas-bridge/v1", tenantID, issuer, clientID, subject}, "\x00")))
	return "cas_" + hex.EncodeToString(sum[:])
}

type casBridgeVerifier struct {
	cfg      config.MCPCASBridgeConfig
	exchange CASExchangeSigner
	key      *rsa.PublicKey
	runtime  *bootstrap.Runtime
}

func newCASBridgeVerifier(cfg config.MCPCASBridgeConfig, runtime *bootstrap.Runtime) (*casBridgeVerifier, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	key, err := cfg.VerificationKey()
	if err != nil || !runtime.Pipeline.MatchesCASBridgeTarget(cfg.AgentID, cfg.TenantID, cfg.DatasourceID) {
		return nil, errors.New("CAS bridge requires a matching reserved Agent and signing key")
	}
	mapping := make(map[string][]string, len(cfg.GroupRoleMap))
	for name, ids := range cfg.GroupRoleMap {
		mapping[name] = slices.Clone(ids)
	}
	cfg.GroupRoleMap = mapping
	cfg.PublicKeyPEM = ""
	return &casBridgeVerifier{cfg: cfg, key: key, runtime: runtime}, nil
}

type casClaims struct {
	JTI          string   `json:"jti,omitempty"`
	Issuer       string   `json:"iss"`
	Audience     string   `json:"aud"`
	ClientID     string   `json:"client_id"`
	Subject      string   `json:"sub"`
	EmployeeID   string   `json:"employee_id"`
	Groups       []string `json:"groups"`
	TenantID     string   `json:"tenant_id"`
	AgentID      string   `json:"agent_id"`
	DatasourceID string   `json:"datasource_id"`
	IssuedAt     int64    `json:"iat"`
	NotBefore    int64    `json:"nbf"`
	Expires      int64    `json:"exp"`
}

func casSegment(encoded string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	return raw, err == nil && len(raw) != 0 && base64.RawURLEncoding.EncodeToString(raw) == encoded
}

// Check exact names before decoding into a struct. encoding/json alone
// accepts duplicate keys, case-folded aliases and missing fields.
func casObject(encoded string, target any, names ...string) bool {
	raw, ok := casSegment(encoded)
	if !ok || !utf8.Valid(raw) {
		return false
	}
	fields, duplicate, valid := uniqueJSONObject(raw)
	if !valid || duplicate || len(fields) != len(names) {
		return false
	}
	for _, name := range names {
		if _, found := fields[name]; !found {
			return false
		}
	}
	return json.Unmarshal(raw, target) == nil
}

func (v *casBridgeVerifier) claims(token, agentID string, now int64) (casClaims, error) {
	if v == nil || v.key == nil || !v.cfg.Enabled || v.cfg.AgentID != agentID || len(token) == 0 || len(token) > 16384 {
		return casClaims{}, errCASAssertion
	}
	typ, aud, lifetime := "JWT", v.cfg.Audience, int64(90)
	fields := []string{"iss", "aud", "client_id", "sub", "employee_id", "groups", "tenant_id", "agent_id", "datasource_id", "iat", "nbf", "exp"}
	if v.cfg.ExchangeAudience != "" {
		typ, aud, lifetime = "agentsql-cas-exchange+jwt", v.cfg.ExchangeAudience, 60
		fields = append(fields, "jti")
	}
	parts := strings.Split(token, ".")
	var header struct {
		Algorithm string `json:"alg"`
		Type      string `json:"typ"`
		KeyID     string `json:"kid"`
	}
	if len(parts) != 3 || !casObject(parts[0], &header, "alg", "typ", "kid") ||
		header.Algorithm != "RS256" || header.Type != typ || header.KeyID != v.cfg.KeyID {
		return casClaims{}, errCASAssertion
	}
	signature, ok := casSegment(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ok || rsa.VerifyPKCS1v15(v.key, crypto.SHA256, digest[:], signature) != nil {
		return casClaims{}, errCASAssertion
	}
	var c casClaims
	if !casObject(parts[1], &c, fields...) || (v.cfg.ExchangeAudience != "" && !exchangeID.MatchString(c.JTI)) ||
		c.Issuer != v.cfg.Issuer || c.Audience != aud || c.ClientID != v.cfg.ClientID ||
		c.TenantID != v.cfg.TenantID || c.AgentID != agentID || c.DatasourceID != v.cfg.DatasourceID ||
		!casSubject.MatchString(c.Subject) || !casEmployee.MatchString(c.EmployeeID) ||
		c.IssuedAt <= 0 || c.NotBefore < c.IssuedAt || c.NotBefore > now || c.Expires <= now || c.Expires-c.IssuedAt > lifetime ||
		len(c.Groups) == 0 || len(c.Groups) > 32 {
		return casClaims{}, errCASAssertion
	}
	seen := make(map[string]bool, len(c.Groups))
	for _, group := range c.Groups {
		if !casSubject.MatchString(group) || seen[group] || len(v.cfg.GroupRoleMap[group]) == 0 {
			return casClaims{}, errCASAssertion
		}
		seen[group] = true
	}
	return c, nil
}

// Verify is also called by verifiedHumanContext during execution. Revalidate
// the assertion and reload the effective role graph on every such check.
func (v *casBridgeVerifier) Verify(ctx context.Context, token, agentID string) (rbac.Principal, error) {
	p, _, err := v.authenticate(ctx, token, agentID)
	return p, err
}

func (v *casBridgeVerifier) authenticate(ctx context.Context, token, agentID string) (rbac.Principal, string, error) {
	var bound string
	if v != nil && v.cfg.ExchangeAudience != "" {
		if v.exchange == nil {
			return rbac.Principal{}, "", errCASAssertion
		}
		var err error
		token, bound, err = v.exchange.OpenCAS(token, v.cfg.TenantID, agentID)
		if err != nil || bound == "" {
			return rbac.Principal{}, "", errCASAssertion
		}
	}
	c, err := v.claims(token, agentID, time.Now().Unix())
	if err != nil || (bound != "" && bound != CASBridgeUserID(c.TenantID, c.Issuer, c.ClientID, c.Subject)) {
		return rbac.Principal{}, "", errCASAssertion
	}
	return v.authorize(ctx, c, agentID)
}

func (v *casBridgeVerifier) authorize(ctx context.Context, c casClaims, agentID string) (rbac.Principal, string, error) {
	if ctx == nil || ctx.Err() != nil || v.runtime == nil || v.runtime.Store == nil {
		return rbac.Principal{}, "", errCASAssertion
	}
	store := v.runtime.Store
	// Authenticate also applies a workspace access ceiling. A DML Agent
	// temporarily restricted to reads is not a dedicated read-only Agent.
	a, err := store.Agents().Get(ctx, agentID)
	if err != nil || a.TenantID != c.TenantID || a.Level != "readonly" || a.Status != "active" || (a.ExpiresAt != nil && !time.Now().Before(*a.ExpiresAt)) {
		return rbac.Principal{}, "", errCASAssertion
	}
	tenant, err := store.RBAC().GetTenant(ctx, c.TenantID)
	if err != nil || tenant.Status != "active" {
		return rbac.Principal{}, "", errCASAssertion
	}
	var roles []model.Role
	seen := map[string]bool{}
	var pending []string
	for _, group := range c.Groups {
		pending = append(pending, v.cfg.GroupRoleMap[group]...)
	}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		if seen[id] {
			continue
		}
		if len(seen) >= rbac.CASBridgeRoleLimit {
			return rbac.Principal{}, "", errCASAssertion
		}
		seen[id] = true
		role, err := store.RBAC().GetRole(ctx, c.TenantID, id)
		if err != nil || role.TenantID != c.TenantID || role.ID != id {
			return rbac.Principal{}, "", errCASAssertion
		}
		roles = append(roles, role)
		pending = append(pending, role.ParentIDs...)
	}
	userID := CASBridgeUserID(c.TenantID, c.Issuer, c.ClientID, c.Subject)
	principal, err := rbac.CASBridgePrincipal(c.TenantID, v.cfg.GroupRoleMap, userID, c.Groups, roles)
	if err != nil || time.Now().Unix() >= c.Expires || ctx.Err() != nil {
		return rbac.Principal{}, "", errCASAssertion
	}
	return principal, c.EmployeeID, nil
}
