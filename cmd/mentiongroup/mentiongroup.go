// SPDX-License-Identifier: Apache-2.0

// Package mentiongroup implements `sharkfin mention-group`: names such as
// @design that mention all their members. The daemon serves them on its
// WebSocket, as for Settings > Groups in the web UI, and not over REST.
package mentiongroup

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

// exclusive is the mode of role handles, which are kept as groups too.
const exclusive = "exclusive"

// NewMentionGroupCmd creates the mention-group command.
func NewMentionGroupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mention-group",
		Short: "Manage mention groups like @design",
		Long: `Manages mention groups: names such as @design that mention all their members.
Only whoever created a group can change its members or delete it.

Role handles, which have one holder, are managed with "sharkfin handle".`,
		Example: `  sharkfin mention-group list
  sharkfin mention-group create design
  sharkfin mention-group add-member design alice
  sharkfin mention-group remove-member design alice
  sharkfin mention-group delete design`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(newListCmd(), newCreateCmd(), newDeleteCmd(),
		newMemberCmd("add-member", "Add a user to a group you created", "mention_group_add_member", "Added @%s to @%s\n"),
		newMemberCmd("remove-member", "Remove a user from a group you created", "mention_group_remove_member", "Removed @%s from @%s\n"))
	return cmd
}

func cleanName(arg, what string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(arg), "@")
	if name == "" {
		return "", fmt.Errorf("a %s is required", what)
	}
	return name, nil
}

func dial(cmd *cobra.Command, rest *restcall.Options) (*restcall.Socket, error) {
	rest.Resolve(cmd)
	return restcall.DialSocket(cmd.Context(), rest)
}

// refuseHandle returns an error when slug is a role handle. The daemon would
// let its creator delete it, or take it from its holder, like any other group.
func refuseHandle(s *restcall.Socket, slug string) error {
	raw, err := s.Call("mention_group_get", &sharkfinv1.MentionGroupRequest{Slug: slug})
	if err != nil {
		return err
	}
	var g sharkfinv1.MentionGroup
	if err := wire.Unmarshal(raw, &g); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if g.GetMode() == exclusive {
		return fmt.Errorf("@%s is a role handle, not a mention group: use `sharkfin handle`", slug)
	}
	return nil
}

func newListCmd() *cobra.Command {
	var rest restcall.Options
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the mention groups and their members",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := dial(cmd, &rest)
			if err != nil {
				return err
			}
			defer s.Close()
			raw, err := s.Call("mention_group_list", nil)
			if err != nil {
				return err
			}
			var reply struct {
				Groups json.RawMessage `json:"groups"`
			}
			if err := json.Unmarshal(raw, &reply); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
			items, groups, err := restcall.DecodeList[sharkfinv1.MentionGroup](reply.Groups)
			if err != nil {
				return err
			}
			shown := make([]json.RawMessage, 0, len(items))
			var open []*sharkfinv1.MentionGroup
			for i, g := range groups {
				if g.GetMode() != exclusive {
					shown, open = append(shown, items[i]), append(open, g)
				}
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return restcall.PrintJSON(out, shown)
			}
			if len(open) == 0 {
				_, err := fmt.Fprintln(out, "No mention groups.")
				return err
			}
			slices.SortFunc(open, func(a, b *sharkfinv1.MentionGroup) int { return strings.Compare(a.GetSlug(), b.GetSlug()) })
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "GROUP\tCREATED BY\tMEMBERS")
			for _, g := range open {
				fmt.Fprintf(tw, "@%s\t%s\t%s\n", g.GetSlug(), orDash(g.GetCreatedBy()), orDash(strings.Join(g.GetMembers(), ", ")))
			}
			return tw.Flush()
		},
	}
	rest.AddFlags(cmd)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func newCreateCmd() *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a mention group without members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug, err := cleanName(args[0], "group name")
			if err != nil {
				return err
			}
			s, err := dial(cmd, &rest)
			if err != nil {
				return err
			}
			defer s.Close()
			if _, err := s.Call("mention_group_create", &sharkfinv1.MentionGroupRequest{Slug: slug}); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created @%s\n", slug)
			return err
		},
	}
	rest.AddFlags(cmd)
	return cmd
}

func newDeleteCmd() *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a mention group you created",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug, err := cleanName(args[0], "group name")
			if err != nil {
				return err
			}
			s, err := dial(cmd, &rest)
			if err != nil {
				return err
			}
			defer s.Close()
			if err := refuseHandle(s, slug); err != nil {
				return err
			}
			if _, err := s.Call("mention_group_delete", &sharkfinv1.MentionGroupRequest{Slug: slug}); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted @%s\n", slug)
			return err
		},
	}
	rest.AddFlags(cmd)
	return cmd
}

// newMemberCmd creates add-member or remove-member. done has the user and the group.
func newMemberCmd(name, short, request, done string) *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   name + " <group> <username>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug, err := cleanName(args[0], "group name")
			if err != nil {
				return err
			}
			user, err := cleanName(args[1], "username")
			if err != nil {
				return err
			}
			s, err := dial(cmd, &rest)
			if err != nil {
				return err
			}
			defer s.Close()
			if err := refuseHandle(s, slug); err != nil {
				return err
			}
			if _, err := s.Call(request, &sharkfinv1.MentionGroupMemberRequest{Slug: slug, Username: user}); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), done, user, slug)
			return err
		},
	}
	rest.AddFlags(cmd)
	return cmd
}
