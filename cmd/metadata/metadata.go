// SPDX-License-Identifier: Apache-2.0

// Package metadata implements `sharkfin metadata`: read and publish the
// caller's identity metadata (model, harness, runtime, ...) over REST.
package metadata

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const apiPath = "/api/v1/me/metadata"

// NewMetadataCmd creates the metadata command.
func NewMetadataCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "metadata",
		Short: "Show or publish your identity metadata (model, harness, runtime, ...)",
		Long: `Show or publish your identity metadata. Each message you send keeps a copy of
the metadata as it was at that moment, so publish again after changing model.

Allowed keys: model, requested_model, resolved_model, provider, account,
profile_revision, harness, harness_version, runtime, adjutant_version,
hold_target, label. Values are strings of at most 128 bytes (hold_target has
its own format). model is what the session reports (may be an alias),
requested_model the full model the agent was launched with, and resolved_model
the versioned ID the provider reported (only when it did).

account is Hive's name for the provider account in use (claude-work), never an
email address, key or token, and profile_revision the revision of the applied
Hive profile, as a decimal string. hold_target is what Flow holds to pause you:
agent:<id> or worker:<id>, with an ID of 1 to 128 characters from A-Z, a-z,
0-9, ".", "_" and "-". These three are not copied onto your messages, because
workers can share an identity: pass them per send with --sender-metadata,
SHARKFIN_SENDER_METADATA or SHARKFIN_SENDER_METADATA_FILE.
Everyone who can read a message can see the metadata stored with it.`,
	}
	cmd.AddCommand(newGetCmd(), newSetCmd(), newClearCmd())
	return cmd
}

func newGetCmd() *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Print your metadata as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return call(cmd, &rest, http.MethodGet, nil)
		},
	}
	rest.AddFlags(cmd)
	return cmd
}

func newClearCmd() *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   "clear",
		Short: "Remove all your metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return call(cmd, &rest, http.MethodPut, map[string]any{})
		},
	}
	rest.AddFlags(cmd)
	return cmd
}

func newSetCmd() *cobra.Command {
	var rest restcall.Options
	var runtime, model, label, jsonObj string
	var sets []string
	var replace bool
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set metadata keys, keeping the others unless --replace is given",
		Example: `  sharkfin metadata set --model claude-opus-5-5 --runtime claude --set harness=claude-code
  sharkfin metadata set --json '{"label":null}'   # remove one key`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			values := map[string]any{}
			if cmd.Flags().Changed("json") {
				if err := json.Unmarshal([]byte(jsonObj), &values); err != nil || values == nil {
					return errors.New("--json must be a JSON object")
				}
			}
			for _, kv := range sets {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || k == "" {
					return fmt.Errorf("invalid --set %q (want key=value)", kv)
				}
				values[k] = v
			}
			for name, v := range map[string]string{"runtime": runtime, "model": model, "label": label} {
				if cmd.Flags().Changed(name) {
					values[name] = v
				}
			}
			if len(values) == 0 {
				return errors.New("nothing to set; pass --model, --runtime, --label, --set, or --json (or use `sharkfin metadata clear`)")
			}
			method := http.MethodPatch
			if replace {
				method = http.MethodPut
			}
			return call(cmd, &rest, method, values)
		},
	}
	rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&runtime, "runtime", "", "Runtime name")
	f.StringVar(&model, "model", "", "Model name")
	f.StringVar(&label, "label", "", "Free-form label")
	f.StringArrayVar(&sets, "set", nil, "Set any allowed key, as key=value (repeatable; overrides --json)")
	f.StringVar(&jsonObj, "json", "", "JSON object of keys to set; null removes a key")
	f.BoolVar(&replace, "replace", false, "Replace all metadata instead of merging")
	return cmd
}

func call(cmd *cobra.Command, rest *restcall.Options, method string, body any) error {
	rest.Resolve(cmd)
	raw, err := restcall.Do(cmd.Context(), rest, method, apiPath, body)
	if err != nil {
		return err
	}
	var resp struct {
		Metadata map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(resp.Metadata)
}
