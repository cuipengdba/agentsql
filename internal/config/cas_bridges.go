package config

import (
	"errors"
	"fmt"
	"reflect"
)

// CASBindings preserves the legacy single-application configuration. An
// explicitly disabled list entry still reserves its Agent, so requests cannot
// silently start using a different kind of human delegation after restart.
func (m MCPConfig) CASBindings() []MCPCASBridgeConfig {
	if m.CASBridges != nil {
		return m.CASBridges
	}
	if m.CASBridge.Enabled {
		return []MCPCASBridgeConfig{m.CASBridge}
	}
	return nil
}

// CASBindingForAgent selects by a server-side Agent ID only. The second
// return value means reserved. Callers must separately check Enabled.
func (m MCPConfig) CASBindingForAgent(agentID string) (MCPCASBridgeConfig, bool) {
	for _, b := range m.CASBindings() {
		if b.AgentID == agentID {
			return b, true
		}
	}
	return MCPCASBridgeConfig{}, false
}

func (m MCPConfig) HasCASExchange() bool {
	for _, b := range m.CASBindings() {
		if b.Enabled && b.ExchangeAudience != "" {
			return true
		}
	}
	return false
}

func (m MCPConfig) validateCASBindings(demo bool) error {
	if m.CASBridges != nil {
		if !reflect.ValueOf(m.CASBridge).IsZero() {
			return errors.New("configure only one of mcp.cas_bridge and mcp.cas_bridges")
		}
		if len(m.CASBridges) == 0 || len(m.CASBridges) > 128 {
			return errors.New("mcp.cas_bridges must contain 1 to 128 applications")
		}
	} else if !m.CASBridge.Enabled && m.CASBridge.SessionEvents != nil {
		return errors.New("validate mcp.cas_bridge: session_events requires an enabled bridge")
	} else if !m.CASBridge.Enabled && m.CASBridge.KeyRotation != nil {
		return errors.New("validate mcp.cas_bridge: key_rotation requires an enabled bridge")
	} else if !m.CASBridge.Enabled && m.CASBridge.ExchangeAudience != "" {
		return errors.New("validate mcp.cas_bridge: exchange requires an enabled bridge")
	}
	// A shared events endpoint is allowed. It must never double as an
	// identity or exchange audience, including for another application.
	bindings := m.CASBindings()
	reserved := map[string]bool{m.Delegation.JWT.Audience: true}
	for _, b := range bindings {
		reserved[b.Audience], reserved[b.ExchangeAudience] = true, true
	}
	agents := map[string]bool{}
	// The identity namespace mirrors CASBridgeUserID. Applications may
	// share an issuer or audience without sharing a signing key or identity.
	namespaces := map[[3]string]bool{}
	publicKeys := map[string]bool{}
	for i, b := range bindings {
		field := "mcp.cas_bridge"
		if m.CASBridges != nil {
			field = fmt.Sprintf("mcp.cas_bridges[%d]", i)
		}
		if !m.Delegation.RequireHumanToken || demo {
			return fmt.Errorf("validate %s: requires human delegation outside demo mode", field)
		}
		if b.SessionEvents != nil && reserved[b.SessionEvents.Audience] {
			return fmt.Errorf("validate %s: session_events audience conflicts with an identity audience", field)
		}
		if b.Enabled && b.ExchangeAudience != "" && (!m.Delegation.JWT.Enabled || m.Delegation.JWT.Audience != b.Audience) {
			return fmt.Errorf("validate %s: exchange requires CAS and delegation JWT with the same MCP audience", field)
		}
		// Disabled entries retain the complete binding, including their
		// verification key. Re-enabling never changes the validation rules.
		b.Enabled = true
		if err := b.Validate(); err != nil {
			return fmt.Errorf("validate %s: %w", field, err)
		}
		if m.CASBridges == nil {
			continue
		}
		keys, err := b.VerificationKeys()
		if err != nil {
			return fmt.Errorf("validate %s: %w", field, err)
		}
		ns := [3]string{b.TenantID, b.Issuer, b.ClientID}
		switch {
		case agents[b.AgentID]:
			return fmt.Errorf("validate %s: repeated Agent", field)
		case namespaces[ns]:
			return fmt.Errorf("validate %s: repeated tenant, issuer and client_id", field)
		}
		for _, key := range keys {
			keyID := string(key.N.Bytes()) // VerificationKey enforces exponent 65537.
			if publicKeys[keyID] {
				return fmt.Errorf("validate %s: repeated application public key", field)
			}
			publicKeys[keyID] = true
		}
		agents[b.AgentID] = true
		namespaces[ns] = true
	}
	return nil
}
