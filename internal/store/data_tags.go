package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/google/uuid"
)

var (
	ErrInvalidDataTag       = errors.New("invalid data tag")
	ErrDataTagConflict      = errors.New("data tag already exists")
	ErrTaggedColumnRevision = errors.New("column enrollment or policy revision has changed")
)

var dataTagKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func (store *Store) CreateDataTag(ctx context.Context, actorID, key, displayName string) (model.DataTag, error) {
	if actorID == "" || !dataTagKey.MatchString(key) || displayName == "" || len(displayName) > 160 ||
		strings.TrimSpace(displayName) != displayName || strings.IndexFunc(displayName, unicode.IsControl) >= 0 {
		return model.DataTag{}, ErrInvalidDataTag
	}
	repository := store.Policies()
	tenantID, err := repository.requireTenant(ctx, "create data tag")
	if err != nil {
		return model.DataTag{}, err
	}
	tx, err := repository.beginMutation(ctx)
	if err != nil {
		return model.DataTag{}, err
	}
	defer tx.Rollback()
	tag := model.DataTag{Key: key, DisplayName: displayName}
	var timestamp databaseTimestamp
	err = tx.QueryRowContext(ctx, repository.bind(`
INSERT INTO data_tags (tenant_id,tag_key,display_name) VALUES (?,?,?)
ON CONFLICT (tenant_id,tag_key) DO NOTHING RETURNING created_at`), tenantID, key, displayName).Scan(&timestamp)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DataTag{}, ErrDataTagConflict
	}
	if err != nil {
		return model.DataTag{}, err
	}
	if tag.CreatedAt, err = timestamp.required("data_tags.created_at"); err != nil {
		return model.DataTag{}, err
	}
	if err := store.appendDataTagAudit(ctx, tx, "data_tag.create", actorID, tag); err != nil {
		return model.DataTag{}, err
	}
	return tag, tx.Commit()
}

