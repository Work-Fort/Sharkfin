// SPDX-License-Identifier: Apache-2.0
package teams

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

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	directoryPath   = "/v1/directory/teams"
	requestTimeout  = 10 * time.Second
	maxResponseSize = 8 << 20
)

// Config locates Hive and the client certificate used to authenticate to it.
type Config struct {
	URL      string // base URL; must be https
	CAFile   string // PEM bundle trusted for Hive; system roots when empty
	CertFile string
	KeyFile  string
	// PollInterval is how often Hive is asked for changes; PollInterval
	// (the package constant) when zero.
	PollInterval time.Duration
}

// client fetches the team directory over mTLS. It is used by one goroutine.
type client struct {
	cfg      Config
	endpoint string
	http     *http.Client
	material []byte // TLS files http was built from
}

func newClient(cfg Config) (*client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse Hive URL: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("the Hive URL must be an https URL")
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("a client certificate and key are required for Hive")
	}
	c := &client{cfg: cfg, endpoint: u.JoinPath(directoryPath).String()}
	if err := c.reloadTLS(); err != nil {
		return nil, err
	}
	return c, nil
}

// reloadTLS rebuilds the HTTP client when a TLS file changed on disk, so
// rotated certificates are picked up without a restart.
func (c *client) reloadTLS() error {
	cert, err := os.ReadFile(c.cfg.CertFile)
	if err != nil {
		return fmt.Errorf("read Hive client certificate: %w", err)
	}
	key, err := os.ReadFile(c.cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("read Hive client key: %w", err)
	}
	var ca []byte
	if c.cfg.CAFile != "" {
		if ca, err = os.ReadFile(c.cfg.CAFile); err != nil {
			return fmt.Errorf("read Hive CA: %w", err)
		}
	}
	material := bytes.Join([][]byte{cert, key, ca}, []byte{0})
	if c.http != nil && bytes.Equal(material, c.material) {
		return nil
	}

	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return fmt.Errorf("load Hive client certificate: %w", err)
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	if c.cfg.CAFile != "" {
		tlsCfg.RootCAs = x509.NewCertPool()
		if !tlsCfg.RootCAs.AppendCertsFromPEM(ca) {
			return fmt.Errorf("no valid PEM certificates found in %s", c.cfg.CAFile)
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsCfg
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	c.http = &http.Client{
		Timeout:   requestTimeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	c.material = material
	return nil
}

// fetch returns the current directory, or nil when Hive answers that etag is
// still current.
func (c *client) fetch(ctx context.Context, etag string) (*domain.TeamSnapshot, error) {
	if err := c.reloadTLS(); err != nil {
		log.Warn("teams: keeping the previously loaded Hive TLS files", "err", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified && etag != "":
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("unexpected status %d from Hive", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read Hive response: %w", err)
	}
	if len(body) > maxResponseSize {
		return nil, errors.New("the Hive response is too large")
	}
	return decode(body, resp.Header.Get("ETag"))
}

// decode validates a directory response. Anything that breaks the contract
// rejects the whole response, so the saved snapshot stays in use.
func decode(body []byte, headerETag string) (*domain.TeamSnapshot, error) {
	var payload struct {
		ETag  string         `json:"etag"`
		Teams *[]domain.Team `json:"teams"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid Hive response: %w", err)
	}
	if payload.Teams == nil {
		return nil, errors.New("invalid Hive response: teams is missing")
	}

	teams := *payload.Teams
	slugs := make(map[string]bool, len(teams))
	handles := make(map[string]bool, len(teams))
	for i := range teams {
		t := &teams[i]
		if t.ID == "" || t.Slug == "" {
			return nil, fmt.Errorf("invalid Hive response: team %d has no id or slug", i)
		}
		if slugs[t.Slug] {
			return nil, fmt.Errorf("invalid Hive response: duplicate team %q", t.Slug)
		}
		slugs[t.Slug] = true

		t.SharkfinHandle = strings.TrimPrefix(t.SharkfinHandle, "@")
		if t.SharkfinHandle != "" {
			if handles[t.SharkfinHandle] {
				return nil, fmt.Errorf("invalid Hive response: duplicate handle %q", t.SharkfinHandle)
			}
			handles[t.SharkfinHandle] = true
		}
		for _, m := range t.Members {
			valid := (m.Kind == domain.TeamMemberAgent && m.Username != "") ||
				(m.Kind == domain.TeamMemberUser && m.Principal != "")
			if !valid {
				return nil, fmt.Errorf("invalid Hive response: team %q has an invalid member", t.Slug)
			}
		}
	}

	etag := headerETag
	if etag == "" && payload.ETag != "" {
		etag = payload.ETag
		if !strings.HasSuffix(etag, `"`) {
			etag = `"` + etag + `"`
		}
	}
	return &domain.TeamSnapshot{ETag: etag, Teams: teams}, nil
}
