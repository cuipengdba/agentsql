package pipeline

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"

	executor "github.com/cuipengdba/agentsql/internal/authorizedexecute"
	"github.com/cuipengdba/agentsql/internal/model"
	"github.com/cuipengdba/agentsql/internal/rules"
	"github.com/cuipengdba/agentsql/internal/store"
)

// WithSharedQueryBudget enables PostgreSQL-backed R008 for the gateway.
// Without the option, the existing process-local limiter is used.
func WithSharedQueryBudget(repository *store.GatewayRateBudgetRepository) Option {
	return func(options *pipelineOptions) error {
		if repository == nil {
			return errors.New("shared query budget requires PostgreSQL metadata")
		}
		options.sharedQueryBudget = repository
		return nil
	}
}

// The gateway already bounds the complete business request. Keep crash recovery
// conservative by retaining a reservation longer than that deadline plus audit
// cleanup. No admission is resumed outside the original bounded context.
const sharedQueryLeaseDuration = executor.DefaultRequestWall + 30*time.Second

type sharedReservation struct {
	ctx         context.Context
	repository  *store.GatewayRateBudgetRepository
	key         [sha256.Size]byte
	agentID     string
	attribution store.GatewayRateAttribution
	lease       [16]byte
}

func newSharedReservation(ctx context.Context, pipeline *Pipeline, agent model.Agent) *sharedReservation {
	mac := hmac.New(sha256.New, pipeline.secret)
	_, _ = mac.Write([]byte("agentsql.gateway.r008.v1"))
	for _, value := range []string{agent.TenantID, agent.ID} {
		_, _ = mac.Write(binary.BigEndian.AppendUint64(nil, uint64(len(value))))
		_, _ = mac.Write([]byte(value))
	}
	var key [sha256.Size]byte
	copy(key[:], mac.Sum(nil))
	instance := hmac.New(sha256.New, pipeline.secret)
	_, _ = instance.Write([]byte("agentsql.gateway.admission-instance.v1"))
	_, _ = instance.Write(pipeline.queryBudgetNonce[:])
	_, _ = instance.Write([]byte(agent.TenantID))
	attribution := store.GatewayRateAttribution{Workspace: agent.TenantID, Agent: agent.ID, Instance: hex.EncodeToString(instance.Sum(nil)[:16])}
	return &sharedReservation{ctx: ctx, repository: pipeline.sharedQueryBudget, key: key, agentID: agent.ID, attribution: attribution}
}

func (reservation *sharedReservation) allow(key string, qps float64, maxConcurrent int) (rules.RateLimitResult, error) {
	if key == "" || key != reservation.agentID {
		return rules.RateLimitResult{}, errors.New("shared query admission identity changed")
	}
	ctx, cancel := context.WithTimeout(reservation.ctx, 2*time.Second)
	defer cancel()
	admitted, err := reservation.repository.ReserveObserved(ctx, reservation.key, reservation.attribution, qps, maxConcurrent, sharedQueryLeaseDuration)
	if err != nil {
		return rules.RateLimitResult{}, err
	}
	if admitted.Allowed {
		reservation.lease = admitted.Lease
		return rules.RateLimitResult{Allowed: true}, nil
	}
	if admitted.Concurrency {
		return rules.RateLimitResult{Reason: rules.RateLimitConcurrency}, nil
	}
	return rules.RateLimitResult{Reason: rules.RateLimitQPS}, nil
}

func (reservation *sharedReservation) release() error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(reservation.ctx), 2*time.Second)
	defer cancel()
	return reservation.repository.Release(ctx, reservation.key, reservation.lease)
}

// SharedQueryBudgetStatus is a read-only check for configured multi-instance
// admission. It exposes a capability mode, never a tenant, Agent or database DSN.
func (pipeline *Pipeline) SharedQueryBudgetStatus(ctx context.Context) (string, error) {
	if pipeline == nil || pipeline.sharedQueryBudget == nil {
		return "", nil
	}
	if err := pipeline.sharedQueryBudget.Check(ctx); err != nil {
		return "", err
	}
	return "postgres_shared", nil
}
