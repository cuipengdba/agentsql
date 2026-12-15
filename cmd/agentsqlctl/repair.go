package main

import (
	"encoding/json"

	"github.com/cuipengdba/agentsql/internal/repair"
	"github.com/spf13/cobra"
)

func newRepairCommand() *cobra.Command {
	var ds string
	var id, revision int64
	var before, after int
	cmd := &cobra.Command{Use: "repair", Short: "Prepare a repair for independent approval"}
	plan := &cobra.Command{Use: "plan-customer-tier", Short: "Print a PostgreSQL customer tier repair plan without connecting or executing", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := repair.CustomerTier(ds, id, revision, before, after)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(p)
		}}
	plan.Flags().StringVar(&ds, "datasource", "", "Authorized PostgreSQL datasource ID")
	plan.Flags().Int64Var(&id, "id", 0, "Customer primary key")
	plan.Flags().Int64Var(&revision, "revision", 0, "Expected current revision")
	plan.Flags().IntVar(&before, "from", -1, "Expected support tier (0 to 3)")
	plan.Flags().IntVar(&after, "to", -1, "Corrected support tier (0 to 3)")
	cmd.AddCommand(plan)
	return cmd
}
