package chatbi

import (
	"context"
	"encoding/base64"
	"strings"
)

// An enrolled account cannot use password login. Its anchor is a server-owned
// personal connector, never a datasource or identity chosen by the handset.
func (i *Identity) loginMobile(ctx context.Context, account, code string) (User, string, error) {
	deny := func() (User, string, error) { return User{}, "", ErrUnauthenticated }
	if len(code) != 43 || len(account) == 0 || len(account) > 100 {
		return deny()
	}
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != code {
		return deny()
	}
	var id ID
	if _, err = i.store.get(ctx, i.store.accountKey(account), &id); err != nil {
		return deny()
	}
	u, _, err := i.store.User(ctx, id)
	if err != nil || u.Account != account || u.ID != id {
		return deny()
	}
	p := Principal{User: u, Workspace: u.Workspace}
	resolved, err := i.checkMobile(ctx, p, code, "")
	if err != nil || i.checkDirectory(ctx, u) != nil {
		return deny()
	}
	token, err := i.issueWithProof(u, u.Workspace, i.mobileAnchors[id], resolved.ID, resolved.MobileProof)
	if err != nil {
		return deny()
	}
	return u, token, nil
}

func (i *Identity) checkMobile(ctx context.Context, p Principal, code, expected string) (resolvedBinding, error) {
	u := p.User
	source := i.mobileAnchors[u.ID]
	if !source.Valid() || u.Origin != 0 || u.Admin || !u.canUse(u.Workspace) || p.Workspace != u.Workspace ||
		i.mobileGateway == nil || !strings.HasPrefix(i.mobileGateway.Endpoint, "https://") || (code == "" && (expected == "" || p.mobileProof == "")) {
		return resolvedBinding{}, ErrUnauthenticated
	}
	var b Binding
	rev, err := i.store.get(ctx, bindingKey(p, source), &b)
	if err != nil || b.Datasource != source || (expected != "" && expected != b.BindingID) {
		return resolvedBinding{}, ErrUnauthenticated
	}
	r, err := i.mobileGateway.resolveFor(ctx, p, b, code, p.mobileProof)
	if err != nil {
		return resolvedBinding{}, ErrUnauthenticated
	}
	// The connector call can outlive a local account or binding change.
	current, _, err := i.store.User(ctx, u.ID)
	if err != nil || current.AuthRevision != u.AuthRevision || current.Admin || !current.canUse(p.Workspace) || current.Workspace != u.Workspace || current.Account != u.Account || current.Origin != 0 {
		return resolvedBinding{}, ErrUnauthenticated
	}
	if now, err := i.store.get(ctx, bindingKey(p, source), &b); err != nil || now != rev {
		return resolvedBinding{}, ErrUnauthenticated
	}
	return r, nil
}
