// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/config"
	pkgpolicy "github.com/Work-Fort/sharkfin/pkg/policy"
)

// NewPolicyCmd creates the policy subcommand for validating HuJSON policy files
// and for reading and changing the daemon's policy.
func NewPolicyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Check policy files, and read and change the daemon's policy",
	}

	checkCmd := &cobra.Command{
		Use:   "check <policy-file> [tests-file]",
		Short: "Validate a policy file and optionally run policy assertion tests",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pol, err := pkgpolicy.LoadFile(args[0])
			if err != nil {
				return err
			}
			outside, err := auth.LoadOutsidePrefixes(config.IssuersFile(cmd.Flags()))
			if err != nil {
				return fmt.Errorf("--oidc-issuers-file: %w", err)
			}
			if err := pol.CheckOutsiders(outside...); err != nil {
				return err
			}
			fmt.Printf("policy OK: %s (%d groups, %d channel rules)\n", args[0], len(pol.Groups), len(pol.Channels))

			if len(args) == 2 {
				results, err := pkgpolicy.RunTestsFile(pol, args[1], outside...)
				if err != nil {
					return err
				}
				failed := 0
				for _, r := range results {
					if r.Passed {
						fmt.Printf("PASS: %s\n", r.Name)
					} else {
						fmt.Printf("FAIL: %s (got %s, want %s)\n", r.Name, r.Got, r.Want)
						failed++
					}
				}
				if failed > 0 {
					return fmt.Errorf("%d of %d policy tests failed", failed, len(results))
				}
				fmt.Printf("all %d policy tests passed\n", len(results))
			}
			return nil
		},
	}

	config.AddIssuersFileFlag(checkCmd.Flags())
	cmd.AddCommand(checkCmd, newShowCmd(), newGroupCmd(), newRuleCmd(), newEvalCmd(), newRevisionsCmd(), newRollbackCmd(), newActivationCmd(), newSetupGrantsCmd())
	return cmd
}
