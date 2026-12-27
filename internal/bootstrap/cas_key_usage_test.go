package bootstrap

import (
	"sync"
	"testing"
	"time"
)

func TestCASKeyLastSeenLocalAndIsolated(t *testing.T) {
	r := &Runtime{}
	now := time.Unix(1800000000, 0).UTC()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.RecordCASKeyUse("tenant", "agent", "orders", i%2 == 0, now.Add(time.Duration(i)*time.Second))
			r.CASKeyLastSeen("tenant", "agent", "orders")
		}()
	}
	wg.Wait()
	a, b := r.CASKeyLastSeen("tenant", "agent", "orders")
	if !a.Equal(now.Add(31*time.Second)) || !b.Equal(now.Add(30*time.Second)) {
		t.Fatal("concurrent receipt timestamp regressed")
	}
	for _, scope := range [][3]string{{"other", "agent", "orders"}, {"tenant", "agent", "another"}, {"tenant", "another", "orders"}} {
		a, b = r.CASKeyLastSeen(scope[0], scope[1], scope[2])
		if !a.IsZero() || !b.IsZero() {
			t.Fatal("service mismatch")
		}
	}
	for _, fresh := range []*Runtime{nil, {}} {
		fresh.RecordCASKeyUse("tenant", "agent", "orders", true, time.Time{})
		a, b = fresh.CASKeyLastSeen("tenant", "agent", "orders")
		if !a.IsZero() || !b.IsZero() {
			t.Fatal("unexpected observation after restart")
		}
	}
}
