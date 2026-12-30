// SPDX-License-Identifier: Apache-2.0

// Package teamstest provides a fake Hive team directory for tests.
package teamstest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// Hive serves GET /v1/directory/teams over mTLS.
type Hive struct {
	Config teams.Config

	mu          sync.Mutex
	status      int
	etag        string
	body        string
	ifNoneMatch []string // one entry per request
	handler     http.HandlerFunc
}

// New starts a fake Hive with no teams.
func New(t testing.TB) *Hive {
	t.Helper()
	h := &Hive{}
	h.SetTeams()

	dir := t.TempDir()
	caCert, caKey := newCert(t, "test-ca", nil, nil)
	write := func(name, typ string, der []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600))
		return path
	}
	serverCert, serverKey := newCert(t, "hive", caCert, caKey)
	clientCert, clientKey := newCert(t, "sharkfin", caCert, caKey)
	clientKeyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	require.NoError(t, err)

	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(h.serve))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{serverCert.Raw}, PrivateKey: serverKey}},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	h.Config = teams.Config{
		URL:      srv.URL,
		CAFile:   write("ca.pem", "CERTIFICATE", caCert.Raw),
		CertFile: write("client.pem", "CERTIFICATE", clientCert.Raw),
		KeyFile:  write("client-key.pem", "PRIVATE KEY", clientKeyDER),
	}
	return h
}

// SetTeams replaces the directory and its ETag.
func (h *Hive) SetTeams(list ...domain.Team) {
	if list == nil {
		list = []domain.Team{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	raw, _ := json.Marshal(list)
	h.status = http.StatusOK
	h.etag = fmt.Sprintf(`"%x"`, time.Now().UnixNano())
	h.body = fmt.Sprintf(`{"etag":%q,"teams":%s}`, h.etag, raw)
}

// SetResponse makes every request return a raw response without an ETag header.
func (h *Hive) SetResponse(status int, body string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status, h.etag, h.body = status, "", body
}

// SetHandler answers every request with fn, also those for other paths, until fn
// is nil.
func (h *Hive) SetHandler(fn http.HandlerFunc) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handler = fn
}

// IfNoneMatch returns the If-None-Match header of every request so far.
func (h *Hive) IfNoneMatch() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.ifNoneMatch...)
}

func (h *Hive) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.handler != nil {
		h.handler(w, r)
		return
	}
	if r.Method != http.MethodGet || r.URL.Path != "/v1/directory/teams" {
		http.NotFound(w, r)
		return
	}
	match := r.Header.Get("If-None-Match")
	h.ifNoneMatch = append(h.ifNoneMatch, match)
	if h.etag != "" {
		w.Header().Set("ETag", h.etag)
		if match == h.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.WriteHeader(h.status)
	_, _ = w.Write([]byte(h.body))
}

// newCert issues a certificate, self-signed as a CA when ca is nil.
func newCert(t testing.TB, name string, ca *x509.Certificate, caKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	if ca == nil {
		tmpl.IsCA, tmpl.BasicConstraintsValid, tmpl.KeyUsage = true, true, x509.KeyUsageCertSign
		ca, caKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert, key
}
