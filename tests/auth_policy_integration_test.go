// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"context"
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
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/gorilla/websocket"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func openIntegrationStore(t *testing.T) domain.Store {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	return store
}

type oidcTestIssuer struct {
	srv     *httptest.Server
	privJWK jwk.Key
	issuer  string
}

func startOIDCTestIssuer(t *testing.T) *oidcTestIssuer {
	t.Helper()
	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privJWK, err := jwk.FromRaw(rawKey)
	require.NoError(t, err)
	require.NoError(t, privJWK.Set(jwk.KeyIDKey, "test-kid"))
	require.NoError(t, privJWK.Set(jwk.AlgorithmKey, jwa.RS256))
	privSet := jwk.NewSet()
	require.NoError(t, privSet.AddKey(privJWK))
	pubSet, err := jwk.PublicSetOf(privSet)
	require.NoError(t, err)
	jwksBytes, err := json.Marshal(pubSet)
	require.NoError(t, err)

	m := &oidcTestIssuer{privJWK: privJWK}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(auth.DiscoveryDoc{
			Issuer:                m.issuer,
			AuthorizationEndpoint: m.issuer + "/authorize",
			TokenEndpoint:         m.issuer + "/token",
			JWKSURI:               m.issuer + "/jwks",
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jwksBytes)
	})
	m.srv = httptest.NewServer(mux)
	m.issuer = m.srv.URL
	t.Cleanup(m.srv.Close)
	return m
}

