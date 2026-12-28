// SPDX-License-Identifier: Apache-2.0
package handle

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/pkg/config"
)

type handleOptions struct {
	addr            string
	credentialsFile string
	clientCert      string
	clientKey       string
	caCert          string
	format          string
	all             bool
	clientVersion   string
	out             io.Writer
}

type handleView struct {
	Slug         string   `json:"slug"`
	Mode         string   `json:"mode"`
	Holder       string   `json:"holder,omitempty"`
	HolderOnline bool     `json:"holder_online,omitempty"`
	Members      []string `json:"members,omitempty"`
}

type handleChange struct {
	Slug           string `json:"slug"`
	Holder         string `json:"holder,omitempty"`
	PreviousHolder string `json:"previous_holder,omitempty"`
	Changed        bool   `json:"changed"`
}

// NewHandleCmd creates the handle command for claimable role handles.
func NewHandleCmd() *cobra.Command {
	var opts handleOptions

	cmd := &cobra.Command{
		Use:   "handle",
		Short: "Claim, release, or inspect role handles like @sharkfin",
		Long: `Role handles are @-mentionable names (for example @sharkfin) held by
whichever agent is currently primary for a project. Mentioning a handle
notifies its holder, so humans need not know which runtime is active.

  sharkfin handle claim sharkfin     # become the holder (silent if already held)
  sharkfin handle release sharkfin   # give it up (holder or admin)
  sharkfin handle who sharkfin       # show the holder and whether it is listening
  sharkfin handle delete old-name    # delete a handle nobody holds (admin)
  sharkfin handle list [--all]       # list handles (--all adds broadcast groups)

Claiming is allowed for usernames matching agent-<handle>-* unless the
policy's "handles" rules say otherwise. Handoffs to a different holder are
announced in the project channel named like the handle; releases are silent.`,
	}

	pf := cmd.PersistentFlags()
	pf.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to workspace .sharkfin/ or XDG)")
	pf.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	pf.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	pf.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
	pf.StringVar(&opts.format, "format", "line", "Output format: line or json")

	prep := func(cmd *cobra.Command) {
		opts.addr = viper.GetString("daemon")
		opts.clientVersion = cmd.Root().Version
		opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
		opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
		opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
		if opts.out == nil {
			opts.out = cmd.OutOrStdout()
		}
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "claim <handle>",
		Short: "Become the holder of a role handle",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runMutate(cmd.Context(), &opts, "claim", args[0])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "release <handle>",
		Short: "Release a role handle you hold",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runMutate(cmd.Context(), &opts, "release", args[0])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "delete <handle>",
		Short: "Delete a role handle nobody holds (admin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runDelete(cmd.Context(), &opts, args[0])
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "who <handle>",
		Short: "Show who holds a role handle",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runWho(cmd.Context(), &opts, args[0])
		},
	})
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List role handles and their holders",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runList(cmd.Context(), &opts)
		},
	}
	listCmd.Flags().BoolVar(&opts.all, "all", false, "Include broadcast mention groups")
	cmd.AddCommand(listCmd)

	return cmd
}

func cleanHandle(s string) (string, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "@")
	if h == "" {
		return "", errors.New("handle cannot be empty")
	}
	return h, nil
}

func runMutate(ctx context.Context, opts *handleOptions, op, raw string) error {
	h, err := cleanHandle(raw)
	if err != nil {
		return err
	}
	body, err := do(ctx, opts, http.MethodPost, "/api/v1/handles/"+url.PathEscape(h)+"/"+op)
	if err != nil {
		return err
	}
	if opts.format == "json" {
		fmt.Fprintln(opts.out, strings.TrimSpace(string(body)))
		return nil
	}
	var res handleChange
	if err := json.Unmarshal(body, &res); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	switch {
	case op == "claim" && !res.Changed:
		fmt.Fprintf(opts.out, "@%s already held by %s (unchanged)\n", res.Slug, res.Holder)
	case op == "claim" && res.PreviousHolder != "":
		fmt.Fprintf(opts.out, "claimed @%s (previously %s)\n", res.Slug, res.PreviousHolder)
	case op == "claim":
		fmt.Fprintf(opts.out, "claimed @%s\n", res.Slug)
	case !res.Changed:
		fmt.Fprintf(opts.out, "@%s has no holder (unchanged)\n", res.Slug)
	default:
		fmt.Fprintf(opts.out, "released @%s (was %s)\n", res.Slug, res.PreviousHolder)
	}
	return nil
}

func runDelete(ctx context.Context, opts *handleOptions, raw string) error {
	h, err := cleanHandle(raw)
	if err != nil {
		return err
	}
	if _, err := do(ctx, opts, http.MethodDelete, "/api/v1/handles/"+url.PathEscape(h)); err != nil {
		return err
	}
	if opts.format == "json" {
		return json.NewEncoder(opts.out).Encode(map[string]any{"slug": h, "deleted": true})
	}
	fmt.Fprintf(opts.out, "deleted @%s\n", h)
	return nil
}

