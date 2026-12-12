// SPDX-License-Identifier: Apache-2.0
package readstatus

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

type options struct {
	addr            string
	credentialsFile string
	clientCert      string
	clientKey       string
	caCert          string
	jsonOut         bool
	out             io.Writer
}

type readCursorEntry struct {
	Username          string `json:"username"`
	DisplayName       string `json:"display_name,omitempty"`
	Type              string `json:"type"`
	LastReadMessageID int64  `json:"last_read_message_id"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

type channelReadCursors struct {
	Channel         string            `json:"channel"`
	ChannelUUID     string            `json:"channel_uuid,omitempty"`
	LatestMessageID int64             `json:"latest_message_id"`
	Cursors         []readCursorEntry `json:"cursors"`
}

// NewReadStatusCmd creates the read-status command for checking who has read up to which message in a channel.
func NewReadStatusCmd() *cobra.Command {
	var opts options

	cmd := &cobra.Command{
		Use:   "read-status <channel>",
		Short: "Show member read cursors for a channel or DM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.addr = viper.GetString("daemon")
			opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
			opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
			opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
			if opts.out == nil {
				opts.out = cmd.OutOrStdout()
			}
			channel := strings.TrimPrefix(strings.TrimSpace(args[0]), "#")
			if channel == "" {
				return errors.New("channel is required")
			}
			return runReadStatus(cmd.Context(), &opts, channel)
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to $XDG_CONFIG_HOME/sharkfin/credentials)")
	flags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	flags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	flags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
	flags.BoolVar(&opts.jsonOut, "json", false, "Output raw JSON response")

	return cmd
}

func runReadStatus(ctx context.Context, opts *options, channel string) error {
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
	endpoint, err := buildReadCursorsURL(opts.addr, useTLS, channel)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("get read cursors: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("read-status failed (%s): %s", resp.Status, strings.TrimSpace(string(respBody)))
	}

	var parsed channelReadCursors
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return fmt.Errorf("decode read cursors: %w", err)
	}

	if opts.jsonOut {
		b, _ := json.Marshal(parsed)
		fmt.Fprintln(opts.out, string(b))
		return nil
	}

	fmt.Fprintf(opts.out, "Channel #%s (latest message id: %d)\n", parsed.Channel, parsed.LatestMessageID)
	if len(parsed.Cursors) == 0 {
		fmt.Fprintln(opts.out, "No read cursors recorded.")
		return nil
	}

	tw := tabwriter.NewWriter(opts.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "USER\tTYPE\tLAST_READ_ID\tSTATUS\tUPDATED_AT")
	for _, rc := range parsed.Cursors {
		status := "caught up"
		if parsed.LatestMessageID > rc.LastReadMessageID {
			status = fmt.Sprintf("behind by %d msg", parsed.LatestMessageID-rc.LastReadMessageID)
		}
		updated := rc.UpdatedAt
		if updated == "" {
			updated = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", rc.Username, rc.Type, rc.LastReadMessageID, status, updated)
	}
	return tw.Flush()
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
	return &http.Client{Transport: transport, Timeout: 15 * time.Second}, useTLS, nil
}

func buildReadCursorsURL(addr string, useTLS bool, channel string) (string, error) {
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
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/channels/" + url.PathEscape(channel) + "/read-cursors"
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
