package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/cuipengdba/agentsql/internal/mask"
	"github.com/cuipengdba/agentsql/internal/model"
)

var ErrMaskRuleConflict = errors.New("mask rule normalized scope and column conflict")

// IsMaskRuleConflict reports whether a repository write collided with the
// database-enforced normalized (datasource, schema, table, column) key.
func IsMaskRuleConflict(err error) bool {
	return errors.Is(err, ErrMaskRuleConflict)
}

// MaskRuleRepository provides CRUD operations for mask rules.
type MaskRuleRepository struct {
	repositoryBase
	auditSeparate bool
	outbox        *ManagementAuditOutboxRepository
	applyMu       interface {
		Lock()
		Unlock()
	}
}

// Create inserts a mask rule and returns the stored record.
func (repository *MaskRuleRepository) Create(ctx context.Context, rule model.MaskRule) (model.MaskRule, error) {
	tenantID, err := repository.requireTenant(ctx, "create mask rule")
	if err != nil {
		return model.MaskRule{}, err
	}
	rule = normalizeMaskRuleRangeFields(rule)
	_, err = repository.db.ExecContext(ctx, repository.bind(`
INSERT INTO mask_rules (
  id, tenant_id, datasource_id, schema_name, table_name, column_name, sensitive_type, algo, enabled,
  range_bucket_width, range_bucket_offset, range_granularity
)
VALUES (?, ?, ?, COALESCE(?, ''), COALESCE(?, ''), ?, ?, ?, ?, ?, ?, ?)`),
		rule.ID,
		tenantID,
		optionalString(rule.DatasourceID),
		rule.SchemaName,
		rule.TableName,
		rule.ColumnName,
		rule.SensitiveType,
		rule.Algo,
		rule.Enabled,
		rule.RangeBucketWidth,
		rule.RangeBucketOffset,
		rule.RangeGranularity,
	)
	if err != nil {
		if repository.hasNormalizedKeyConflict(ctx, rule.DatasourceID, rule.SchemaName, rule.TableName, rule.ColumnName, "") {
			return model.MaskRule{}, maskRuleConflictError("create", rule, err)
		}
		return model.MaskRule{}, fmt.Errorf("create mask rule %q: %w", rule.ID, err)
	}
	created, err := repository.Get(ctx, rule.ID)
	if err != nil {
		return model.MaskRule{}, fmt.Errorf("read created mask rule %q: %w", rule.ID, err)
	}
	return created, nil
}

