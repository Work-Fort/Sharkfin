// SPDX-License-Identifier: Apache-2.0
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

func cleanRef(arg string) (string, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(arg), "#")
	if ref == "" {
		return "", errors.New("channel cannot be empty")
	}
	return ref, nil
}

// call sends a request for the channel ref and decodes the reply into out.
func call(cmd *cobra.Command, opts *restcall.Options, method, ref, suffix string, body, out any) error {
	opts.Resolve(cmd)
	raw, err := restcall.Do(cmd.Context(), opts, method, "/api/v1/channels/"+url.PathEscape(ref)+suffix, body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func newMoveCmd() *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "move <channel> <parent>|none",
		Short: "Move a channel under a parent, or back to the top level",
		Long: `Makes a channel a sub-channel of a parent, or moves a sub-channel back to the
top level with "none".

The channel keeps its name, UUID, history, members, watches and aliases, and
policy rules for it keep working. In the sidebar a sub-channel shows without the
"<parent>-" part of its name. It is grouped under its parent's team, and stays
in that team when it moves back to the top level. A move that changes its team
needs the set_channel_team permission as well.

The parent must be an active top-level channel. A public channel cannot go under
a private one, and a channel that has sub-channels cannot become a sub-channel.

Needs the move_channel permission (admins have it) and, when a policy is active,
"manage" on the channel and on its old and new parent. Direct messages and
archived channels cannot be moved. For a parent that is itself named "none", use
its UUID.`,
		Example: `  sharkfin channel move release-notes release
  sharkfin channel move release-notes none`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := cleanRef(args[0])
			if err != nil {
				return err
			}
			parent := strings.TrimPrefix(strings.TrimSpace(args[1]), "#")
			if parent == "" {
				return errors.New(`parent cannot be empty (use "none" for the top level)`)
			}
			if parent == "none" {
				parent = ""
			}
			var res struct {
				Name       string `json:"name"`
				ParentName string `json:"parent_name"`
			}
			if err := call(cmd, &opts, http.MethodPatch, ref, "", map[string]string{"parent": parent}, &res); err != nil {
				return err
			}
			if res.ParentName == "" {
				fmt.Fprintf(cmd.OutOrStdout(), "#%s is now a top-level channel\n", res.Name)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "#%s is now a sub-channel of #%s\n", res.Name, res.ParentName)
			}
			return nil
		},
	}
	opts.AddFlags(cmd)
	return cmd
}

func newRenameCmd() *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "rename <channel> <new-name>",
		Short: "Rename a channel and the sub-channels named after it",
		Long: `Renames a channel. Its sub-channels named "<old name>-..." are renamed with it,
all or nothing. UUIDs, history and members stay, and the old names keep working
as aliases.

Policy rules match channel names, so check rules that use an old name.

Needs the rename_channel permission (admins have it) and, when a policy is
active, "manage" on every renamed channel under its old and new name.`,
		Example: `  sharkfin channel rename release shipping`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := cleanRef(args[0])
			if err != nil {
				return err
			}
			name := strings.TrimPrefix(strings.TrimSpace(args[1]), "#")
			if name == "" {
				return errors.New("new name cannot be empty")
			}
			type rename struct {
				OldName string `json:"old_name"`
				NewName string `json:"new_name"`
			}
			var res struct {
				rename
				SubChannels []rename `json:"sub_channels"`
			}
			if err := call(cmd, &opts, http.MethodPatch, ref, "", map[string]string{"name": name}, &res); err != nil {
				return err
			}
			for _, r := range append([]rename{res.rename}, res.SubChannels...) {
				fmt.Fprintf(cmd.OutOrStdout(), "#%s is now #%s\n", r.OldName, r.NewName)
			}
			return nil
		},
	}
	opts.AddFlags(cmd)
	return cmd
}

func newArchiveCmd(archive bool) *cobra.Command {
	var opts restcall.Options
	cmd := &cobra.Command{
		Use:   "archive <channel>",
		Short: "Archive a channel",
		Long: `Archives a channel: it leaves the channel list and nobody can post in it, but its
history stays readable. Undo with "sharkfin channel unarchive".

Needs the archive_channel permission (admins have it) and, when a policy is
active, "manage" on the channel. #general and direct messages cannot be archived.`,
		Example: `  sharkfin channel archive old-project`,
	}
	verb, word := "archive", "archived"
	if !archive {
		verb, word = "unarchive", "active again"
		cmd.Use = "unarchive <channel>"
		cmd.Short = "Bring an archived channel back"
		cmd.Long = `Brings an archived channel back to the channel list, with posting allowed again.

Needs the archive_channel permission (admins have it) and, when a policy is
active, "manage" on the channel.`
		cmd.Example = `  sharkfin channel unarchive old-project`
	}
	cmd.Args = cobra.ExactArgs(1)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ref, err := cleanRef(args[0])
		if err != nil {
			return err
		}
		var res struct {
			Name string `json:"name"`
		}
		if err := call(cmd, &opts, http.MethodPost, ref, "/"+verb, nil, &res); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "#%s is now %s\n", res.Name, word)
		return nil
	}
	opts.AddFlags(cmd)
	return cmd
}
