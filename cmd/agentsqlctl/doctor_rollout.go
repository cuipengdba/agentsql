package main

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"

	"github.com/spf13/cobra"
)

type rolloutReport struct {
	Signature string `json:"signature"`
	Status    string `json:"status"`
	Stage     string `json:"stage"`
	Mode      string `json:"mode"`
	Gateways  int    `json:"gateways"`
	ChatBI    int    `json:"chatbi"`
	Recovery  string `json:"recovery"`
}

// Compare only the same topology, storage schema and admission mode. A change
// to any of these requires independent evidence outside this release path.
func checkRollout(mode, from, to, recovery string, snapshots [3]doctorSnapshot) rolloutReport {
	r := rolloutReport{Signature: "unverified", Status: "blocked", Stage: "baseline", Mode: mode, Recovery: recovery}
	expected := [3]string{from, to, to}
	if recovery == "rollback" {
		expected[2] = from
	}
	base := snapshots[0]
	original := indexDoctorSnapshot(base)
	for i, s := range snapshots {
		r.Stage = [3]string{"baseline", "upgrade", "recovery"}[i]
		if validateDoctorSnapshot(s) != nil || s.ExpectedVersion != expected[i] || s.KeyID != base.KeyID || *s.RequireSharedQueryBudget != *base.RequireSharedQueryBudget || len(s.Checks) != len(original) {
			return r
		}
		for _, c := range s.Checks {
			prior := original[c.id()]
			if prior == nil || c.Status != "ready" || c.Budget == "unreported" || (*s.RequireSharedQueryBudget && c.Name == "gateway_readiness" && c.Budget != "postgres_shared") {
				return r
			}
			if c.Name == "gateway_health" || c.Name == "chatbi_health" {
				if c.Version != expected[i] {
					return r
				}
				c.Version = from
				if i == 0 {
					if c.Name == "gateway_health" {
						r.Gateways++
					} else {
						r.ChatBI++
					}
				}
			}
			if !reflect.DeepEqual(c, *prior) {
				return r
			}
		}
		if i == 0 {
			if (mode == "gateway" && (r.Gateways < 2 || r.ChatBI != 0)) ||
				(mode == "chatbi" && (r.ChatBI < 2 || r.Gateways != 0)) ||
				(mode == "combined" && (r.Gateways < 2 || r.ChatBI < 2)) {
				return r
			}
		}
	}
	r.Status = "consistent"
	r.Stage = "complete"
	return r
}

func newerRolloutVersion(from, to string) bool {
	if !validSnapshotVersion(from) || !validSnapshotVersion(to) {
		return false
	}
	a, b := strings.Split(from[1:], "."), strings.Split(to[1:], ".")
	for i := range a {
		if len(a[i]) > 1 && a[i][0] == '0' || len(b[i]) > 1 && b[i][0] == '0' {
			return false
		}
	}
	for i := range a {
		if len(a[i]) != len(b[i]) {
			return len(a[i]) < len(b[i])
		}
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func newDoctorRolloutCommand() *cobra.Command {
	var mode, from, to, recovery string
	var paths [3]string
	var deployment, rolloutID, publicPath string
	cmd := &cobra.Command{Use: "rollout", Short: "Check multi-instance snapshots before upgrade, after upgrade and after recovery", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !newerRolloutVersion(from, to) || (mode != "gateway" && mode != "chatbi" && mode != "combined") || (recovery != "restart" && recovery != "rollback") {
				return errors.New("specify a deployment mode, increasing formal versions and restart or rollback")
			}
			var snapshots [3]doctorSnapshot
			var infos [3]os.FileInfo
			signed := cmd.Flags().Changed("public-key") || cmd.Flags().Changed("deployment-id") || cmd.Flags().Changed("rollout-id")
			var verifier rolloutVerifier
			if signed {
				var err error
				verifier, err = newRolloutVerifier(publicPath, deployment, rolloutID)
				if err != nil {
					return err
				}
			}
			for i, path := range paths {
				info, err := os.Lstat(path)
				if err != nil || !info.Mode().IsRegular() {
					return errInvalidDoctorSnapshot
				}
				for _, prev := range infos[:i] {
					if os.SameFile(prev, info) {
						return errInvalidDoctorSnapshot
					}
				}
				infos[i] = info
				if signed {
					snapshots[i], err = verifier.accept(path, rolloutStageNames[i])
					if err != nil {
						return err
					}
					continue
				}
				snapshots[i], err = readDoctorSnapshot(path)
				if err != nil {
					return errInvalidDoctorSnapshot
				}
			}
			report := checkRollout(mode, from, to, recovery, snapshots)
			if signed {
				report.Signature = "verified"
			}
			if err := json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
				return err
			}
			if report.Status != "consistent" {
				return doctorFailure{code: 1}
			}
			return nil
		}}
	cmd.Flags().StringVar(&mode, "mode", "", "gateway, chatbi or combined")
	cmd.Flags().StringVar(&from, "from-version", "", "baseline version")
	cmd.Flags().StringVar(&to, "to-version", "", "upgraded version")
	cmd.Flags().StringVar(&recovery, "recovery", "", "restart at the new version or rollback to the baseline")
	cmd.Flags().StringVar(&publicPath, "public-key", "", "trusted operations Ed25519 public key file for all three signed stages")
	cmd.Flags().StringVar(&deployment, "deployment-id", "", "independently expected deployment ID for signature verification")
	cmd.Flags().StringVar(&rolloutID, "rollout-id", "", "independently expected maintenance run ID for signature verification")
	for i, n := range rolloutStageNames {
		cmd.Flags().StringVar(&paths[i], n, "", "independent doctor snapshot for "+n)
	}
	cmd.AddCommand(newRolloutKeygenCommand(), newRolloutSignCommand())
	return cmd
}
