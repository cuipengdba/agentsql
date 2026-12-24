package chatbi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const maxDirectoryAnchors = 32

// An enrollment is part of the encrypted local user. It carries no passwords,
// gateway credentials, names, workspace grants or data permissions.
type directoryLink struct {
	Subject string            `json:"subject"`
	Anchors []directoryAnchor `json:"anchors"`
}

type directoryAnchor struct {
	Workspace  ID     `json:"workspace_id"`
	Datasource ID     `json:"datasource_id"`
	BindingID  string `json:"binding_id"`
}

type directoryStatus struct {
	Status    string `json:"status"`
	Subject   string `json:"subject"`
	Revision  int64  `json:"revision"`
	Challenge string `json:"challenge"`
}

func validDirectorySubject(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 64 && err == nil && strings.ToLower(value) == value
}

// encoding/json otherwise accepts duplicate keys and case aliases. A
// contradictory status response cannot authorize a suspension or a login.
func unambiguousDirectoryJSON(d *json.Decoder, depth int) bool {
	v, err := d.Token()
	if err != nil || v == nil || depth > 2 {
		return false
	}
	delim, ok := v.(json.Delim)
	if !ok {
		return true
	}
	if delim != '{' {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] || name != strings.ToLower(name) || !unambiguousDirectoryJSON(d, depth+1) {
			return false
		}
		seen[name] = true
	}
	end, err := d.Token()
	return err == nil && end == json.Delim('}')
}

func (a directoryAnchor) matches(user User, b Binding) bool {
	return a.Workspace.Valid() && a.Datasource.Valid() && a.BindingID != "" &&
		user.canUse(a.Workspace) && databaseBinding(b) && b.User == user.ID &&
		b.Workspace == a.Workspace && b.Datasource == a.Datasource && b.BindingID == a.BindingID
}

func (g *ControlledGateway) directoryStatus(ctx context.Context, b Binding) (directoryStatus, error) {
	fail := func() (directoryStatus, error) { return directoryStatus{}, ErrGatewayIdentityUnavailable }
	if g == nil || b.Name == "" || len(b.ConnectorToken) != 43 {
		return fail()
	}
	u, err := validateEndpoint(g.Endpoint, false)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, "/mcp") {
		return fail()
	}
	u.Path = strings.TrimSuffix(u.Path, "/mcp") + "/api/v1/integrations/sqlbot/identity-status"
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fail()
	}
	challenge := hex.EncodeToString(nonce[:])
	name := b.Name
	if b.ResolveName != "" {
		name = b.ResolveName
	}
	payload, _ := json.Marshal(map[string]string{"binding_id": b.BindingID, "workspace_id": string(b.Workspace),
		"sqlbot_user_id": string(b.User), "datasource_name": name, "challenge": challenge})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return fail()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.ConnectorToken)
	client := &http.Client{Transport: g.Transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return fail()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if err != nil || len(body) > 4096 || !unambiguousDirectoryJSON(json.NewDecoder(bytes.NewReader(body)), 0) {
		return fail()
	}
	var envelope struct {
		Code *int            `json:"code"`
		Msg  string          `json:"msg"`
		Data directoryStatus `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || decoder.Decode(new(any)) != io.EOF || envelope.Code == nil || *envelope.Code != 0 {
		return fail()
	}
	status := envelope.Data
	if status.Challenge != challenge || !validDirectorySubject(status.Subject) || status.Revision <= 0 ||
		(status.Status != "active" && status.Status != "disabled") {
		return fail()
	}
	status.Challenge = ""
	return status, nil
}

// Only a previously reviewed, still current mapping can prove liveness. A
// second mapping to the same person can tolerate loss of a single connector.
// Data access independently checks each actual binding and expected subject.
func (i *Identity) checkDirectory(ctx context.Context, user User) error {
	link := user.GatewayIdentity
	if link == nil {
		return nil
	}
	if i == nil || i.directoryGateway == nil || user.Admin || user.ID == "1" || user.Origin != 0 ||
		!validDirectorySubject(link.Subject) || len(link.Anchors) == 0 || len(link.Anchors) > maxDirectoryAnchors {
		return ErrUnauthenticated
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for _, a := range link.Anchors {
		k := bindingKey(Principal{User: user, Workspace: a.Workspace}, a.Datasource)
		var b Binding
		_, before, err := i.store.getWithDigest(ctx, k, &b)
		if err != nil || !a.matches(user, b) {
			continue
		}
		status, err := i.directoryGateway.directoryStatus(ctx, b)
		if err != nil || status.Subject != link.Subject {
			continue
		}
		if status.Status != "active" {
			return ErrUnauthenticated
		}
		// The remote check can outlive a local account or connector change.
		if _, after, err := i.store.getWithDigest(ctx, k, &b); err != nil || before != after {
			return ErrUnauthenticated
		}
		current, _, err := i.store.User(ctx, user.ID)
		if err != nil || current.Account != user.Account || current.Admin || current.Origin != 0 ||
			current.AuthRevision != user.AuthRevision || !current.canUse(a.Workspace) || current.GatewayIdentity == nil ||
			current.GatewayIdentity.Subject != link.Subject || !slices.Equal(current.GatewayIdentity.Anchors, link.Anchors) {
			return ErrUnauthenticated
		}
		return nil
	}
	return ErrUnauthenticated
}
