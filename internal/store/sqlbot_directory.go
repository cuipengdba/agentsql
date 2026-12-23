package store

import "context"

// SQLBotIdentityStatus is only for a previously authenticated connector. Read
// the exact mapping, tenant and person in one snapshot. A disabled connector,
// changed assignment or failed lookup is never evidence of a disabled person.
func (r *SQLBotBindingRepository) SQLBotIdentityStatus(ctx context.Context, b SQLBotBinding) (string, error) {
	tenant, err := r.requireTenant(ctx, "check SQLBot identity")
	if err != nil || tenant != b.TenantID || b.ParentBindingID != "" || !b.Enabled || b.Revision < 1 {
		return "", ErrSQLBotBindingDenied
	}
	var status string
	err = r.db.QueryRowContext(ctx, r.bind(`SELECT u.status FROM sqlbot_bindings b
		JOIN users u ON u.tenant_id=b.tenant_id AND u.id=b.agentsql_user_id
		JOIN tenants t ON t.id=b.tenant_id AND t.status='active'
		WHERE b.tenant_id=? AND b.id=? AND b.revision=? AND b.enabled=TRUE
		AND b.agentsql_user_id=? AND b.workspace_id=? AND b.sqlbot_user_id=?
		AND b.datasource_name=? AND b.parent_binding_id=''`),
		tenant, b.ID, b.Revision, b.AgentSQLUserID, b.WorkspaceID, b.SQLBotUserID, b.DatasourceName).Scan(&status)
	if err != nil || status != "active" && status != "disabled" {
		return "", ErrSQLBotBindingDenied
	}
	return status, nil
}
