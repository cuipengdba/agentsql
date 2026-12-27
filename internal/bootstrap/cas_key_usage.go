package bootstrap

import (
	"sync"
	"time"
)

// Local diagnostic only. Keys come from configured service bindings; neither
// the caller's principal nor an assertion or key identifier is retained.
type casService struct{ tenant, agent, datasource string }
type casLastSeen struct{ current, next time.Time }
type casKeyUsage struct {
	mu   sync.RWMutex
	seen map[casService]casLastSeen
}

// RecordCASKeyUse records an authenticated ingress, not an authorization
// decision. The configured service count is also the hard bound on memory.
func (r *Runtime) RecordCASKeyUse(tenant, agent, datasource string, next bool, at time.Time) {
	if r == nil || tenant == "" || agent == "" || datasource == "" || at.IsZero() {
		return
	}
	u := &r.casKeyUsage
	k := casService{tenant, agent, datasource}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen == nil {
		u.seen = make(map[casService]casLastSeen)
	}
	v, known := u.seen[k]
	if !known && len(u.seen) >= 128 {
		return
	}
	slot := &v.current
	if next {
		slot = &v.next
	}
	if at.After(*slot) {
		*slot = at.UTC()
		u.seen[k] = v
	}
}

// CASKeyLastSeen reports this process's two slots. Zero means unobserved.
func (r *Runtime) CASKeyLastSeen(tenant, agent, datasource string) (current, next time.Time) {
	if r == nil {
		return
	}
	u := &r.casKeyUsage
	u.mu.RLock()
	defer u.mu.RUnlock()
	v := u.seen[casService{tenant, agent, datasource}]
	return v.current, v.next
}
