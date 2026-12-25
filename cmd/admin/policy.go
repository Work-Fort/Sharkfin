// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func newPolicyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Inspect and manage DB-stored authorization policies",
	}

	cmd.AddCommand(
		newPolicyShowCmd(),
		newPolicyImportCmd(),
		newPolicyRevisionsCmd(),
	)
	return cmd
}

func newPolicyShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Print the latest stored DB policy revision",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			rev, err := s.GetLatestPolicyRevision()
			if err != nil {
				return err
			}
			if rev == nil {
				fmt.Fprintln(cmd.OutOrStdout(), "No policy revisions stored in database.")
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), rev.PolicyJSON)
			return nil
		},
	}
}

func newPolicyImportCmd() *cobra.Command {
	var note string
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Validate a HuJSON policy file and store it as the next DB policy revision",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := os.ReadFile(args[0])
			if err != nil {
				return fmt.Errorf("read policy file: %w", err)
			}
			pol, err := policy.Parse(data)
			if err != nil {
				return fmt.Errorf("validate policy: %w", err)
			}
			outside, err := auth.LoadOutsidePrefixes(config.IssuersFile(cmd.Flags()))
			if err != nil {
				return fmt.Errorf("--oidc-issuers-file: %w", err)
			}
			if err := pol.CheckOutsiders(outside...); err != nil {
				return fmt.Errorf("validate policy: %w", err)
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			if active, err := policyDecides(s); err != nil {
				return err
			} else if active && len(pol.Rules) == 0 {
				return policy.ErrNoRules
			}

			if note == "" {
				note = "imported via sharkfin admin policy import"
			}
			rev, err := s.SavePolicyRevision(string(data), "cli-admin", note)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Imported policy revision v%d (%s)\n", rev.Version, rev.Note)
			return nil
		},
	}
	config.AddIssuersFileFlag(cmd.Flags())
	cmd.Flags().StringVar(&note, "note", "", "Optional revision note")
	return cmd
}

func newPolicyRevisionsCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "revisions",
		Short: "List stored DB policy revisions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()

			revs, err := s.ListPolicyRevisions(limit)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "VERSION\tUPDATED_BY\tCREATED_AT\tNOTE")
			for _, r := range revs {
				fmt.Fprintf(tw, "v%d\t%s\t%s\t%s\n", r.Version, r.UpdatedBy, r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), r.Note)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of revisions to list")
	return cmd
}
