package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"
)

// GatewayRateBudgetRepository shares one R008 budget among gateways with the
// same PostgreSQL metadata database. The caller supplies an authenticated key
// hash and bounds the business query's lifetime below the reservation window.
type GatewayRateBudgetRepository struct{ repositoryBase }

type GatewayRateAdmission struct {
	Lease       [16]byte
	Allowed     bool
	Concurrency bool
}

var ErrGatewayRateLeaseLost = errors.New("shared query admission is no longer valid")

func (store *Store) SharedGatewayRateBudget() *GatewayRateBudgetRepository {
	if store == nil || store.metaDB == nil || store.metaDriver != DialectPostgres {
		return nil
	}
	return &GatewayRateBudgetRepository{repositoryBase: repositoryBase{db: store.metaDB, dialect: store.metaDriver}}
}

func (repository *GatewayRateBudgetRepository) Reserve(ctx context.Context, scope [sha256.Size]byte,
	qps float64, maxConcurrent int, lifetime time.Duration,
) (GatewayRateAdmission, error) {
	return repository.reserve(ctx, scope, GatewayRateAttribution{}, qps, maxConcurrent, lifetime)
}

func (repository *GatewayRateBudgetRepository) ReserveObserved(ctx context.Context, scope [sha256.Size]byte,
	attribution GatewayRateAttribution, qps float64, maxConcurrent int, lifetime time.Duration,
) (GatewayRateAdmission, error) {
	if attribution.Workspace == "" || len(attribution.Workspace) > 256 || attribution.Agent == "" ||
		len(attribution.Agent) > 256 || len(attribution.Instance) != 32 {
		return GatewayRateAdmission{}, errors.New("invalid query admission attribution")
	}
	return repository.reserve(ctx, scope, attribution, qps, maxConcurrent, lifetime)
}

func (repository *GatewayRateBudgetRepository) reserve(ctx context.Context, scope [sha256.Size]byte,
	attribution GatewayRateAttribution, qps float64, maxConcurrent int, lifetime time.Duration,
) (GatewayRateAdmission, error) {
	start := time.Now()
	if ctx == nil {
		return GatewayRateAdmission{}, ErrNilContext
	}
	if repository == nil || repository.db == nil || repository.dialect != DialectPostgres ||
		qps <= 0 || math.IsNaN(qps) || math.IsInf(qps, 0) || maxConcurrent <= 0 ||
		lifetime < time.Second || lifetime > 5*time.Minute {
		return GatewayRateAdmission{}, errors.New("invalid shared query admission configuration")
	}
	capacity := math.Max(1, qps)
	tx, err := repository.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("begin shared query admission: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_rate_buckets(scope_hash,tokens,updated_at)
		VALUES ($1,$2,clock_timestamp()) ON CONFLICT (scope_hash) DO NOTHING`, scope[:], capacity); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("create shared query budget: %w", err)
	}
	var previous time.Time
	var tokens float64
	if err := tx.QueryRowContext(ctx, `SELECT tokens,updated_at FROM gateway_rate_buckets
		WHERE scope_hash=$1 FOR UPDATE`, scope[:]).Scan(&tokens, &previous); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("lock shared query budget: %w", err)
	}
	var now time.Time
	if err := tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("read shared query budget clock: %w", err)
	}
	if now.Before(previous) || math.IsNaN(tokens) || math.IsInf(tokens, 0) || tokens < 0 {
		return GatewayRateAdmission{}, errors.New("invalid shared query budget state")
	}
	tokens = math.Min(capacity, tokens+now.Sub(previous).Seconds()*qps)
	if _, err := tx.ExecContext(ctx, `DELETE FROM gateway_rate_leases WHERE scope_hash=$1 AND expires_at<=$2`, scope[:], now); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("expire completed query reservations: %w", err)
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM gateway_rate_leases WHERE scope_hash=$1`, scope[:]).Scan(&active); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("count shared query reservations: %w", err)
	}
	concurrency := active >= maxConcurrent
	allowed := !concurrency && tokens >= 1
	finish := func(result GatewayRateAdmission) (GatewayRateAdmission, error) {
		if attribution.Workspace != "" {
			if err := recordGatewayRateObservation(ctx, tx, attribution, now, time.Since(start), allowed, concurrency); err != nil {
				return GatewayRateAdmission{}, fmt.Errorf("record shared query admission: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return GatewayRateAdmission{}, fmt.Errorf("commit shared query admission: %w", err)
		}
		return result, nil
	}
	if !allowed {
		return finish(GatewayRateAdmission{Concurrency: concurrency})
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("generate shared query reservation ID: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE gateway_rate_buckets SET tokens=$2,updated_at=$3 WHERE scope_hash=$1`,
		scope[:], tokens-1, now); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("consume shared query token: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_rate_leases
		(scope_hash,lease_id,expires_at,observation_workspace,observation_agent,observation_instance) VALUES ($1,$2,$3,$4,$5,$6)`,
		scope[:], id[:], now.Add(lifetime), attribution.Workspace, attribution.Agent, attribution.Instance); err != nil {
		return GatewayRateAdmission{}, fmt.Errorf("store shared query reservation: %w", err)
	}
	return finish(GatewayRateAdmission{Lease: id, Allowed: true})
}

// Release ends only this request's reservation. An expired or unknown lease
// cannot prove the query remained under admission through the business stage.
func (repository *GatewayRateBudgetRepository) Release(ctx context.Context, scope [sha256.Size]byte, lease [16]byte) error {
	if ctx == nil {
		return ErrNilContext
	}
	if repository == nil || repository.db == nil || repository.dialect != DialectPostgres {
		return ErrGatewayRateLeaseLost
	}
	var valid bool
	err := repository.db.QueryRowContext(ctx, `DELETE FROM gateway_rate_leases
		WHERE scope_hash=$1 AND lease_id=$2 RETURNING expires_at>clock_timestamp()`, scope[:], lease[:]).Scan(&valid)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !valid {
		return ErrGatewayRateLeaseLost
	}
	if err != nil {
		return fmt.Errorf("release shared query reservation: %w", err)
	}
	return nil
}

// Check detects missing or inaccessible quota tables independently of a
// successful PostgreSQL connection ping. It acquires no reservation.
func (repository *GatewayRateBudgetRepository) Check(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if repository == nil || repository.db == nil || repository.dialect != DialectPostgres {
		return ErrGatewayRateLeaseLost
	}
	rows, err := repository.db.QueryContext(ctx, `SELECT budget.scope_hash, lease.lease_id
		FROM gateway_rate_buckets AS budget LEFT JOIN gateway_rate_leases AS lease USING (scope_hash)
		LEFT JOIN gateway_rate_observations AS observation ON observation.workspace=lease.observation_workspace LIMIT 0`)
	if err != nil {
		return fmt.Errorf("inspect shared query admission tables: %w", err)
	}
	return rows.Close()
}
