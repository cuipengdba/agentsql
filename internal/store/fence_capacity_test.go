package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestB2FenceReadersLeaveRoomForLiveChecks(t *testing.T) {
	opened := openTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now()
	instance, err := opened.Fence().Heartbeat(ctx, RuntimeInstance{InstanceID: "parallel", ProtocolVersion: 2, ArtifactDigest: "artifact"}, now, time.Minute)
	require.NoError(t, err)
	n := opened.metaDB.Stats().MaxOpenConnections - 1
	require.Positive(t, n)
	// Each call uses a different repository handle backed by the same pool.
	for i := 0; i < n; i++ {
		_, err := opened.Fence().BeginRead(ctx, 2, "not-enrolled", now)
		require.ErrorIs(t, err, ErrFenceLost)
	}
	for round := 0; round < 2; round++ {
		var readers []*ControlSnapshot
		for i := 0; i < n; i++ {
			s, err := opened.Fence().BeginRead(ctx, 2, instance.InstanceID, now)
			require.NoError(t, err)
			readers = append(readers, s)
		}
		wait, stop := context.WithTimeout(ctx, 50*time.Millisecond)
		excess, err := opened.Fence().BeginRead(wait, 2, instance.InstanceID, now)
		stop()
		if excess != nil {
			_ = excess.Close()
		}
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NoError(t, opened.metaDB.PingContext(ctx))
		for _, s := range readers {
			require.NoError(t, s.FinalCheck(ctx, time.Now()))
			require.NoError(t, s.Close())
			require.NoError(t, s.Close())
		}
	}
}
