package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
	"github.com/google/uuid"
)

type MySQLColumnGrant struct {
	Column string `json:"column"`
	Usage  string `json:"usage"`
}

// verifyMySQLMCPScope runs inside the control-plane mutation fence. Retain
// the same InnoDB metadata lock through the policy commit, as for enrollment.
func (runtime *Runtime) verifyMySQLMCPScope(ctx context.Context, ds model.Datasource, grant model.Policy, required map[string][]string) (func() error, error) {
	b := grant.RelationBinding
	account, configured := runtime.mysqlAccounts[ds.ID]
	password, present := os.LookupEnv(account.PasswordEnv)
	if !runtime.mysqlColumnEnabled || !runtime.b2.allow(ds) || !configured || !present ||
		b == nil || b.SchemaName != ds.Database || b.DatasourceID != ds.ID || grant.DatasourceID != ds.ID ||
		grant.ObjectName != ds.Database+"."+b.RelationName {
		return nil, store.ErrTaggedColumnRevision
	}
	lease, err := runtime.business.BindMySQLColumnCatalog(ctx, ds, runtime.secret, account.Username, password, ds.Database, b.RelationName)
	if err != nil {
		return nil, errors.Join(store.ErrTaggedColumnRevision, err)
	}
	if !mysqlScopeGrantMatches(grant, lease.Catalog(), required) {
		_ = lease.Close()
		return nil, store.ErrTaggedColumnRevision
	}
	return lease.Close, nil
}

func mysqlScopeGrantMatches(grant model.Policy, catalog executor.MySQLColumnCatalog, required map[string][]string) bool {
	b := grant.RelationBinding
	if b == nil || b.Status != "healthy" || b.StableObjectID == nil || b.CatalogFingerprint == nil ||
		catalog.Schema != b.SchemaName || catalog.Table != b.RelationName || catalog.ServerUUID == "" ||
		catalog.TableID <= 0 || catalog.Fingerprint == "" || catalog.Fingerprint != *b.CatalogFingerprint ||
		fmt.Sprintf("mysql:%s:%d", catalog.ServerUUID, catalog.TableID) != *b.StableObjectID {
		return false
	}
	columns := make(map[int]bool)
	refs := make(map[string]bool)
	output := false
	for _, p := range grant.ColumnPermissions {
		if p.ColumnOrdinal <= 0 || p.ColumnOrdinal > len(catalog.Columns) ||
			p.ParentRevision != grant.Revision || p.RelationEnrollmentID != b.ID || p.PolicyID != grant.ID {
			return false
		}
		col := catalog.Columns[p.ColumnOrdinal-1]
		if col.Ordinal != p.ColumnOrdinal || col.Name != p.ColumnName || col.TypeDigest == "" || col.TypeDigest != p.ColumnTypeDigest {
			return false
		}
		columns[col.Ordinal] = true
		switch p.Usage {
		case "output":
			output = true
		case "reference":
			if values, needed := required[col.Name]; needed {
				if !col.MCPScopeSafe {
					return false
				}
				for _, value := range values {
					if !col.AcceptsScopeValue(value) {
						return false
					}
				}
				refs[col.Name] = true
			}
		default:
			return false
		}
	}
	return output && len(columns) <= store.MaxTaggedPolicyColumns && len(refs) == len(required)
}

