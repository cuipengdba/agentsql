package store

import (
	"context"
	"errors"
	"testing"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/stretchr/testify/require"
)

func TestTaggedPolicyRestrictionRejectsStaleProofAndOnlyRemovesReviewedColumns(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	agent, datasource := createPolicyDependencies(t, s)
	stableID, fingerprint := "pg:123:456", "reviewed-catalog"
	input := model.Policy{
		ID: "tagged-policy", AgentID: agent.ID, DatasourceID: datasource.ID,
		ObjectType: "column", ObjectName: "public.orders", Action: "allow",
		RelationBinding: &model.RelationPolicyBinding{
			ID: "tagged-binding", SchemaName: "public", RelationName: "orders",
			StableObjectID: &stableID, CatalogFingerprint: &fingerprint, Status: "healthy",
		},
	}
	for index, name := range []string{"id", "customer_email"} {
		for _, usage := range []string{"output", "reference"} {
			input.ColumnPermissions = append(input.ColumnPermissions, model.PolicyColumnPermission{
				RelationEnrollmentID: "tagged-binding", ColumnOrdinal: index + 1,
				ColumnName: name, ColumnTypeDigest: "type-" + name, Usage: usage,
			})
		}
	}
	policy, err := s.Policies().Create(ctx, input)
	require.NoError(t, err)
	_, err = s.CreateDataTag(ctx, "workspace-admin", "contact", "Contact information")
	require.NoError(t, err)
	_, err = s.AttachDataTagColumn(ctx, "workspace-admin", "contact", policy.ID, 2, policy.Revision)
	require.NoError(t, err)

	preview, err := s.PreviewTaggedPolicyRestriction(ctx, "contact", policy.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"customer_email"}, preview.RemoveColumns)
	require.Equal(t, []string{"id"}, preview.RetainColumns)

	catalogChanged := errors.New("catalog verification failed")
	_, err = s.ApplyTaggedPolicyRestriction(ctx, "workspace-admin", "contact", policy.ID, preview.Digest,
		func(context.Context, model.Datasource, model.Policy) (func() error, error) {
			return nil, catalogChanged
		})
	require.ErrorIs(t, err, catalogChanged)
	rechecked, err := s.Policies().Get(ctx, policy.ID)
	require.NoError(t, err)
	require.Equal(t, policy.Revision, rechecked.Revision)
	require.Equal(t, policy.ColumnPermissions, rechecked.ColumnPermissions)

	released := false
	result, err := s.ApplyTaggedPolicyRestriction(ctx, "workspace-admin", "contact", policy.ID, preview.Digest,
		func(_ context.Context, ds model.Datasource, current model.Policy) (func() error, error) {
			require.Equal(t, datasource.ID, ds.ID)
			require.Equal(t, policy.Revision, current.Revision)
			return func() error { released = true; return nil }, nil
		})
	require.NoError(t, err)
	require.True(t, released)
	require.Equal(t, policy.Revision+1, result.AppliedRevision)
	rechecked, err = s.Policies().Get(ctx, policy.ID)
	require.NoError(t, err)
	require.Equal(t, result.AppliedRevision, rechecked.Revision)
	require.Equal(t, policy.AgentID, rechecked.AgentID)
	require.Equal(t, policy.RelationBindingID, rechecked.RelationBindingID)
	require.True(t, rechecked.LegacyUnrepresentable)
	require.Nil(t, rechecked.Columns)
	require.Len(t, rechecked.ColumnPermissions, 2)
	for _, permission := range rechecked.ColumnPermissions {
		require.Equal(t, "id", permission.ColumnName)
		require.Equal(t, result.AppliedRevision, permission.ParentRevision)
	}
	_, err = s.PreviewTaggedPolicyRestriction(ctx, "contact", policy.ID)
	require.ErrorIs(t, err, ErrTaggedColumnRevision)
}
