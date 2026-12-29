package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/cuipengdba/agentsql/internal/accessreport"
	"github.com/spf13/cobra"
)

// Separate command: retain the legacy two-file schema and exit codes.
func newDoctorAccessBatchCommand() *cobra.Command {
	var plan string
	var current, previous []string
	var batch accessreport.Batch
	var digestOnly bool
	cmd := &cobra.Command{
		Use: "access-batch", Short: "Merge synthetic receipt files offline and report retest gaps", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			budget := accessreport.BatchMaxBytes
			read := func(file string) (json.RawMessage, error) {
				fail := errors.New("invalid local review file or size limit")
				info, e := os.Lstat(file)
				if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > int64(min(accessreport.MaxBytes, budget)) {
					return nil, fail
				}
				f, e := os.Open(file)
				if e != nil {
					return nil, fail
				}
				defer f.Close()
				raw, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
				if err != nil || int64(len(raw)) != info.Size() {
					return nil, fail
				}
				budget -= len(raw)
				return raw, nil
			}
			raw, e := read(plan)
			if e != nil {
				return e
			}
			batch.Plan = raw
			if digestOnly {
				db, want, e := accessreport.Decode(raw, false)
				if e != nil {
					return e
				}
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"database": db, "plan_sha256": accessreport.PlanDigest(db, want)})
			}
			if len(current)+len(previous) > 256 {
				return errAccessEvidence
			}
			batch.Files = nil
			batch.Prior = nil
			for _, file := range current {
				v, e := read(file)
				if e != nil {
					return e
				}
				batch.Files = append(batch.Files, v)
			}
			for _, file := range previous {
				v, e := read(file)
				if e != nil {
					return e
				}
				batch.Prior = append(batch.Prior, v)
			}
			result, e := batch.Compare(time.Now().UTC())
			if e != nil {
				return e
			}
			if e = json.NewEncoder(cmd.OutOrStdout()).Encode(result); e != nil {
				return e
			}
			if !result.Passed {
				return doctorFailure{code: 1}
			}
			return nil
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&plan, "plan", "", "independently reviewed synthetic test plan")
	flags.BoolVar(&digestOnly, "digest-only", false, "show the plan fingerprint without importing observations")
	flags.StringVar(&batch.Round, "round", "", "current round ID")
	flags.StringVar(&batch.Baseline, "baseline", "", "authorization baseline ID")
	flags.StringArrayVar(&current, "observations", nil, "receipt file (repeatable)")
	flags.StringVar(&batch.PriorRound, "prior-round", "", "previous round ID")
	flags.StringArrayVar(&previous, "prior", nil, "previous receipt (repeatable)")
	flags.BoolVar(&batch.ConfirmLegacy, "confirm-legacy", false, "explicitly attribute legacy observations to supplied rounds and baseline")
	return cmd
}
