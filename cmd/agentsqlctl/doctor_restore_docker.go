package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const localDockerSocket = "unix:///var/run/docker.sock"

func runIsolatedBackupRestore(ctx context.Context, pair postgresBackupPair, image string, paths []string, report backupRestoreReport) (result backupRestoreReport) {
	report.Stage = "isolated_target"
	if runtime.GOOS != "linux" {
		return report
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		return report
	}
	// Use one explicitly local Linux engine and no host directories, ports
	// or service credentials. All restore commands go through its UNIX socket.
	run := backupDocker{binary: docker}
	if _, ok := run.command(ctx, nil, "image", "inspect", "--format", "{{.Id}}", image); !ok {
		return report
	}
	id, ok := run.command(ctx, nil, "create", "--pull=never", "--network", "none",
		"--label", "com.agentsql.restore-rehearsal=true", "--memory", "3g", "--cpus", "2",
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-e", "POSTGRES_DB=postgres",
		image, "postgres", "-c", "listen_addresses=")
	if !ok || !backupDigest.MatchString(id) {
		return report
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
		defer cancel()
		_, result.Rollback = run.command(cleanup, nil, "rm", "-f", "-v", id)
		if !result.Rollback {
			result.Status, result.Stage = "blocked", "cleanup"
		}
	}()
	state, ok := run.command(ctx, nil, "inspect", "--format",
		"{{.HostConfig.NetworkMode}} {{index .Config.Labels \"com.agentsql.restore-rehearsal\"}}", id)
	if !ok || state != "none true" {
		return report
	}
	if _, ok := run.command(ctx, nil, "start", id); !ok {
		return report
	}
	if !run.waitReady(ctx, id, pair.Postgres) {
		return report
	}
	names := []string{"agentsql_rehearsal_metadata", "agentsql_rehearsal_audit"}
	report.Stage = "restore"
	for index, database := range names {
		if _, ok := run.command(ctx, nil, "exec", id, "createdb", "-U", "postgres", database); !ok {
			return report
		}
		source, err := os.Open(paths[index])
		if err != nil {
			return report
		}
		_, restored := run.command(ctx, source, "exec", "-i", id, "pg_restore", "-U", "postgres",
			"--single-transaction", "--exit-on-error", "--no-owner", "--no-acl", "--dbname", database)
		source.Close()
		if !restored {
			return report
		}
	}
	report.Stage = "attestation"
	meta, audit := backupCheckSQL(pair)
	for index, query := range []string{meta, audit} {
		value, ok := run.command(ctx, nil, "exec", id, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1",
			"-U", "postgres", "-d", names[index], "-c", query)
		if !ok || value != "t" {
			return report
		}
	}
	report.Status, report.Stage, report.Restored = "verified", "attestation", true
	return report
}

type backupDocker struct{ binary string }

func (docker backupDocker) command(ctx context.Context, input io.Reader, arguments ...string) (string, bool) {
	args := append([]string{"--host", localDockerSocket}, arguments...)
	command := exec.CommandContext(ctx, docker.binary, args...)
	command.Stdin, command.Stderr = input, io.Discard
	stdout, err := command.StdoutPipe()
	if err != nil || command.Start() != nil {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(stdout, 4097))
	if err != nil || len(raw) > 4096 {
		_ = command.Process.Kill()
		_ = command.Wait()
		return "", false
	}
	if command.Wait() != nil {
		return "", false
	}
	return strings.TrimSpace(string(raw)), true
}

func (docker backupDocker) waitReady(ctx context.Context, container string, major int) bool {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		process, ok := docker.command(ctx, nil, "exec", container, "cat", "/proc/1/comm")
		if ok && process == "postgres" {
			observed, ok := docker.command(ctx, nil, "exec", container, "psql", "-X", "-qAt", "-U", "postgres",
				"-d", "postgres", "-c", "SHOW server_version_num")
			if actual, err := strconv.Atoi(observed); ok && err == nil {
				return actual/10000 == major
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}
