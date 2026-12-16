package store

import (
	"context"
	"errors"
)

const MaxDataTagImpactColumns = 256

var ErrDataTagImpactLimit = errors.New("data tag impact exceeds column review limit")

// DataTagImpact describes recorded associations, not effective access. No
// database credentials, binder identities, digests or business data are exposed.
type DataTagImpact struct {
	TagKey      string                `json:"tag_key"`
	DisplayName string                `json:"display_name"`
	Policies    []DataTagImpactPolicy `json:"policies"`
}

type DataTagImpactPolicy struct {
	PolicyID       string                `json:"policy_id"`
	AgentID        string                `json:"agent_id"`
	DatasourceID   string                `json:"datasource_id"`
	ObjectName     string                `json:"object_name"`
	PolicyRevision int64                 `json:"policy_revision"`
	Columns        []DataTagImpactColumn `json:"columns"`
}

type DataTagImpactColumn struct {
	Ordinal          int    `json:"column_ordinal"`
	Name             string `json:"column_name"`
	EnrolledRevision int64  `json:"enrolled_revision"`
	Current          bool   `json:"metadata_current"`
}

// One statement keeps the tag, policies and enrollments in the same metadata
// snapshot. Join all owners before projecting any names, even for stale links.
// The outer join distinguishes an existing empty tag from an unknown tag.
const dataTagImpactSQL = `
SELECT t.display_name, COALESCE(p.id,''), COALESCE(p.agent_id,''), COALESCE(p.datasource_id,''),
       COALESCE(p.object_name,''), COALESCE(p.revision,0), COALESCE(a.column_ordinal,0),
       COALESCE(a.column_name,''), COALESCE(a.policy_revision,0),
       CASE WHEN p.revision=a.policy_revision AND d.db_type='postgres'
            AND p.action='allow' AND p.object_type='column' AND p.row_filter IS NULL
            AND b.id=a.relation_binding_id AND b.status='healthy'
            AND b.stable_object_id IS NOT NULL AND b.stable_object_id<>''
            AND b.catalog_fingerprint=a.catalog_fingerprint AND b.catalog_fingerprint<>''
            AND cp.parent_revision=p.revision AND cp.column_name=a.column_name
            AND cp.column_type_digest=a.column_type_digest
            AND NOT EXISTS (SELECT 1 FROM policy_column_permission_staging st
                            WHERE st.tenant_id=p.tenant_id AND st.policy_id=p.id)
       THEN 1 ELSE 0 END
FROM data_tags t
LEFT JOIN (data_tag_policy_columns a
    JOIN policies p ON p.tenant_id=a.tenant_id AND p.id=a.policy_id
    JOIN agents ag ON ag.tenant_id=p.tenant_id AND ag.id=p.agent_id
    JOIN datasources d ON d.tenant_id=p.tenant_id AND d.id=p.datasource_id)
  ON a.tenant_id=t.tenant_id AND a.tag_key=t.tag_key
LEFT JOIN relation_policy_bindings b
  ON b.tenant_id=p.tenant_id AND b.policy_id=p.id AND b.id=p.relation_binding_id AND b.datasource_id=p.datasource_id
LEFT JOIN policy_column_permissions cp
  ON cp.tenant_id=p.tenant_id AND cp.policy_id=p.id AND cp.relation_enrollment_id=b.id
 AND cp.column_ordinal=a.column_ordinal AND cp.usage='output'
WHERE t.tenant_id=? AND t.tag_key=?
ORDER BY a.policy_id,a.column_ordinal LIMIT ?`

func (s *Store) DataTagImpact(ctx context.Context, key string) (DataTagImpact, error) {
	if !dataTagKey.MatchString(key) {
		return DataTagImpact{}, ErrInvalidDataTag
	}
	repo := s.Policies()
	tenant, err := repo.requireTenant(ctx, "inspect data tag impact")
	if err != nil {
		return DataTagImpact{}, err
	}
	rows, err := repo.db.QueryContext(ctx, repo.bind(dataTagImpactSQL), tenant, key, MaxDataTagImpactColumns+1)
	if err != nil {
		return DataTagImpact{}, err
	}
	defer rows.Close()
	result := DataTagImpact{TagKey: key, Policies: make([]DataTagImpactPolicy, 0)}
	count := 0
	for rows.Next() {
		count++
		if count > MaxDataTagImpactColumns {
			return DataTagImpact{}, ErrDataTagImpactLimit
		}
		var policy DataTagImpactPolicy
		var column DataTagImpactColumn
		var current int
		if err := rows.Scan(&result.DisplayName, &policy.PolicyID, &policy.AgentID, &policy.DatasourceID,
			&policy.ObjectName, &policy.PolicyRevision, &column.Ordinal, &column.Name, &column.EnrolledRevision, &current); err != nil {
			return DataTagImpact{}, err
		}
		if column.Ordinal == 0 {
			continue
		}
		column.Current = current == 1
		n := len(result.Policies)
		if n == 0 || result.Policies[n-1].PolicyID != policy.PolicyID {
			result.Policies = append(result.Policies, policy)
			n++
		}
		group := &result.Policies[n-1]
		group.Columns = append(group.Columns, column)
	}
	if err := rows.Err(); err != nil {
		return DataTagImpact{}, err
	}
	if count == 0 {
		return DataTagImpact{}, ErrNotFound
	}
	return result, nil
}
