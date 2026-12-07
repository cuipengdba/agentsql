package main

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/spf13/cobra"
)

type doctorComparison struct {
	Schema  int                     `json:"schema_version"`
	Status  string                  `json:"status"`
	Error   string                  `json:"error,omitempty"`
	Changes []doctorChange          `json:"changes"`
	Issues  []doctorComparisonIssue `json:"issues"`
}

type doctorChange struct {
	Name    string               `json:"name"`
	Target  string               `json:"target,omitempty"`
	Before  *doctorSnapshotCheck `json:"before"`
	After   *doctorSnapshotCheck `json:"after"`
	Allowed bool                 `json:"allowed"`
}

type doctorComparisonIssue struct {
	Name   string `json:"name"`
	Target string `json:"target,omitempty"`
	Side   string `json:"side"`
	Reason string `json:"reason"`
}

type doctorComparisonFailure struct{ code int }

func (failure doctorComparisonFailure) Error() string {
	if failure.code == 2 {
		return "doctor comparison has invalid input"
	}
	return "doctor comparison blocked"
}

func (failure doctorComparisonFailure) ExitCode() int { return failure.code }

func newDoctorCompareCommand() *cobra.Command {
	var before, after, allowedVersion string
	var allowedTargets []string
	command := &cobra.Command{
		Use: "compare", Short: "Compare two sanitized canary snapshots offline", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			baseline, err := readDoctorSnapshot(before)
			if err != nil {
				return invalidDoctorComparison(command.OutOrStdout(), "invalid_before")
			}
			candidate, err := readDoctorSnapshot(after)
			if err != nil {
				return invalidDoctorComparison(command.OutOrStdout(), "invalid_after")
			}
			if baseline.KeyID != candidate.KeyID {
				return invalidDoctorComparison(command.OutOrStdout(), "different_snapshot_keys")
			}
			if baseline.ExpectedVersion != candidate.ExpectedVersion ||
				*baseline.RequireSharedQueryBudget != *candidate.RequireSharedQueryBudget {
				return invalidDoctorComparison(command.OutOrStdout(), "different_check_requirements")
			}
			allowed, err := doctorUpgradeScope(baseline, allowedVersion, allowedTargets)
			if err != nil {
				return invalidDoctorComparison(command.OutOrStdout(), "invalid_upgrade_scope")
			}
			comparison := compareDoctorSnapshots(baseline, candidate, allowed, allowedVersion)
			if err := json.NewEncoder(command.OutOrStdout()).Encode(comparison); err != nil {
				return err
			}
			if comparison.Status == "blocked" {
				return doctorComparisonFailure{code: 1}
			}
			return nil
		},
	}
	command.Flags().StringVar(&before, "before", "", "baseline snapshot JSON file")
	command.Flags().StringVar(&after, "after", "", "candidate snapshot JSON file")
	command.Flags().StringVar(&allowedVersion, "allow-version", "", "replacement version allowed only for the named targets")
	command.Flags().StringArrayVar(&allowedTargets, "allow-target", nil, "stable target ID from the baseline snapshot (repeatable)")
	return command
}

func newDoctorComparison() doctorComparison {
	return doctorComparison{Schema: doctorSnapshotSchema, Status: "unchanged", Changes: []doctorChange{}, Issues: []doctorComparisonIssue{}}
}

func invalidDoctorComparison(writer io.Writer, reason string) error {
	comparison := newDoctorComparison()
	comparison.Status, comparison.Error = "invalid", reason
	if err := json.NewEncoder(writer).Encode(comparison); err != nil {
		return err
	}
	return doctorComparisonFailure{code: 2}
}

func doctorUpgradeScope(baseline doctorSnapshot, version string, ids []string) (map[string]bool, error) {
	if version == "" && len(ids) == 0 {
		return nil, nil
	}
	invalid := errors.New("invalid planned upgrade")
	if !validSnapshotVersion(version) || version == baseline.ExpectedVersion || len(ids) == 0 || len(ids) > maxDoctorLiveOrigins {
		return nil, invalid
	}
	known := make(map[string]bool)
	for _, check := range baseline.Checks {
		if check.Name == "gateway_health" || check.Name == "chatbi_health" {
			known[check.Target] = true
		}
	}
	allowed := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !known[id] || allowed[id] {
			return nil, invalid
		}
		allowed[id] = true
	}
	return allowed, nil
}

func compareDoctorSnapshots(before, after doctorSnapshot, allowed map[string]bool, allowedVersion string) doctorComparison {
	report := newDoctorComparison()
	left, right := indexDoctorSnapshot(before), indexDoctorSnapshot(after)
	all := make(map[doctorCheckID]bool, len(left)+len(right))
	for id := range left {
		all[id] = true
	}
	for id := range right {
		all[id] = true
	}
	for _, id := range slices.SortedFunc(maps.Keys(all), orderDoctorChecks) {
		old, next := left[id], right[id]
		baselineVersion, candidateVersion := before.ExpectedVersion, after.ExpectedVersion
		if allowed[id.target] && next != nil && next.Version == allowedVersion {
			candidateVersion = allowedVersion
		}
		report.check(id, "before", old, baselineVersion, *before.RequireSharedQueryBudget)
		report.check(id, "after", next, candidateVersion, *after.RequireSharedQueryBudget)
		if reflect.DeepEqual(old, next) {
			continue
		}
		allowedChange := false
		if old != nil && next != nil && allowed[id.target] && old.Version == baselineVersion && next.Version == allowedVersion {
			updated := *old
			updated.Version = allowedVersion
			allowedChange = reflect.DeepEqual(&updated, next)
		}
		report.Changes = append(report.Changes, doctorChange{id.name, id.target, old, next, allowedChange})
		if !allowedChange {
			report.Status = "blocked"
		}
	}
	if report.Status != "blocked" && len(report.Changes) != 0 {
		report.Status = "expected"
	}
	return report
}

func indexDoctorSnapshot(snapshot doctorSnapshot) map[doctorCheckID]*doctorSnapshotCheck {
	checks := make(map[doctorCheckID]*doctorSnapshotCheck, len(snapshot.Checks))
	for i := range snapshot.Checks {
		check := &snapshot.Checks[i]
		checks[check.id()] = check
	}
	return checks
}

func (report *doctorComparison) check(id doctorCheckID, side string, check *doctorSnapshotCheck, version string, requireShared bool) {
	var reason string
	switch {
	case check == nil:
		reason = "missing_check"
	case check.Status != "ready":
		reason = check.Status
	case check.Version != "" && check.Version != version:
		reason = "unexpected_version"
	case check.Budget == "unreported":
		reason = "missing_query_budget"
	case requireShared && check.Budget != "" && check.Budget != "postgres_shared":
		reason = "shared_query_budget_required"
	default:
		return
	}
	report.Status = "blocked"
	report.Issues = append(report.Issues, doctorComparisonIssue{id.name, id.target, side, reason})
}
