package chatbi

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ConnectPersonal is local to the operator. The browser cannot choose keys,
// grant access, override a mapping or provide a gateway endpoint.
func (service *Service) ConnectPersonal(ctx context.Context, input Binding) error {
	valid := func(v string, max int) bool {
		return v != "" && len(v) <= max && strings.TrimSpace(v) == v && utf8.ValidString(v) && strings.IndexFunc(v, unicode.IsControl) < 0
	}
	if service == nil || service.Store == nil || service.Gateway == nil ||
		!input.Workspace.Valid() || !input.User.Valid() || !input.Datasource.Valid() ||
		!valid(input.Name, 100) || !valid(input.BindingID, 256) || !valid(input.ConnectorToken, 16384) ||
		!valid(input.AgentKey, 4096) || (input.Dialect != "pg" && input.Dialect != "mysql") {
		return ErrUnavailable
	}
	// Do not allow file-specific metadata or alternate resolution targets.
	b := Binding{User: input.User, Workspace: input.Workspace, Datasource: input.Datasource, Name: input.Name, Dialect: input.Dialect, BindingID: input.BindingID, ConnectorToken: input.ConnectorToken, AgentKey: input.AgentKey}
	user, rev, err := service.Store.User(ctx, b.User)
	if err != nil || rev <= 0 || user.ID != b.User || !user.canUse(b.Workspace) {
		return ErrUnauthenticated
	}
	p := Principal{User: user, Workspace: b.Workspace}
	key := bindingKey(p, b.Datasource)
	var found Binding
	if _, err := service.Store.get(ctx, key, &found); err == nil {
		return ErrConflict
	} else if !errors.Is(err, ErrNotFound) {
		return ErrUnavailable
	}
	columns, err := service.semanticSchema(ctx, p, b)
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		return ErrGatewaySourceDenied
	}
	return service.Store.writeSemanticChecked(ctx, key, b, 0, "connections.binding.connect", nil, rev)
}
