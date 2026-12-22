// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
)

func newSettingCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "setting",
		Short: "Show or change server settings directly via the database",
	}
	cmd.AddCommand(newSettingListCmd(), newSettingSetCmd())
	return cmd
}

func newSettingListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the server settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()
			settings, err := pkgdaemon.ServerSettings(s)
			if err != nil {
				return err
			}
			keys := make([]string, 0, len(settings))
			for k := range settings {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "KEY\tVALUE")
			for _, k := range keys {
				fmt.Fprintf(w, "%s\t%s\n", k, settings[k])
			}
			return w.Flush()
		},
	}
}

func newSettingSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: `Change a server setting; "" returns to the startup value`,
		Example: `  sharkfin admin setting set media_max_upload 100MiB
  sharkfin admin setting set media_max_upload ""`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			if key == "" {
				return fmt.Errorf("key is required")
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()
			value, err := pkgdaemon.SetServerSetting(s, key, args[1])
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set %s to %q\n", key, value)
			return nil
		},
	}
}
