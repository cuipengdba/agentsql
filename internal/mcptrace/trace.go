// Package mcptrace links gateway audit entries. These IDs are not credentials
// or authorization inputs. Clients cannot select them via headers or tool args.
package mcptrace

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

const (
	Header     = "X-AgentSQL-Trace-ID"
	CallHeader = "X-AgentSQL-Call-ID"
)

var validID = regexp.MustCompile("^mct_[0-9a-f]{32}$")

func Valid(id string) bool { return validID.MatchString(id) }

func New() string {
	var id [16]byte
	rand.Read(id[:])
	return "mct_" + hex.EncodeToString(id[:])
}

// Issued links a fresh gateway-issued credential to its verified uses across
// replicas, without changing its wire format or keeping a token lookup table.
// Use only at issuance or AFTER successful verification of the same credential.
// Direct assertions have no gateway issuance and get a fresh ID per request.
func Issued(tenantID, agentID, token string) string {
	digest := sha256.Sum256([]byte("agentsql/mcp-trace/v1\x00" + tenantID + "\x00" + agentID + "\x00" + token))
	return "mct_" + hex.EncodeToString(digest[:16])
}