func (m *oidcTestIssuer) sign(t *testing.T, sub, username, aud string, groups []string) string {
	t.Helper()
	now := time.Now()
	tok, err := jwt.NewBuilder().
		Subject(sub).
		Issuer(m.issuer).
		Audience([]string{aud}).
		IssuedAt(now).
		Expiration(now.Add(time.Hour)).
		Claim("preferred_username", username).
		Claim("name", username).
		Claim("groups", groups).
		Build()
	require.NoError(t, err)
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, m.privJWK))
	require.NoError(t, err)
	return string(signed)
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func makeIntCA(t *testing.T, cn string) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert, k, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func makeIntLeaf(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dns []string, ips []net.IP, eku x509.ExtKeyUsage) ([]byte, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{eku},
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &k.PublicKey, caKey)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(k)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func TestIntegration_OIDCSessionOfflineAndPolicyHotReload(t *testing.T) {
	dir := t.TempDir()
	oidcIssuer := startOIDCTestIssuer(t)
	cacheFile := filepath.Join(dir, "oidc-cache.json")
	polFile := filepath.Join(dir, "policy.hujson")

	// Initial policy: alice is admin; bob can only read "general" (cannot write).
	require.NoError(t, os.WriteFile(polFile, []byte(`{
		"groups": {
			"admin": ["alice"],
			"human": ["bob"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:human"]}
		]
	}`), 0600))

	store := openIntegrationStore(t)
	addr := freeTCPAddr(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := pkgdaemon.NewServerWithConfig(ctx, pkgdaemon.ServerConfig{
		Addr:        addr,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC: &auth.OIDCConfig{
			Issuer:    oidcIssuer.issuer,
			ClientID:  "sharkfin-client",
			Audiences: []string{"scope-client"},
			CacheFile: cacheFile,
		},
		SessionTTL: 24 * time.Hour,
		PolicyFile: polFile,
	})
	require.NoError(t, err)
	go func() { _ = srv.Start() }()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = srv.Shutdown(sctx)
	})

	baseURL := "http://" + addr
	require.Eventually(t, func() bool {
		resp, err := http.Get(baseURL + "/ui/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 3*time.Second, 25*time.Millisecond)

	// Shut down mock OIDC server now — cached JWKS must keep working!
	oidcIssuer.srv.Close()

	// Scope client JWT exchanges at POST /api/v1/auth/session for a long-lived session token.
	aliceJWT := oidcIssuer.sign(t, "sub-alice", "alice", "scope-client", nil)
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/auth/session", nil)
	req.Header.Set("Authorization", "Bearer "+aliceJWT)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	var sessResp struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
		Identity  struct {
			Username string   `json:"username"`
			Role     string   `json:"role"`
			Groups   []string `json:"groups"`
		} `json:"identity"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&sessResp))
	require.True(t, strings.HasPrefix(sessResp.Token, auth.SessionTokenPrefix))
	require.Equal(t, "alice", sessResp.Identity.Username)
	require.Equal(t, "admin", sessResp.Identity.Role)
	require.Equal(t, []string{"admin"}, sessResp.Identity.Groups)

	// Bob (human) exchanges token too; can read general but cannot write yet.
	bobJWT := oidcIssuer.sign(t, "sub-bob", "bob", "scope-client", nil)
	bobReq, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/auth/session", nil)
	bobReq.Header.Set("Authorization", "Bearer "+bobJWT)
	bobResp, err := http.DefaultClient.Do(bobReq)
	require.NoError(t, err)
	var bobSess struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.NewDecoder(bobResp.Body).Decode(&bobSess))
	bobResp.Body.Close()
	require.Equal(t, http.StatusCreated, bobResp.StatusCode)

	postMsg := func(tok, ch, body string) int {
		b, _ := json.Marshal(map[string]string{"body": body})
		r, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/channels/"+ch+"/messages", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(r)
		require.NoError(t, err)
		res.Body.Close()
		return res.StatusCode
	}

	require.Equal(t, http.StatusForbidden, postMsg(bobSess.Token, "general", "blocked before reload"))

	// Hot-reload policy via atomic file swap (grants write on general to group:human)
	tmpPol := filepath.Join(dir, "policy.hujson.tmp")
	require.NoError(t, os.WriteFile(tmpPol, []byte(`{
		"groups": {
			"admin": ["alice"],
			"human": ["bob"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:human"], "write": ["group:human"]}
		]
	}`), 0600))
	require.NoError(t, os.Rename(tmpPol, polFile))

	require.Eventually(t, func() bool {
		return postMsg(bobSess.Token, "general", "allowed after fsnotify hot-reload") == http.StatusCreated
	}, 3*time.Second, 50*time.Millisecond)

	// Revoke Bob's session and verify immediate 401.
	delReq, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/v1/auth/session", nil)
	delReq.Header.Set("Authorization", "Bearer "+bobSess.Token)
	delResp, err := http.DefaultClient.Do(delReq)
	require.NoError(t, err)
	delResp.Body.Close()
	require.Equal(t, http.StatusNoContent, delResp.StatusCode)

	require.Equal(t, http.StatusUnauthorized, postMsg(bobSess.Token, "general", "after revoke"))
}

func TestIntegration_MTLSAgentListenerAndNotificationStream(t *testing.T) {
	dir := t.TempDir()
	srvCA, srvCAKey, srvCAPEM := makeIntCA(t, "test-srv-ca")
	agentCA, agentCAKey, agentCAPEM := makeIntCA(t, "test-agent-ca")

	srvCert, srvKey := makeIntLeaf(t, srvCA, srvCAKey, "127.0.0.1", []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)
	srvCertFile := filepath.Join(dir, "srv.crt")
	srvKeyFile := filepath.Join(dir, "srv.key")
	agentCAFile := filepath.Join(dir, "agent-ca.crt")
	require.NoError(t, os.WriteFile(srvCertFile, srvCert, 0600))
	require.NoError(t, os.WriteFile(srvKeyFile, srvKey, 0600))
	require.NoError(t, os.WriteFile(agentCAFile, agentCAPEM, 0600))

	polFile := filepath.Join(dir, "policy.hujson")
	require.NoError(t, os.WriteFile(polFile, []byte(`{
		"groups": {
			"admin": ["alice"],
			"agent-operations": ["agent-example"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:agent-operations"], "write": ["group:agent-operations"]}
		]
	}`), 0600))

	oidcIssuer := startOIDCTestIssuer(t)
	store := openIntegrationStore(t)
	httpAddr := freeTCPAddr(t)
	mtlsAddr := freeTCPAddr(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := pkgdaemon.NewServerWithConfig(ctx, pkgdaemon.ServerConfig{
		Addr:        httpAddr,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC: &auth.OIDCConfig{
			Issuer:   oidcIssuer.issuer,
			ClientID: "sharkfin-client",
		},
		PolicyFile: polFile,
		MTLS: &auth.MTLSConfig{
			Addr:         mtlsAddr,
			CertFile:     srvCertFile,
			KeyFile:      srvKeyFile,
			ClientCAFile: agentCAFile,
			SANSuffix:    ".agents.example.com",
		},
	})
	require.NoError(t, err)
	go func() { _ = srv.Start() }()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = srv.Shutdown(sctx)
	})

	// Prepare agent mTLS client
	agentCert, agentKey := makeIntLeaf(t, agentCA, agentCAKey, "agent-example", []string{"agent-example.agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)
	pair, err := tls.X509KeyPair(agentCert, agentKey)
	require.NoError(t, err)
	srvPool := x509.NewCertPool()
	require.True(t, srvPool.AppendCertsFromPEM(srvCAPEM))
	agentClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:      srvPool,
				Certificates: []tls.Certificate{pair},
			},
		},
	}

	require.Eventually(t, func() bool {
		r, err := agentClient.Get("https://" + mtlsAddr + "/ui/health")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	}, 3*time.Second, 25*time.Millisecond)

	// Alice joins #general and subscribes to /notifications/subscribe via OIDC JWT
	aliceJWT := oidcIssuer.sign(t, "sub-alice", "alice", "sharkfin-client", nil)
	hdr := http.Header{"Authorization": {"Bearer " + aliceJWT}}
	joinReq, _ := http.NewRequest(http.MethodPost, "http://"+httpAddr+"/api/v1/channels/general/join", nil)
	joinReq.Header = hdr.Clone()
	joinResp, err := http.DefaultClient.Do(joinReq)
	require.NoError(t, err)
	joinResp.Body.Close()
	require.Less(t, joinResp.StatusCode, 300)

	conn, _, err := websocket.DefaultDialer.Dial("ws://"+httpAddr+"/notifications/subscribe", hdr)
	require.NoError(t, err)
	defer conn.Close()

	// Agent sends a message over mTLS
	msgBody, _ := json.Marshal(map[string]string{"body": "agent status ok"})
	postReq, _ := http.NewRequest(http.MethodPost, "https://"+mtlsAddr+"/api/v1/channels/general/messages", bytes.NewReader(msgBody))
	postReq.Header.Set("Content-Type", "application/json")
	postResp, err := agentClient.Do(postReq)
	require.NoError(t, err)
	postResp.Body.Close()
	require.Equal(t, http.StatusCreated, postResp.StatusCode)

	// Alice receives the notification with verified from_type: "agent"
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	// Frames are workfort.common.v1.Notification (string id, snake_case).
	var notif commonv1.Notification
	require.NoError(t, wire.Unmarshal(raw, &notif))
	notifID, err := strconv.ParseInt(notif.GetId(), 10, 64)
	require.NoError(t, err)
	require.Greater(t, notifID, int64(0))
	require.Equal(t, "agent-example", notif.GetFrom())
	require.Equal(t, "agent", notif.GetFromType())
	require.Equal(t, "general", notif.GetChannel())
	require.Equal(t, "agent status ok", notif.GetBody())
	require.Equal(t, "passive", notif.GetUrgency())

	// Once an admin marks it as a bot, the type survives later certificate
	// logins and its messages still notify, mention, and count as unread.
	require.NoError(t, store.SetUserType("agent-example", domain.IdentityTypeService))
	for _, body := range []string{"build done", "@alice please review"} {
		msgBody, _ := json.Marshal(map[string]string{"body": body})
		postResp, err := agentClient.Post("https://"+mtlsAddr+"/api/v1/channels/general/messages", "application/json", bytes.NewReader(msgBody))
		require.NoError(t, err)
		postResp.Body.Close()
		require.Equal(t, http.StatusCreated, postResp.StatusCode)

		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, raw, err := conn.ReadMessage()
		require.NoError(t, err)
		require.NoError(t, wire.Unmarshal(raw, &notif))
		require.Equal(t, "service", notif.GetFromType())
		require.Equal(t, body, notif.GetBody())
	}
	require.Equal(t, "active", notif.GetUrgency())

	ident, err := store.GetIdentityByUsername("agent-example")
	require.NoError(t, err)
	require.Equal(t, domain.IdentityTypeService, ident.Type)
	require.Equal(t, domain.RoleAgent, ident.Role)

	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	general, err := store.GetChannelByName("general")
	require.NoError(t, err)
	counts, err := store.GetUnreadCounts(alice.ID)
	require.NoError(t, err)
	found := false
	for _, c := range counts {
		if c.Channel == general.Name {
			found = true
			require.Equal(t, 3, c.UnreadCount)
			require.Equal(t, 1, c.MentionCount)
		}
	}
	require.True(t, found)
}

func TestIntegration_WatchesAndNotifyEndpointsWithPolicy(t *testing.T) {
	tmp := t.TempDir()
	polFile := filepath.Join(tmp, "policy.hujson")
	require.NoError(t, os.WriteFile(polFile, []byte(`{
		"groups": {"users": ["alice"], "ops": ["bob"]},
		"channels": [
			{"channel": "general", "read": ["group:users"], "write": ["group:users"]},
			{"channel": "dev", "read": ["group:users"], "write": ["group:users"]},
			{"channel": "ops-only", "read": ["group:ops"], "write": ["group:ops"]}
		]
	}`), 0600))

	oidcIssuer := startOIDCTestIssuer(t)
	store := openIntegrationStore(t)
	_, err := store.CreateChannel("dev", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("ops-only", false, nil, "channel")
	require.NoError(t, err)

	httpAddr := freeTCPAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := pkgdaemon.NewServerWithConfig(ctx, pkgdaemon.ServerConfig{
		Addr:        httpAddr,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC: &auth.OIDCConfig{
			Issuer:   oidcIssuer.issuer,
			ClientID: "sharkfin-client",
		},
		PolicyFile: polFile,
	})
	require.NoError(t, err)
	go func() { _ = srv.Start() }()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = srv.Shutdown(sctx)
	})

	require.Eventually(t, func() bool {
		r, err := http.Get("http://" + httpAddr + "/ui/health")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	}, 3*time.Second, 25*time.Millisecond)

	aliceJWT := oidcIssuer.sign(t, "sub-alice", "alice", "sharkfin-client", nil)
	doReq := func(method, path, body string) *http.Response {
		req, reqErr := http.NewRequest(method, "http://"+httpAddr+path, strings.NewReader(body))
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer "+aliceJWT)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		return resp
	}

	// Set dev -> mentions
	resp := doReq(http.MethodPut, "/api/v1/channels/dev/notify", `{"level":"mentions"}`)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// Invalid level -> 400
	resp = doReq(http.MethodPut, "/api/v1/channels/dev/notify", `{"level":"loud"}`)
	resp.Body.Close()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Missing channel -> 404
	resp = doReq(http.MethodPut, "/api/v1/channels/does-not-exist/notify", `{"level":"all"}`)
	resp.Body.Close()
	require.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Policy-denied channel -> 403
	resp = doReq(http.MethodPut, "/api/v1/channels/ops-only/notify", `{"level":"all"}`)
	resp.Body.Close()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	// GET /api/v1/watches lists general:all (auto-joined) and dev:mentions
	resp = doReq(http.MethodGet, "/api/v1/watches", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var watches []struct {
		Channel     string `json:"channel"`
		NotifyLevel string `json:"notify_level"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&watches))
	resp.Body.Close()
	require.Len(t, watches, 2)
	require.Equal(t, "dev", watches[0].Channel)
	require.Equal(t, "mentions", watches[0].NotifyLevel)
	require.Equal(t, "general", watches[1].Channel)
	require.Equal(t, "all", watches[1].NotifyLevel)

	// Mute dev -> omitted from default /api/v1/watches, visible with ?all=true
	resp = doReq(http.MethodPut, "/api/v1/channels/dev/notify", `{"level":"none"}`)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp = doReq(http.MethodGet, "/api/v1/watches", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	watches = nil
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&watches))
	resp.Body.Close()
	require.Len(t, watches, 1)
	require.Equal(t, "general", watches[0].Channel)

	resp = doReq(http.MethodGet, "/api/v1/watches?all=true", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	watches = nil
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&watches))
	resp.Body.Close()
	require.Len(t, watches, 2)
}

