// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
)

var lineCollapser = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func openStore(cmd *cobra.Command) (domain.Store, error) {
	return infra.Open(config.DatabaseDSN(cmd.Flags()))
}

// policyDecides reports whether the policy's rules replaced the database roles.
func policyDecides(s domain.Store) (bool, error) {
	v, err := s.GetSetting(domain.SettingPolicyUnified)
	if err != nil && !errors.Is(err, domain.ErrSettingNotFound) {
		return false, err
	}
	return v == "true", nil
}

// openRoleStore is openStore for commands that change database roles, which no
// longer have an effect once the policy decides.
func openRoleStore(cmd *cobra.Command) (domain.Store, error) {
	s, err := openStore(cmd)
	if err != nil {
		return nil, err
	}
	active, err := policyDecides(s)
	if err == nil && active {
		err = errors.New("roles are managed by the policy: change its groups and rules with \"sharkfin policy\"")
	}
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// NewAdminCmd creates the admin subcommand for direct DB role management.
func NewAdminCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Manage roles and permissions directly via the database",
	}

	cmd.PersistentFlags().String("db", "", "Database DSN (postgres://... or path to SQLite file)")

	cmd.AddCommand(
		newSetRoleCmd(),
		newSetNotifyCmd(),
		newListChannelsCmd(),
		newRenameChannelCmd(),
		newCreateRoleCmd(),
		newDeleteRoleCmd(),
		newGrantCmd(),
		newRevokeCmd(),
		newListRolesCmd(),
		newKeyCmd(),
		newPushKeyCmd(),
		newPolicyCmd(),
		newUserCmd(),
		newIdentityCmd(),
		newDeactivateExternalCmd(),
		newChannelCmd(),
		newSettingCmd(),
		newAliasCmd(),
		newSeqMapCmd(),
		newRewriteRefsCmd(),
		newRewriteTextCmd(),
	)

	return cmd
}

func newSetNotifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-notify <username> <channel> <all|mentions|none>",
		Short: "Set a user's or agent's notification level for a channel",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := strings.TrimSpace(args[0])
			chName := strings.TrimPrefix(strings.TrimSpace(args[1]), "#")
			level := strings.ToLower(strings.TrimSpace(args[2]))
			if !domain.ValidNotifyLevel(level) {
				return fmt.Errorf("invalid notify level %q (want all, mentions, or none)", args[2])
			}

			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			ident, err := s.GetIdentityByUsername(username)
			if err != nil {
				return fmt.Errorf("get identity %q: %w", username, err)
			}
			ch, err := s.GetChannelByName(chName)
			if err != nil {
				return fmt.Errorf("get channel %q: %w", chName, err)
			}
			if err := s.SetChannelNotifyLevel(ch.ID, ident.ID, level); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set notify level %q for %q on #%s\n", level, ident.Username, ch.Name)
			return nil
		},
	}
}

func newListChannelsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list-channels",
		Short: "List all non-DM channels with their immutable UUIDs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			channels, err := s.ListAllChannelsWithMembership("")
			if err != nil {
				return err
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "UUID\tNAME\tVISIBILITY")
			for _, ch := range channels {
				vis := "private"
				if ch.Public {
					vis = "public"
				}
				fmt.Fprintf(w, "%s\t#%s\t%s\n", ch.UUID, ch.Name, vis)
			}
			return w.Flush()
		},
	}
}

func newRenameChannelCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename-channel <channel-or-uuid> <new-name>",
		Short: "Rename a non-DM channel, and its sub-channels named after it, while preserving IDs and UUIDs",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			newName := strings.TrimPrefix(strings.TrimSpace(args[1]), "#")
			if ref == "" {
				return fmt.Errorf("channel reference is required")
			}
			if err := domain.ValidateChannelName(newName); err != nil {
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
			if ch.Type != "channel" {
				return domain.ErrCannotRenameDM
			}
			if ch.Name == newName {
				return fmt.Errorf("channel is already named #%s", newName)
			}
			renames, err := s.RenameChannelFamily(ch.ID, newName, nil)
			if err != nil {
				return err
			}
			for _, r := range renames {
				fmt.Fprintf(cmd.OutOrStdout(), "Renamed channel #%s -> #%s (uuid=%s)\n", r.OldName, r.NewName, r.UUID)
			}
			return nil
		},
	}
}

func newSetRoleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-role <username> <role>",
		Short: "Set a user's role",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openRoleStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := s.SetUserRole(args[0], args[1]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set role %q on user %q\n", args[1], args[0])
			return nil
		},
	}
}

func newCreateRoleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "create-role <name>",
		Short: "Create a custom role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openRoleStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := s.CreateRole(args[0]); err != nil {
				return err
			}
			// Custom emojis are for everyone unless someone takes them away.
			if err := s.GrantPermission(args[0], "emoji:use"); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created role %q\n", args[0])
			return nil
		},
	}
}

func newDeleteRoleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete-role <name>",
		Short: "Delete a custom role",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openRoleStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := s.DeleteRole(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted role %q\n", args[0])
			return nil
		},
	}
}

func newGrantCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "grant <role> <permission>",
		Short: "Grant a permission to a role",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openRoleStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := s.GrantPermission(args[0], args[1]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Granted %q to role %q\n", args[1], args[0])
			return nil
		},
	}
}

func newRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <role> <permission>",
		Short: "Revoke a permission from a role",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openRoleStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := s.RevokePermission(args[0], args[1]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Revoked %q from role %q\n", args[1], args[0])
			return nil
		},
	}
}

func newListRolesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list-roles",
		Short: "List all roles and their permissions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			roles, err := s.ListRoles()
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			for _, r := range roles {
				label := r.Name
				if r.BuiltIn {
					label += " (built-in)"
				}

				perms, err := s.GetRolePermissions(r.Name)
				if err != nil {
					return err
				}

				if len(perms) == 0 {
					fmt.Fprintf(out, "%s: (no permissions)\n", label)
				} else {
					fmt.Fprintf(out, "%s: %s\n", label, strings.Join(perms, ", "))
				}
			}
			return nil
		},
	}
}

func newKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "key",
		Short: "Issue and revoke revocable per-agent API keys",
	}
	cmd.AddCommand(
		newKeyCreateCmd(),
		newKeyRevokeCmd(),
	)
	return cmd
}

func newKeyCreateCmd() *cobra.Command {
	var (
		identityName string
		identType    string
		displayName  string
		ttlStr       string
		joinRaw      string
		outFile      string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Mint a revocable key bound to an agent or service identity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(identityName)
			if name == "" {
				return fmt.Errorf("--identity is required")
			}
			switch identType {
			case "agent", "service", "user":
			default:
				return fmt.Errorf("invalid --type %q (want agent, service, or user)", identType)
			}
			ttl, err := time.ParseDuration(ttlStr)
			if err != nil || ttl <= 0 {
				return fmt.Errorf("invalid --ttl %q: must be a positive duration (e.g. 2160h)", ttlStr)
			}
			disp := strings.TrimSpace(displayName)
			if disp == "" {
				disp = name
			}

			type joinSpec struct {
				channel string
				level   string
			}
			var joins []joinSpec
			if strings.TrimSpace(joinRaw) != "" {
				for _, rawEntry := range strings.Split(joinRaw, ",") {
					entry := strings.TrimSpace(rawEntry)
					if entry == "" {
						continue
					}
					chName := entry
					level := domain.NotifyAll
					if left, right, hasColon := strings.Cut(entry, ":"); hasColon {
						chName = strings.TrimSpace(left)
						level = strings.ToLower(strings.TrimSpace(right))
						if !domain.ValidNotifyLevel(level) {
							return fmt.Errorf("invalid notify level %q for channel %q (want all, mentions, or none)", right, chName)
						}
					}
					if chName == "" {
						return fmt.Errorf("invalid --join entry %q", rawEntry)
					}
					joins = append(joins, joinSpec{channel: chName, level: level})
				}
			}

			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			ident, err := s.UpsertIdentity("key:"+name, name, disp, identType, identType)
			if err != nil {
				return fmt.Errorf("upsert identity: %w", err)
			}

			for _, j := range joins {
				ch, err := s.GetChannelByName(j.channel)
				if err != nil {
					return fmt.Errorf("join channel %q: %w", j.channel, err)
				}
				if err := s.SetChannelNotifyLevel(ch.ID, ident.ID, j.level); err != nil {
					return fmt.Errorf("set notify level %q on %q: %w", j.level, j.channel, err)
				}
			}

			sm := auth.NewSessionManager(s, ttl)
			rawKey, expiresAt, err := sm.CreateKey(ident.ID, "api_key", nil)
			if err != nil {
				return fmt.Errorf("create key: %w", err)
			}

			if outFile != "" {
				if err := os.MkdirAll(filepath.Dir(outFile), 0700); err != nil {
					return fmt.Errorf("create credentials dir: %w", err)
				}
				if err := os.WriteFile(outFile, []byte(rawKey+"\n"), 0600); err != nil {
					return fmt.Errorf("write %s: %w", outFile, err)
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "Issued key for %s (type=%s, expires_at=%s) -> %s (mode 0600)\n",
					ident.Username, ident.Type, expiresAt.UTC().Format(time.RFC3339), outFile)
				return nil
			}

			fmt.Fprintln(cmd.OutOrStdout(), rawKey)
			fmt.Fprintf(cmd.ErrOrStderr(), "Issued key for %s (type=%s, expires_at=%s)\n",
				ident.Username, ident.Type, expiresAt.UTC().Format(time.RFC3339))
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&identityName, "identity", "", "Identity username bound to this key (required)")
	flags.StringVar(&identType, "type", "agent", "Identity type: agent, service, or user")
	flags.StringVar(&displayName, "display-name", "", "Optional display name (defaults to --identity)")
	flags.StringVar(&ttlStr, "ttl", "2160h", "Key lifetime duration (e.g. 2160h for 90 days)")
	flags.StringVar(&joinRaw, "join", "", "Comma-separated list of existing channels to join (optional :all|:mentions|:none level suffix)")
	flags.StringVar(&outFile, "out", "", "Write key to file (mode 0600) instead of stdout")

	return cmd
}

func newKeyRevokeCmd() *cobra.Command {
	var filePath string

	cmd := &cobra.Command{
		Use:   "revoke [key|-]",
		Short: "Revoke an issued agent/service API key",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var rawKey string
			switch {
			case filePath != "":
				b, err := os.ReadFile(filePath)
				if err != nil {
					return fmt.Errorf("read %s: %w", filePath, err)
				}
				rawKey = strings.TrimSpace(string(b))
			case len(args) == 1 && args[0] == "-":
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return fmt.Errorf("read stdin: %w", err)
				}
				rawKey = strings.TrimSpace(string(b))
			case len(args) == 1:
				rawKey = strings.TrimSpace(args[0])
			default:
				return fmt.Errorf("provide a key, '-', or --file <path>")
			}
			if rawKey == "" {
				return fmt.Errorf("key is empty")
			}

			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := auth.NewSessionManager(s, 0).Revoke(rawKey); err != nil {
				return fmt.Errorf("revoke key: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Revoked key")
			return nil
		},
	}

	cmd.Flags().StringVar(&filePath, "file", "", "Path to file containing the key to revoke")
	return cmd
}
