package adminapi

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/cuipengdba/agentsql/internal/config"
	"github.com/golang-jwt/jwt/v5"
)

const delegationJWKSPath = "/api/v1/auth/delegation-jwks"
const delegationJWTType = "agentsql-delegation+jwt"
const jwtLifetime = 5 * time.Minute

// DelegationJWT is loaded once at startup and shared by the console and MCP.
// Only the signed public claims are intended for other services. The opaque
// session binding is visible only to gateway replicas with the same secret.
type DelegationJWT struct {
	issuer, resource, kid string
	signer                *rsa.PrivateKey
	keys                  map[string]*rsa.PublicKey
	jwks                  []byte
	binding               cipher.AEAD
}

func LoadDelegationJWT(m config.MCPConfig, tokenKey []byte) (*DelegationJWT, error) {
	c := m.Delegation.JWT
	if !c.Enabled {
		return nil, nil
	}
	bad := errors.New("delegation JWT requires a dedicated, owner-only PKCS#8 RSA key (2048–4096 bits) and distinct verification keys")
	if len(tokenKey) == 0 || !m.Delegation.RequireHumanToken || c.Validate() != nil {
		return nil, bad
	}
	f, err := os.Open(c.PrivateKeyFile)
	if err != nil {
		return nil, bad
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return nil, bad
	}
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(raw) > 16384 || !bytes.HasPrefix(raw, []byte("-----BEGIN PRIVATE KEY-----")) || bytes.Count(raw, []byte("-----BEGIN")) != 1 {
		return nil, bad
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, bad
	}
	pk, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	signer, ok := pk.(*rsa.PrivateKey)
	if err != nil || !ok || signer.N.BitLen() < 2048 || signer.N.BitLen() > 4096 || signer.E != 65537 || signer.Validate() != nil {
		return nil, bad
	}
	keys := map[string]*rsa.PublicKey{c.KeyID: &signer.PublicKey}
	ids := []string{c.KeyID}
	for kid, public := range c.VerificationKeys {
		key, err := (config.MCPCASBridgeConfig{PublicKeyPEM: public}).VerificationKey()
		if err != nil {
			return nil, bad
		}
		keys[kid] = key
		ids = append(ids, kid)
	}
	sort.Strings(ids)
	for _, binding := range m.CASBindings() {
		appKeys, err := binding.VerificationKeys()
		if err != nil {
			return nil, bad
		}
		for _, appKey := range appKeys {
			for _, key := range keys {
				if appKey.Equal(key) {
					return nil, bad
				}
			}
		}
	}
	published := make([]map[string]string, 0, len(ids))
	seen := make(map[string]bool)
	for _, kid := range ids {
		k := keys[kid]
		n := base64.RawURLEncoding.EncodeToString(k.N.Bytes())
		if seen[n] {
			return nil, bad
		}
		seen[n] = true
		published = append(published, map[string]string{"kid": kid, "kty": "RSA", "use": "sig", "alg": "RS256", "n": n, "e": "AQAB"})
	}
	jwks, err := json.Marshal(map[string]any{"keys": published})
	if err != nil {
		return nil, bad
	}
	mac := hmac.New(sha256.New, tokenKey)
	mac.Write([]byte("agentsql/delegation-jwt/session-binding/v1"))
	cipherBlock, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, bad
	}
	binding, err := cipher.NewGCMWithRandomNonce(cipherBlock)
	if err != nil {
		return nil, bad
	}
	return &DelegationJWT{issuer: c.Issuer, resource: c.Audience, kid: c.KeyID, signer: signer, keys: keys, jwks: jwks, binding: binding}, nil
}

func (j *DelegationJWT) audience() string {
	if j == nil {
		return ""
	}
	return j.resource
}

func (j *DelegationJWT) serveKeys(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
	_, _ = w.Write(j.jwks)
}

const casDelegationJWTType = "agentsql-cas-delegation+jwt"

func (p delegationTokenPayload) jwtType() string {
	if p.Purpose == casDelegationJWTType {
		return casDelegationJWTType
	}
	return delegationJWTType
}

func (j *DelegationJWT) context(kid, typ string) []byte {
	return []byte(typ + "\x00" + j.issuer + "\x00" + j.resource + "\x00" + kid)
}

func (j *DelegationJWT) token(p delegationTokenPayload, kid, sealed string) *jwt.Token {
	t := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": j.issuer, "aud": j.resource, "sub": p.UserID, "tid": p.TenantID,
		"agent_id": p.AgentID, "jti": p.JTI, "iat": p.IssuedAt, "nbf": p.IssuedAt, "exp": p.Expires,
		"binding": sealed,
	})
	t.Header["typ"] = p.jwtType()
	t.Header["kid"] = kid
	return t
}

