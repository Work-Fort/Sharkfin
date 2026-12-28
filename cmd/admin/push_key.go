// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newPushKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "push-key",
		Short: "Show or replace the key that signs wakes for the push relay",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "show",
			Short: "Print the ID (JWK thumbprint) of the public key",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				s, err := openStore(cmd)
				if err != nil {
					return err
				}
				defer s.Close()
				key, err := s.PushSenderKey()
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), key.ID)
				return nil
			},
		},
		&cobra.Command{
			Use:   "rotate",
			Short: "Replace the key and remove the relay registrations bound to it",
			Long: "Replace the key that signs wakes for the push relay. A running daemon uses the new one at once.\n" +
				"The relay's grants are bound to the old key, so their registrations are removed: devices get\n" +
				"no wakes through the relay until they register again. UnifiedPush isn't affected.",
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				s, err := openStore(cmd)
				if err != nil {
					return err
				}
				defer s.Close()
				key, removed, err := s.RotatePushSenderKey()
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "New push sender key %s; removed %d relay registrations\n", key.ID, removed)
				return nil
			},
		},
	)
	return cmd
}
