package chatbi

import (
	"context"
	"strings"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/parser"
	"github.com/cuipengdba/agentsql/internal/rowfilter"
)

func (service *Service) schema(ctx context.Context, principal Principal, binding Binding) ([]Column, error) {
	columns, _, err := service.schemaWithPermissionSnapshot(ctx, principal, binding)
	return columns, err
}

func (service *Service) schemaWithPermissionSnapshot(ctx context.Context, principal Principal, binding Binding) ([]Column, *accessSnapshot, error) {
	columns, snapshot, _, err := service.gatewaySchemaWithPermissionSnapshot(ctx, principal, binding)
	if err != nil {
		return nil, nil, err
	}
	columns, err = filterManagedFileSchema(binding, columns)
	if err != nil {
		return nil, nil, err
	}
	visible := columns
	if snapshot.enterprise == nil {
		visible, err = filterDatabaseSchema(binding, columns)
	}
	if err != nil {
		return nil, nil, err
	}
	if err := service.dataPermissionUnchanged(ctx, principal.Workspace, snapshot); err != nil {
		return nil, nil, err
	}
	return visible, snapshot, nil
}

// gatewaySchema also covers schema discovery paths that deliberately bypass
// selected-table filtering. No such path may expose metadata while an active
// compatibility rule lacks an enforcement engine.
func (service *Service) gatewaySchema(ctx context.Context, principal Principal, binding Binding) ([]Column, error) {
	columns, _, _, err := service.gatewaySchemaWithPermissionSnapshot(ctx, principal, binding)
	return columns, err
}