func holderLine(v handleView) string {
	if v.Mode != "exclusive" {
		return fmt.Sprintf("@%s broadcast members=%s", v.Slug, strings.Join(v.Members, ","))
	}
	if v.Holder == "" {
		return fmt.Sprintf("@%s unheld", v.Slug)
	}
	status := "offline"
	if v.HolderOnline {
		status = "online"
	}
	return fmt.Sprintf("@%s held by %s (%s)", v.Slug, v.Holder, status)
}

func runWho(ctx context.Context, opts *handleOptions, raw string) error {
	h, err := cleanHandle(raw)
	if err != nil {
		return err
	}
	body, err := do(ctx, opts, http.MethodGet, "/api/v1/handles/"+url.PathEscape(h))
	if err != nil {
		return err
	}
	if opts.format == "json" {
		fmt.Fprintln(opts.out, strings.TrimSpace(string(body)))
		return nil
	}
	var v handleView
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	fmt.Fprintln(opts.out, holderLine(v))
	return nil
}

func runList(ctx context.Context, opts *handleOptions) error {
	path := "/api/v1/handles"
	if opts.all {
		path += "?all=true"
	}
	body, err := do(ctx, opts, http.MethodGet, path)
	if err != nil {
		return err
	}
	if opts.format == "json" {
		fmt.Fprintln(opts.out, strings.TrimSpace(string(body)))
		return nil
	}
	var views []handleView
	if err := json.Unmarshal(body, &views); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if len(views) == 0 {
		fmt.Fprintln(opts.out, "(no handles)")
		return nil
	}
	tw := tabwriter.NewWriter(opts.out, 0, 2, 2, ' ', 0)
	for _, v := range views {
		holder, status := v.Holder, ""
		switch {
		case v.Mode != "exclusive":
			holder, status = strings.Join(v.Members, ","), "broadcast"
		case v.Holder == "":
			holder, status = "-", "unheld"
		case v.HolderOnline:
			status = "online"
		default:
			status = "offline"
		}
		fmt.Fprintf(tw, "@%s\t%s\t%s\n", v.Slug, holder, status)
	}
	return tw.Flush()
}

func do(ctx context.Context, opts *handleOptions, method, apiPath string) ([]byte, error) {
	switch opts.format {
	case "line", "json":
	default:
		return nil, fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return nil, errors.New("--client-cert and --client-key must be set together")
	}
	var token string
	if opts.clientCert == "" {
		tok, _, err := config.ResolveCredentials(config.CredentialsOptions{
			CredentialsFile: opts.credentialsFile,
			Identity:        viper.GetString("identity"),
		})
		if err != nil {
			return nil, err
		}
		if tok == "" {
			tok = strings.TrimSpace(os.Getenv("SHARKFIN_TOKEN"))
		}
		token = tok
		if token == "" {
			return nil, fmt.Errorf("no credentials found; provide --credentials-file, .sharkfin/identities/<identity>, %s, or mTLS --client-cert/--client-key",
				config.DefaultCredentialsPath())
		}
	}
	httpClient, useTLS, err := buildHTTPClient(opts)
	if err != nil {
		return nil, err
	}
	endpoint, err := buildURL(opts.addr, useTLS, apiPath)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("handle request: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("handle request failed (%s): %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func buildHTTPClient(opts *handleOptions) (*http.Client, bool, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	useTLS := false
	if opts.clientCert != "" || opts.caCert != "" {
		tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if opts.clientCert != "" {
			cert, err := tls.LoadX509KeyPair(opts.clientCert, opts.clientKey)
			if err != nil {
				return nil, false, fmt.Errorf("load client cert/key: %w", err)
			}
			tlsCfg.Certificates = []tls.Certificate{cert}
			useTLS = true
		}
		if opts.caCert != "" {
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			caPEM, err := os.ReadFile(opts.caCert)
			if err != nil {
				return nil, false, fmt.Errorf("read ca cert: %w", err)
			}
			if !pool.AppendCertsFromPEM(caPEM) {
				return nil, false, fmt.Errorf("no valid CA certs in %s", opts.caCert)
			}
			tlsCfg.RootCAs = pool
			useTLS = true
		}
		transport.TLSClientConfig = tlsCfg
	}
	return &http.Client{Transport: transport, Timeout: 15 * time.Second}, useTLS, nil
}

func buildURL(addr string, useTLS bool, apiPath string) (string, error) {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return "", errors.New("daemon address is empty")
	}
	if !strings.Contains(raw, "://") {
		scheme := "http"
		if useTLS {
			scheme = "https"
		}
		raw = scheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse daemon address %q: %w", addr, err)
	}
	switch u.Scheme {
	case "http", "https":
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	default:
		return "", fmt.Errorf("unsupported daemon URL scheme %q", u.Scheme)
	}
	pathPart, query, _ := strings.Cut(apiPath, "?")
	u.Path = strings.TrimRight(u.Path, "/") + pathPart
	u.RawQuery = query
	return u.String(), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
