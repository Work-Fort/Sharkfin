// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func generateTestCA(t *testing.T, cn string) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return cert, key, pemBytes
}

func generateTestLeaf(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dnsNames []string, ips []net.IP, eku x509.ExtKeyUsage) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{eku},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	require.NoError(t, err)
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

func TestMTLSListenerAndSANExtraction(t *testing.T) {
	dir := t.TempDir()
	srvCA, srvCAKey, srvCAPEM := generateTestCA(t, "test-server-ca")
	agentCA, agentCAKey, agentCAPEM := generateTestCA(t, "test-agent-ca")
	rogueCA, rogueCAKey, _ := generateTestCA(t, "rogue-ca")

	srvCertPEM, srvKeyPEM := generateTestLeaf(t, srvCA, srvCAKey, "localhost", []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	srvCertFile := filepath.Join(dir, "srv.crt")
	srvKeyFile := filepath.Join(dir, "srv.key")
	agentCAFile := filepath.Join(dir, "agent-ca.crt")
	require.NoError(t, os.WriteFile(srvCertFile, srvCertPEM, 0600))
	require.NoError(t, os.WriteFile(srvKeyFile, srvKeyPEM, 0600))
	require.NoError(t, os.WriteFile(agentCAFile, agentCAPEM, 0600))

	reloader, err := NewMTLSReloader(MTLSConfig{
		CertFile:     srvCertFile,
		KeyFile:      srvKeyFile,
		ClientCAFile: agentCAFile,
		SANSuffix:    ".agents.example.com",
	})
	require.NoError(t, err)

	mw := NewMiddleware(MiddlewareOptions{
		MTLSOnly:      true,
		MTLSSANSuffix: ".agents.example.com",
	})

	ln, err := tls.Listen("tcp", "127.0.0.1:0", reloader.TLSConfig())
	require.NoError(t, err)
	defer ln.Close()

	srv := &http.Server{
		Handler: mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := IdentityFromContext(r.Context())
			require.True(t, ok)
			_, _ = w.Write([]byte(id.Username + ":" + id.Type))
		})),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	srvPool := x509.NewCertPool()
	require.True(t, srvPool.AppendCertsFromPEM(srvCAPEM))

	// Valid agent cert -> 200 with extracted agent name
	validCertPEM, validKeyPEM := generateTestLeaf(t, agentCA, agentCAKey, "agent-example", []string{"agent-example.agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)
	validPair, err := tls.X509KeyPair(validCertPEM, validKeyPEM)
	require.NoError(t, err)
	clientValid := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:      srvPool,
				Certificates: []tls.Certificate{validPair},
			},
		},
	}
	resp, err := clientValid.Get("https://" + ln.Addr().String() + "/check")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// Multi-label SAN rejected with 401
	nestedPEM, nestedKeyPEM := generateTestLeaf(t, agentCA, agentCAKey, "bad", []string{"a.b.agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)
	nestedPair, err := tls.X509KeyPair(nestedPEM, nestedKeyPEM)
	require.NoError(t, err)
	clientNested := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:      srvPool,
				Certificates: []tls.Certificate{nestedPair},
			},
		},
	}
	respNested, err := clientNested.Get("https://" + ln.Addr().String() + "/check")
	require.NoError(t, err)
	defer respNested.Body.Close()
	require.Equal(t, http.StatusUnauthorized, respNested.StatusCode)

	// Untrusted CA rejected at TLS handshake
	roguePEM, rogueKeyPEM := generateTestLeaf(t, rogueCA, rogueCAKey, "agent-rogue", []string{"agent-rogue.agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)
	roguePair, err := tls.X509KeyPair(roguePEM, rogueKeyPEM)
	require.NoError(t, err)
	clientRogue := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:      srvPool,
				Certificates: []tls.Certificate{roguePair},
			},
		},
	}
	_, err = clientRogue.Get("https://" + ln.Addr().String() + "/check")
	require.Error(t, err)
}
