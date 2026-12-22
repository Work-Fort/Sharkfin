// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
)

func newChannelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "channel",
		Short: "Archive channels or set the default ones directly via the database",
	}
	cmd.AddCommand(
		newChannelArchiveCmd(),
		newChannelUnarchiveCmd(),
		newChannelDefaultCmd(),
	)
	return cmd
}

func newChannelDefaultCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "default <channel> on|off",
		Short: "Set whether new users join a public channel, by name or UUID",
		Long: `Sets whether new users and agents join a public channel when they first
connect. Nobody who already connected joins or leaves. The setting belongs to
the channel, so it stays when the channel is renamed.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			var on bool
			switch strings.ToLower(strings.TrimSpace(args[1])) {
			case "on":
				on = true
			case "off":
			default:
				return fmt.Errorf("invalid value %q (want on or off)", args[1])
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			ch, err := s.GetChannelByRef(ref)
			if err != nil {
				return err
			}
			if _, err := pkgdaemon.SetChannelDefault(s, ch, on); err != nil {
				return err
			}
			if on {
				fmt.Fprintf(cmd.OutOrStdout(), "New users join #%s (uuid=%s)\n", ch.Name, ch.UUID)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "New users no longer join #%s (uuid=%s)\n", ch.Name, ch.UUID)
			}
			return nil
		},
	}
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
