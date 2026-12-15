package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/cuipengdba/agentsql/internal/model"
)

const MaxTaggedPolicyColumns = 128

// TaggedPolicyRestriction describes removal from one enrolled column policy.
// It does not describe effective access granted by other policies.
type TaggedPolicyRestriction struct {
	TagKey          string   `json:"tag_key"`
	PolicyID        string   `json:"policy_id"`
	AgentID         string   `json:"agent_id"`
	DatasourceID    string   `json:"datasource_id"`
	ObjectName      string   `json:"object_name"`
	PolicyRevision  int64    `json:"policy_revision"`
	RemoveColumns   []string `json:"remove_columns"`
	RetainColumns   []string `json:"retain_columns"`
	Digest          string   `json:"digest"`
	AppliedRevision int64    `json:"applied_revision,omitempty"`
}

// PreviewTaggedPolicyRestriction reads one consistent proposal from current
// metadata. A proposal alone cannot mutate a policy.
func (s *Store) PreviewTaggedPolicyRestriction(ctx context.Context, tagKey, policyID string) (TaggedPolicyRestriction, error) {
	if !dataTagKey.MatchString(tagKey) || policyID == "" {
		return TaggedPolicyRestriction{}, ErrInvalidDataTag
	}
	repo := s.Policies()
	var options *sql.TxOptions
	if repo.dialect == DialectPostgres {
		options = &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	}
	tx, err := repo.db.BeginTx(ctx, options)
	if err != nil {
		return TaggedPolicyRestriction{}, err
	}
	defer tx.Rollback()
	plan, _, err := repo.taggedRestriction(ctx, tx, tagKey, policyID)
	return plan, err
}

// ApplyTaggedPolicyRestriction serializes against policy and tag mutations,
// repeats the preview and retains the business catalog lease through commit.
func (s *Store) ApplyTaggedPolicyRestriction(ctx context.Context, actorID, tagKey, policyID, digest string,
	revalidate func(context.Context, model.Datasource, model.Policy) (func() error, error),
) (TaggedPolicyRestriction, error) {
	if actorID == "" || !dataTagKey.MatchString(tagKey) || policyID == "" || len(digest) != sha256.Size*2 || revalidate == nil {
		return TaggedPolicyRestriction{}, ErrInvalidDataTag
	}
	repo := s.Policies()
	tx, err := repo.beginMutation(ctx)
	if err != nil {
		return TaggedPolicyRestriction{}, err
	}
	var release func() error
	defer func() {
		_ = tx.Rollback()
		if release != nil {
			_ = release()
		}
	}()
	if _, err := repo.lockPolicy(ctx, tx, policyID); err != nil {
		return TaggedPolicyRestriction{}, err
	}
	plan, policy, err := repo.taggedRestriction(ctx, tx, tagKey, policyID)
	if err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if plan.Digest != digest {
		return TaggedPolicyRestriction{}, ErrTaggedColumnRevision
	}
	if repo.dialect == DialectPostgres {
		var found int
		err := tx.QueryRowContext(ctx, repo.bind(`SELECT 1 FROM datasources WHERE tenant_id=? AND id=? FOR SHARE`),
			policy.TenantID, policy.DatasourceID).Scan(&found)
		if err != nil {
			return TaggedPolicyRestriction{}, err
		}
	}
	datasource, err := s.Datasources().getWith(ctx, tx, policy.DatasourceID)
	if err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if datasource.DBType != "postgres" {
		return TaggedPolicyRestriction{}, ErrTaggedColumnRevision
	}
	release, err = revalidate(ctx, datasource, policy)
	if err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if release == nil {
		return TaggedPolicyRestriction{}, ErrTaggedColumnRevision
	}
	remove := make(map[string]bool, len(plan.RemoveColumns))
	for _, column := range plan.RemoveColumns {
		remove[column] = true
	}
	remaining := make([]model.PolicyColumnPermission, 0, len(policy.ColumnPermissions))
	for _, permission := range policy.ColumnPermissions {
		if !remove[permission.ColumnName] {
			remaining = append(remaining, permission)
		}
	}
	policy.ColumnPermissions = remaining
	policy.Columns = nil
	policy.LegacyUnrepresentable = true
	plan.AppliedRevision = policy.Revision + 1
	result, err := tx.ExecContext(ctx, repo.bind(`UPDATE policies
SET columns=NULL,legacy_unrepresentable=TRUE,updated_at=CURRENT_TIMESTAMP
WHERE tenant_id=? AND id=? AND revision=?`), policy.TenantID, policy.ID, policy.Revision)
	if err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return TaggedPolicyRestriction{}, errors.Join(ErrTaggedColumnRevision, err)
	}
	if err := repo.replaceChildren(ctx, tx, policy, plan.AppliedRevision); err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if _, err := tx.ExecContext(ctx, repo.bind("UPDATE policies SET revision=? WHERE tenant_id=? AND id=?"),
		plan.AppliedRevision, policy.TenantID, policy.ID); err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if err := s.appendDataTagAudit(ctx, tx, "data_tag.restrict_policy", actorID, plan); err != nil {
		return TaggedPolicyRestriction{}, err
	}
	if err := tx.Commit(); err != nil {
		return TaggedPolicyRestriction{}, err
	}
	return plan, nil
}

