// SPDX-License-Identifier: Apache-2.0

// Package webhook implements `sharkfin webhook`: the caller's own webhooks.
package webhook

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	apiPath     = "/api/v1/webhooks"
	formatUsage = "Payload format: proto (Standard Webhooks) or legacy (flat JSON)"
)

// NewWebhookCmd creates the webhook command.
func NewWebhookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "webhook",
		Short: "Manage your webhooks",
		Long: `Manages your own webhooks: URLs that get an HTTP POST for your account's events.

Outside users, and accounts without a policy grant of their own, can't create or
change webhooks.`,
		Example: `  sharkfin webhook list
  sharkfin webhook create https://example.com/webhook --format proto
  sharkfin webhook update <id> --format legacy
  sharkfin webhook delete <id>`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(newListCmd(), newCreateCmd(), newUpdateCmd(), newDeleteCmd())
	return cmd
}

func checkFormat(format string) error {
	if format != "proto" && format != "legacy" {
		return errors.New("--format must be proto or legacy")
	}
	return nil
}

func list(cmd *cobra.Command, rest *restcall.Options) ([]json.RawMessage, []*sharkfinv1.MessageWebhook, error) {
	raw, err := restcall.Do(cmd.Context(), rest, http.MethodGet, apiPath, nil)
	if err != nil {
		return nil, nil, err
	}
	return restcall.DecodeList[sharkfinv1.MessageWebhook](raw)
}

func newListCmd() *cobra.Command {
	var rest restcall.Options
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your webhooks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rest.Resolve(cmd)
			items, hooks, err := list(cmd, &rest)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return restcall.PrintJSON(out, items)
			}
			if len(hooks) == 0 {
				_, err := fmt.Fprintln(out, "No webhooks.")
				return err
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tFORMAT\tURL")
			for _, h := range hooks {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", h.GetId(), h.GetFormat(), h.GetUrl())
			}
			return tw.Flush()
		},
	}
	rest.AddFlags(cmd)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

// change sends req and prints the webhook that it leaves.
func change(cmd *cobra.Command, rest *restcall.Options, method, path string, req []byte, asJSON bool, verb string) error {
	rest.Resolve(cmd)
	raw, err := restcall.Do(cmd.Context(), rest, method, path, json.RawMessage(req))
	if err != nil {
		return err
	}
	if asJSON {
		return restcall.PrintJSON(cmd.OutOrStdout(), json.RawMessage(raw))
	}
	var h sharkfinv1.MessageWebhook
	if err := wire.Unmarshal(raw, &h); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s webhook %s (%s) for %s\n", verb, h.GetId(), h.GetFormat(), h.GetUrl())
	return err
}

func newCreateCmd() *cobra.Command {
	var rest restcall.Options
	var format string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "create <url>",
		Short: "Add a webhook",
		Long: `Adds a webhook for an http:// or https:// URL. A URL that you added before keeps
its ID, and its format unless you give --format. A new one is legacy without it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.TrimSpace(args[0])
			if u, err := url.Parse(target); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return errors.New("the URL must be a valid http:// or https:// URL")
			}
			req := &sharkfinv1.RegisterWebhookRequest{Url: target}
			if cmd.Flags().Changed("format") {
				if err := checkFormat(format); err != nil {
					return err
				}
				req.Format = &format
			}
			body, err := wire.Marshal(req)
			if err != nil {
				return fmt.Errorf("encode request: %w", err)
			}
			return change(cmd, &rest, http.MethodPost, apiPath, body, asJSON, "Added")
		},
	}
	rest.AddFlags(cmd)
	cmd.Flags().StringVar(&format, "format", "", formatUsage)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

// idPath returns the path of a webhook. An empty ID would address the list.
func idPath(arg string) (id, path string, err error) {
	if id = strings.TrimSpace(arg); id == "" {
		return "", "", errors.New("a webhook ID is required")
	}
	return id, apiPath + "/" + url.PathEscape(id), nil
}

func newUpdateCmd() *cobra.Command {
	var rest restcall.Options
	var format string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "update <id> --format proto|legacy",
		Short: "Change the payload format of a webhook",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, path, err := idPath(args[0])
			if err != nil {
				return err
			}
			if err := checkFormat(format); err != nil {
				return err
			}
			body, err := wire.Marshal(&sharkfinv1.UpdateWebhookRequest{Format: format})
			if err != nil {
				return fmt.Errorf("encode request: %w", err)
			}
			return change(cmd, &rest, http.MethodPatch, path, body, asJSON, "Updated")
		},
	}
	rest.AddFlags(cmd)
	cmd.Flags().StringVar(&format, "format", "", formatUsage)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	_ = cmd.MarkFlagRequired("format")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a webhook",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, path, err := idPath(args[0])
			if err != nil {
				return err
			}
			rest.Resolve(cmd)
			// The daemon also answers 204 for an ID that isn't one of the
			// caller's, so a mistyped one would look deleted.
			_, hooks, err := list(cmd, &rest)
			if err != nil {
				return err
			}
			for _, h := range hooks {
				if h.GetId() != id {
					continue
				}
				if _, err := restcall.Do(cmd.Context(), &rest, http.MethodDelete, path, nil); err != nil {
					return err
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "Deleted webhook %s for %s\n", id, h.GetUrl())
				return err
			}
			return fmt.Errorf("you have no webhook with the ID %q", id)
		},
	}
	rest.AddFlags(cmd)
	return cmd
}
