package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDoctorRollout(t *testing.T) {
	const old, next = "v6.9.0", "v6.10.0"
	for _, mode := range []string{"gateway", "chatbi", "combined"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			snapshot := func(v string) doctorSnapshot {
				shared := mode != "chatbi"
				revision := 1
				s := doctorSnapshot{Schema: 1, ExpectedVersion: v, KeyID: strings.Repeat("a", 64), RequireSharedQueryBudget: &shared,
					Checks: []doctorSnapshotCheck{{Name: "config", Status: "ready"}, {Name: "metadata_schema", Driver: "postgres", Status: "ready", Current: &revision, Latest: &revision}}}
				if mode != "chatbi" {
					for _, id := range []string{"b", "c"} {
						target := strings.Repeat(id, 64)
						s.Checks = append(s.Checks, doctorSnapshotCheck{Name: "gateway_health", Status: "ready", Version: v, Target: target}, doctorSnapshotCheck{Name: "gateway_readiness", Status: "ready", Budget: "postgres_shared", Target: target})
					}
				}
				if mode != "gateway" {
					for _, id := range []string{"d", "e"} {
						s.Checks = append(s.Checks, doctorSnapshotCheck{Name: "chatbi_health", Status: "ready", Version: v, Target: strings.Repeat(id, 64)})
					}
				}
				return s
			}
			snapshots := [3]doctorSnapshot{snapshot(old), snapshot(next), snapshot(next)}
			save := func(name string, s doctorSnapshot) string {
				data, err := json.Marshal(s)
				require.NoError(t, err)
				path := filepath.Join(dir, name)
				require.NoError(t, os.WriteFile(path, data, 0600))
				return path
			}
			args := []string{"doctor", "rollout", "--mode", mode, "--from-version", old, "--to-version", next, "--recovery", "restart", "--before", save("baseline", snapshots[0]), "--upgraded", save("upgraded", snapshots[1]), "--recovered", save("recovered", snapshots[2])}
			var out, stderr bytes.Buffer
			require.Zero(t, run(args, &out, &stderr), stderr.String())
			require.Contains(t, out.String(), `"status":"consistent"`)
			require.NotContains(t, out.String(), dir)
			require.NotContains(t, out.String(), snapshots[0].KeyID)
			args[len(args)-1] = args[len(args)-3]
			require.NotZero(t, run(args, &out, &stderr))
			snapshots[2] = snapshot(old)
			require.Equal(t, "consistent", checkRollout(mode, old, next, "rollback", snapshots).Status)
			require.Equal(t, "blocked", checkRollout(mode, old, next, "restart", snapshots).Status)
			for _, change := range []func(*doctorSnapshot){
				func(s *doctorSnapshot) { s.KeyID = strings.Repeat("f", 64) },
				func(s *doctorSnapshot) { s.Checks[2].Version = old },
				func(s *doctorSnapshot) { s.Checks[2].Target = strings.Repeat("a", 64) },
				func(s *doctorSnapshot) { s.Checks = s.Checks[:len(s.Checks)-1] },
				func(s *doctorSnapshot) { s.Checks[1].Driver = "sqlite" },
				func(s *doctorSnapshot) { s.Checks[2].Status = "blocked"; s.Checks[2].Version = "" },
				func(s *doctorSnapshot) { s.RequireSharedQueryBudget = nil },
			} {
				snapshots[1] = snapshot(next)
				change(&snapshots[1])
				r := checkRollout(mode, old, next, "rollback", snapshots)
				require.Equal(t, "blocked", r.Status)
				require.Equal(t, "upgrade", r.Stage)
			}
			if mode != "chatbi" {
				snapshots[1] = snapshot(next)
				snapshots[1].Checks[3].Budget = "local"
				require.Equal(t, "blocked", checkRollout(mode, old, next, "rollback", snapshots).Status)
			}
		})
	}
	require.False(t, newerRolloutVersion(next, old))
	require.False(t, newerRolloutVersion(old, old))
	require.False(t, newerRolloutVersion(old, "v6.010.0"))
	require.True(t, newerRolloutVersion(old, next))
}
