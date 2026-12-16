package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func impactFixture(t *testing.T) (*Store, model.Policy) {
	t.Helper()
	s := openTestStore(t)
	ctx := context.Background()
	a, d := createPolicyDependencies(t, s)
	stable, fp := "pg:42:70", "private-fingerprint"
	input := model.Policy{
		ID: "impact-orders", AgentID: a.ID, DatasourceID: d.ID, ObjectType: "column", ObjectName: "public.orders", Action: "allow",
		RelationBinding: &model.RelationPolicyBinding{ID: "impact-binding", SchemaName: "public", RelationName: "orders", StableObjectID: &stable, CatalogFingerprint: &fp, Status: "healthy"},
	}
	for i, name := range []string{"account", "phone"} {
		input.ColumnPermissions = append(input.ColumnPermissions, model.PolicyColumnPermission{
			RelationEnrollmentID: "impact-binding", ColumnOrdinal: i + 1, ColumnName: name, ColumnTypeDigest: "private-type-" + name, Usage: "output",
		})
	}
	p, err := s.Policies().Create(ctx, input)
	require.NoError(t, err)
	_, err = s.CreateDataTag(ctx, "admin", "contact", "Customer details")
	require.NoError(t, err)
	for _, n := range []int{2, 1} {
		_, err = s.AttachDataTagColumn(ctx, "admin", "contact", p.ID, n, p.Revision)
		require.NoError(t, err)
	}
	return s, p
}

func TestDataTagImpactReadOnlyAndEnrollmentDrift(t *testing.T) {
	s, p := impactFixture(t)
	ctx := context.Background()
	var before, after int
	require.NoError(t, s.metaDB.QueryRowContext(ctx, "SELECT count(*) FROM management_audit_outbox").Scan(&before))
	result, err := s.DataTagImpact(ctx, "contact")
	require.NoError(t, err)
	require.Equal(t, "Customer details", result.DisplayName)
	require.Len(t, result.Policies, 1)
	group := result.Policies[0]
	require.Equal(t, p.ID, group.PolicyID)
	require.Equal(t, p.AgentID, group.AgentID)
	require.Equal(t, p.DatasourceID, group.DatasourceID)
	require.Equal(t, p.Revision, group.PolicyRevision)
	require.Equal(t, []DataTagImpactColumn{
		{Ordinal: 1, Name: "account", EnrolledRevision: p.Revision, Current: true},
		{Ordinal: 2, Name: "phone", EnrolledRevision: p.Revision, Current: true},
	}, group.Columns)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	for _, hidden := range []string{"private-", "impact-binding", "pg:42:70", "tenant_id", "column_type_digest", "catalog_fingerprint"} {
		require.NotContains(t, string(raw), hidden)
	}
	unchanged, err := s.Policies().Get(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, p.Revision, unchanged.Revision)
	require.Equal(t, p.ColumnPermissions, unchanged.ColumnPermissions)
	require.NoError(t, s.metaDB.QueryRowContext(ctx, "SELECT count(*) FROM management_audit_outbox").Scan(&after))
	require.Equal(t, before, after)

	for _, field := range []string{"column_name", "column_type_digest", "relation_binding_id", "catalog_fingerprint"} {
		t.Run(field, func(t *testing.T) {
			_, err := s.metaDB.ExecContext(ctx, "UPDATE data_tag_policy_columns SET "+field+"='changed' WHERE policy_id=? AND column_ordinal=2", p.ID)
			require.NoError(t, err)
			stale, err := s.DataTagImpact(ctx, "contact")
			require.NoError(t, err)
			require.True(t, stale.Policies[0].Columns[0].Current)
			require.False(t, stale.Policies[0].Columns[1].Current)
			_, err = s.AttachDataTagColumn(ctx, "admin", "contact", p.ID, 2, p.Revision)
			require.NoError(t, err)
		})
	}
	_, err = s.metaDB.ExecContext(ctx, "UPDATE policies SET revision=revision+1 WHERE id=?", p.ID)
	require.NoError(t, err)
	changed, err := s.DataTagImpact(ctx, "contact")
	require.NoError(t, err)
	require.Equal(t, p.Revision+1, changed.Policies[0].PolicyRevision)
	for _, c := range changed.Policies[0].Columns {
		require.Equal(t, p.Revision, c.EnrolledRevision)
		require.False(t, c.Current)
	}
}

func TestDataTagImpactDoesNotExposeAnotherWorkspace(t *testing.T) {
	s, p := impactFixture(t)
	ctx := context.Background()
	_, err := s.RBAC().CreateTenant(ctx, model.Tenant{ID: "impact-other", Name: "Other", Status: "active"})
	require.NoError(t, err)
	foreign, err := WithTenant(ctx, "impact-other")
	require.NoError(t, err)
	_, err = s.DataTagImpact(foreign, "contact")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.CreateDataTag(foreign, "other-admin", "contact", "Local tag")
	require.NoError(t, err)
	// The legacy FK constrains policy ID but not the owner's workspace.
	_, err = s.metaDB.ExecContext(ctx, `INSERT INTO data_tag_policy_columns
 (tenant_id,tag_key,policy_id,column_ordinal,column_name,column_type_digest,relation_binding_id,catalog_fingerprint,policy_revision)
 VALUES ('impact-other','contact',?,1,'must-not-leak','type','binding','opaque',1)`, p.ID)
	require.NoError(t, err)
	other, err := s.DataTagImpact(foreign, "contact")
	require.NoError(t, err)
	require.Equal(t, DataTagImpact{TagKey: "contact", DisplayName: "Local tag", Policies: []DataTagImpactPolicy{}}, other)
	own, err := s.DataTagImpact(ctx, "contact")
	require.NoError(t, err)
	require.Len(t, own.Policies, 1)
	require.Len(t, own.Policies[0].Columns, 2)
	for _, key := range []string{"", "CONTACT", "contact/other"} {
		_, err = s.DataTagImpact(ctx, key)
		require.ErrorIs(t, err, ErrInvalidDataTag)
	}
}

func TestDataTagImpactLimitNeverReturnsPartialResults(t *testing.T) {
	s, p := impactFixture(t)
	ctx := context.Background()
	tx, err := s.metaDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	for i := 3; i <= MaxDataTagImpactColumns; i++ {
		_, err = tx.ExecContext(ctx, `INSERT INTO data_tag_policy_columns
 (tenant_id,tag_key,policy_id,column_ordinal,column_name,column_type_digest,relation_binding_id,catalog_fingerprint,policy_revision)
 VALUES (?,'contact',?,?,?,'type','binding','fp',1)`, DefaultTenantID, p.ID, i, fmt.Sprintf("legacy-%03d", i))
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
	full, err := s.DataTagImpact(ctx, "contact")
	require.NoError(t, err)
	require.Len(t, full.Policies[0].Columns, MaxDataTagImpactColumns)
	_, err = s.metaDB.ExecContext(ctx, `INSERT INTO data_tag_policy_columns
 (tenant_id,tag_key,policy_id,column_ordinal,column_name,column_type_digest,relation_binding_id,catalog_fingerprint,policy_revision)
 VALUES (?,'contact',?,257,'legacy-257','type','binding','fp',1)`, DefaultTenantID, p.ID)
	require.NoError(t, err)
	over, err := s.DataTagImpact(ctx, "contact")
	require.ErrorIs(t, err, ErrDataTagImpactLimit)
	require.Equal(t, DataTagImpact{}, over)
}
