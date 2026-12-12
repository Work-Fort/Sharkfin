// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
	"github.com/gorilla/websocket"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
)

func TestE2E_PolicyCheckCLI(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()
	polPath := filepath.Join(dir, "permissions.hujson")
	testsPath := filepath.Join(dir, "permissions-tests.hujson")
	badTestsPath := filepath.Join(dir, "bad-tests.hujson")

	if err := os.WriteFile(polPath, []byte(`{
		"groups": {
			"admin": ["alice"],
			"agent-operations": ["agent-example"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "agent-*", "read": ["group:agent-operations"], "write": ["group:agent-operations"]}
		]
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testsPath, []byte(`{
		"tests": [
			{"name": "admin can manage", "username": "alice", "channel": "general", "action": "manage", "expect": "allow"},
			{"name": "agent can write own stream", "username": "agent-example", "channel": "agent-demo", "action": "write", "expect": "allow"},
			{"name": "agent cannot manage", "username": "agent-example", "channel": "agent-demo", "action": "manage", "expect": "deny"}
		]
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badTestsPath, []byte(`{
		"tests": [
			{"name": "wrong expectation", "username": "agent-example", "channel": "agent-demo", "action": "manage", "expect": "allow"}
		]
	}`), 0600); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(sharkfinBin, "policy", "check", polPath, testsPath).CombinedOutput()
	if err != nil {
		t.Fatalf("policy check failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "all 3 policy tests passed") {
		t.Fatalf("unexpected output: %s", out)
	}

	if err := exec.Command(sharkfinBin, "policy", "check", polPath, badTestsPath).Run(); err == nil {
		t.Fatal("expected policy check to fail on bad test expectation")
	}
}

func TestE2E_OIDCSessionOfflineAndNotificationReplay(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()

	// Start minimal OIDC discovery + JWKS server.
	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privJWK, err := jwk.FromRaw(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = privJWK.Set(jwk.KeyIDKey, "e2e-kid")
	_ = privJWK.Set(jwk.AlgorithmKey, jwa.RS256)
	privSet := jwk.NewSet()
	_ = privSet.AddKey(privJWK)
	pubSet, _ := jwk.PublicSetOf(privSet)
	jwksBytes, _ := json.Marshal(pubSet)

	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 issuer,
			"authorization_endpoint": issuer + "/authorize",
			"token_endpoint":         issuer + "/token",
			"jwks_uri":               issuer + "/jwks",
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jwksBytes)
	})
	oidcSrv := httptest.NewServer(mux)
	issuer = oidcSrv.URL
	defer oidcSrv.Close()

	signOIDC := func(sub, username, aud string) string {
		now := time.Now()
		tok, err := jwt.NewBuilder().
			Subject(sub).
			Issuer(issuer).
			Audience([]string{aud}).
			IssuedAt(now).
			Expiration(now.Add(time.Hour)).
			Claim("preferred_username", username).
			Claim("name", username).
			Build()
		if err != nil {
			t.Fatal(err)
		}
		b, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, privJWK))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	polPath := filepath.Join(dir, "policy.hujson")
	if err := os.WriteFile(polPath, []byte(`{
		"groups": {"admin": ["alice"], "human": ["bob"]},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:human"], "write": ["group:human"]}
		]
	}`), 0600); err != nil {
		t.Fatal(err)
	}

	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	cacheFile := filepath.Join(dir, "oidc-cache.json")
	dbPath := filepath.Join(dir, "sharkfin.db")

	cmd := exec.Command(sharkfinBin,
		"daemon",
		"--daemon", addr,
		"--db", dbPath,
		"--log-level", "disabled",
		"--oidc-issuer", issuer,
		"--oidc-client-id", "sharkfin-client",
		"--oidc-audiences", "scope-client",
		"--jwks-cache-file", cacheFile,
		"--policy-file", polPath,
	)
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "cfg"),
		"XDG_STATE_HOME="+filepath.Join(dir, "state"),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	})

	baseURL := "http://" + addr
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(baseURL + "/ui/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}

	// Shut down OIDC server completely — daemon must operate off cached JWKS + sessions.
	oidcSrv.Close()

	// Exchange Scope-audience JWT for a persistent session token.
	aliceJWT := signOIDC("sub-alice", "alice", "scope-client")
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/auth/session", nil)
	req.Header.Set("Authorization", "Bearer "+aliceJWT)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var sess struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || !strings.HasPrefix(sess.Token, "sf_sess_") {
		t.Fatalf("unexpected session create response: status=%d token=%q", resp.StatusCode, sess.Token)
	}

	// Alice joins #general so notifications for regular messages are delivered.
	joinReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/channels/general/join", nil)
	joinReq.Header.Set("Authorization", "Bearer "+sess.Token)
	joinResp, err := http.DefaultClient.Do(joinReq)
	if err != nil {
		t.Fatal(err)
	}
	joinResp.Body.Close()
	if joinResp.StatusCode >= 300 {
		t.Fatalf("alice join general failed: status=%d", joinResp.StatusCode)
	}

	// Bob posts a message in general.
	bobJWT := signOIDC("sub-bob", "bob", "scope-client")
	msgBody, _ := json.Marshal(map[string]string{"body": "offline resilience works"})
	postReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/channels/general/messages", bytes.NewReader(msgBody))
	postReq.Header.Set("Authorization", "Bearer "+bobJWT)
	postReq.Header.Set("Content-Type", "application/json")
	postResp, err := http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusCreated {
		t.Fatalf("bob send failed: status=%d", postResp.StatusCode)
	}

	// Alice connects to /notifications/subscribe?since=0 using her sf_sess_ token.
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+addr+"/notifications/subscribe?since=0&ping_interval=30s&pong_timeout=90s", http.Header{
		"Authorization": {"Bearer " + sess.Token},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var notif struct {
		ID       int64  `json:"id"`
		From     string `json:"from"`
		FromType string `json:"from_type"`
		Body     string `json:"body"`
		Urgency  string `json:"urgency"`
	}
	if err := json.Unmarshal(raw, &notif); err != nil {
		t.Fatal(err)
	}
	if notif.From != "bob" || notif.FromType != "user" || notif.Body != "offline resilience works" || notif.Urgency != "passive" {
		t.Fatalf("unexpected notification payload: %+v", notif)
	}

	// Revoke Alice's session and ensure subsequent calls return 401.
	delReq, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/v1/auth/session", nil)
	delReq.Header.Set("Authorization", "Bearer "+sess.Token)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete session status = %d, want 204", delResp.StatusCode)
	}

	checkReq, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/channels", nil)
	checkReq.Header.Set("Authorization", "Bearer "+sess.Token)
	checkResp, err := http.DefaultClient.Do(checkReq)
	if err != nil {
		t.Fatal(err)
	}
	checkResp.Body.Close()
	if checkResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, want 401", checkResp.StatusCode)
	}
}

