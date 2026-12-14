// SPDX-License-Identifier: Apache-2.0

// Package setstate implements `sharkfin set-state`: set the caller's presence
// state and optional work item over REST.
package setstate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
	"github.com/Work-Fort/sharkfin/cmd/who"
)

type options struct {
	rest     restcall.Options
	workItem string
	jsonOut  bool
	out      io.Writer
}

// NewSetStateCmd creates the set-state command.
func NewSetStateCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:       "set-state <active|idle|waking|working>",
		Short:     "Set your presence state and optional work item",
		Long:      "Set your presence state (shown by `sharkfin who` and the web UI). Omitting --work-item clears it.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"active", "idle", "waking", "working"},
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.rest.Resolve(cmd)
			if opts.out == nil {
				opts.out = cmd.OutOrStdout()
			}
			return run(cmd.Context(), &opts, args[0])
		},
	}
	opts.rest.AddFlags(cmd)
	cmd.Flags().StringVar(&opts.workItem, "work-item", "", "Work item you are on (max 128 bytes)")
	cmd.Flags().BoolVar(&opts.jsonOut, "json", false, "Output JSON")
	return cmd
}

func run(ctx context.Context, opts *options, state string) error {
	switch state {
	case "active", "idle", "waking", "working":
	default:
		return fmt.Errorf("invalid state %q (want active, idle, waking, or working)", state)
	}
	body := map[string]string{"state": state}
	if opts.workItem != "" {
		body["work_item"] = opts.workItem
	}
	raw, err := restcall.Do(ctx, &opts.rest, http.MethodPut, "/api/v1/me/state", body)
	if err != nil {
		return err
	}
	var e who.Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if opts.jsonOut {
		enc := json.NewEncoder(opts.out)
		enc.SetIndent("", "  ")
		return enc.Encode(e)
	}
	if e.WorkItem != "" {
		fmt.Fprintf(opts.out, "%s: %s (%s)\n", e.Username, e.State, e.WorkItem)
	} else {
		fmt.Fprintf(opts.out, "%s: %s\n", e.Username, e.State)
	}
	return nil
}
