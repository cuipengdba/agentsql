package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/cuipengdba/agentsql/internal/model"
)

// EvidenceWindow returns the audit metadata needed by a single workspace
// export. One ordered statement captures a stable view without offset paging.
func (repository *AuditLogRepository) EvidenceWindow(ctx context.Context, from, until time.Time, limit int) ([]model.AuditLog, error) {
	tenantID, err := repository.requireTenant(ctx, "read audit evidence window")
	if err != nil {
		return nil, err
	}
	if from.IsZero() || !from.Before(until) || limit < 1 || limit > 10001 {
		return nil, fmt.Errorf("invalid audit evidence query")
	}
	rows, err := repository.db.QueryContext(ctx, repository.bind(`
SELECT id,tenant_id,ts,decision,action,actor_id,
  CASE WHEN length(details_json)<=65536 THEN details_json END
FROM audit_logs WHERE tenant_id=? AND ts>=? AND ts<?
ORDER BY ts,id LIMIT ?`), tenantID, from.UTC(), until.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("read audit evidence window: %w", err)
	}
	defer rows.Close()
	logs := make([]model.AuditLog, 0)
	for rows.Next() {
		var log model.AuditLog
		var timestamp databaseTimestamp
		var action, actor, details sql.NullString
		if err := rows.Scan(&log.ID, &log.TenantID, &timestamp, &log.Decision, &action, &actor, &details); err != nil {
			return nil, err
		}
		log.TS, err = timestamp.required("audit_logs.ts")
		if err != nil {
			return nil, err
		}
		log.Action, log.ActorID, log.DetailsJSON = stringPointer(action), stringPointer(actor), stringPointer(details)
		logs = append(logs, log)
	}
	return logs, rows.Err()
}