func TestE2E_MTLSListenerAndSIGHUPPolicyReload(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()

	genCA := func(cn string) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
		c, _ := x509.ParseCertificate(der)
		return c, k, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	genLeaf := func(ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dns []string, ips []net.IP, eku x509.ExtKeyUsage) ([]byte, []byte) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  []x509.ExtKeyUsage{eku},
			DNSNames:     dns,
			IPAddresses:  ips,
		}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, ca, &k.PublicKey, caKey)
		kd, _ := x509.MarshalECPrivateKey(k)
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
	}

	srvCA, srvCAKey, srvCAPEM := genCA("srv-ca")
	agentCA, agentCAKey, agentCAPEM := genCA("agent-ca")
	srvCert, srvKey := genLeaf(srvCA, srvCAKey, "127.0.0.1", nil, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	agCert, agKey := genLeaf(agentCA, agentCAKey, "agent-example", []string{"agent-example.agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)

	srvCertFile := filepath.Join(dir, "srv.crt")
	srvKeyFile := filepath.Join(dir, "srv.key")
	agentCAFile := filepath.Join(dir, "agent-ca.crt")
	polFile := filepath.Join(dir, "policy.hujson")
	_ = os.WriteFile(srvCertFile, srvCert, 0600)
	_ = os.WriteFile(srvKeyFile, srvKey, 0600)
	_ = os.WriteFile(agentCAFile, agentCAPEM, 0600)
	_ = os.WriteFile(polFile, []byte(`{
		"groups": {"agent-operations": ["agent-example"]},
		"channels": [{"channel": "general", "read": ["group:agent-operations"]}]
	}`), 0600)

	httpAddr, _ := harness.FreePort()
	mtlsAddr, _ := harness.FreePort()
	cmd := exec.Command(sharkfinBin,
		"daemon",
		"--daemon", httpAddr,
		"--db", filepath.Join(dir, "sharkfin.db"),
		"--log-level", "disabled",
		"--policy-file", polFile,
		"--mtls-addr", mtlsAddr,
		"--mtls-cert", srvCertFile,
		"--mtls-key", srvKeyFile,
		"--mtls-client-ca", agentCAFile,
		"--mtls-san-suffix", ".agents.example.com",
	)
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "cfg"),
		"XDG_STATE_HOME="+filepath.Join(dir, "state"),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	})

	pair, _ := tls.X509KeyPair(agCert, agKey)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(srvCAPEM)
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:      pool,
				Certificates: []tls.Certificate{pair},
			},
		},
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := client.Get("https://" + mtlsAddr + "/ui/health")
		if err == nil {
			r.Body.Close()
			if r.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}

	// Initially read-only on general -> write returns 403.
	body, _ := json.Marshal(map[string]string{"body": "denied first"})
	r1, err := client.Post("https://"+mtlsAddr+"/api/v1/channels/general/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r1.Body.Close()
	if r1.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 before SIGHUP reload, got %d", r1.StatusCode)
	}

	// Update policy and send SIGHUP for immediate reload.
	_ = os.WriteFile(polFile, []byte(`{
		"groups": {"agent-operations": ["agent-example"]},
		"channels": [{"channel": "general", "read": ["group:agent-operations"], "write": ["group:agent-operations"]}]
	}`), 0600)
	_ = cmd.Process.Signal(syscall.SIGHUP)

	var postOK bool
	for i := 0; i < 40; i++ {
		b2, _ := json.Marshal(map[string]string{"body": "hello via mTLS"})
		r2, err := client.Post("https://"+mtlsAddr+"/api/v1/channels/general/messages", "application/json", bytes.NewReader(b2))
		if err == nil {
			r2.Body.Close()
			if r2.StatusCode == http.StatusCreated {
				postOK = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !postOK {
		t.Fatal("expected mTLS POST to succeed after SIGHUP policy reload")
	}

	// Verify listed message carries from: agent-example, from_type: agent.
	listResp, err := client.Get("https://" + mtlsAddr + "/api/v1/channels/general/messages")
	if err != nil {
		t.Fatal(err)
	}
	defer listResp.Body.Close()
	var msgs []struct {
		From     string `json:"from"`
		FromType string `json:"from_type"`
		Body     string `json:"body"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&msgs)
	if len(msgs) != 1 || msgs[0].From != "agent-example" || msgs[0].FromType != "agent" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}

func TestE2E_WatchOnceBurstAndCursorResume(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()

	// Start minimal OIDC issuer.
	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privJWK, err := jwk.FromRaw(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = privJWK.Set(jwk.KeyIDKey, "watch-kid")
	_ = privJWK.Set(jwk.AlgorithmKey, jwa.RS256)
	privSet := jwk.NewSet()
	_ = privSet.AddKey(privJWK)
	pubSet, _ := jwk.PublicSetOf(privSet)
	jwksBytes, _ := json.Marshal(pubSet)

	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 issuer,
			"authorization_endpoint": issuer + "/authorize",
			"token_endpoint":         issuer + "/token",
			"jwks_uri":               issuer + "/jwks",
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jwksBytes)
	})
	oidcSrv := httptest.NewServer(mux)
	issuer = oidcSrv.URL
	defer oidcSrv.Close()

	signOIDC := func(sub, username string) string {
		now := time.Now()
		tok, err := jwt.NewBuilder().
			Subject(sub).
			Issuer(issuer).
			Audience([]string{"sharkfin-client"}).
			IssuedAt(now).
			Expiration(now.Add(time.Hour)).
			Claim("preferred_username", username).
			Build()
		if err != nil {
			t.Fatal(err)
		}
		b, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, privJWK))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Prepare agent mTLS PKI.
	genCA := func(cn string) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
		c, _ := x509.ParseCertificate(der)
		return c, k, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	genLeaf := func(ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dns []string, ips []net.IP, eku x509.ExtKeyUsage) ([]byte, []byte) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  []x509.ExtKeyUsage{eku},
			DNSNames:     dns,
			IPAddresses:  ips,
		}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, ca, &k.PublicKey, caKey)
		kd, _ := x509.MarshalECPrivateKey(k)
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
	}

	srvCA, srvCAKey, srvCAPEM := genCA("srv-ca")
	agentCA, agentCAKey, agentCAPEM := genCA("agent-ca")
	srvCert, srvKey := genLeaf(srvCA, srvCAKey, "127.0.0.1", nil, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	agCert, agKey := genLeaf(agentCA, agentCAKey, "agent-example", []string{"agent-example.agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)

	srvCertFile := filepath.Join(dir, "srv.crt")
	srvKeyFile := filepath.Join(dir, "srv.key")
	agentCAFile := filepath.Join(dir, "agent-ca.crt")
	polFile := filepath.Join(dir, "policy.hujson")
	_ = os.WriteFile(srvCertFile, srvCert, 0600)
	_ = os.WriteFile(srvKeyFile, srvKey, 0600)
	_ = os.WriteFile(agentCAFile, agentCAPEM, 0600)
	_ = os.WriteFile(polFile, []byte(`{
		"groups": {"admin": ["alice"], "agent-operations": ["agent-example"]},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:agent-operations"], "write": ["group:agent-operations"]}
		]
	}`), 0600)

	httpAddr, _ := harness.FreePort()
	mtlsAddr, _ := harness.FreePort()
	cmd := exec.Command(sharkfinBin,
		"daemon",
		"--daemon", httpAddr,
		"--db", filepath.Join(dir, "sharkfin.db"),
		"--log-level", "disabled",
		"--oidc-issuer", issuer,
		"--oidc-client-id", "sharkfin-client",
		"--jwks-cache-file", filepath.Join(dir, "oidc-cache.json"),
		"--policy-file", polFile,
		"--mtls-addr", mtlsAddr,
		"--mtls-cert", srvCertFile,
		"--mtls-key", srvKeyFile,
		"--mtls-client-ca", agentCAFile,
		"--mtls-san-suffix", ".agents.example.com",
	)
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "cfg"),
		"XDG_STATE_HOME="+filepath.Join(dir, "state"),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	})

	baseURL := "http://" + httpAddr
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(baseURL + "/ui/health")
		if err == nil {
			r.Body.Close()
			if r.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}

	// Exchange Alice's OIDC JWT for a persistent session token and join #general.
	aliceJWT := signOIDC("sub-alice", "alice")
	sessReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/auth/session", nil)
	sessReq.Header.Set("Authorization", "Bearer "+aliceJWT)
	sessResp, err := http.DefaultClient.Do(sessReq)
	if err != nil {
		t.Fatal(err)
	}
	var sess struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(sessResp.Body).Decode(&sess)
	sessResp.Body.Close()
	if sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("create session status = %d", sessResp.StatusCode)
	}

	joinReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/channels/general/join", nil)
	joinReq.Header.Set("Authorization", "Bearer "+sess.Token)
	joinResp, err := http.DefaultClient.Do(joinReq)
	if err != nil {
		t.Fatal(err)
	}
	joinResp.Body.Close()
	if joinResp.StatusCode >= 300 {
		t.Fatalf("join general status = %d", joinResp.StatusCode)
	}

	pair, _ := tls.X509KeyPair(agCert, agKey)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(srvCAPEM)
	agentClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:      pool,
				Certificates: []tls.Certificate{pair},
			},
		},
	}

	// Run sharkfin watch --once in background and capture stdout.
	cursorFile := filepath.Join(dir, "watch.cursor")
	var outBuf bytes.Buffer
	watchCmd := exec.Command(sharkfinBin,
		"watch",
		"--daemon", httpAddr,
		"--log-level", "disabled",
		"--token", sess.Token,
		"--once",
		"--burst", "400ms",
		"--since", "0",
		"--state-file", cursorFile,
		"--prefix", "inbox",
		"--channel", "general",
	)
	watchCmd.Env = cmd.Env
	watchCmd.Stdout = &outBuf
	var errBuf bytes.Buffer
	watchCmd.Stderr = &errBuf
	if err := watchCmd.Start(); err != nil {
		t.Fatal(err)
	}

	// Give watch a moment to connect, then agent posts a >250-char multiline message + burst message.
	time.Sleep(150 * time.Millisecond)
	longMsg := strings.Repeat("word ", 55) + "\nsecond line"
	for _, m := range []string{longMsg, "burst followup"} {
		body, _ := json.Marshal(map[string]string{"body": m})
		r, err := agentClient.Post("https://"+mtlsAddr+"/api/v1/channels/general/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("agent send status = %d", r.StatusCode)
		}
	}

	if err := watchCmd.Wait(); err != nil {
		t.Fatalf("watch --once failed: %v\nstderr: %s", err, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines from watch burst, got %d:\n%s", len(lines), outBuf.String())
	}
	firstRe := regexp.MustCompile(`^inbox \[id=[0-9]+\] #general agent-example \(agent\): `)
	secondRe := regexp.MustCompile(`^inbox \[id=[0-9]+\] #general agent-example \(agent\): burst followup$`)
	if !firstRe.MatchString(lines[0]) || !strings.Contains(lines[0], "second line") {
		t.Fatalf("unexpected first line (want untruncated multiline collapse): %q", lines[0])
	}
	if !secondRe.MatchString(lines[1]) {
		t.Fatalf("unexpected second line: %q", lines[1])
	}

	// Post a 3rd message while watch is not running, then resume from cursor file in JSON mode.
	body3, _ := json.Marshal(map[string]string{"body": "missed while offline"})
	r3, err := agentClient.Post("https://"+mtlsAddr+"/api/v1/channels/general/messages", "application/json", bytes.NewReader(body3))
	if err != nil {
		t.Fatal(err)
	}
	r3.Body.Close()
	if r3.StatusCode != http.StatusCreated {
		t.Fatalf("agent 3rd send status = %d", r3.StatusCode)
	}

	watch2 := exec.Command(sharkfinBin,
		"watch",
		"--daemon", httpAddr,
		"--log-level", "disabled",
		"--token", sess.Token,
		"--once",
		"--burst", "150ms",
		"--state-file", cursorFile,
		"--format", "json",
	)
	watch2.Env = cmd.Env
	out2, err := watch2.CombinedOutput()
	if err != nil {
		t.Fatalf("watch resume failed: %v\n%s", err, string(out2))
	}
	lines2 := strings.Split(strings.TrimSpace(string(out2)), "\n")
	if len(lines2) != 1 {
		t.Fatalf("expected exactly 1 replayed message from cursor, got %d:\n%s", len(lines2), string(out2))
	}
	var payload struct {
		From     string `json:"from"`
		FromType string `json:"from_type"`
		Body     string `json:"body"`
		Channel  string `json:"channel"`
	}
	if err := json.Unmarshal([]byte(lines2[0]), &payload); err != nil {
		t.Fatalf("decode watch JSON: %v (%s)", err, lines2[0])
	}
	if payload.From != "agent-example" || payload.FromType != "agent" || payload.Channel != "general" || payload.Body != "missed while offline" {
		t.Fatalf("unexpected replayed payload: %+v", payload)
	}
}