func (store *Store) ListDataTags(ctx context.Context, after string, limit int) ([]model.DataTag, error) {
	if limit < 1 || limit > 100 || after != "" && !dataTagKey.MatchString(after) {
		return nil, ErrInvalidDataTag
	}
	repository := store.Policies()
	tenantID, err := repository.requireTenant(ctx, "list data tags")
	if err != nil {
		return nil, err
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(`
SELECT tag_key,display_name,created_at FROM data_tags WHERE tenant_id=? AND tag_key>? ORDER BY tag_key LIMIT ?`),
		tenantID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := make([]model.DataTag, 0)
	for rows.Next() {
		var tag model.DataTag
		var created databaseTimestamp
		if err := rows.Scan(&tag.Key, &tag.DisplayName, &created); err != nil {
			return nil, err
		}
		if tag.CreatedAt, err = created.required("data_tags.created_at"); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

func (store *Store) AttachDataTagColumn(ctx context.Context, actorID, tagKey, policyID string, ordinal int, revision int64) (model.TaggedPolicyColumn, error) {
	if actorID == "" || !dataTagKey.MatchString(tagKey) || policyID == "" || ordinal < 1 || revision < 1 {
		return model.TaggedPolicyColumn{}, ErrInvalidDataTag
	}
	repository := store.Policies()
	tenantID, err := repository.requireTenant(ctx, "tag an enrolled policy column")
	if err != nil {
		return model.TaggedPolicyColumn{}, err
	}
	tx, err := repository.beginMutation(ctx)
	if err != nil {
		return model.TaggedPolicyColumn{}, err
	}
	defer tx.Rollback()
	// The association is derived from enrolled metadata at the requested
	// revision. Names, fingerprints and column types never come from the caller.
	row := tx.QueryRowContext(ctx, repository.bind(`
INSERT INTO data_tag_policy_columns (tenant_id,tag_key,policy_id,column_ordinal,column_name,column_type_digest,
  relation_binding_id,catalog_fingerprint,policy_revision)
SELECT p.tenant_id,t.tag_key,p.id,cp.column_ordinal,cp.column_name,cp.column_type_digest,b.id,b.catalog_fingerprint,p.revision
FROM policies p
JOIN data_tags t ON t.tenant_id=p.tenant_id AND t.tag_key=?
JOIN datasources d ON d.id=p.datasource_id AND d.tenant_id=p.tenant_id AND d.db_type='postgres'
JOIN relation_policy_bindings b ON b.id=p.relation_binding_id AND b.policy_id=p.id AND b.tenant_id=p.tenant_id
JOIN policy_column_permissions cp ON cp.policy_id=p.id AND cp.tenant_id=p.tenant_id AND cp.relation_enrollment_id=b.id
WHERE p.tenant_id=? AND p.id=? AND p.revision=? AND p.action='allow' AND b.status='healthy'
  AND b.catalog_fingerprint IS NOT NULL AND b.catalog_fingerprint<>'' AND b.stable_object_id IS NOT NULL
  AND cp.column_ordinal=? AND cp.usage='output' AND cp.parent_revision=p.revision
ON CONFLICT (tenant_id,tag_key,policy_id,column_ordinal) DO UPDATE SET
  column_name=excluded.column_name,column_type_digest=excluded.column_type_digest,relation_binding_id=excluded.relation_binding_id,
  catalog_fingerprint=excluded.catalog_fingerprint,policy_revision=excluded.policy_revision
RETURNING tag_key,policy_id,column_ordinal,column_name,column_type_digest,relation_binding_id,catalog_fingerprint,
  policy_revision,created_at,1`), tagKey, tenantID, policyID, revision, ordinal)
	column, err := scanTaggedColumn(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.TaggedPolicyColumn{}, ErrTaggedColumnRevision
	}
	if err != nil {
		return model.TaggedPolicyColumn{}, err
	}
	if err := store.appendDataTagAudit(ctx, tx, "data_tag.attach_column", actorID, column); err != nil {
		return model.TaggedPolicyColumn{}, err
	}
	return column, tx.Commit()
}

func (store *Store) ListTaggedPolicyColumns(ctx context.Context, tagKey, policyID string, limit int) ([]model.TaggedPolicyColumn, error) {
	if !dataTagKey.MatchString(tagKey) || limit < 1 || limit > 1000 {
		return nil, ErrInvalidDataTag
	}
	repository := store.Policies()
	tenantID, err := repository.requireTenant(ctx, "list tagged policy columns")
	if err != nil {
		return nil, err
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(`
SELECT a.tag_key,a.policy_id,a.column_ordinal,a.column_name,a.column_type_digest,a.relation_binding_id,
  a.catalog_fingerprint,a.policy_revision,a.created_at,
  CASE WHEN EXISTS (
    SELECT 1 FROM policies p
    JOIN relation_policy_bindings b ON b.id=p.relation_binding_id AND b.policy_id=p.id AND b.tenant_id=p.tenant_id
    JOIN policy_column_permissions cp ON cp.policy_id=p.id AND cp.tenant_id=p.tenant_id AND cp.relation_enrollment_id=b.id
    WHERE p.tenant_id=a.tenant_id AND p.id=a.policy_id AND p.revision=a.policy_revision AND p.action='allow'
    AND b.id=a.relation_binding_id AND b.status='healthy' AND b.catalog_fingerprint=a.catalog_fingerprint
    AND cp.column_ordinal=a.column_ordinal AND cp.column_name=a.column_name AND cp.column_type_digest=a.column_type_digest
    AND cp.parent_revision=p.revision AND cp.usage='output'
  ) THEN 1 ELSE 0 END
FROM data_tag_policy_columns a WHERE a.tenant_id=? AND a.tag_key=? AND (?='' OR a.policy_id=?)
ORDER BY a.policy_id,a.column_ordinal LIMIT ?`), tenantID, tagKey, policyID, policyID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := make([]model.TaggedPolicyColumn, 0)
	for rows.Next() {
		column, err := scanTaggedColumn(rows)
		if err != nil {
			return nil, err
		}
		columns = append(columns, column)
	}
	return columns, rows.Err()
}

func scanTaggedColumn(row rowScanner) (model.TaggedPolicyColumn, error) {
	var item model.TaggedPolicyColumn
	var created databaseTimestamp
	var current int
	if err := row.Scan(&item.TagKey, &item.PolicyID, &item.ColumnOrdinal, &item.ColumnName, &item.ColumnTypeDigest,
		&item.RelationBindingID, &item.CatalogFingerprint, &item.PolicyRevision, &created, &current); err != nil {
		return model.TaggedPolicyColumn{}, err
	}
	parsed, err := created.required("data_tag_policy_columns.created_at")
	item.CreatedAt = parsed
	item.Current = current != 0
	return item, err
}

func (store *Store) appendDataTagAudit(ctx context.Context, tx *sql.Tx, action, actorID string, details any) error {
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return store.Outbox().Append(ctx, tx, model.ManagementAuditOutbox{
		EventUUID: uuid.NewString(), Action: action, ActorType: "admin", ActorID: actorID, DetailsJSON: string(payload),
	})
}
