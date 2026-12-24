// SPDX-License-Identifier: Apache-2.0

// Package channel manages existing channels through the daemon.
package channel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

// NewChannelCmd creates the channel command.
func NewChannelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "channel",
		Short: "Manage a channel",
	}
	cmd.AddCommand(newCreateCmd(), newVisibilityCmd(), newTeamCmd(), newMoveCmd(), newRenameCmd(), newArchiveCmd(true), newArchiveCmd(false))
	return cmd
}

func newVisibilityCmd() *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "visibility <channel> public|private",
		Short: "Make a channel public or private",
		Long: `Makes a channel public or private.

Public: everyone who can read public channels sees the channel and its whole
history, including messages sent while it was private. Private: only its
members can read it; members stay members. When a policy is active, private
channels also need a rule that lets those members read.

Sub-channels are not changed with their parent: each keeps its own visibility.
A sub-channel of a private channel cannot be made public.

Explicit channel blocks in the server's policy file (permissions.hujson) still
win over this setting: a channel with its own rule is readable by whoever that
rule names, not by the policy's "public_channels" groups.

Needs the change_channel_visibility permission (admins have it) and, when a
policy is active, "manage" on the channel. Direct messages and archived
channels cannot be changed.`,
		Example: `  sharkfin channel visibility design public
  sharkfin channel visibility design private`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			if ref == "" {
				return errors.New("channel cannot be empty")
			}
			var public bool
			switch strings.ToLower(strings.TrimSpace(args[1])) {
			case "public":
				public = true
			case "private":
			default:
				return fmt.Errorf("invalid visibility %q (want public or private)", args[1])
			}
			opts.Resolve(cmd)
			raw, err := restcall.Do(cmd.Context(), &opts, http.MethodPatch, "/api/v1/channels/"+url.PathEscape(ref), map[string]bool{"public": public})
			if err != nil {
				return err
			}
			var res struct {
				Name   string `json:"name"`
				Public bool   `json:"public"`
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
			word := "private"
			if res.Public {
				word = "public"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "#%s is now %s\n", res.Name, word)
			return nil
		},
	}
	opts.AddFlags(cmd)
	return cmd
}

func newTeamCmd() *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "team <channel> <slug>|none",
		Short: "Group a channel under a team",
		Long: `Groups a channel under a Hive team, or under no team with "none".

The team is for grouping only, such as in the sidebar. It never gives or
removes access: members of the team get no access from it, and nobody loses any.
Who can use a channel stays with the policy file (including its "team:<slug>"
entries), roles and channel membership.

Sub-channels always have their parent's team and cannot be set. The channel
keeps its team when the team is renamed.

Needs the set_channel_team permission (admins have it) and, when a policy is
active, "manage" on the channel. Direct messages and archived channels cannot
be changed. Setting a team needs the server to be connected to Hive
(--hive-url); "none" always works.`,
		Example: `  sharkfin channel team release-notes core
  sharkfin channel team release-notes none`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			if ref == "" {
				return errors.New("channel cannot be empty")
			}
			slug := strings.TrimSpace(args[1])
			if slug == "" {
				return errors.New(`team cannot be empty (use "none" for no team)`)
			}
			if slug == "none" {
				slug = ""
			}
			opts.Resolve(cmd)
			raw, err := restcall.Do(cmd.Context(), &opts, http.MethodPatch, "/api/v1/channels/"+url.PathEscape(ref), map[string]string{"team": slug})
			if err != nil {
				return err
			}
			var res struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
			if slug == "" {
				fmt.Fprintf(cmd.OutOrStdout(), "#%s has no team\n", res.Name)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "#%s is now grouped under %s\n", res.Name, slug)
			}
			return nil
		},
	}
	opts.AddFlags(cmd)
	return cmd
}
