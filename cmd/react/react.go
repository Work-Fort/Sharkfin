// SPDX-License-Identifier: Apache-2.0
package react

import (
	"bytes"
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
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type reactOptions struct {
	addr            string
	credentialsFile string
	clientCert      string
	clientKey       string
	caCert          string
	remove          bool
	toggle          bool
	list            bool
	format          string
	channel         string
	clientVersion   string
	out             io.Writer
}

// target is the message a reaction applies to: a global id, or a
// per-channel seq (#channel#seq).
type target struct {
	id      int64
	channel string
	seq     int64
}

func (t target) label() string {
	if t.channel != "" {
		return fmt.Sprintf("#%s#%d", t.channel, t.seq)
	}
	return fmt.Sprintf("id=%d", t.id)
}

func (t target) reactionsPath() string {
	if t.channel != "" {
		return "/api/v1/channels/" + url.PathEscape(t.channel) + "/messages/" + strconv.FormatInt(t.seq, 10) + "/reactions"
	}
	return "/api/v1/messages/" + strconv.FormatInt(t.id, 10) + "/reactions"
}

// parseTarget accepts sharkfin#42, #sharkfin#42, sharkfin/42 (channel + seq),
// a bare seq with --channel, or a bare global message id.
func parseTarget(arg, channel string) (target, error) {
	arg = strings.TrimSpace(arg)
	positive := func(v string) (int64, bool) {
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil && n > 0
	}
	if channel = strings.TrimPrefix(strings.TrimSpace(channel), "#"); channel != "" {
		seq, ok := positive(arg)
		if !ok {
			return target{}, fmt.Errorf("invalid message number %q (must be a positive integer with --channel)", arg)
		}
		return target{channel: channel, seq: seq}, nil
	}
	ref := strings.TrimPrefix(arg, "#")
	if i := strings.LastIndexAny(ref, "#/"); i > 0 {
		ch, num := ref[:i], ref[i+1:]
		seq, ok := positive(num)
		if !ok || strings.ContainsAny(ch, "#/") {
			return target{}, fmt.Errorf("invalid message reference %q (want channel#N)", arg)
		}
		return target{channel: ch, seq: seq}, nil
	}
	id, ok := positive(arg)
	if !ok {
		return target{}, fmt.Errorf("invalid message-id %q (must be a positive integer or channel#N)", arg)
	}
	return target{id: id}, nil
}

// NewReactCmd creates the react subcommand for adding, removing, toggling, or listing message reactions.
func NewReactCmd() *cobra.Command {
	var opts reactOptions

	cmd := &cobra.Command{
		Use:   "react <channel#N | message-id> [emoji]",
		Short: "Add, remove, toggle, or list emoji reactions on a message",
		Long: `Manages emoji reactions on a Sharkfin message.

The message is a channel reference (sharkfin#42, '#sharkfin#42', sharkfin/42,
or -c sharkfin 42), where N is the per-channel message number, or a bare
global message ID.

When [emoji] is omitted (and --list is not set), it defaults to 👍 (thumbs up).
Supports Unicode emoji as well as common shortcodes (+1, :rocket:, etc.).`,
		Example: `  sharkfin react sharkfin#42
  sharkfin react -c sharkfin 42 🚀
  sharkfin react 3831 --list`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.addr = viper.GetString("daemon")
			opts.clientVersion = cmd.Root().Version
			opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
			opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
			opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
			if opts.out == nil {
				opts.out = cmd.OutOrStdout()
			}

			tgt, err := parseTarget(args[0], opts.channel)
			if err != nil {
				return err
			}

			if opts.list && (opts.remove || opts.toggle) {
				return errors.New("--list cannot be combined with --remove or --toggle")
			}
			if opts.remove && opts.toggle {
				return errors.New("--remove and --toggle cannot be used together")
			}
			if opts.list && len(args) > 1 {
				return errors.New("unexpected emoji argument with --list")
			}

			emoji := "👍"
			if len(args) == 2 {
				emoji = strings.TrimSpace(args[1])
				if emoji == "" {
					return errors.New("emoji cannot be empty")
				}
			}

			return runReact(cmd.Context(), &opts, tgt, emoji)
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to workspace .sharkfin/ or XDG)")
	flags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	flags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	flags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
	flags.BoolVarP(&opts.remove, "remove", "r", false, "Remove your reaction instead of adding")
	flags.BoolVarP(&opts.toggle, "toggle", "t", false, "Toggle your reaction on or off")
	flags.BoolVarP(&opts.list, "list", "L", false, "List reactions on the message")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	flags.StringVarP(&opts.channel, "channel", "c", "", "Channel of the message; the argument is then its per-channel number")

	return cmd
}

func runReact(ctx context.Context, opts *reactOptions, tgt target, emoji string) error {
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}

	var token string
	if opts.clientCert == "" {
		tok, _, err := config.ResolveCredentials(config.CredentialsOptions{
			CredentialsFile: opts.credentialsFile,
			Identity:        viper.GetString("identity"),
		})
		if err != nil {
			return err
		}
		if tok == "" {
			tok = strings.TrimSpace(os.Getenv("SHARKFIN_TOKEN"))
		}
		token = tok
		if token == "" {
			return fmt.Errorf("no credentials found; provide --credentials-file, .sharkfin/identities/<identity>, %s, or mTLS --client-cert/--client-key",
				config.DefaultCredentialsPath())
		}
	}

	httpClient, useTLS, err := buildHTTPClient(opts)
	if err != nil {
		return err
	}

	var (
		method   string
		apiPath  string
		reqBody  io.Reader
		haveBody bool
	)
	basePath := tgt.reactionsPath()
	switch {
	case opts.list:
		method = http.MethodGet
		apiPath = basePath
	case opts.remove:
		method = http.MethodDelete
		apiPath = basePath + "/" + emoji
	default:
		method = http.MethodPost
		apiPath = basePath
		payload := map[string]any{"emoji": emoji}
		if opts.toggle {
			payload["toggle"] = true
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(b)
		haveBody = true
	}

	endpoint, err := buildURL(opts.addr, useTLS, apiPath)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return err
	}
	if haveBody {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("react request: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("react failed (%s): %s", resp.Status, strings.TrimSpace(string(respBody)))
	}

	if opts.format == "json" {
		fmt.Fprintln(opts.out, strings.TrimSpace(string(respBody)))
		return nil
	}

	if opts.list {
		var parsed struct {
			MessageID int64                  `json:"message_id"`
			Channel   string                 `json:"channel"`
			Reactions []domain.ReactionGroup `json:"reactions"`
		}
		if err := json.Unmarshal(respBody, &parsed); err != nil {
			return fmt.Errorf("decode reactions: %w", err)
		}
		if len(parsed.Reactions) == 0 {
			fmt.Fprintf(opts.out, "%s (no reactions)\n", tgt.label())
			return nil
		}
		var parts []string
		for _, g := range parsed.Reactions {
			parts = append(parts, fmt.Sprintf("%s %d (%s)", g.Emoji, g.Count, strings.Join(g.Users, ", ")))
		}
		fmt.Fprintf(opts.out, "%s %s\n", tgt.label(), strings.Join(parts, " | "))
		return nil
	}

	var parsed struct {
		MessageID int64  `json:"message_id"`
		Channel   string `json:"channel"`
		Emoji     string `json:"emoji"`
		Added     bool   `json:"added"`
		Changed   bool   `json:"changed"`
	}
	_ = json.Unmarshal(respBody, &parsed)
	action := "added"
	if !parsed.Added {
		action = "removed"
	}
	if !parsed.Changed {
		action = "unchanged"
	}
	if parsed.Emoji == "" {
		parsed.Emoji = emoji
	}
	fmt.Fprintf(opts.out, "reacted %s emoji=%s action=%s channel=%s\n", tgt.label(), parsed.Emoji, action, parsed.Channel)
	return nil
}

func buildHTTPClient(opts *reactOptions) (*http.Client, bool, error) {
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
	u.Path = strings.TrimRight(u.Path, "/") + apiPath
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
