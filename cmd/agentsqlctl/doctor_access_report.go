package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/spf13/cobra"
)

var errAccessEvidence = errors.New("access-report requires two complete synthetic JSON files for the same database (1 MiB each at most)")

func newDoctorAccessReportCommand() *cobra.Command {
	var plan, observations string
	command := &cobra.Command{
		Use:   "access-report",
		Short: "Compare synthetic Q&A, MCP and BI access checks offline",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, expected, err := readAccessEvidence(plan, false)
			if err != nil {
				return err
			}
			actualDB, actual, err := readAccessEvidence(observations, true)
			if err != nil || actualDB != db {
				return errAccessEvidence
			}
			report, err := accessreport.Compare(db, expected, actual)
			if err != nil {
				return err
			}
			if err = json.NewEncoder(cmd.OutOrStdout()).Encode(report); err != nil {
				return err
			}
			if !report.Passed {
				return doctorFailure{code: 1}
			}
			return nil
		},
	}
	command.Flags().StringVar(&plan, "plan", "", "expected access decisions in a local JSON file")
	command.Flags().StringVar(&observations, "observations", "", "observed access decisions in a local JSON file")
	return command
}

// Use the same strict decoder as the access review console. Do not
// echo input values, filenames, raw database rows or decoder diagnostics.
func readAccessEvidence(path string, actual bool) (string, []accessreport.Record, error) {
	const limit = accessreport.MaxBytes
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", nil, errAccessEvidence
	}
	f, err := os.Open(path)
	if err != nil {
		return "", nil, errAccessEvidence
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", nil, errAccessEvidence
	}
	database, records, err := accessreport.Decode(data, actual)
	if err != nil {
		return "", nil, errAccessEvidence
	}
	return database, records, nil
}
