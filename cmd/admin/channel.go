// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func newChannelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "channel",
		Short: "Archive or unarchive channels directly via the database",
	}
	cmd.AddCommand(
		newChannelArchiveCmd(),
		newChannelUnarchiveCmd(),
	)
	return cmd
}

func newChannelArchiveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "archive <channel>",
		Short: "Archive a channel by name or UUID (cannot archive #general or DMs)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			ch, err := s.GetChannelByRef(ref)
			if err != nil {
				return err
			}
			updated, err := s.SetChannelArchived(ch.ID, true, "cli-admin")
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Archived #%s (uuid=%s)\n", updated.Name, updated.UUID)
			return nil
		},
	}
}

func newChannelUnarchiveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unarchive <channel>",
		Short: "Restore an archived channel by name or UUID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			ch, err := s.GetChannelByRef(ref)
			if err != nil {
				return err
			}
			updated, err := s.SetChannelArchived(ch.ID, false, "")
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Unarchived #%s (uuid=%s)\n", updated.Name, updated.UUID)
			return nil
		},
	}
}
