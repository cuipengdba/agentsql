package main

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/cuipengdba/agentsql/internal/chatbi"
	"github.com/spf13/cobra"
)

func newChatBISyncUsersCommand(configuration *string) *cobra.Command {
	var enroll bool
	var apply string
	var selected []string
	command := &cobra.Command{
		Use:   "sync-users",
		Short: "Review gateway identity links or confirmed Q&A suspensions (local operator only)",
		Long:  "Preview only by default. Use --enroll to review existing personal mappings. Run the same command with --apply and the reviewed digest to commit eligible changes. Never creates, enables or grants access to users.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("apply") && apply == "" {
				return errors.New("supply the exact review digest")
			}
			cfg, err := chatbi.LoadConfig(*configuration)
			if err != nil {
				return err
			}
			info, err := os.Stat(cfg.StorePath)
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				return errors.New("an initialized Q&A store is required")
			}
			service, err := chatbi.Assemble(cmd.Context(), cfg)
			if err != nil {
				return err
			}
			defer service.Store.Close()
			var targets []chatbi.ID
			for _, id := range selected {
				targets = append(targets, chatbi.ID(id))
			}
			report, err := service.SyncUsers(cmd.Context(), enroll, apply, targets...)
			if errors.Is(err, chatbi.ErrConflict) {
				return errors.New("directory review no longer matches, preview again")
			}
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
		},
	}
	command.Flags().BoolVar(&enroll, "enroll", false, "Review new personal links and changes to the same person's authoritative mappings")
	command.Flags().StringVar(&apply, "apply", "", "Commit the eligible changes from this exact review digest")
	command.Flags().StringArrayVar(&selected, "user", nil, "Restrict to a Q&A user ID (repeatable, default all eligible users)")
	return command
}
