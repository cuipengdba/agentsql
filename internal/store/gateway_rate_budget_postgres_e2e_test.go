package store

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPostgresGatewayQueryBudgetAcrossInstances(t *testing.T) {
	if testing.Short() {
		t.Skip("shared query admission requires an isolated PostgreSQL container")
	}
	ctx := dockerTestContext(t)
	dsn := startPostgres18StoreContainer(t, ctx, "agentsql_shared_query_budget", "query-budget-fixture")
	opts := MetadataOptions{Driver: DialectPostgres, PostgresDSN: dsn, MaxOpenConns: 4, AutoMigrate: true}
	first, err := OpenMetadata(ctx, opts, []byte(testSecret))
	require.NoError(t, err)
	defer first.Close()
	second, err := OpenMetadata(ctx, opts, []byte(testSecret))
	require.NoError(t, err)
	defer second.Close()
	a := first.SharedGatewayRateBudget()
	b := second.SharedGatewayRateBudget()
	require.NoError(t, a.Check(ctx))
	require.NoError(t, b.Check(ctx))

	scope := sha256.Sum256([]byte("synthetic-tenant-a/agent"))
	other := sha256.Sum256([]byte("synthetic-tenant-b/agent"))
	start := make(chan struct{})
	type admissionResult struct {
		admission GatewayRateAdmission
		err       error
	}
	results := make(chan admissionResult, 2)
	for _, repository := range []*GatewayRateBudgetRepository{a, b} {
		go func() {
			<-start
			admission, err := repository.Reserve(ctx, scope, 10, 1, time.Minute)
			results <- admissionResult{admission, err}
		}()
	}
	close(start)
	firstResult, secondResult := <-results, <-results
	require.NoError(t, firstResult.err)
	require.NoError(t, secondResult.err)
	winner, denied := firstResult.admission, secondResult.admission
	if denied.Allowed {
		winner, denied = denied, winner
	}
	require.True(t, winner.Allowed)
	require.False(t, denied.Allowed)
	require.True(t, denied.Concurrency)

	independent, err := b.Reserve(ctx, other, 10, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, independent.Allowed)
	require.ErrorIs(t, b.Release(ctx, other, winner.Lease), ErrGatewayRateLeaseLost)
	require.NoError(t, b.Release(ctx, scope, winner.Lease))
	require.ErrorIs(t, a.Release(ctx, scope, winner.Lease), ErrGatewayRateLeaseLost)
	newLease, err := a.Reserve(ctx, scope, 10, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, newLease.Allowed)
	require.NotEqual(t, winner.Lease, newLease.Lease)

	_, err = first.metaDB.ExecContext(ctx, `UPDATE gateway_rate_leases
		SET expires_at=clock_timestamp()-interval '1 second' WHERE scope_hash=$1`, scope[:])
	require.NoError(t, err)
	replacement, err := b.Reserve(ctx, scope, 10, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, replacement.Allowed)
	require.ErrorIs(t, a.Release(ctx, scope, newLease.Lease), ErrGatewayRateLeaseLost)
	require.NoError(t, b.Release(ctx, scope, replacement.Lease))
	require.NoError(t, a.Release(ctx, other, independent.Lease))

	lowQPS := sha256.Sum256([]byte("synthetic-tenant-a/limited-agent"))
	once, err := a.Reserve(ctx, lowQPS, 0.01, 2, time.Minute)
	require.NoError(t, err)
	require.True(t, once.Allowed)
	require.NoError(t, a.Release(ctx, lowQPS, once.Lease))
	budgetExceeded, err := b.Reserve(ctx, lowQPS, 0.01, 2, time.Minute)
	require.NoError(t, err)
	require.False(t, budgetExceeded.Allowed)
	require.False(t, budgetExceeded.Concurrency)

	require.NoError(t, second.Close())
	_, err = b.Reserve(ctx, scope, 10, 1, time.Minute)
	require.Error(t, err)
	require.Error(t, b.Check(ctx))
}

