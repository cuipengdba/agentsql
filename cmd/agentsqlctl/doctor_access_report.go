package main

import (
	"bytes"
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

// Reuse the Q&A fixture decoder to reject duplicate object fields. Do not
// echo input values, filenames, raw database rows or decoder diagnostics.
func readAccessEvidence(path string, actual bool) (string, []accessreport.Record, error) {
	const limit = 1 << 20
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
	var file qaRegressionRow
	if err != nil || len(data) > limit || json.Unmarshal(data, &file) != nil || len(file) != 2 {
		return "", nil, errAccessEvidence
	}
	var database string
	var rows []json.RawMessage
	if json.Unmarshal(file["database"], &database) != nil || json.Unmarshal(file["records"], &rows) != nil || len(rows) == 0 || len(rows) > 1300 {
		return "", nil, errAccessEvidence
	}
	records := make([]accessreport.Record, len(rows))
	for i, data := range rows {
		var row qaRegressionRow
		if json.Unmarshal(data, &row) != nil || json.Unmarshal(data, &records[i]) != nil {
			return "", nil, errAccessEvidence
		}
		for name, value := range row {
			if bytes.Equal(value, []byte("null")) {
				return "", nil, errAccessEvidence
			}
			switch name {
			case "case", "channel", "phase", "outcome":
			case "scope":
				if records[i].Outcome != "allow" {
					return "", nil, errAccessEvidence
				}
			case "at", "audit_id":
				if !actual {
					return "", nil, errAccessEvidence
				}
			default:
				return "", nil, errAccessEvidence
			}
		}
	}
	return database, records, nil
}
