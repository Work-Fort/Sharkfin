// SPDX-License-Identifier: Apache-2.0

// Package attachment implements `sharkfin attachment url|get|share|share-get|share-revoke`.
package attachment

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/authheader"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/media"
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
	download        bool
	ttl             string
	replace         bool
	output          string
	force           bool
	out             io.Writer
}

// NewAttachmentCmd creates the attachment command group.
func NewAttachmentCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "attachment",
		Short: "Fetch and share message attachments",
		Long: `Message lines show attachments as tags like
[📎 shot.png image/png 240KB att_…]. Use the att_ id with these commands.
Access follows the channel: you can fetch attachments of messages you can read.`,
	}
	prep := func(cmd *cobra.Command) {
		opts.addr = viper.GetString("daemon")
		opts.clientVersion = cmd.Root().Version
		opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
		opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
		opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
		opts.out = cmd.OutOrStdout()
	}

	urlCmd := &cobra.Command{
		Use:   "url <att_id>",
		Short: "Print a short-lived URL for an attachment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runURL(cmd.Context(), &opts, args[0])
		},
	}
	urlCmd.Flags().BoolVar(&opts.download, "download", false, "Request a download (attachment) URL instead of an inline one")
	urlCmd.Flags().StringVar(&opts.format, "format", "line", "Output format: line or json")

	getCmd := &cobra.Command{
		Use:   "get <att_id>",
		Short: "Download an attachment",
		Example: `  sharkfin attachment get att_0123456789abcdef0123456789abcdef
  sharkfin attachment get att_0123456789abcdef0123456789abcdef -o /tmp/shot.png
  sharkfin attachment get att_0123456789abcdef0123456789abcdef -o - | file -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prep(cmd)
			return runGet(cmd.Context(), &opts, args[0])
		},
	}
	getCmd.Flags().StringVarP(&opts.output, "output", "o", "", "Output path, or - for stdout (default: the attachment's filename in the current directory)")
	getCmd.Flags().BoolVar(&opts.force, "force", false, "Overwrite an existing output file")

	for _, c := range append([]*cobra.Command{urlCmd, getCmd}, shareCmds(&opts, prep)...) {
		f := c.Flags()
		f.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to $XDG_CONFIG_HOME/sharkfin/credentials)")
		f.StringVar(&opts.token, "token", "", "Bearer token")
		f.StringVar(&opts.tokenFile, "token-file", "", "Path to file containing Bearer token")
		f.StringVar(&opts.apiKey, "api-key", "", "API key")
		f.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
		f.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
		f.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
		cmd.AddCommand(c)
	}
	return cmd
}

type signedURL struct {
	ID           string `json:"id"`
	URL          string `json:"url"`
	URLExpiresAt string `json:"url_expires_at"`
}

func fetchURL(ctx context.Context, opts *options, client *http.Client, base *url.URL, id string, download bool) (*signedURL, error) {
	if !media.ValidAttachmentID(id) {
		return nil, fmt.Errorf("invalid attachment id %q", id)
	}
	auth, err := resolveAuth(opts)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"ids": []string{id}}
	if download {
		payload["disposition"] = "attachment"
	}
	body, _ := json.Marshal(payload)
	endpoint := *base
	endpoint.Path = strings.TrimRight(base.Path, "/") + "/api/v1/attachments/urls"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request url: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("attachment url failed (%s): %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		URLs map[string]signedURL `json:"urls"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	u, ok := parsed.URLs[id]
	if !ok {
		return nil, fmt.Errorf("attachment %s not found or not accessible", id)
	}
	u.ID = id
	u.URL = resolveMediaURL(base, u.URL)
	return &u, nil
}

// resolveMediaURL makes relative /media/... URLs absolute against the daemon
// base (keeping any path prefix); absolute (e.g. S3 presigned) URLs pass through.
func resolveMediaURL(base *url.URL, raw string) string {
	ref, err := url.Parse(raw)
	if err != nil || ref.IsAbs() {
		return raw
	}
	out := *base
	out.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(ref.Path, "/")
	out.RawPath = ""
	out.RawQuery = ref.RawQuery
	return out.String()
}

func runURL(ctx context.Context, opts *options, id string) error {
	if opts.format != "line" && opts.format != "json" {
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	client, base, err := setup(opts)
	if err != nil {
		return err
	}
	u, err := fetchURL(ctx, opts, client, base, id, opts.download)
	if err != nil {
		return err
	}
	if opts.format == "json" {
		return json.NewEncoder(opts.out).Encode(u)
	}
	_, err = fmt.Fprintf(opts.out, "%s\nexpires %s\n", u.URL, u.URLExpiresAt)
	return err
}

func runGet(ctx context.Context, opts *options, id string) error {
	client, base, err := setup(opts)
	if err != nil {
		return err
	}
	client.Timeout = 30 * time.Minute
	u, err := fetchURL(ctx, opts, client, base, id, true)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.URL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed (%s)", resp.Status)
	}

	if opts.output == "-" {
		_, err := io.Copy(opts.out, resp.Body)
		return err
	}
	path := opts.output
	if path == "" {
		path = filenameFrom(resp.Header.Get("Content-Disposition"), id)
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if opts.force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists (use --force or -o)", path)
		}
		return err
	}
	n, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(path)
		return fmt.Errorf("download: %w", copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	_, err = fmt.Fprintf(opts.out, "saved %s (%s)\n", path, media.HumanSize(n))
	return err
}

// filenameFrom picks a safe local filename from Content-Disposition, never a path.
func filenameFrom(disposition, id string) string {
	if _, params, err := mime.ParseMediaType(disposition); err == nil {
		if name := media.SanitizeFilename(params["filename"]); name != "" && name != "file" {
			return filepath.Base(name)
		}
	}
	return id
}

func setup(opts *options) (*http.Client, *url.URL, error) {
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return nil, nil, errors.New("--client-cert and --client-key must be set together")
	}
	client, useTLS, err := buildHTTPClient(opts)
	if err != nil {
		return nil, nil, err
	}
	base, err := baseURL(opts.addr, useTLS)
	if err != nil {
		return nil, nil, err
	}
	return client, base, nil
}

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

func baseURL(addr string, useTLS bool) (*url.URL, error) {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return nil, errors.New("daemon address is empty")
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
		return nil, fmt.Errorf("parse daemon address %q: %w", addr, err)
	}
	switch u.Scheme {
	case "http", "https":
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	default:
		return nil, fmt.Errorf("unsupported daemon URL scheme %q", u.Scheme)
	}
	u.RawQuery, u.Fragment = "", ""
	return u, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
