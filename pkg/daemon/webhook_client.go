// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/charmbracelet/log"
)

const webhookTimeout = 5 * time.Second

// WebhookTLSConfig holds the TLS files for outbound webhook requests.
// CertFile and KeyFile (a client certificate for mTLS) go together; CAFile
// replaces the system roots for verifying webhook servers. All are optional.
type WebhookTLSConfig struct {
	CertFile string
	KeyFile  string
	CAFile   string
}

// Validate reports settings that can never work, before any file is read.
func (c *WebhookTLSConfig) Validate() error {
	if c == nil {
		return nil
	}
	if (c.CertFile == "") != (c.KeyFile == "") {
		return errors.New("the webhook client certificate and key must be set together")
	}
	return nil
}

func (c *WebhookTLSConfig) empty() bool {
	return c == nil || (c.CertFile == "" && c.KeyFile == "" && c.CAFile == "")
}

// webhookHTTPClient sends webhook requests. When TLS files are configured
// it rereads them before each request and rebuilds its client when they
// changed, so renewed short-lived certificates are used without a restart.
// It is safe for concurrent use.
type webhookHTTPClient struct {
	cfg WebhookTLSConfig

	mu       sync.Mutex
	http     *http.Client
	material []byte // TLS files http was built from

	// metrics counts failed deliveries; nil records nothing. Set before the
	// client is shared.
	metrics *Metrics
}

// newWebhookHTTPClient loads cfg's files up front so bad settings fail fast.
func newWebhookHTTPClient(cfg *WebhookTLSConfig) (*webhookHTTPClient, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	hc := &webhookHTTPClient{}
	if cfg.empty() {
		hc.http = newWebhookStdClient(nil)
		return hc, nil
	}
	hc.cfg = *cfg
	if err := hc.reloadTLS(); err != nil {
		return nil, err
	}
	return hc, nil
}

func newWebhookStdClient(tlsCfg *tls.Config) *http.Client {
	c := &http.Client{
		Timeout: webhookTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if tlsCfg != nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = tlsCfg
		c.Transport = tr
	}
	return c
}

// reloadTLS rebuilds the client when a TLS file changed on disk. On error
// the previous client stays in place. The caller holds mu, or owns hc.
func (hc *webhookHTTPClient) reloadTLS() error {
	var cert, key, ca []byte
	var err error
	if hc.cfg.CertFile != "" {
		if cert, err = os.ReadFile(hc.cfg.CertFile); err != nil {
			return fmt.Errorf("read webhook client certificate: %w", err)
		}
		if key, err = os.ReadFile(hc.cfg.KeyFile); err != nil {
			return fmt.Errorf("read webhook client key: %w", err)
		}
	}
	if hc.cfg.CAFile != "" {
		if ca, err = os.ReadFile(hc.cfg.CAFile); err != nil {
			return fmt.Errorf("read webhook CA: %w", err)
		}
	}
	material := bytes.Join([][]byte{cert, key, ca}, []byte{0})
	if hc.http != nil && bytes.Equal(material, hc.material) {
		return nil
	}

	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if hc.cfg.CertFile != "" {
		pair, err := tls.X509KeyPair(cert, key)
		if err != nil {
			return fmt.Errorf("load webhook client certificate: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{pair}
	}
	if hc.cfg.CAFile != "" {
		tlsCfg.RootCAs = x509.NewCertPool()
		if !tlsCfg.RootCAs.AppendCertsFromPEM(ca) {
			return fmt.Errorf("no valid PEM certificates found in %s", hc.cfg.CAFile)
		}
	}
	if hc.http != nil {
		hc.http.CloseIdleConnections()
	}
	hc.http = newWebhookStdClient(tlsCfg)
	hc.material = material
	return nil
}

// client returns the current HTTP client, reloading changed TLS files.
func (hc *webhookHTTPClient) client() *http.Client {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if !hc.cfg.empty() {
		if err := hc.reloadTLS(); err != nil {
			log.Warn("webhook: keeping the previously loaded TLS files", "err", err)
		}
	}
	return hc.http
}

// postJSON POSTs payload as JSON and returns the response status.
func (hc *webhookHTTPClient) postJSON(url string, payload any) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("marshal webhook payload: %w", err)
	}
	resp, err := hc.client().Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
