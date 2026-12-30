// SPDX-License-Identifier: Apache-2.0
package harness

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
)

// HiveMember is one member of a HiveTeam, in Hive's directory format.
type HiveMember struct {
	Kind          string `json:"kind"` // "agent" or "user"
	Principal     string `json:"principal,omitempty"`
	Username      string `json:"username,omitempty"`
	CanHoldHandle bool   `json:"can_hold_handle"`
}

// HiveTeam is one team in Hive's directory format.
type HiveTeam struct {
	ID             string       `json:"id"`
	Slug           string       `json:"slug"`
	DisplayName    string       `json:"display_name,omitempty"`
	SharkfinHandle string       `json:"sharkfin_handle,omitempty"`
	Members        []HiveMember `json:"members"`
}

// HiveStub serves Hive's GET /v1/directory/teams over mTLS.
type HiveStub struct {
	URL, CAFile, CertFile, KeyFile string

	mu   sync.Mutex
	body []byte
}

// StartHiveStub starts a fake Hive with no teams; it stops with the test.
func StartHiveStub(t testing.TB) *HiveStub {
	t.Helper()
	h, stop, err := NewHiveStub(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return h
}

// NewHiveStub starts a fake Hive with no teams, writing its CA and a client
// certificate for Sharkfin into dir. Call stop to shut it down.
func NewHiveStub(dir string) (h *HiveStub, stop func(), err error) {
	h = &HiveStub{}
	h.SetTeams()
	caCert, caKey, err := hiveCert("test-ca", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	serverCert, serverKey, err := hiveCert("hive", caCert, caKey)
	if err != nil {
		return nil, nil, err
	}
	clientCert, clientKey, err := hiveCert("sharkfin", caCert, caKey)
	if err != nil {
		return nil, nil, err
	}
	clientKeyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		return nil, nil, err
	}
	write := func(name, typ string, der []byte) string {
		path := filepath.Join(dir, name)
		if werr := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); werr != nil && err == nil {
			err = werr
		}
		return path
	}
	h.CAFile = write("ca.pem", "CERTIFICATE", caCert.Raw)
	h.CertFile = write("client.pem", "CERTIFICATE", clientCert.Raw)
	h.KeyFile = write("client-key.pem", "PRIVATE KEY", clientKeyDER)
	if err != nil {
		return nil, nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/directory/teams" {
			http.NotFound(w, r)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		_, _ = w.Write(h.body)
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{serverCert.Raw}, PrivateKey: serverKey}},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
	}
	srv.StartTLS()
	h.URL = srv.URL
	return h, srv.Close, nil
}

// SetTeams replaces the directory.
func (h *HiveStub) SetTeams(list ...HiveTeam) {
	if list == nil {
		list = []HiveTeam{}
	}
	raw, _ := json.Marshal(list)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.body = []byte(fmt.Sprintf(`{"teams":%s}`, raw))
}

// WithHive points the daemon at a Hive stub and polls it every interval.
func WithHive(h *HiveStub, interval time.Duration) DaemonOption {
	return func(c *daemonConfig) { c.hive, c.hiveInterval = h, interval }
}

func hiveCert(name string, ca *x509.Certificate, caKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	if ca == nil {
		tmpl.IsCA, tmpl.BasicConstraintsValid, tmpl.KeyUsage = true, true, x509.KeyUsageCertSign
		ca, caKey = tmpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}
