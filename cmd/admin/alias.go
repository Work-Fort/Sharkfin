// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newAliasCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alias",
		Short: "Manage channel aliases (former names that keep #name links working)",
		Long: "Channel aliases are former channel names that still resolve to the live channel, so\n" +
			"historical #old-name, #old-name#seq and /c/<old-name>/<seq> links keep working.\n" +
			"Renames record aliases automatically; use these commands to seed aliases for renames\n" +
			"done before aliases existed, or to free a name for reuse.",
	}
	cmd.AddCommand(newAliasAddCmd(), newAliasListCmd(), newAliasRmCmd())
	return cmd
}

func newAliasAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <channel-ref> <alias>",
		Short: "Make <alias> resolve to a channel (by name, alias or UUID)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			alias := domain.NormalizeChannelAlias(args[1])
			if err := domain.ValidateChannelName(alias); err != nil {
				return err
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
			if err := s.AddChannelAlias(ch.ID, alias); err != nil {
				return fmt.Errorf("add alias #%s: %w", alias, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added alias #%s -> #%s (uuid=%s)\n", alias, ch.Name, ch.UUID)
			return nil
		},
	}
}

func newAliasListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list [channel-ref]",
		Short: "List channel aliases, optionally for one channel",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			var channelID int64
			if len(args) == 1 {
				ch, err := s.GetChannelByRef(strings.TrimPrefix(strings.TrimSpace(args[0]), "#"))
				if err != nil {
					return err
				}
				channelID = ch.ID
			}
			aliases, err := s.ListChannelAliases()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			n := 0
			for _, a := range aliases {
				if channelID != 0 && a.ChannelID != channelID {
					continue
				}
				if n == 0 {
					fmt.Fprintln(w, "ALIAS\tCHANNEL\tUUID\tCREATED")
				}
				n++
				fmt.Fprintf(w, "#%s\t#%s\t%s\t%s\n", a.Alias, a.ChannelName, a.ChannelUUID, a.CreatedAt.UTC().Format(time.RFC3339))
			}
			if n == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No aliases")
				return nil
			}
			return w.Flush()
		},
	}
}

func newAliasRmCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm <alias>",
		Short: "Remove an alias, freeing the name for reuse",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			alias := domain.NormalizeChannelAlias(args[0])
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()
			if err := s.RemoveChannelAlias(alias); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed alias #%s\n", alias)
			return nil
		},
	}
}