// Get returns a mask rule by ID.
func (repository *MaskRuleRepository) Get(ctx context.Context, id string) (model.MaskRule, error) {
	tenantID, tenantErr := repository.requireTenant(ctx, "get mask rule")
	if tenantErr != nil {
		return model.MaskRule{}, tenantErr
	}
	rule, err := scanMaskRule(repository.db.QueryRowContext(ctx, repository.bind(`
SELECT id, tenant_id, datasource_id, COALESCE(schema_name, ''), COALESCE(table_name, ''), column_name, sensitive_type, algo,
       created_at, updated_at, enabled, range_bucket_width, range_bucket_offset, range_granularity
FROM mask_rules
WHERE id = ? AND tenant_id = ?`), id, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.MaskRule{}, fmt.Errorf("get mask rule %q: %w", id, errors.Join(ErrNotFound, err))
	}
	if err != nil {
		return model.MaskRule{}, fmt.Errorf("get mask rule %q: %w", id, err)
	}
	return rule, nil
}

// ListByDatasource returns datasource-specific and global mask rules, including
// disabled drafts, in stable table and column order.
func (repository *MaskRuleRepository) ListByDatasource(
	ctx context.Context,
	datasourceID string,
) ([]model.MaskRule, error) {
	if ctx == nil {
		return nil, fmt.Errorf("list mask rules: %w", ErrNilContext)
	}
	return repository.listByDatasource(ctx, datasourceID, false)
}

// ListEnabledByDatasource is the runtime-only view used to compile redactors.
func (repository *MaskRuleRepository) ListEnabledByDatasource(
	ctx context.Context,
	datasourceID string,
) ([]model.MaskRule, error) {
	return repository.listByDatasource(ctx, datasourceID, true)
}

func (repository *MaskRuleRepository) listByDatasource(
	ctx context.Context,
	datasourceID string,
	enabledOnly bool,
) ([]model.MaskRule, error) {
	return repository.listByDatasourceWith(ctx, repository.db, datasourceID, enabledOnly, 0)
}

func (repository *MaskRuleRepository) listByDatasourceWith(
	ctx context.Context, queryer policyQueryer, datasourceID string, enabledOnly bool, limit int,
) ([]model.MaskRule, error) {
	if ctx == nil {
		return nil, fmt.Errorf("list mask rules: %w", ErrNilContext)
	}
	tenantID, err := repository.requireTenant(ctx, "list mask rules")
	if err != nil {
		return nil, err
	}
	enabledClause := ""
	if enabledOnly {
		enabledClause = " AND enabled = ?"
	}
	query := `
SELECT id, tenant_id, datasource_id, COALESCE(schema_name, ''), COALESCE(table_name, ''), column_name, sensitive_type, algo,
       created_at, updated_at, enabled, range_bucket_width, range_bucket_offset, range_granularity
FROM mask_rules
WHERE tenant_id = ? AND (datasource_id = ? OR datasource_id IS NULL OR TRIM(datasource_id) = '')` + enabledClause + `
ORDER BY schema_name ASC, table_name ASC, column_name ASC, id ASC`
	args := []any{tenantID, datasourceID}
	if enabledOnly {
		args = append(args, true)
	}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := queryer.QueryContext(ctx, repository.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list mask rules for datasource %q: %w", datasourceID, err)
	}
	rules := make([]model.MaskRule, 0)
	for rows.Next() {
		rule, err := scanMaskRule(rows)
		if err != nil {
			return nil, fmt.Errorf(
				"scan mask rules for datasource %q: %w",
				datasourceID,
				closeMaskRuleRowsAfterError(rows, err),
			)
		}
		rules = append(rules, rule)
	}
	iterationError := rows.Err()
	closeError := rows.Close()
	if iterationError != nil || closeError != nil {
		return nil, fmt.Errorf(
			"finish mask rules for datasource %q: %w",
			datasourceID,
			errors.Join(iterationError, closeError),
		)
	}
	return rules, nil
}

// List returns all mask rules ordered by table and column.
func (repository *MaskRuleRepository) List(ctx context.Context) ([]model.MaskRule, error) {
	if ctx == nil {
		return nil, fmt.Errorf("list mask rules: %w", ErrNilContext)
	}
	tenantID, err := repository.requireTenant(ctx, "list mask rules")
	if err != nil {
		return nil, err
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(`
SELECT id, tenant_id, datasource_id, COALESCE(schema_name, ''), COALESCE(table_name, ''), column_name, sensitive_type, algo,
       created_at, updated_at, enabled, range_bucket_width, range_bucket_offset, range_granularity
FROM mask_rules
WHERE tenant_id = ?
ORDER BY schema_name ASC, table_name ASC, column_name ASC, id ASC`), tenantID)
	if err != nil {
		return nil, fmt.Errorf("list mask rules: %w", err)
	}
	rules := make([]model.MaskRule, 0)
	for rows.Next() {
		rule, err := scanMaskRule(rows)
		if err != nil {
			return nil, fmt.Errorf("scan mask rules: %w", closeMaskRuleRowsAfterError(rows, err))
		}
		rules = append(rules, rule)
	}
	iterationError := rows.Err()
	closeError := rows.Close()
	if iterationError != nil || closeError != nil {
		return nil, fmt.Errorf("finish mask rules: %w", errors.Join(iterationError, closeError))
	}
	return rules, nil
}

// Update replaces mutable mask-rule fields and returns the stored record.
func (repository *MaskRuleRepository) Update(ctx context.Context, rule model.MaskRule) (model.MaskRule, error) {
	tenantID, tenantErr := repository.requireTenant(ctx, "update mask rule")
	if tenantErr != nil {
		return model.MaskRule{}, tenantErr
	}
	rule = normalizeMaskRuleRangeFields(rule)
	result, err := repository.db.ExecContext(ctx, repository.bind(`
UPDATE mask_rules
SET datasource_id = ?, schema_name = COALESCE(?, ''), table_name = COALESCE(?, ''), column_name = ?, sensitive_type = ?,
    algo = ?, enabled = ?, range_bucket_width = ?, range_bucket_offset = ?,
    range_granularity = ?, updated_at = CURRENT_TIMESTAMP
WHERE id = ? AND tenant_id = ?`),
		optionalString(rule.DatasourceID),
		rule.SchemaName,
		rule.TableName,
		rule.ColumnName,
		rule.SensitiveType,
		rule.Algo,
		rule.Enabled,
		rule.RangeBucketWidth,
		rule.RangeBucketOffset,
		rule.RangeGranularity,
		rule.ID,
		tenantID,
	)
	if err != nil {
		if repository.hasNormalizedKeyConflict(ctx, rule.DatasourceID, rule.SchemaName, rule.TableName, rule.ColumnName, rule.ID) {
			return model.MaskRule{}, maskRuleConflictError("update", rule, err)
		}
		return model.MaskRule{}, fmt.Errorf("update mask rule %q: %w", rule.ID, err)
	}
	if err := checkRowsAffected(result, "mask rule", rule.ID); err != nil {
		return model.MaskRule{}, fmt.Errorf("update mask rule %q: %w", rule.ID, err)
	}
	updated, err := repository.Get(ctx, rule.ID)
	if err != nil {
		return model.MaskRule{}, fmt.Errorf("read updated mask rule %q: %w", rule.ID, err)
	}
	return updated, nil
}

// Delete removes a mask rule by ID.
func (repository *MaskRuleRepository) Delete(ctx context.Context, id string) error {
	tenantID, err := repository.requireTenant(ctx, "delete mask rule")
	if err != nil {
		return err
	}
	result, err := repository.db.ExecContext(ctx, repository.bind("DELETE FROM mask_rules WHERE id = ? AND tenant_id = ?"), id, tenantID)
	if err != nil {
		return fmt.Errorf("delete mask rule %q: %w", id, err)
	}
	if err := checkRowsAffected(result, "mask rule", id); err != nil {
		return fmt.Errorf("delete mask rule %q: %w", id, err)
	}
	return nil
}

func scanMaskRule(scanner rowScanner) (model.MaskRule, error) {
	var rule model.MaskRule
	var datasourceID sql.NullString
	var rangeBucketWidth, rangeBucketOffset sql.NullInt64
	var rangeGranularity sql.NullString
	var createdAt, updatedAt databaseTimestamp
	if err := scanner.Scan(
		&rule.ID,
		&rule.TenantID,
		&datasourceID,
		&rule.SchemaName,
		&rule.TableName,
		&rule.ColumnName,
		&rule.SensitiveType,
		&rule.Algo,
		&createdAt,
		&updatedAt,
		&rule.Enabled,
		&rangeBucketWidth,
		&rangeBucketOffset,
		&rangeGranularity,
	); err != nil {
		return model.MaskRule{}, fmt.Errorf("scan mask rule: %w", err)
	}

	rule.DatasourceID = stringPointer(datasourceID)
	rule.RangeBucketWidth = int64Pointer(rangeBucketWidth)
	rule.RangeBucketOffset = int64Pointer(rangeBucketOffset)
	rule.RangeGranularity = stringPointer(rangeGranularity)
	var err error
	rule.CreatedAt, err = createdAt.required("mask_rules.created_at")
	if err != nil {
		return model.MaskRule{}, fmt.Errorf("scan mask rule: %w", err)
	}
	rule.UpdatedAt, err = updatedAt.required("mask_rules.updated_at")
	if err != nil {
		return model.MaskRule{}, fmt.Errorf("scan mask rule: %w", err)
	}
	return rule, nil
}

func normalizeMaskRuleRangeFields(rule model.MaskRule) model.MaskRule {
	if rule.Algo != string(mask.AlgoRange) {
		rule.RangeBucketWidth = nil
		rule.RangeBucketOffset = nil
		rule.RangeGranularity = nil
		return rule
	}
	switch mask.SensitiveType(rule.SensitiveType) {
	case mask.TypeNumber:
		rule.RangeGranularity = nil
	case mask.TypeDate:
		rule.RangeBucketWidth = nil
		rule.RangeBucketOffset = nil
	}
	return rule
}

func (repository *MaskRuleRepository) hasNormalizedKeyConflict(
	ctx context.Context,
	datasourceID *string,
	schemaName string,
	tableName string,
	columnName string,
	excludeID string,
) bool {
	tenantID, tenantErr := repository.requireTenant(ctx, "check mask rule conflict")
	if tenantErr != nil {
		return false
	}
	trimFunction := "TRIM"
	if repository.dialect == DialectPostgres {
		trimFunction = "BTRIM"
	}
	query := fmt.Sprintf(`
SELECT COUNT(*)
FROM mask_rules
WHERE COALESCE(NULLIF(%[1]s(datasource_id),''),'') = ?
  AND tenant_id = ?
  AND schema_name = ?
  AND table_name = ?
  AND LOWER(%[1]s(column_name)) = LOWER(%[1]s(?))
  AND id <> ?`, trimFunction)
	scope := ""
	if datasourceID != nil {
		scope = strings.TrimSpace(*datasourceID)
	}
	var count int
	err := repository.db.QueryRowContext(
		ctx, repository.bind(query), scope, tenantID, schemaName, tableName, columnName, excludeID,
	).Scan(&count)
	return err == nil && count != 0
}

func maskRuleConflictError(operation string, rule model.MaskRule, cause error) error {
	scope := ""
	if rule.DatasourceID != nil {
		scope = strings.TrimSpace(*rule.DatasourceID)
	}
	return fmt.Errorf(
		"%s mask rule %q: %w: scope=%q schema=%q table=%q column=%q: %v",
		operation,
		rule.ID,
		ErrMaskRuleConflict,
		scope,
		rule.SchemaName,
		rule.TableName,
		strings.ToLower(strings.TrimSpace(rule.ColumnName)),
		cause,
	)
}

func closeMaskRuleRowsAfterError(rows *sql.Rows, cause error) error {
	if err := rows.Close(); err != nil {
		return errors.Join(cause, fmt.Errorf("close mask rule rows: %w", err))
	}
	return cause
}
