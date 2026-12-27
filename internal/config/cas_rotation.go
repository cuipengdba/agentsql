package config

import (
	"crypto/rsa"
	"errors"
	"time"

	"gopkg.in/yaml.v3"
)

// MCPCASKeyRotationConfig adds exactly one key to a single application.
// All four fields are required. The primary key is retired automatically.
type MCPCASKeyRotationConfig struct {
	NextKeyID        string `yaml:"next_kid"`
	NextPublicKeyPEM string `yaml:"next_public_key_pem"`
	AcceptFrom       string `yaml:"accept_from"`
	RetireAt         string `yaml:"retire_at"`
}

var errCASRotation = errors.New("invalid cas_bridge key_rotation: require a distinct next_kid and public key, and UTC accept_from before retire_at")

// Reject malformed schedules without returning decoder errors containing
// operator-supplied data. A nil pointer is reserved for an omitted plan.
func (r *MCPCASKeyRotationConfig) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode || len(node.Content) != 8 {
		return errCASRotation
	}
	var plan MCPCASKeyRotationConfig
	fields := map[string]*string{
		"next_kid": &plan.NextKeyID, "next_public_key_pem": &plan.NextPublicKeyPEM,
		"accept_from": &plan.AcceptFrom, "retire_at": &plan.RetireAt,
	}
	for i := 0; i < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		dst := fields[k.Value]
		if dst == nil || k.Kind != yaml.ScalarNode || v.Kind != yaml.ScalarNode ||
			(v.ShortTag() != "!!str" && !(v.ShortTag() == "!!timestamp" && (k.Value == "accept_from" || k.Value == "retire_at"))) {
			return errCASRotation
		}
		*dst = v.Value
		delete(fields, k.Value)
	}
	*r = plan
	return nil
}

// yaml.v3 skips null pointers. Reject explicit null instead of silently
// trusting a retired key or removing the mandatory session check.
func validateCASOptionsNode(app *yaml.Node) error {
	var fields struct {
		Plan   yaml.Node `yaml:"key_rotation"`
		Events yaml.Node `yaml:"session_events"`
	}
	if app.Decode(&fields) != nil || (fields.Plan.Kind != 0 && fields.Plan.Kind != yaml.MappingNode) {
		return errCASRotation
	}
	if fields.Events.Kind != 0 && fields.Events.Kind != yaml.MappingNode {
		return errors.New("session_events must contain an audience")
	}
	return nil
}

// RotationWindow returns the half-open overlap [start,end) in UTC.
// No plan returns two zero times. A past deadline remains binding on restart.
func (c MCPCASBridgeConfig) RotationWindow() (start, end time.Time, err error) {
	p := c.KeyRotation
	if p == nil {
		return
	}
	const layout = "2006-01-02T15:04:05Z"
	start, startErr := time.Parse(layout, p.AcceptFrom)
	end, endErr := time.Parse(layout, p.RetireAt)
	if startErr != nil || endErr != nil || start.Format(layout) != p.AcceptFrom ||
		end.Format(layout) != p.RetireAt || start.Unix() <= 0 || !start.Before(end) {
		return time.Time{}, time.Time{}, errCASRotation
	}
	return start, end, nil
}

// VerificationKeys returns the configured primary and, if present, successor
// public keys in that order. Validate both even outside the overlap window.
func (c MCPCASBridgeConfig) VerificationKeys() ([]*rsa.PublicKey, error) {
	primary, err := c.VerificationKey()
	if err != nil {
		return nil, err
	}
	keys := []*rsa.PublicKey{primary}
	if p := c.KeyRotation; p != nil {
		if !casIdentifier.MatchString(p.NextKeyID) || p.NextKeyID == c.KeyID {
			return nil, errCASRotation
		}
		if _, _, err := c.RotationWindow(); err != nil {
			return nil, err
		}
		next, err := (MCPCASBridgeConfig{PublicKeyPEM: p.NextPublicKeyPEM}).VerificationKey()
		if err != nil || primary.Equal(next) {
			return nil, errCASRotation
		}
		keys = append(keys, next)
	}
	return keys, nil
}
