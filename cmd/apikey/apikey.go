// SPDX-License-Identifier: Apache-2.0

// Package apikey implements `sharkfin api-key`: API keys, for administrators.
package apikey

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	apiPath = "/api/v1/api-keys"
	// The defaults of Settings > API keys in the web UI.
	defaultScope  = "agent-build"
	defaultExpiry = "90d"
)

// NewAPIKeyCmd creates the api-key command.
func NewAPIKeyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "api-key",
		Short: "Manage API keys (administrators)",
		Long: `Manages API keys, your own and those of others. Needs the manage_roles permission.
The daemon decides whose keys you may create and revoke.`,
		Example: `  sharkfin api-key list --all
  sharkfin api-key create ci --principal ci-bot --expires 30d
  sharkfin api-key revoke <id>`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(newListCmd(), newCreateCmd(), newRevokeCmd())
	return cmd
}

func cleanName(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), "@") }

// owner returns the username in the --principal flag, or the caller's own.
func owner(cmd *cobra.Command, rest *restcall.Options, principal string) (string, error) {
	if cmd.Flags().Changed("principal") {
		if principal = cleanName(principal); principal == "" {
			return "", errors.New("--principal must not be empty")
		}
		return principal, nil
	}
	raw, err := restcall.Do(cmd.Context(), rest, http.MethodGet, "/api/v1/auth/session", nil)
	if err != nil {
		return "", fmt.Errorf("find your username: %w", err)
	}
	var s sharkfinv1.GetSessionResponse
	if err := wire.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("find your username: decode response: %w", err)
	}
	if name := s.GetIdentity().GetUsername(); name != "" {
		return name, nil
	}
	return "", errors.New("the daemon did not return your username; give --principal")
}

func stateOf(k *sharkfinv1.SharkfinApiKey, now time.Time) string {
	if k.GetRevokedAt() != "" {
		return "revoked"
	}
	if t, err := time.Parse(time.RFC3339, k.GetExpiresAt()); err == nil && !t.After(now) {
		return "expired"
	}
	return "active"
}

func orNever(s string) string {
	if s == "" {
		return "never"
	}
	return s
}

func newListCmd() *cobra.Command {
	var rest restcall.Options
	var principal string
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your API keys, or those of others",
		Long:  "Lists your API keys, also revoked and expired ones. Secrets are never shown.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rest.Resolve(cmd)
			path := apiPath
			if !all {
				name, err := owner(cmd, &rest, principal)
				if err != nil {
					return err
				}
				path += "?" + url.Values{"principal": {name}}.Encode()
			}
			raw, err := restcall.Do(cmd.Context(), &rest, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			items, keys, err := restcall.DecodeList[sharkfinv1.SharkfinApiKey](raw)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return restcall.PrintJSON(out, items)
			}
			if len(keys) == 0 {
				_, err := fmt.Fprintln(out, "No API keys.")
				return err
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tPRINCIPAL\tPREFIX\tSCOPES\tSTATE\tEXPIRES\tLAST USED")
			now := time.Now()
			for _, k := range keys {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					k.GetId(), strings.Join(strings.Fields(k.GetName()), " "), k.GetPrincipal(), k.GetKeyPrefix(),
					strings.Join(k.GetScopes(), ","), stateOf(k, now), orNever(k.GetExpiresAt()), orNever(k.GetLastUsedAt()))
			}
			return tw.Flush()
		},
	}
	rest.AddFlags(cmd)
	cmd.Flags().StringVar(&principal, "principal", "", "List the keys of this user instead of yours")
	cmd.Flags().BoolVar(&all, "all", false, "List everyone's keys")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.MarkFlagsMutuallyExclusive("principal", "all")
	return cmd
}

// parseExpiry reads --expires. It returns nil for a key that never expires.
func parseExpiry(s string, now time.Time) (*timestamppb.Timestamp, error) {
	s = strings.TrimSpace(s)
	if s == "never" {
		return nil, nil
	}
	var at time.Time
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid --expires %q: give up to 65535 days", s)
		}
		at = now.AddDate(0, 0, int(n))
	} else if d, err := time.ParseDuration(s); err == nil {
		at = now.Add(d)
	} else if at, err = time.Parse(time.RFC3339, s); err != nil {
		return nil, fmt.Errorf("invalid --expires %q (want for example 90d, 12h, 2027-01-31T00:00:00Z or never)", s)
	}
	if !at.After(now) {
		return nil, errors.New("--expires must be in the future")
	}
	return timestamppb.New(at), nil
}

func newCreateCmd() *cobra.Command {
	var rest restcall.Options
	var principal, expires string
	var scopes []string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create an API key and print its secret once",
		Long: `Creates an API key that signs in as you, or as --principal.

Only the secret goes to standard output, and the details go to standard error.
With --json, standard output has the whole key, including the secret. The secret
can't be shown again.

Scopes add policy groups to the key; they don't limit it. Only a super admin may
give a scope that makes the key a super admin's.`,
		Example: `  sharkfin api-key create laptop
  sharkfin api-key create ci --principal ci-bot --expires never > ci.key`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("a name is required")
			}
			expiresAt, err := parseExpiry(expires, time.Now())
			if err != nil {
				return err
			}
			rest.Resolve(cmd)
			who, err := owner(cmd, &rest, principal)
			if err != nil {
				return err
			}
			body, err := wire.Marshal(&sharkfinv1.CreateSharkfinApiKeyRequest{
				Name: name, Principal: who, Scopes: scopes, ExpiresAt: expiresAt,
			})
			if err != nil {
				return fmt.Errorf("encode request: %w", err)
			}
			raw, err := restcall.Do(cmd.Context(), &rest, http.MethodPost, apiPath, json.RawMessage(body))
			if err != nil {
				return err
			}
			if asJSON {
				return restcall.PrintJSON(cmd.OutOrStdout(), json.RawMessage(raw))
			}
			var k sharkfinv1.SharkfinApiKey
			// The errors must not quote the response: it has the secret.
			if err := wire.Unmarshal(raw, &k); err != nil || k.GetKey() == "" {
				return errors.New("the daemon's answer has no readable key; if `sharkfin api-key list` shows a new one, revoke it")
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Created API key %s (%s) for @%s, expires: %s. The secret is shown only this once:\n",
				k.GetName(), k.GetId(), k.GetPrincipal(), orNever(k.GetExpiresAt()))
			_, err = fmt.Fprintln(cmd.OutOrStdout(), k.GetKey())
			return err
		},
	}
	rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&principal, "principal", "", "Username the key signs in as (default: yours); a new one creates an agent")
	f.StringSliceVar(&scopes, "scope", []string{defaultScope}, "Policy group to add to the key (repeatable or comma-separated)")
	f.StringVar(&expires, "expires", defaultExpiry, "When the key expires: days (30d), a duration (12h), an RFC 3339 time, or never")
	f.BoolVar(&asJSON, "json", false, "Output JSON, including the secret")
	return cmd
}

func newRevokeCmd() *cobra.Command {
	var rest restcall.Options
	cmd := &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke an API key",
		Long:  "Revokes an API key. Whatever uses it is signed out at once. This can't be undone.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return errors.New("a key ID is required")
			}
			rest.Resolve(cmd)
			if _, err := restcall.Do(cmd.Context(), &rest, http.MethodDelete, apiPath+"/"+url.PathEscape(id), nil); err != nil {
				return err
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Revoked API key %s\n", id)
			return err
		},
	}
	rest.AddFlags(cmd)
	return cmd
}