func TestIntegration_AdminSettingsEndpoints(t *testing.T) {
	tmp := t.TempDir()
	polFile := filepath.Join(tmp, "policy.hujson")
	require.NoError(t, os.WriteFile(polFile, []byte(`{
		"groups": {"admin": ["alice"], "human": ["bob"]},
		"channels": [{"channel": "general", "read": ["*"], "write": ["*"]}]
	}`), 0600))

	oidcIssuer := startOIDCTestIssuer(t)
	store := openIntegrationStore(t)
	httpAddr := freeTCPAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := pkgdaemon.NewServerWithConfig(ctx, pkgdaemon.ServerConfig{
		Addr:        httpAddr,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC: &auth.OIDCConfig{
			Issuer:   oidcIssuer.issuer,
			ClientID: "sharkfin-client",
		},
		PolicyFile: polFile,
	})
	require.NoError(t, err)
	go func() { _ = srv.Start() }()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer scancel()
		_ = srv.Shutdown(sctx)
	})

	require.Eventually(t, func() bool {
		r, err := http.Get("http://" + httpAddr + "/ui/health")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	}, 3*time.Second, 25*time.Millisecond)

	aliceJWT := oidcIssuer.sign(t, "sub-alice", "alice", "sharkfin-client", nil)
	bobJWT := oidcIssuer.sign(t, "sub-bob", "bob", "sharkfin-client", nil)

	doReq := func(jwtTok, method, path, body string) *http.Response {
		req, reqErr := http.NewRequest(method, "http://"+httpAddr+path, strings.NewReader(body))
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer "+jwtTok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		return resp
	}

	// Non-admin Bob gets 403 on GET and PUT
	r := doReq(bobJWT, http.MethodGet, "/api/v1/admin/settings", "")
	r.Body.Close()
	require.Equal(t, http.StatusForbidden, r.StatusCode)

	r = doReq(bobJWT, http.MethodPut, "/api/v1/admin/settings", `{"key":"auto_join_channels","value":"general:all"}`)
	r.Body.Close()
	require.Equal(t, http.StatusForbidden, r.StatusCode)

	// Invalid auto_join_channels -> 400
	r = doReq(aliceJWT, http.MethodPut, "/api/v1/admin/settings", `{"key":"auto_join_channels","value":"general:badlevel"}`)
	r.Body.Close()
	require.Equal(t, http.StatusBadRequest, r.StatusCode)

	// Admin Alice updates and reads auto_join_channels cleanly
	r = doReq(aliceJWT, http.MethodPut, "/api/v1/admin/settings", `{"key":"auto_join_channels","value":"general,alerts:mentions"}`)
	require.Equal(t, http.StatusOK, r.StatusCode)
	var putResp struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&putResp))
	r.Body.Close()
	require.Equal(t, "auto_join_channels", putResp.Key)
	require.Equal(t, "general:all,alerts:mentions", putResp.Value)

	r = doReq(aliceJWT, http.MethodGet, "/api/v1/admin/settings", "")
	require.Equal(t, http.StatusOK, r.StatusCode)
	var getResp struct {
		Settings map[string]string `json:"settings"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&getResp))
	r.Body.Close()
	require.Equal(t, "general:all,alerts:mentions", getResp.Settings["auto_join_channels"])
}
