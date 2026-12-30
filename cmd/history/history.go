// SPDX-License-Identifier: Apache-2.0

// Package history implements the "sharkfin history" command.
package history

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
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/authheader"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const (
	defaultLimit = 20
	maxLimit     = 200
	// maxResponseBytes bounds a page of maxLimit messages of 1 MiB or less.
	maxResponseBytes = 32 << 20
)

type options struct {
	addr            string
	credentialsFile string
	token           string
	tokenFile       string
	apiKey          string
	clientCert      string
	clientKey       string
	caCert          string
	clientVersion   string
	format          string
	limit           int
	before          int64
	after           int64
	around          int64
	byID            bool
	out             io.Writer
}

// message keeps the raw server object so --format json passes it through.
type message struct {
	ID          int64
	Seq         int64
	ChannelType string
	From        string
	FromType    string
	Body        string
	SentAt      string // RFC 3339 UTC; empty from older servers
	Attach      []media.TagInfo
	raw         json.RawMessage
}

func (m *message) UnmarshalJSON(b []byte) error {
	var v struct {
		ID          int64           `json:"id"`
		Seq         int64           `json:"seq"`
		ChannelType string          `json:"channel_type"`
		From        string          `json:"from"`
		FromType    string          `json:"from_type"`
		Body        string          `json:"body"`
		SentAt      string          `json:"sent_at"`
		Attach      []media.TagInfo `json:"attachments"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*m = message{ID: v.ID, Seq: v.Seq, ChannelType: v.ChannelType, From: v.From, FromType: v.FromType, Body: v.Body, SentAt: v.SentAt, Attach: v.Attach, raw: append(json.RawMessage(nil), b...)}
	return nil
}

// NewHistoryCmd creates the history command.
func NewHistoryCmd() *cobra.Command {
	var opts options

	cmd := &cobra.Command{
		Use:   "history <channel>",
		Short: "Show messages from a channel or DM",
		Long: `Reads messages from a channel or DM, oldest first. It shows every message,
whatever your watch level, and does not move your read or watch cursors.
Public channels can be read without joining.

Each line shows the message number, the time it was sent (UTC), the sender and
the text:

  [#general#42] 2026-12-30T10:57:09Z alice (user): hello

--before, --after and --around take the per-channel message number, the N in
#channel#N. Use --by-id to page by global message ID instead (the id= shown by
older servers and used by watch --since).

To follow a "^" (the message above), pass the number of the message containing
it to --before.`,
		Example: `  sharkfin history general
  sharkfin history general --before 42 --limit 1
  sharkfin history general --around 42 --limit 5
  sharkfin history general --by-id --before 3831 --limit 1`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.addr = viper.GetString("daemon")
			opts.clientVersion = cmd.Root().Version
			opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
			opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
			opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
			opts.out = cmd.OutOrStdout()
			channel := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			if channel == "" {
				return errors.New("channel is required")
			}
			for name, v := range map[string]int64{"before": opts.before, "after": opts.after, "around": opts.around} {
				if cmd.Flags().Changed(name) && v <= 0 {
					return fmt.Errorf("--%s must be a positive message number", name)
				}
			}
			return runHistory(cmd.Context(), &opts, channel)
		},
	}

	flags := cmd.Flags()
	flags.Int64Var(&opts.before, "before", 0, "Show messages before this message number (#channel#N)")
	flags.Int64Var(&opts.after, "after", 0, "Show messages after this message number")
	flags.Int64Var(&opts.around, "around", 0, "Show messages around this message number, including it")
	flags.BoolVar(&opts.byID, "by-id", false, "Interpret --before/--after/--around as global message IDs")
	flags.IntVar(&opts.limit, "limit", defaultLimit, "Maximum number of messages (1-200)")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	cmd.MarkFlagsMutuallyExclusive("before", "after", "around")
	flags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to $XDG_CONFIG_HOME/sharkfin/credentials)")
	flags.StringVar(&opts.token, "token", "", "Bearer token")
	flags.StringVar(&opts.tokenFile, "token-file", "", "Path to file containing Bearer token")
	flags.StringVar(&opts.apiKey, "api-key", "", "API key")
	flags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	flags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	flags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")

	return cmd
}

func runHistory(ctx context.Context, opts *options, channel string) error {
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	if opts.limit < 1 || opts.limit > maxLimit {
		return fmt.Errorf("--limit must be between 1 and %d", maxLimit)
	}
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}

	authHeader, err := resolveAuth(opts)
	if err != nil {
		return err
	}
	httpClient, useTLS, err := buildHTTPClient(opts)
	if err != nil {
		return err
	}
	fetch := func(cursor string, id int64) ([]message, error) {
		if cursor != "" && !opts.byID {
			cursor += "_seq"
		}
		return fetchPage(ctx, opts, httpClient, useTLS, authHeader, channel, cursor, id)
	}

	var msgs []message
	switch {
	case opts.around > 0:
		var older, newer []message
		if older, err = fetch("before", opts.around); err != nil {
			return err
		}
		// after=id-1 includes the target itself; after=0 is valid for id 1.
		if newer, err = fetch("after", opts.around-1); err != nil {
			return err
		}
		msgs = window(older, newer, opts.limit)
	case opts.before > 0:
		msgs, err = fetch("before", opts.before)
	case opts.after > 0:
		msgs, err = fetch("after", opts.after)
	default:
		msgs, err = fetch("", 0)
	}
	if err != nil {
		return err
	}
	return write(opts, channel, msgs)
}

// window picks up to limit messages centered on the first of newer, giving
// unused room on one side to the other. Both inputs are in ascending order.
func window(older, newer []message, limit int) []message {
	nOlder := min(len(older), limit/2)
	nNewer := min(len(newer), limit-nOlder)
	nOlder = min(len(older), limit-nNewer)
	out := make([]message, 0, nOlder+nNewer)
	out = append(out, older[len(older)-nOlder:]...)
	return append(out, newer[:nNewer]...)
}

// resolveAuth returns the Authorization header value, or "" for mTLS only.
// Explicit credentials take precedence in the same order as "sharkfin watch".
func resolveAuth(opts *options) (string, error) {
	if opts.token != "" {
		return "Bearer " + opts.token, nil
	}
	if opts.tokenFile != "" {
		raw, err := os.ReadFile(opts.tokenFile)
		if err != nil {
			return "", fmt.Errorf("read --token-file: %w", err)
		}
		tok := strings.TrimSpace(string(raw))
		if tok == "" {
			return "", errors.New("--token-file is empty")
		}
		return "Bearer " + tok, nil
	}
	if key := firstNonEmpty(opts.apiKey, os.Getenv("SHARKFIN_API_KEY")); key != "" {
		return authheader.ForAPIKey(key), nil
	}
	if opts.clientCert != "" {
		return "", nil
	}
	token, _, err := config.ResolveCredentials(config.CredentialsOptions{
		CredentialsFile: opts.credentialsFile,
		Identity:        viper.GetString("identity"),
	})
	if err != nil {
		return "", err
	}
	if token == "" {
		token = strings.TrimSpace(os.Getenv("SHARKFIN_TOKEN"))
	}
	if token == "" {
		return "", fmt.Errorf("no credentials found; provide --credentials-file, .sharkfin/identities/<identity>, %s, or mTLS --client-cert/--client-key",
			config.DefaultCredentialsPath())
	}
	return "Bearer " + token, nil
}

func fetchPage(ctx context.Context, opts *options, client *http.Client, useTLS bool, authHeader, channel, cursor string, id int64) ([]message, error) {
	endpoint, err := buildURL(opts.addr, useTLS, channel)
	if err != nil {
		return nil, err
	}
	q := url.Values{"limit": {strconv.Itoa(opts.limit)}}
	if cursor != "" {
		q.Set(cursor, strconv.FormatInt(id, 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get history: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("history failed (%s): %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var msgs []message
	if err := json.Unmarshal(body, &msgs); err != nil {
		return nil, fmt.Errorf("decode history: %w", err)
	}
	return msgs, nil
}

var lineCollapse = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func write(opts *options, channel string, msgs []message) error {
	if opts.format == "json" {
		raw := make([]json.RawMessage, 0, len(msgs))
		for _, m := range msgs {
			raw = append(raw, m.raw)
		}
		return json.NewEncoder(opts.out).Encode(raw)
	}
	for _, m := range msgs {
		target := "#" + channel
		if m.ChannelType == "dm" {
			target = "dm:" + channel
		}
		ref := fmt.Sprintf("[id=%d] %s", m.ID, target)
		if m.Seq > 0 {
			ref = fmt.Sprintf("[%s#%d]", target, m.Seq)
		}
		if m.SentAt != "" {
			ref += " " + m.SentAt
		}
		if _, err := fmt.Fprintf(opts.out, "%s %s (%s): %s\n",
			ref, m.From, firstNonEmpty(m.FromType, "user"), media.WithTags(lineCollapse.Replace(m.Body), m.Attach)); err != nil {
			return err
		}
	}
	return nil
}

func buildHTTPClient(opts *options) (*http.Client, bool, error) {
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
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}, useTLS, nil
}

func buildURL(addr string, useTLS bool, channel string) (string, error) {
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
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/channels/" + url.PathEscape(channel) + "/messages"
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