func (j *DelegationJWT) sign(p delegationTokenPayload) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sealed := base64.RawURLEncoding.EncodeToString(j.binding.Seal(nil, nil, raw, j.context(j.kid, p.jwtType())))
	return j.token(p, j.kid, sealed).SignedString(j.signer)
}

// The gateway only accepts its own canonical claim set. No remote key discovery,
// ambiguous headers, extra claims or fallback to a different verifier.
func (j *DelegationJWT) parse(raw string, now time.Time) (delegationTokenPayload, error) {
	return j.parseTyped(raw, now, delegationJWTType)
}

func (j *DelegationJWT) parseTyped(raw string, now time.Time, typ string) (delegationTokenPayload, error) {
	var zero delegationTokenPayload
	limit := 8192
	if typ == casDelegationJWTType {
		limit = 16384
	}
	if j == nil || len(raw) > limit || strings.ContainsAny(raw, " \t\r\n") {
		return zero, ErrInvalidAdminToken
	}
	var kid string
	tok, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) {
		kid, _ = t.Header["kid"].(string)
		if t.Method != jwt.SigningMethodRS256 || t.Header["typ"] != typ || len(t.Header) != 3 || j.keys[kid] == nil {
			return nil, ErrInvalidAdminToken
		}
		return j.keys[kid], nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithStrictDecoding(), jwt.WithIssuer(j.issuer), jwt.WithAudience(j.resource), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || !tok.Valid {
		return zero, ErrInvalidAdminToken
	}
	sealed, _ := tok.Claims.(jwt.MapClaims)["binding"].(string)
	data, err := base64.RawURLEncoding.Strict().DecodeString(sealed)
	if err != nil {
		return zero, ErrInvalidAdminToken
	}
	decoded, err := j.binding.Open(nil, nil, data, j.context(kid, typ))
	var p delegationTokenPayload
	if err != nil || json.Unmarshal(decoded, &p) != nil || p.JTI == "" || p.jwtType() != typ || p.Expires <= p.IssuedAt || p.Expires-p.IssuedAt > int64(jwtLifetime/time.Second) {
		return zero, ErrInvalidAdminToken
	}
	if typ == casDelegationJWTType {
		if p.CASProof == "" || p.ParentSID != "" || p.ParentJTI != "" || p.Expires-p.IssuedAt > 60 {
			return zero, ErrInvalidAdminToken
		}
	} else if p.Purpose != delegationTokenPurpose || p.ParentSID == "" || p.ParentJTI == "" || p.CASProof != "" {
		return zero, ErrInvalidAdminToken
	}
	expected, err := j.token(p, kid, sealed).SigningString()
	if err != nil || !strings.HasPrefix(raw, expected+".") {
		return zero, ErrInvalidAdminToken
	}
	return p, nil
}

func (j *DelegationJWT) parseCredential(key []byte, raw string, now time.Time) (delegationTokenPayload, error) {
	if strings.Count(raw, ".") == 2 {
		return j.parse(raw, now)
	}
	return parseDelegationToken(key, raw, now)
}

// SignCAS seals the original proof so each MCP request can still recheck the
// trusted application key, employee, tenant, group mapping and current roles.
func (j *DelegationJWT) SignCAS(proof, userID, tenantID, agentID string, expires int64) (string, error) {
	now := time.Now().Unix()
	if j == nil || proof == "" || userID == "" || tenantID == "" || agentID == "" || expires <= now || expires-now > 60 {
		return "", ErrInvalidAdminToken
	}
	id, err := randomHex(16)
	if err != nil {
		return "", err
	}
	raw, err := j.sign(delegationTokenPayload{Purpose: casDelegationJWTType, JTI: id, IssuedAt: now, Expires: expires, UserID: userID, TenantID: tenantID, AgentID: agentID, CASProof: proof})
	if err != nil || len(raw) > 16384 {
		return "", ErrInvalidAdminToken
	}
	return raw, nil
}

func (j *DelegationJWT) OpenCAS(raw, tenantID, agentID string) (string, string, error) {
	p, err := j.parseTyped(raw, time.Now(), casDelegationJWTType)
	if err != nil || p.TenantID != tenantID || p.AgentID != agentID || p.UserID == "" {
		return "", "", ErrInvalidAdminToken
	}
	return p.CASProof, p.UserID, nil
}

func (j *DelegationJWT) CASAudience() string { return j.audience() }
