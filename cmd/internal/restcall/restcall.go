// SPDX-License-Identifier: Apache-2.0

// Package restcall performs authenticated REST calls against the Sharkfin
// daemon for CLI subcommands (Bearer credentials or mTLS).
package restcall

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
	"strings"
	"time"

	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/config"
)

const (
	// requestTimeout bounds one request, or one socket connection with all its requests.
	requestTimeout = 15 * time.Second
	uploadTimeout  = 3 * time.Minute
)

// Options holds connection and credential settings.
type Options struct {
	Addr            string
	CredentialsFile string
	ClientCert      string
	ClientKey       string
	CACert          string
	ClientVersion   string
}

// StatusError is returned for non-2xx responses.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("request failed (%d %s): %s", e.Code, http.StatusText(e.Code), e.Body)
}

// AddFlags registers the credential flags on cmd.
func (o *Options) AddFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&o.CredentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to workspace .sharkfin/ or XDG)")
	f.StringVar(&o.ClientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	f.StringVar(&o.ClientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	f.StringVar(&o.CACert, "ca-cert", "", "CA certificate PEM path for server verification")
}

// Resolve fills defaults from viper and the SHARKFIN_* environment.
func (o *Options) Resolve(cmd *cobra.Command) {
	o.Addr = viper.GetString("daemon")
	o.ClientVersion = cmd.Root().Version
	o.ClientCert = firstNonEmpty(o.ClientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
	o.ClientKey = firstNonEmpty(o.ClientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
	o.CACert = firstNonEmpty(o.CACert, os.Getenv("SHARKFIN_CA_CERT"))
}

// Do sends method apiPath with an optional JSON body and returns the raw
// response body for 2xx responses, or a *StatusError otherwise.
func Do(ctx context.Context, o *Options, method, apiPath string, reqBody any) ([]byte, error) {
	if reqBody == nil {
		return send(ctx, o, method, apiPath, "", nil, requestTimeout)
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	return send(ctx, o, method, apiPath, "application/json", raw, requestTimeout)
}

// Upload is Do with a body of another type than JSON, and more time to send it.
func Upload(ctx context.Context, o *Options, method, apiPath, contentType string, body []byte) ([]byte, error) {
	return send(ctx, o, method, apiPath, contentType, body, uploadTimeout)
}

// send performs a request; no contentType means no body.
func send(ctx context.Context, o *Options, method, apiPath, contentType string, reqBody []byte, timeout time.Duration) ([]byte, error) {
	token, err := resolveToken(o)
	if err != nil {
		return nil, err
	}
	httpClient, useTLS, err := buildHTTPClient(o)
	if err != nil {
		return nil, err
	}
	httpClient.Timeout = timeout
	endpoint, err := buildURL(o.Addr, useTLS, apiPath)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if contentType != "" {
		body = bytes.NewReader(reqBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(o.ClientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(out))}
	}
	return out, nil
}

// resolveToken returns the Bearer token, or "" when a client certificate signs in.
func resolveToken(o *Options) (string, error) {
	if (o.ClientCert != "") != (o.ClientKey != "") {
		return "", errors.New("--client-cert and --client-key must be set together")
	}
	if o.ClientCert != "" {
		return "", nil
	}
	token, _, err := config.ResolveCredentials(config.CredentialsOptions{
		CredentialsFile: o.CredentialsFile,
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
	return token, nil
}

func buildHTTPClient(o *Options) (*http.Client, bool, error) {
	tlsCfg, err := buildTLSConfig(o)
	if err != nil {
		return nil, false, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if tlsCfg != nil {
		transport.TLSClientConfig = tlsCfg
	}
	return &http.Client{Transport: transport}, tlsCfg != nil, nil
}

// buildTLSConfig returns nil when neither a client certificate nor a CA is set.
func buildTLSConfig(o *Options) (*tls.Config, error) {
	if o.ClientCert == "" && o.CACert == "" {
		return nil, nil
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.ClientCert != "" {
		cert, err := tls.LoadX509KeyPair(o.ClientCert, o.ClientKey)
		if err != nil {
			return nil, fmt.Errorf("load client cert/key: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	if o.CACert != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		caPEM, err := os.ReadFile(o.CACert)
		if err != nil {
			return nil, fmt.Errorf("read ca cert: %w", err)
		}
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("no valid CA certs in %s", o.CACert)
		}
		tlsCfg.RootCAs = pool
	}
	return tlsCfg, nil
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

// DecodeList decodes a JSON array into its items and their messages.
func DecodeList[T any, M interface {
	*T
	proto.Message
}](raw []byte) ([]json.RawMessage, []M, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, nil, fmt.Errorf("decode response: %w", err)
	}
	msgs := make([]M, len(items))
	for i, item := range items {
		msgs[i] = new(T)
		if err := wire.Unmarshal(item, msgs[i]); err != nil {
			return nil, nil, fmt.Errorf("decode response: %w", err)
		}
	}
	return items, msgs, nil
}

// PrintJSON writes v, such as the daemon's own JSON, as one line.
func PrintJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
