package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDoctorRolloutSignedStages(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	call := func(ok bool, args ...string) string {
		t.Helper()
		cmd := newDoctorRolloutCommand()
		var out, stderr bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&stderr)
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		cmd.SetArgs(args)
		err := cmd.Execute()
		if ok {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
		require.NotContains(t, out.String()+stderr.String(), dir)
		return out.String()
	}
	keys := func(name string) {
		t.Helper()
		call(true, "keygen", "--private-seed-out", path(name+".seed"), "--public-key-out", path(name+".pub"))
	}
	keys("ops")
	keys("other")
	call(false, "keygen", "--private-seed-out", path("ops.seed"), "--public-key-out", path("ops.pub"))
	const old, next = "v6.19.0", "v6.20.0"
	save := func(name, version string, blocked bool) string {
		t.Helper()
		shared := false
		rev := 1
		s := doctorSnapshot{Schema: doctorSnapshotSchema, ExpectedVersion: version, KeyID: strings.Repeat("a", 64), RequireSharedQueryBudget: &shared,
			Checks: []doctorSnapshotCheck{
				{Name: "config", Status: "ready"},
				{Name: "metadata_schema", Status: "ready", Current: &rev, Latest: &rev, Driver: "postgres"},
				{Name: "chatbi_health", Status: "ready", Target: strings.Repeat("b", 64), Version: version},
				{Name: "chatbi_health", Status: "ready", Target: strings.Repeat("c", 64), Version: version},
			}}
		if blocked {
			s.Checks[3].Status = "blocked"
			s.Checks[3].Version = ""
		}
		require.NoError(t, writeDoctorSnapshot(path(name), s))
		return path(name)
	}
	before := save("before.json", old, false)
	upgraded := save("upgraded.json", next, false)
	recovered := save("recovered.json", next, false)
	rollback := save("rollback.json", old, false)
	blocked := save("blocked.json", next, true)
	sign := func(ok bool, stage, snapshot, previous, name, deployment, run, seed string) string {
		t.Helper()
		args := []string{"sign", "--stage", stage, "--snapshot", snapshot, "--deployment-id", deployment, "--rollout-id", run,
			"--private-seed", path(seed + ".seed"), "--out", path(name)}
		if previous != "" {
			args = append(args, "--previous", previous)
		}
		call(ok, args...)
		return path(name)
	}
	const deployment, run = "cluster-a", "change-42"
	first := sign(true, "before", before, "", "one", deployment, run, "ops")
	second := sign(true, "upgraded", upgraded, first, "two", deployment, run, "ops")
	third := sign(true, "recovered", recovered, second, "three", deployment, run, "ops")
	reverse := sign(true, "recovered", rollback, second, "rollback", deployment, run, "ops")
	unhealthy := sign(true, "recovered", blocked, second, "unhealthy", deployment, run, "ops")
	verify := func(ok bool, recovery, a, b, c string, options ...string) string {
		t.Helper()
		args := []string{"--mode", "chatbi", "--from-version", old, "--to-version", next, "--recovery", recovery, "--before", a, "--upgraded", b, "--recovered", c}
		return call(ok, append(args, options...)...)
	}
	trust := func(d, r, key string) []string {
		return []string{"--public-key", path(key + ".pub"), "--deployment-id", d, "--rollout-id", r}
	}
	expected := trust(deployment, run, "ops")
	legacy := verify(true, "restart", before, upgraded, recovered)
	require.Contains(t, legacy, `"signature":"unverified"`)
	signed := verify(true, "restart", first, second, third, expected...)
	require.Contains(t, signed, `"signature":"verified"`)
	require.Contains(t, signed, `"status":"consistent"`)
	require.NotContains(t, signed, strings.Repeat("a", 64))
	require.NotContains(t, signed, deployment)
	verify(true, "rollback", first, second, reverse, expected...)
	report := verify(false, "restart", first, second, unhealthy, expected...)
	require.Contains(t, report, `"signature":"verified"`)
	require.Contains(t, report, `"status":"blocked"`)
	verify(false, "restart", first, second, reverse, expected...)
	verify(false, "restart", first, second, third, trust("other", run, "ops")...)
	verify(false, "restart", first, second, third, trust(deployment, "change-43", "ops")...)
	verify(false, "restart", first, second, third, trust(deployment, run, "other")...)
	verify(false, "restart", first, second, third, "--public-key", path("ops.pub"))
	verify(false, "restart", first, second, third)
	verify(false, "restart", before, upgraded, recovered, expected...)
	verify(false, "restart", first, second, recovered, expected...)
	verify(false, "restart", first, third, second, expected...)
	verify(false, "restart", second, first, third, expected...)
	verify(false, "restart", first, second, second, expected...)
	// Even a separately signed copy with the same scope and observations
	// is a different predecessor. It cannot replace a link in this chain.
	otherFirst := sign(true, "before", before, "", "another-one", deployment, run, "ops")
	verify(false, "restart", otherFirst, second, third, expected...)
	otherSecond := sign(true, "upgraded", upgraded, first, "another-two", deployment, run, "ops")
	verify(false, "restart", first, otherSecond, third, expected...)
	foreign := sign(true, "before", before, "", "another-deployment", "other", run, "ops")
	verify(false, "restart", foreign, second, third, expected...)
	sign(false, "upgraded", upgraded, foreign, "wrong-deployment", deployment, run, "ops")
	sign(false, "upgraded", upgraded, first, "wrong-run", deployment, "different", "ops")
	sign(false, "upgraded", upgraded, first, "wrong-key", deployment, run, "other")
	sign(false, "before", before, "", "one", deployment, run, "ops")
	sign(false, "before", before, first, "wrong-initial", deployment, run, "ops")
	sign(false, "upgraded", upgraded, "", "missing-link", deployment, run, "ops")
	sign(false, "recovered", recovered, first, "bad-order", deployment, run, "ops")
	sign(false, "upgraded", before, first, "not-upgraded", deployment, run, "ops")
	sign(false, "before", before, "", "bad-id", "env/other", run, "ops")
	data, err := os.ReadFile(third)
	require.NoError(t, err)
	var doc rolloutEnvelope
	require.NoError(t, json.Unmarshal(data, &doc))
	doc.Payload.Snapshot.Checks[1].Driver = "sqlite"
	tampered, err := json.Marshal(doc)
	require.NoError(t, err)
	for _, invalid := range [][]byte{
		append(tampered, '\n'), append(data, ' '),
		bytes.Replace(data, []byte(`"stage":"recovered"`), []byte(`"stage":"upgraded","stage":"recovered"`), 1),
		bytes.Replace(data, []byte(`"payload":`), []byte(`"extra":1,"payload":`), 1),
		bytes.Repeat([]byte("0"), (128<<10)+1),
	} {
		require.NoError(t, os.WriteFile(path("mutated"), invalid, 0600))
		require.Empty(t, verify(false, "restart", first, second, path("mutated"), expected...))
	}
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Chmod(path("ops.seed"), 0644))
		sign(false, "before", before, "", "public-seed", deployment, run, "ops")
	}
}
