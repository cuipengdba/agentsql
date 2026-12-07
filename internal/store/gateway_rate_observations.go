package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// GatewayRateAttribution is supplied after the Gateway authenticates the
// Agent. The process label is scoped to the current workspace.
type GatewayRateAttribution struct {
	Workspace string
	Agent     string
	Instance  string
}

type GatewayRateSummaryRow struct {
	Scope             string `json:"scope"`
	Label             string `json:"label,omitempty"`
	Active            int64  `json:"active_reservations"`
	Admitted          int64  `json:"admitted"`
	QPSDenied         int64  `json:"qps_denied"`
	ConcurrencyDenied int64  `json:"concurrency_denied"`
	AdmissionWaitUS   int64  `json:"admission_wait_us"`
	MaximumWaitUS     int64  `json:"maximum_wait_us"`
}

type GatewayRateSummary struct {
	WindowStart time.Time               `json:"window_start"`
	ObservedAt  time.Time               `json:"observed_at"`
	Truncated   bool                    `json:"truncated"`
	Rows        []GatewayRateSummaryRow `json:"rows"`
}

func recordGatewayRateObservation(ctx context.Context, tx *sql.Tx, scope GatewayRateAttribution, now time.Time, delay time.Duration, admitted, concurrency bool) error {
	hour := now.Unix() / 3600
	one, rate, capacity := 0, 0, 0
	switch {
	case admitted:
		one = 1
	case concurrency:
		capacity = 1
	default:
		rate = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_rate_observations
		(workspace,agent,instance,hour,admitted,qps_denied,concurrency_denied,admission_wait_us,maximum_wait_us)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8)
		ON CONFLICT(workspace,agent,instance,hour) DO UPDATE SET
			admitted=gateway_rate_observations.admitted+EXCLUDED.admitted,
			qps_denied=gateway_rate_observations.qps_denied+EXCLUDED.qps_denied,
			concurrency_denied=gateway_rate_observations.concurrency_denied+EXCLUDED.concurrency_denied,
			admission_wait_us=gateway_rate_observations.admission_wait_us+EXCLUDED.admission_wait_us,
			maximum_wait_us=GREATEST(gateway_rate_observations.maximum_wait_us,EXCLUDED.maximum_wait_us)`,
		scope.Workspace, scope.Agent, scope.Instance, hour, one, rate, capacity, delay.Microseconds()); err != nil {
		return err
	}
	// Each write retires a bounded portion of expired hourly observations in
	// the same workspace. Skip rows already being retired by another request.
	_, err := tx.ExecContext(ctx, `DELETE FROM gateway_rate_observations WHERE ctid IN (
		SELECT ctid FROM gateway_rate_observations WHERE workspace=$1 AND hour<$2
		ORDER BY hour LIMIT 32 FOR UPDATE SKIP LOCKED)`, scope.Workspace, hour-23)
	return err
}

// Summary uses a single read-only PostgreSQL snapshot and returns no query
// payload, quota hash, lease ID, or rows belonging to other workspaces.
func (repository *GatewayRateBudgetRepository) Summary(ctx context.Context, hours int) (GatewayRateSummary, error) {
	summary := GatewayRateSummary{Rows: []GatewayRateSummaryRow{}}
	if repository == nil || repository.db == nil || repository.dialect != DialectPostgres || hours < 1 || hours > 24 {
		return summary, errors.New("shared query admission summary unavailable")
	}
	tenant, err := repository.requireTenant(ctx, "shared query admission summary")
	if err != nil {
		return summary, err
	}
	tx, err := repository.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return summary, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&summary.ObservedAt); err != nil {
		return summary, err
	}
	summary.ObservedAt = summary.ObservedAt.UTC()
	hour := summary.ObservedAt.Unix() / 3600
	summary.WindowStart = time.Unix((hour-int64(hours)+1)*3600, 0).UTC()
	rows, err := tx.QueryContext(ctx, `
		WITH measurements AS (
		  SELECT agent,instance,0::bigint AS active,admitted,qps_denied,concurrency_denied,admission_wait_us,maximum_wait_us
		    FROM gateway_rate_observations WHERE workspace=$1 AND hour BETWEEN $2 AND $3
		  UNION ALL
		  SELECT observation_agent,observation_instance,count(*),0,0,0,0,0
		    FROM gateway_rate_leases WHERE observation_workspace=$1 AND expires_at>$4
		    GROUP BY observation_agent,observation_instance
		)
		SELECT CASE WHEN GROUPING(agent)=0 THEN 'agent' WHEN GROUPING(instance)=0 THEN 'instance' ELSE 'workspace' END,
		       COALESCE(agent,instance,''),COALESCE(SUM(active),0),COALESCE(SUM(admitted),0),
		       COALESCE(SUM(qps_denied),0),COALESCE(SUM(concurrency_denied),0),
		       COALESCE(SUM(admission_wait_us),0),COALESCE(MAX(maximum_wait_us),0)
		FROM measurements GROUP BY GROUPING SETS ((),(agent),(instance))
		ORDER BY GROUPING(agent)+GROUPING(instance) DESC, 1,2 LIMIT 501`,
		tenant, summary.WindowStart.Unix()/3600, hour, summary.ObservedAt)
	if err != nil {
		return summary, err
	}
	defer rows.Close()
	for rows.Next() {
		var row GatewayRateSummaryRow
		if err := rows.Scan(&row.Scope, &row.Label, &row.Active, &row.Admitted, &row.QPSDenied, &row.ConcurrencyDenied,
			&row.AdmissionWaitUS, &row.MaximumWaitUS); err != nil {
			return summary, err
		}
		if len(summary.Rows) < 500 {
			summary.Rows = append(summary.Rows, row)
		} else {
			summary.Truncated = true
		}
	}
	return summary, rows.Err()
}