func TestPostgresGatewayAdmissionObservationsAreScoped(t *testing.T) {
	if testing.Short() {
		t.Skip("query admission observability requires isolated PostgreSQL")
	}
	ctx := dockerTestContext(t)
	dsn := startPostgres18StoreContainer(t, ctx, "agentsql_query_admission_summary", "synthetic-observation-password")
	options := MetadataOptions{Driver: DialectPostgres, PostgresDSN: dsn, MaxOpenConns: 4, AutoMigrate: true}
	first, err := OpenMetadata(ctx, options, []byte(testSecret))
	require.NoError(t, err)
	defer first.Close()
	second, err := OpenMetadata(ctx, options, []byte(testSecret))
	require.NoError(t, err)
	defer second.Close()
	firstBudget, secondBudget := first.SharedGatewayRateBudget(), second.SharedGatewayRateBudget()
	firstScope := GatewayRateAttribution{"tenant-a", "observed-agent", "0123456789abcdef0123456789abcdef"}
	secondScope := GatewayRateAttribution{"tenant-a", "observed-agent", "fedcba9876543210fedcba9876543210"}
	other := GatewayRateAttribution{"tenant-b", "other-agent", "ffffffffffffffffffffffffffffffff"}
	firstKey := sha256.Sum256([]byte("isolated-observations:first"))
	otherKey := sha256.Sum256([]byte("isolated-observations:other"))
	firstLease, err := firstBudget.ReserveObserved(ctx, firstKey, firstScope, 0.01, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, firstLease.Allowed)
	denied, err := secondBudget.ReserveObserved(ctx, firstKey, secondScope, 0.01, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, denied.Concurrency)
	otherLease, err := secondBudget.ReserveObserved(ctx, otherKey, other, 10, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, otherLease.Allowed)
	workA, err := WithTenant(ctx, "tenant-a")
	require.NoError(t, err)
	workB, err := WithTenant(ctx, "tenant-b")
	require.NoError(t, err)
	summary, err := secondBudget.Summary(workA, 2)
	require.NoError(t, err)
	require.Len(t, summary.Rows, 4)
	require.Equal(t, "workspace", summary.Rows[0].Scope)
	require.EqualValues(t, 1, summary.Rows[0].Active)
	require.EqualValues(t, 1, summary.Rows[0].ConcurrencyDenied)
	for _, row := range summary.Rows {
		require.NotEqual(t, other.Agent, row.Label)
		require.NotEqual(t, other.Instance, row.Label)
	}
	isolated, err := firstBudget.Summary(workB, 2)
	require.NoError(t, err)
	require.Len(t, isolated.Rows, 3)
	require.EqualValues(t, 0, isolated.Rows[0].ConcurrencyDenied)
	_, err = first.metaDB.ExecContext(ctx, `UPDATE gateway_rate_leases SET expires_at=clock_timestamp()-interval '1 second' WHERE scope_hash=$1`, firstKey[:])
	require.NoError(t, err)
	denied, err = secondBudget.ReserveObserved(ctx, firstKey, secondScope, 0.01, 1, time.Minute)
	require.NoError(t, err)
	require.False(t, denied.Allowed)
	require.False(t, denied.Concurrency)
	summary, err = firstBudget.Summary(workA, 2)
	require.NoError(t, err)
	require.EqualValues(t, 0, summary.Rows[0].Active)
	require.EqualValues(t, 1, summary.Rows[0].QPSDenied)
	require.EqualValues(t, 1, summary.Rows[0].Admitted)
	require.Greater(t, summary.Rows[0].AdmissionWaitUS, int64(0))
	require.NoError(t, second.Close())
	_, err = secondBudget.Summary(workA, 2)
	require.Error(t, err)
	_, err = secondBudget.ReserveObserved(ctx, firstKey, secondScope, 1, 1, time.Minute)
	require.Error(t, err)
}
