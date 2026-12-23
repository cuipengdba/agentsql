package bootstrap

import (
	"context"
	"errors"
	"strings"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/store"
)

// RestrictTaggedPolicy verifies the current enrolled columns without executing
// a business query and keeps the relation locked until the policy is committed.
func (runtime *Runtime) RestrictTaggedPolicy(ctx context.Context, actorID, tagKey, policyID, digest string) (store.TaggedPolicyRestriction, error) {
	if runtime == nil || runtime.Store == nil || runtime.business == nil {
		return store.TaggedPolicyRestriction{}, errors.New("PostgreSQL column verification is unavailable")
	}
	return runtime.Store.ApplyTaggedPolicyRestriction(ctx, actorID, tagKey, policyID, digest, runtime.verifyTaggedPolicy)
}

func (runtime *Runtime) verifyTaggedPolicy(ctx context.Context, datasource model.Datasource, policy model.Policy) (func() error, error) {
	return runtime.verifyEnrolledPolicy(ctx, datasource, policy, nil)
}

// VerifyMCPScopeColumns keeps the catalog lease until the metadata commit.
// No user-supplied SQL or business rows are involved in this check.
func (runtime *Runtime) VerifyMCPScopeColumns(ctx context.Context, datasource model.Datasource, policy model.Policy, required map[string][]string) (func() error, error) {
	if runtime == nil || runtime.business == nil || len(required) == 0 || runtime.B2Status().State != B2StateActive || !runtime.B2Ready() {
		return nil, store.ErrTaggedColumnRevision
	}
	if datasource.DBType == "mysql" {
		return runtime.verifyMySQLMCPScope(ctx, datasource, policy, required)
	}
	if datasource.DBType != "postgres" {
		return nil, store.ErrTaggedColumnRevision
	}
	return runtime.verifyEnrolledPolicy(ctx, datasource, policy, required)
}

func (runtime *Runtime) verifyEnrolledPolicy(ctx context.Context, datasource model.Datasource, policy model.Policy, required map[string][]string) (func() error, error) {
	binding := policy.RelationBinding
	if binding == nil || binding.CatalogFingerprint == nil || binding.StableObjectID == nil {
		return nil, store.ErrTaggedColumnRevision
	}
	columns := make(map[int]model.PolicyColumnPermission)
	projection := make([]string, 0)
	for _, permission := range policy.ColumnPermissions {
		if prior, exists := columns[permission.ColumnOrdinal]; exists {
			if prior.ColumnName != permission.ColumnName || prior.ColumnTypeDigest != permission.ColumnTypeDigest {
				return nil, store.ErrTaggedColumnRevision
			}
			continue
		}
		if len(columns) == store.MaxTaggedPolicyColumns {
			return nil, store.ErrTaggedColumnRevision
		}
		columns[permission.ColumnOrdinal] = permission
		projection = append(projection, quoteEnrolledPostgresIdentifier(permission.ColumnName))
	}
	relationName := quoteEnrolledPostgresIdentifier(binding.SchemaName) + "." + quoteEnrolledPostgresIdentifier(binding.RelationName)
	proof := "SELECT " + strings.Join(projection, ", ") + " FROM " + relationName
	lease, err := runtime.business.BindPostgresPolicySelect(ctx, datasource, runtime.secret, proof, executor.DefaultLimits)
	if err != nil {
		return nil, errors.Join(store.ErrTaggedColumnRevision, err)
	}
	enrollment := lease.Enrollment
	if len(enrollment.Relations) != 1 || enrollment.StatementClass != "SELECT" || len(enrollment.WriteTargets) != 0 {
		_ = lease.Close()
		return nil, store.ErrTaggedColumnRevision
	}
	relation := enrollment.Relations[0]
	if relation.Kind != 'r' || relation.CatalogFingerprint != *binding.CatalogFingerprint ||
		executor.PostgresStableObjectID(relation.DatabaseOID, relation.RelationOID) != *binding.StableObjectID {
		_ = lease.Close()
		return nil, store.ErrTaggedColumnRevision
	}
	proven := make(map[int]bool, len(columns))
	references := make(map[string]bool)
	for _, use := range enrollment.ColumnUses {
		ordinal := int(use.Attnum)
		column, ok := columns[ordinal]
		if !ok || use.RelationOID != relation.RelationOID || column.ColumnName != use.Name ||
			column.ColumnTypeDigest != executor.PostgresColumnTypeDigest(use.TypeOID, use.TypeModifier, use.CollationOID) {
			_ = lease.Close()
			return nil, store.ErrTaggedColumnRevision
		}
		if use.Usage == "output" {
			proven[ordinal] = true
			if _, needed := required[use.Name]; needed && (use.TypeOID == 25 || use.TypeOID == 1043) &&
				(use.CollationOID == 100 || use.CollationOID == 950 || use.CollationOID == 951) {
				references[use.Name] = true
			}
		}
	}
	if len(proven) != len(columns) || len(references) != len(required) {
		_ = lease.Close()
		return nil, store.ErrTaggedColumnRevision
	}
	return lease.Close, nil
}
