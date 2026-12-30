package store

import (
	"context"
	"database/sql"
	"errors"
	"github.com/cuipengdba/agentsql/internal/model"
)

// FindReviewReferences looks up exact audit numbers under the caller's tenant.
// Neither SQL nor error, session, person or connection data is selected.
func (r *AuditLogRepository) FindReviewReferences(ctx context.Context, ids []int64) (map[int64]model.AuditLog, error) {
	out := map[int64]model.AuditLog{}
	if r == nil || r.db == nil || ctx == nil || len(ids) > 1300 {
		return nil, errors.New("invalid audit selection")
	}
	tenant, err := r.requireTenant(ctx, "review audit references")
	if err != nil {
		return nil, err
	}
	for len(ids) > 0 {
		count := min(200, len(ids))
		args := []any{tenant}
		for _, id := range ids[:count] {
			if id <= 0 {
				return nil, errors.New("invalid audit reference")
			}
			args = append(args, id)
		}
		ids = ids[count:]
		q := r.bind("SELECT id,tenant_id,ts,agent_id,datasource_id,mcp_tool,db_type,decision,details_json FROM audit_logs WHERE tenant_id=? AND id IN (" + auditPlaceholders(count) + ")")
		rows, err := r.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var event model.AuditLog
			var timestamp databaseTimestamp
			var a, source, tool, db, details sql.NullString
			if err := rows.Scan(&event.ID, &event.TenantID, &timestamp, &a, &source, &tool, &db, &event.Decision, &details); err != nil {
				rows.Close()
				return nil, err
			}
			event.TS, err = timestamp.required("audit_logs.ts")
			if err != nil {
				rows.Close()
				return nil, err
			}
			event.AgentID, event.DatasourceID, event.MCPTool, event.DBType = stringPointer(a), stringPointer(source), stringPointer(tool), stringPointer(db)
			event.DetailsJSON = stringPointer(details)
			out[event.ID] = event
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
	}
	return out, nil
}