// BindMySQLColumnPolicy is the administrative two-phase enrollment boundary.
// The first catalog read holds no control lock. The second revalidates while
// the metadata CAS is held, and keeps the business MDL until commit returns.
func (runtime *Runtime) BindMySQLColumnPolicy(ctx context.Context, policyID string, expectedRevision int64,
	schema, table string, grants []MySQLColumnGrant,
) (model.Policy, error) {
	if runtime == nil || !runtime.mysqlColumnEnabled || runtime.Store == nil || runtime.business == nil ||
		policyID == "" || expectedRevision <= 0 || schema == "" || table == "" ||
		len(grants) == 0 || len(grants) > 256 {
		return model.Policy{}, fmt.Errorf("MySQL column enrollment is unavailable or invalid")
	}
	policy, err := runtime.Store.Policies().Get(ctx, policyID)
	if err != nil {
		return model.Policy{}, err
	}
	if policy.Revision != expectedRevision || policy.Action != "allow" || policy.ObjectType != "column" ||
		policy.ObjectName != schema+"."+table || policy.RowFilter != nil {
		return model.Policy{}, store.ErrRevisionMismatch
	}
	datasource, err := runtime.Store.Datasources().Get(ctx, policy.DatasourceID)
	if err != nil || datasource.DBType != "mysql" {
		return model.Policy{}, fmt.Errorf("policy datasource is not MySQL: %w", err)
	}
	account, configured := runtime.mysqlAccounts[datasource.ID]
	password, present := os.LookupEnv(account.PasswordEnv)
	if !configured || !present || account.Username == "" {
		return model.Policy{}, fmt.Errorf("MySQL metadata identity account is unavailable")
	}
	requested := make(map[string]struct{}, len(grants))
	for _, grant := range grants {
		if grant.Column == "" || (grant.Usage != "output" && grant.Usage != "reference") {
			return model.Policy{}, fmt.Errorf("invalid MySQL column grant")
		}
		key := grant.Column + "\x00" + grant.Usage
		if _, duplicate := requested[key]; duplicate {
			return model.Policy{}, fmt.Errorf("duplicate MySQL column grant")
		}
		requested[key] = struct{}{}
	}
	var discovered executor.MySQLColumnCatalog
	discover := func(phase context.Context) error {
		lease, err := runtime.business.BindMySQLColumnCatalog(phase, datasource, runtime.secret,
			account.Username, password, schema, table)
		if err != nil {
			return err
		}
		discovered = lease.Catalog()
		return lease.Close()
	}
	revalidate := func(phase context.Context) (store.RevalidatedColumnBinding, error) {
		lease, err := runtime.business.BindMySQLColumnCatalog(phase, datasource, runtime.secret,
			account.Username, password, schema, table)
		if err != nil {
			return store.RevalidatedColumnBinding{}, err
		}
		catalog := lease.Catalog()
		if discovered.Fingerprint == "" || catalog.Fingerprint != discovered.Fingerprint ||
			catalog.ServerUUID != discovered.ServerUUID || catalog.TableID != discovered.TableID {
			_ = lease.Close()
			return store.RevalidatedColumnBinding{}, errors.New("MySQL catalog changed between discovery and revalidation")
		}
		byName := make(map[string]executor.MySQLCatalogColumn, len(catalog.Columns))
		for _, column := range catalog.Columns {
			byName[column.Name] = column
		}
		bindingID := uuid.NewString()
		permissions := make([]model.PolicyColumnPermission, 0, len(grants))
		for _, grant := range grants {
			column, exists := byName[grant.Column]
			if !exists || column.Ordinal <= 0 || column.TypeDigest == "" {
				_ = lease.Close()
				return store.RevalidatedColumnBinding{}, fmt.Errorf("requested MySQL column is unproven")
			}
			permissions = append(permissions, model.PolicyColumnPermission{PolicyID: policyID,
				RelationEnrollmentID: bindingID, ColumnOrdinal: column.Ordinal, ColumnName: column.Name,
				ColumnTypeDigest: column.TypeDigest, Usage: grant.Usage})
		}
		stable := fmt.Sprintf("mysql:%s:%d", catalog.ServerUUID, catalog.TableID)
		fingerprint := catalog.Fingerprint
		return store.RevalidatedColumnBinding{Binding: model.RelationPolicyBinding{
			ID: bindingID, PolicyID: policyID, DatasourceID: datasource.ID,
			SchemaName: catalog.Schema, RelationName: catalog.Table,
			StableObjectID: &stable, CatalogFingerprint: &fingerprint, Status: "healthy", Revision: 1,
		}, Permissions: permissions, Release: lease.Close}, nil
	}
	bound, err := runtime.Store.Policies().FinalizeColumnBindingTwoPhase(ctx, policyID, expectedRevision, discover, revalidate)
	if err != nil {
		return model.Policy{}, err
	}
	if bound.ID != policyID || strings.TrimSpace(bound.ID) == "" {
		return model.Policy{}, fmt.Errorf("MySQL column policy binding was not committed")
	}
	return bound, nil
}