func (service *Service) gatewaySchemaWithPermissionSnapshot(ctx context.Context, principal Principal, binding Binding) ([]Column, *accessSnapshot, map[string]bool, error) {
	snapshot, err := service.dataPermissionSnapshot(ctx, principal.Workspace)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := service.rolePrincipalUnchanged(ctx, principal, snapshot); err != nil {
		return nil, nil, nil, err
	}
	ctx, managed, err := service.enterpriseAuthorize(ctx, principal, binding, snapshot.enterprise)
	if err != nil {
		return nil, nil, nil, err
	}
	rows, columnRules, err := applicableDataPermissions(snapshot.rules, principal, binding)
	if err != nil {
		return nil, nil, nil, err
	}
	columns, err := service.Gateway.Schema(ctx, principal, binding)
	if err == nil && managed != nil {
		if columns, err = filterDatabaseSchema(binding, columns); err != nil {
			return nil, nil, nil, err
		}
		if columns, err = filterDisabledTables(binding, columns); err != nil {
			return nil, nil, nil, err
		}
		if columns, err = filterDisabledFields(binding, columns); err != nil {
			return nil, nil, nil, err
		}
		columns, err = enterpriseSchema(columns, managed)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if len(rows) != 0 {
		variables := service.newRowVariableSnapshot(ctx, principal)
		if _, _, _, err := compileApplicableRowPermissionsWithVariables(rows, binding.Datasource, columns, binding.Dialect, variables.resolve); err != nil {
			return nil, nil, nil, err
		}
		if err := variables.unchanged(ctx); err != nil {
			return nil, nil, nil, err
		}
	}
	blocked, err := compileApplicableColumnPermissions(columnRules, binding.Datasource, columns)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(blocked) != 0 {
		visible := make([]Column, 0, len(columns))
		for _, column := range columns {
			if !blocked[disabledFieldKey(column.Schema, column.Table, column.Name)] {
				visible = append(visible, column)
			}
		}
		columns = visible
	}
	if err := service.dataPermissionUnchanged(ctx, principal.Workspace, snapshot); err != nil {
		return nil, nil, nil, err
	}
	if err := service.rolePrincipalUnchanged(ctx, principal, snapshot); err != nil {
		return nil, nil, nil, err
	}
	if managed != nil {
		if _, _, err := service.enterpriseAuthorize(ctx, principal, binding, snapshot.enterprise); err != nil {
			return nil, nil, nil, err
		}
		if err := service.dataPermissionUnchanged(ctx, principal.Workspace, snapshot); err != nil {
			return nil, nil, nil, err
		}
	}
	return columns, snapshot, blocked, nil
}

func (service *Service) semanticSchema(ctx context.Context, principal Principal, binding Binding) ([]Column, error) {
	columns, _, err := service.semanticSchemaWithPermissionSnapshot(ctx, principal, binding)
	return columns, err
}

func (service *Service) semanticSchemaWithPermissionSnapshot(ctx context.Context, principal Principal, binding Binding) ([]Column, *accessSnapshot, error) {
	columns, snapshot, err := service.schemaWithPermissionSnapshot(ctx, principal, binding)
	if err != nil {
		return nil, nil, err
	}
	columns, err = filterDisabledTables(binding, columns)
	if err != nil {
		return nil, nil, err
	}
	columns, err = filterDisabledFields(binding, columns)
	if err != nil {
		return nil, nil, err
	}
	return columns, snapshot, nil
}

func (service *Service) query(ctx context.Context, principal Principal, binding Binding, sql string) (QueryData, error) {
	return service.queryWithVariables(ctx, principal, binding, sql, service.newRowVariableSnapshot(ctx, principal))
}

func (service *Service) queryWithVariables(ctx context.Context, principal Principal, binding Binding, sql string, variables *rowVariableSnapshot) (QueryData, error) {
	snapshot, err := service.dataPermissionSnapshot(ctx, principal.Workspace)
	if err != nil {
		return QueryData{}, err
	}
	if err := service.rolePrincipalUnchanged(ctx, principal, snapshot); err != nil {
		return QueryData{}, err
	}
	ctx, managed, err := service.enterpriseAuthorize(ctx, principal, binding, snapshot.enterprise)
	if err != nil {
		return QueryData{}, err
	}
	rows, columnRules, err := applicableDataPermissions(snapshot.rules, principal, binding)
	if err != nil {
		return QueryData{}, err
	}
	// Remember the server-authored operation before row predicate rewriting.
	// Every read (including history and export) uses the same gateway checks.
	countProjection := binding.Type == "excel" && strings.HasPrefix(sql, managedCountPrefix)
	if countProjection {
		selected, err := managedFileSelectedTables(binding)
		if err != nil || len(selected) != 1 {
			return QueryData{}, ErrGateway
		}
		for table := range selected {
			if !managedFileNamePattern.MatchString(table) || sql != managedCountSQL(table) {
				return QueryData{}, ErrGateway
			}
		}
	}
	effectiveBinding := binding
	if managed != nil || len(rows)+len(columnRules) != 0 {
		columns, checked, blocked, err := service.gatewaySchemaWithPermissionSnapshot(ctx, principal, binding)
		if err != nil || !sameDataPermissionSnapshot(snapshot, checked) {
			return QueryData{}, ErrGateway
		}
		if len(rows) != 0 {
			schema, table, filters, err := compileApplicableRowPermissionsWithVariables(rows, binding.Datasource, columns, binding.Dialect, variables.resolve)
			if err != nil {
				return QueryData{}, err
			}
			if binding.Dialect == "mysql" {
				sql, _, err = rowfilter.RewriteMySQLSingleTable(sql, schema, table, filters)
			} else {
				sql, _, err = rowfilter.RewriteSingleTable(sql, schema, table, filters)
			}
			if err != nil {
				return QueryData{}, ErrGateway
			}
		}
		if managed != nil {
			sql, err = enterpriseRewrite(sql, managed)
			if err != nil {
				return QueryData{}, err
			}
		}
		effectiveBinding, err = bindingWithPermissionColumns(binding, blocked)
		if err != nil {
			return QueryData{}, ErrGateway
		}
	}
	if err := authorizeEnabledTablesSQL(binding, sql); err != nil {
		return QueryData{}, err
	}
	if err := authorizeEnabledFieldsSQL(effectiveBinding, sql); err != nil {
		return QueryData{}, err
	}
	if err := authorizeManagedFileSQL(binding, sql); err != nil {
		return QueryData{}, err
	}
	if err := authorizeDatabaseSelectedSQL(binding, sql); err != nil {
		return QueryData{}, err
	}
	if managed != nil {
		if err := service.dataPermissionUnchanged(ctx, principal.Workspace, snapshot); err != nil {
			return QueryData{}, err
		}
	}
	if (snapshot.enterprise != nil || len(rows)+len(columnRules) > 0) && ctx.Value(previewKey{}) != nil {
		// Local permission filters and variable values are intentionally never cached.
		ctx = context.WithValue(ctx, previewKey{}, (*managedPreview)(nil))
	}
	data, err := service.Gateway.Query(ctx, principal, binding, sql)
	if err == nil && managed != nil {
		if _, _, err := service.enterpriseAuthorize(ctx, principal, binding, snapshot.enterprise); err != nil {
			return QueryData{}, err
		}
	}
	if err != nil {
		return QueryData{}, err
	}
	if err := service.dataPermissionUnchanged(ctx, principal.Workspace, snapshot); err != nil {
		return QueryData{}, err
	}
	if err := service.rolePrincipalUnchanged(ctx, principal, snapshot); err != nil {
		return QueryData{}, err
	}
	if err := variables.unchanged(ctx); err != nil {
		return QueryData{}, err
	}
	if countProjection {
		return managedCountResult(data)
	}
	return data, nil
}

// File imports share a physical PostgreSQL database. The server-held datasource
// configuration is the outer table boundary, even when every imported sheet
// is selected. A later browser selection can only narrow that boundary.
func managedFileSelectedTables(binding Binding) (map[string]bool, error) {
	if databaseBinding(binding) {
		return nil, nil
	}
	if binding.Type != "excel" || binding.Dialect != "pg" ||
		!managedFileOperationPattern.MatchString(binding.ManagedFileID) {
		return nil, ErrGateway
	}
	_, sheets, err := decodeSQLBotExcelConfig(binding.Configuration)
	if err != nil {
		return nil, ErrGateway
	}
	imported := make(map[string]bool, len(sheets))
	for _, sheet := range sheets {
		if imported[sheet.TableName] {
			return nil, ErrGateway
		}
		imported[sheet.TableName] = true
	}
	if binding.SelectedTables == "" {
		return imported, nil
	}
	// An explicit empty choice must not be mistaken for the legacy empty
	// string, which means every imported sheet is selected.
	if binding.SelectedTables == "!" {
		return map[string]bool{}, nil
	}
	parts := strings.Split(binding.SelectedTables, ",")
	if len(parts) == 0 || len(parts) > 8 {
		return nil, ErrGateway
	}
	selected := make(map[string]bool, len(parts))
	for _, name := range parts {
		if !managedFileNamePattern.MatchString(name) || !imported[name] || selected[name] {
			return nil, ErrGateway
		}
		selected[name] = true
	}
	return selected, nil
}

func filterManagedFileSchema(binding Binding, columns []Column) ([]Column, error) {
	selected, err := managedFileSelectedTables(binding)
	if err != nil || selected == nil {
		return columns, err
	}
	visible := make([]Column, 0, len(columns))
	found := make(map[string]bool, len(selected))
	for _, column := range columns {
		if column.Schema == "agentsql_files" && selected[column.Table] {
			visible = append(visible, column)
			found[column.Table] = true
		}
	}
	if len(found) != len(selected) {
		return nil, ErrGateway
	}
	return visible, nil
}

func authorizeManagedFileSQL(binding Binding, sql string) error {
	selected, err := managedFileSelectedTables(binding)
	if err != nil || selected == nil {
		return err
	}
	query, err := parser.ParsePostgresClosedSelect(sql)
	if err != nil || len(query.Relations) == 0 {
		return ErrGateway
	}
	for _, relation := range query.Relations {
		if relation.Schema != "agentsql_files" || !selected[relation.Name] {
			return ErrGateway
		}
	}
	return nil
}

// Ask uses the current gateway-visible schema as its exact model grounding.
// This check reports a model failure for a hallucinated managed-file relation
// without executing it or disclosing a guessed table name to the client.
func validateGeneratedManagedFileSQL(binding Binding, columns []Column, sql string) error {
	if binding.Type != "excel" || binding.Dialect != "pg" ||
		!managedFileOperationPattern.MatchString(binding.ManagedFileID) {
		return nil
	}
	postgres, err := parser.NewParser(model.DialectPostgres)
	if err != nil {
		return ErrModel
	}
	query, err := postgres.Parse(sql)
	if err != nil || query.IsMulti || query.StmtType != "SELECT" || len(query.Tables) == 0 {
		return ErrModel
	}
	visible := make(map[string]bool)
	for _, column := range columns {
		if column.Schema == "agentsql_files" {
			visible[column.Table] = true
		}
	}
	for _, relation := range query.Tables {
		if relation.Schema != "agentsql_files" || !visible[relation.Table] {
			return ErrModel
		}
	}
	return nil
}
