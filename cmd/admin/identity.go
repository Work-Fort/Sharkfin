// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newIdentityCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "identity",
		Short: "Check and change which sign-in an identity is linked to",
	}
	cmd.AddCommand(newIdentityCheckCmd(), newIdentityRebindCmd())
	return cmd
}

func newIdentityCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "List identities whose usual sign-in would be refused (changes no identity)",
		Long: `List identities whose usual sign-in would be refused, because the stored
auth ID belongs to a different kind of sign-in:

  - agents and services not linked to their own key or certificate
  - people linked to a key or certificate instead of the identity provider

Fix one with "sharkfin admin identity rebind". Agents and services that sign in
through the identity provider are listed too; leave those as they are.`,
		Args: cobra.NoArgs,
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
			found := false
			for _, ident := range identities {
				problem := ident.SignInProblem()
				if problem == "" {
					continue
				}
				if !found {
					fmt.Fprintln(w, "USERNAME\tTYPE\tAUTH_ID_KIND\tSTATUS\tPROBLEM")
					found = true
				}
				status := "active"
				if ident.IsDeactivated() {
					status = "deactivated"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", ident.Username, ident.Type, domain.AuthIDKind(ident.AuthID), status, problem)
			}
			if !found {
				fmt.Fprintln(w, "No identities need a rebind.")
			}
			return w.Flush()
		},
	}
}

func newIdentityRebindCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rebind <username> <auth-id>",
		Short: "Link an identity to a different sign-in, keeping its role, channels and history",
		Long: `Link an identity to a different sign-in, keeping its role, channels and
history. Whoever signs in with <auth-id> becomes this identity. The auth ID is
mtls:<name> for a certificate, key:<name> for an API key, or the subject (sub)
the identity provider issues for a person. Existing sessions and keys stay valid.`,
		Example: `  sharkfin admin identity rebind build-agent mtls:build-agent
  sharkfin admin identity rebind alice 6f1c1c52-0000-4000-8000-000000000000`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			username, authID := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if username == "" || authID == "" {
				return fmt.Errorf("username and auth ID are required")
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			old, err := s.RebindIdentity(username, authID)
			if err != nil {
				return err
			}
			log.Warn("admin: identity rebound", "username", username, "old_auth_id", old, "new_auth_id", authID)
			fmt.Fprintf(cmd.OutOrStdout(), "Rebound %q from %q to %q\n", username, old, authID)
			return nil
		},
	}
}
