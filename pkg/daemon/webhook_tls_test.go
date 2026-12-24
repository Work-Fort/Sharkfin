// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return &testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issueClient returns PEM cert and key for a client certificate.
func (ca *testCA) issueClient(t *testing.T, cn string) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	require.NoError(t, err)
	kb, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
}

// newMTLSHookServer requires client certificates from clientCA and writes
// its own certificate to a CA file the webhook client can trust.
func newMTLSHookServer(t *testing.T, clientCA *testCA) (*httptest.Server, string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	pool := x509.NewCertPool()
	pool.AddCert(clientCA.cert)
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	caFile := filepath.Join(t.TempDir(), "server-ca.pem")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600))
	return srv, caFile, &hits
}

func writePair(t *testing.T, dir string, cert, key []byte) (string, string) {
	t.Helper()
	cf, kf := filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key")
	require.NoError(t, os.WriteFile(cf, cert, 0o600))
	require.NoError(t, os.WriteFile(kf, key, 0o600))
	return cf, kf
}

func TestWebhookTLS_DeliversWithClientCert(t *testing.T) {
	ca := newTestCA(t, "step-b")
	srv, caFile, hits := newMTLSHookServer(t, ca)
	cert, key := ca.issueClient(t, "sharkfin")
	cf, kf := writePair(t, t.TempDir(), cert, key)

	hc, err := newWebhookHTTPClient(&WebhookTLSConfig{CertFile: cf, KeyFile: kf, CAFile: caFile})
	require.NoError(t, err)
	status, err := hc.postJSON(srv.URL, map[string]string{"event": "ping"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.EqualValues(t, 1, hits.Load())

	// Without a client certificate the server refuses the handshake.
	plain, err := newWebhookHTTPClient(&WebhookTLSConfig{CAFile: caFile})
	require.NoError(t, err)
	_, err = plain.postJSON(srv.URL, map[string]string{"event": "ping"})
	require.Error(t, err)
}

func TestWebhookTLS_HotReloadsRenewedCert(t *testing.T) {
	trusted := newTestCA(t, "trusted")
	other := newTestCA(t, "other")
	srv, caFile, hits := newMTLSHookServer(t, trusted)

	dir := t.TempDir()
	cert, key := other.issueClient(t, "sharkfin")
	cf, kf := writePair(t, dir, cert, key)
	hc, err := newWebhookHTTPClient(&WebhookTLSConfig{CertFile: cf, KeyFile: kf, CAFile: caFile})
	require.NoError(t, err)
	_, err = hc.postJSON(srv.URL, map[string]string{"event": "ping"})
	require.Error(t, err, "a certificate from an untrusted CA must be refused")

	cert, key = trusted.issueClient(t, "sharkfin")
	writePair(t, dir, cert, key)
	status, err := hc.postJSON(srv.URL, map[string]string{"event": "ping"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.EqualValues(t, 1, hits.Load())

	// A broken file on disk keeps the last good certificate in use.
	require.NoError(t, os.WriteFile(kf, []byte("garbage"), 0o600))
	status, err = hc.postJSON(srv.URL, map[string]string{"event": "ping"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
}

func TestWebhookTLS_StartupValidation(t *testing.T) {
	ca := newTestCA(t, "step-b")
	cert, key := ca.issueClient(t, "sharkfin")
	dir := t.TempDir()
	cf, kf := writePair(t, dir, cert, key)
	caFile := filepath.Join(dir, "ca.pem")
	require.NoError(t, os.WriteFile(caFile, ca.pem, 0o600))
	bad := filepath.Join(dir, "bad.pem")
	require.NoError(t, os.WriteFile(bad, []byte("not pem"), 0o600))

	cases := map[string]WebhookTLSConfig{
		"cert without key": {CertFile: cf},
		"key without cert": {KeyFile: kf},
		"missing cert":     {CertFile: filepath.Join(dir, "nope.crt"), KeyFile: kf},
		"bad key":          {CertFile: cf, KeyFile: bad},
		"bad CA":           {CertFile: cf, KeyFile: kf, CAFile: bad},
		"missing CA":       {CAFile: filepath.Join(dir, "nope.pem")},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newWebhookHTTPClient(&cfg)
			require.Error(t, err)
		})
	}
	_, err := newWebhookHTTPClient(&WebhookTLSConfig{CertFile: cf, KeyFile: kf, CAFile: caFile})
	require.NoError(t, err)
	_, err = newWebhookHTTPClient(nil)
	require.NoError(t, err)
}

// Redirects are not followed and requests time out after 5s.
func TestWebhookTLS_ClientSettings(t *testing.T) {
	hc, err := newWebhookHTTPClient(nil)
	require.NoError(t, err)
	c := hc.client()
	require.Equal(t, 5*time.Second, c.Timeout)
	require.ErrorIs(t, c.CheckRedirect(nil, nil), http.ErrUseLastResponse)
}

// The subscriber delivers per-identity webhooks over mTLS.
func TestWebhookTLS_SubscriberUsesClientCert(t *testing.T) {
	ca := newTestCA(t, "step-b")
	srv, caFile, hits := newMTLSHookServer(t, ca)
	cert, key := ca.issueClient(t, "sharkfin")
	cf, kf := writePair(t, t.TempDir(), cert, key)

	f := newPromptFixture(t)
	flowSvc, err := f.store.UpsertIdentity("uuid-flow-svc", "flow-svc", "flow-svc", "service", "user")
	require.NoError(t, err)
	_, err = f.store.RegisterWebhook(flowSvc.ID, srv.URL, "")
	require.NoError(t, err)
	sub, err := NewWebhookSubscriberWithTLS(f.hub.bus, f.store, &WebhookTLSConfig{CertFile: cf, KeyFile: kf, CAFile: caFile})
	require.NoError(t, err)
	t.Cleanup(sub.Close)

	q := f.serviceAsk(t, flowSvc)
	_, _, err = f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return hits.Load() >= 1 }, 3*time.Second, 20*time.Millisecond)
}

// A half-configured client certificate stops the server from starting.
func TestWebhookTLS_ServerRefusesHalfConfig(t *testing.T) {
	_, err := NewServerWithConfig(t.Context(), ServerConfig{
		Store:      testStore(t),
		WebhookTLS: &WebhookTLSConfig{CertFile: "/nonexistent/client.crt"},
	})
	require.ErrorContains(t, err, "must be set together")
}