func (repo *PolicyRepository) taggedRestriction(ctx context.Context, tx *sql.Tx, tagKey, policyID string) (TaggedPolicyRestriction, model.Policy, error) {
	tenantID, err := repo.requireTenant(ctx, "review data tag policy change")
	if err != nil {
		return TaggedPolicyRestriction{}, model.Policy{}, err
	}
	policy, err := scanPolicy(tx.QueryRowContext(ctx, repo.bind(policySelect+` WHERE id=? AND tenant_id=?`), policyID, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return TaggedPolicyRestriction{}, model.Policy{}, ErrNotFound
	}
	if err != nil {
		return TaggedPolicyRestriction{}, model.Policy{}, err
	}
	if policy.ObjectType != "column" || policy.Action != "allow" || policy.RowFilter != nil || policy.RelationBindingID == nil {
		return TaggedPolicyRestriction{}, model.Policy{}, ErrTaggedColumnRevision
	}
	policies := []model.Policy{policy}
	if err := repo.loadChildrenWith(ctx, tx, policies); err != nil {
		return TaggedPolicyRestriction{}, model.Policy{}, err
	}
	policy = policies[0]
	binding := policy.RelationBinding
	if binding == nil || binding.ID != *policy.RelationBindingID || binding.Status != "healthy" ||
		binding.StableObjectID == nil || binding.CatalogFingerprint == nil || len(policy.ColumnStaging) != 0 {
		return TaggedPolicyRestriction{}, model.Policy{}, ErrTaggedColumnRevision
	}
	permissions := make(map[int]model.PolicyColumnPermission)
	for _, permission := range policy.ColumnPermissions {
		if permission.RelationEnrollmentID != binding.ID || permission.ParentRevision != policy.Revision {
			return TaggedPolicyRestriction{}, model.Policy{}, ErrTaggedColumnRevision
		}
		if permission.Usage == "output" {
			permissions[permission.ColumnOrdinal] = permission
		}
	}
	if len(permissions) > MaxTaggedPolicyColumns {
		return TaggedPolicyRestriction{}, model.Policy{}, ErrInvalidDataTag
	}
	rows, err := tx.QueryContext(ctx, repo.bind(`SELECT column_ordinal,column_name,column_type_digest,relation_binding_id,catalog_fingerprint,policy_revision
FROM data_tag_policy_columns WHERE tenant_id=? AND tag_key=? AND policy_id=? ORDER BY column_ordinal LIMIT ?`),
		tenantID, tagKey, policyID, MaxTaggedPolicyColumns+1)
	if err != nil {
		return TaggedPolicyRestriction{}, model.Policy{}, err
	}
	defer rows.Close()
	plan := TaggedPolicyRestriction{TagKey: tagKey, PolicyID: policyID, AgentID: policy.AgentID,
		DatasourceID: policy.DatasourceID, ObjectName: policy.ObjectName, PolicyRevision: policy.Revision}
	remove := make(map[int]bool)
	for rows.Next() {
		var ordinal int
		var name, columnType, bindingID, fingerprint string
		var revision int64
		if err := rows.Scan(&ordinal, &name, &columnType, &bindingID, &fingerprint, &revision); err != nil {
			return TaggedPolicyRestriction{}, model.Policy{}, err
		}
		permission, valid := permissions[ordinal]
		if !valid || name != permission.ColumnName || columnType != permission.ColumnTypeDigest || bindingID != binding.ID ||
			revision != policy.Revision || fingerprint != *binding.CatalogFingerprint {
			return TaggedPolicyRestriction{}, model.Policy{}, ErrTaggedColumnRevision
		}
		remove[ordinal] = true
		plan.RemoveColumns = append(plan.RemoveColumns, name)
	}
	if err := rows.Err(); err != nil {
		return TaggedPolicyRestriction{}, model.Policy{}, err
	}
	if len(remove) == 0 || len(remove) == len(permissions) {
		return TaggedPolicyRestriction{}, model.Policy{}, ErrTaggedColumnRevision
	}
	for _, permission := range policy.ColumnPermissions {
		if permission.Usage == "output" && !remove[permission.ColumnOrdinal] {
			plan.RetainColumns = append(plan.RetainColumns, permission.ColumnName)
		}
	}
	proposal, err := json.Marshal(struct {
		TenantID    string
		BindingID   string
		Fingerprint string
		Plan        TaggedPolicyRestriction
	}{tenantID, binding.ID, *binding.CatalogFingerprint, plan})
	if err != nil {
		return TaggedPolicyRestriction{}, model.Policy{}, err
	}
	hash := sha256.Sum256(proposal)
	plan.Digest = hex.EncodeToString(hash[:])
	return plan, policy, nil
}
