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

func newUserCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "Inspect, retype, deactivate, or reactivate user and agent identities",
	}
	cmd.AddCommand(
		newUserListCmd(),
		newUserSetTypeCmd(),
		newUserDeactivateCmd(),
		newUserReactivateCmd(),
	)
	return cmd
}

func newUserListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all identities with their role, type, and active/deactivated status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			identities, err := s.ListIdentities()
			if err != nil {
				return err
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "USERNAME\tTYPE\tROLE\tSTATUS\tDEACTIVATED_AT")
			for _, ident := range identities {
				status := "active"
				deactivatedAt := "-"
				if ident.DeactivatedAt != nil {
					status = "deactivated"
					deactivatedAt = ident.DeactivatedAt.UTC().Format(time.RFC3339)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", ident.Username, ident.Type, ident.Role, status, deactivatedAt)
			}
			return w.Flush()
		},
	}
}

func newUserSetTypeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-type <username> <user|agent|service>",
		Short: "Set an identity's type (service marks an integration, shown as a bot)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			username, identType := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if username == "" {
				return fmt.Errorf("username is required")
			}
			if err := domain.ValidateIdentityType(identType); err != nil {
				return err
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if err := s.SetUserType(username, identType); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set type of %q to %s\n", username, identType)
			return nil
		},
	}
}

func newUserDeactivateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "deactivate <username>",
		Aliases: []string{"disable"},
		Short:   "Deactivate an identity (revokes active sessions and hides from @mentions while preserving message history)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := strings.TrimSpace(args[0])
			if username == "" {
				return fmt.Errorf("username is required")
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			updated, err := s.SetIdentityDeactivated(username, true)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deactivated identity %q (id=%s)\n", updated.Username, updated.ID)
			return nil
		},
	}
}

func newUserReactivateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "reactivate <username>",
		Aliases: []string{"enable"},
		Short:   "Reactivate a previously deactivated identity",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			username := strings.TrimSpace(args[0])
			if username == "" {
				return fmt.Errorf("username is required")
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			updated, err := s.SetIdentityDeactivated(username, false)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Reactivated identity %q (id=%s)\n", updated.Username, updated.ID)
			return nil
		},
	}
}
