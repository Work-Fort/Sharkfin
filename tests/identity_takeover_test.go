// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
)

// signInServer is a daemon with OIDC, API keys and client certificates, on the
// real auth middleware.
type signInServer struct {
	t        *testing.T
	store    domain.Store
	issuer   *oidcTestIssuer
	httpAddr string
	mtlsAddr string
	client   func(name string) *http.Client
}

// credential signs requests in. An empty token means the client certificate.
type credential struct {
	name   string
	token  string
	client *http.Client
	base   string
	tls    *tls.Config
}

// forEachBackend runs fn on SQLite and, when SHARKFIN_DB names one, Postgres.
// Postgres runs in its own schema, so it can't disturb other packages' tests.
func forEachBackend(t *testing.T, fn func(t *testing.T, s *signInServer), configure ...configureServer) {
	forEachDSN(t, func(t *testing.T, dsn string) { fn(t, startSignInServer(t, dsn, configure...)) })
}

// forEachDSN is forEachBackend for tests that start their own server.
func forEachDSN(t *testing.T, fn func(t *testing.T, dsn string)) {
	t.Run("sqlite", func(t *testing.T) {
		fn(t, filepath.Join(t.TempDir(), "sharkfin.db"))
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB not set to a postgres DSN")
		}
		fn(t, freshSchema(t, dsn))
	})
}

// freshSchema returns a DSN for an empty schema of a Postgres database, which is
// dropped after the test.
func freshSchema(t *testing.T, dsn string) string {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("signin_%d", time.Now().UnixNano())
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
		db.Close()
	})
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

// configureServer prepares the store and changes the config before the server
// starts.
type configureServer func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig)

func startSignInServer(t *testing.T, dsn string, configure ...configureServer) *signInServer {
	t.Helper()
	store, err := infra.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	// The first identity becomes admin, so make it one no test uses.
	_, err = store.UpsertIdentity("sub-owner", "owner", "Owner", "user", "user")
	require.NoError(t, err)

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, data, 0600))
		return p
	}
	ca, caKey, caPEM := makeIntCA(t, "test-ca")
	cert, key := makeIntLeaf(t, ca, caKey, "127.0.0.1", nil, []net.IP{net.ParseIP("127.0.0.1")}, x509.ExtKeyUsageServerAuth)

	httpLn, mtlsLn := listenLocal(t), listenLocal(t)
	s := &signInServer{t: t, store: store, issuer: startOIDCTestIssuer(t), httpAddr: httpLn.Addr().String(), mtlsAddr: mtlsLn.Addr().String()}
	cfg := pkgdaemon.ServerConfig{
		Addr:        s.httpAddr,
		Listener:    httpLn,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC:        &auth.OIDCConfig{Issuer: s.issuer.issuer, ClientID: "web-client", Audiences: []string{"app-client"}},
		SessionTTL:  time.Hour,
		// boss is a super admin by username.
		BootstrapSuperAdmins: auth.ParseBootstrapSuperAdmins("boss"),
		MTLS: &auth.MTLSConfig{
			Addr:         s.mtlsAddr,
			CertFile:     write("srv.crt", cert),
			KeyFile:      write("srv.key", key),
			ClientCAFile: write("ca.crt", caPEM),
		},
		MTLSListener: mtlsLn,
	}
	for _, fn := range configure {
		fn(t, store, &cfg)
	}
	srv, err := pkgdaemon.NewServerWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	startDaemon(t, srv)

	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(caPEM))
	s.client = func(name string) *http.Client {
		cert, key := makeIntLeaf(t, ca, caKey, name, nil, nil, x509.ExtKeyUsageClientAuth)
		pair, err := tls.X509KeyPair(cert, key)
		require.NoError(t, err)
		return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{pair}}}}
	}
	probe := s.client("probe")
	waitHealthy(t, probe, "http://"+s.httpAddr+"/ui/health")
	waitHealthy(t, probe, "https://"+s.mtlsAddr+"/ui/health")
	return s
}

func (s *signInServer) byToken(token string) credential {
	return credential{name: "token", token: token, client: http.DefaultClient, base: s.httpAddr}
}

func (s *signInServer) byCert(name string) credential {
	c := s.client(name)
	return credential{name: "certificate", client: c, base: s.mtlsAddr, tls: c.Transport.(*http.Transport).TLSClientConfig}
}

// byKey mints a key the way "sharkfin admin key create" does.
func (s *signInServer) byKey(name string) credential {
	s.t.Helper()
	ident, err := s.store.UpsertIdentity("key:"+name, name, name, "agent", "agent")
	require.NoError(s.t, err)
	raw, _, err := auth.NewSessionManager(s.store, time.Hour).CreateKey(ident.ID, "api_key", nil)
	require.NoError(s.t, err)
	c := s.byToken(raw)
	c.name = "key"
	return c
}

func (c credential) do(method, path, body string) (int, string, error) {
	scheme := "http"
	if c.tls != nil {
		scheme = "https"
	}
	req, err := http.NewRequest(method, scheme+"://"+c.base+path, bytes.NewReader([]byte(body)))
	if err != nil {
		return 0, "", err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

func (c credential) presence() (int, error) {
	d := websocket.Dialer{TLSClientConfig: c.tls, HandshakeTimeout: 5 * time.Second}
	scheme, hdr := "ws", http.Header{}
	if c.tls != nil {
		scheme = "wss"
	}
	if c.token != "" {
		hdr.Set("Authorization", "Bearer "+c.token)
	}
	conn, resp, err := d.Dial(scheme+"://"+c.base+"/presence", hdr)
	if resp == nil {
		return 0, err
	}
	if conn != nil {
		conn.Close()
	}
	return resp.StatusCode, nil
}

// work does what an agent runner does: presence, metadata, a message.
func (c credential) work() error {
	if code, err := c.presence(); err != nil || code != http.StatusSwitchingProtocols {
		return fmt.Errorf("%s presence: %d %v", c.name, code, err)
	}
	for _, step := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPatch, "/api/v1/me/metadata", `{"runtime":"claude"}`, http.StatusOK},
		{http.MethodPost, "/api/v1/channels/general/join", "", 0},
		{http.MethodPost, "/api/v1/channels/general/messages", `{"body":"working"}`, http.StatusCreated},
	} {
		code, body, err := c.do(step.method, step.path, step.body)
		if err != nil {
			return err
		}
		if code != step.want && (step.want != 0 || code >= 300) {
			return fmt.Errorf("%s %s: %d %s", c.name, step.path, code, body)
		}
	}
	return nil
}

func (s *signInServer) identity(name string) *domain.Identity {
	s.t.Helper()
	ident, err := s.store.GetIdentityByUsername(name)
	require.NoError(s.t, err)
	return ident
}

func (s *signInServer) requireRefused(c credential) {
	s.t.Helper()
	before, err := s.store.ListIdentities()
	require.NoError(s.t, err)

	code, err := c.presence()
	require.NoError(s.t, err)
	require.Equal(s.t, http.StatusConflict, code, "presence")
	for _, path := range []string{"/ws", "/notifications/subscribe", "/api/v1/me/metadata"} {
		code, _, err := c.do(http.MethodGet, path, "")
		require.NoError(s.t, err)
		require.Equal(s.t, http.StatusConflict, code, path)
	}
	code, body, err := c.do(http.MethodPost, "/api/v1/auth/session", "")
	require.NoError(s.t, err)
	require.Equal(s.t, http.StatusConflict, code)
	require.Equal(s.t, domain.ErrIdentityConflict.Error()+"\n", body, "the reason names nobody")

	after, err := s.store.ListIdentities()
	require.NoError(s.t, err)
	require.Equal(s.t, before, after, "a refused sign-in changes no identity")
}

func TestSignIn_RefusesTakeover(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		sign := func(sub, username string) credential {
			return s.byToken(s.issuer.sign(t, sub, username, "app-client", nil))
		}
		bot := s.byKey("bot")
		require.NoError(t, bot.work())
		_, err := s.store.UpsertIdentity("sub-boss", "boss", "Boss", "user", "user")
		require.NoError(t, err)
		require.NoError(t, s.store.SetUserRole("boss", domain.RoleSuperAdmin))
		_, err = s.store.UpsertIdentity("sub-pat", "pat", "Pat", "user", "user")
		require.NoError(t, err)

		s.requireRefused(sign("sub-new", "bot"))
		s.requireRefused(sign("sub-new", "boss"))
		s.requireRefused(sign("sub-new", "pat"))
		s.requireRefused(sign("sub-pat", "bot")) // renamed at the provider
		s.requireRefused(sign("mtls:bot", "bot"))
		s.requireRefused(sign("key:free", "free"))
		s.requireRefused(s.byCert("pat"))

		require.NoError(t, bot.work())
	})
}

func TestSignIn_AgentKeyAndCertificate(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		// Key only, and certificate only.
		require.NoError(t, s.byKey("key-only").work())
		require.NoError(t, s.byCert("cert-only").work())

		// Alternating.
		key, cert := s.byKey("both"), s.byCert("both")
		id := s.identity("both").ID
		for range 3 {
			require.NoError(t, key.work())
			require.NoError(t, cert.work())
		}
		require.Equal(t, id, s.identity("both").ID)

		// Several workers at once under one name, starting with a race to
		// create it.
		workers := []credential{s.byCert("crew"), s.byCert("crew")}
		run := func() {
			errs := make(chan error, len(workers))
			var wg sync.WaitGroup
			for _, w := range workers {
				wg.Go(func() {
					for range 4 {
						if err := w.work(); err != nil {
							errs <- err
							return
						}
					}
				})
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
		}
		run()
		id = s.identity("crew").ID
		workers = append(workers, s.byKey("crew"), s.byKey("crew"))
		run()
		require.Equal(t, id, s.identity("crew").ID)

		// A key made over the API for a principal that signed in by certificate.
		owner := s.byToken(s.issuer.sign(t, "sub-owner", "owner", "web-client", nil))
		id = s.identity("cert-only").ID
		code, body, err := owner.do(http.MethodPost, "/api/v1/api-keys", `{"name":"ci","principal":"cert-only","scopes":["super_admin"]}`)
		require.NoError(t, err)
		require.Equal(t, http.StatusForbidden, code, "an admin makes no key with super admin rights: %s", body)
		code, body, err = owner.do(http.MethodPost, "/api/v1/api-keys", `{"name":"ci","principal":"cert-only","scopes":["agent-build"]}`)
		require.NoError(t, err)
		require.Equal(t, http.StatusCreated, code, "an admin makes a key for an existing identity: %s", body)
		var made struct {
			Key string `json:"key"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &made))
		require.NoError(t, s.byToken(made.Key).work())
		require.NoError(t, s.byCert("cert-only").work())
		require.Equal(t, id, s.identity("cert-only").ID)
	})
}

func TestSignIn_PersonAcrossClients(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		swap := func(sub, username, client string) string {
			code, body, err := s.byToken(s.issuer.sign(t, sub, username, client, nil)).do(http.MethodPost, "/api/v1/auth/session", "")
			require.NoError(t, err)
			require.Equal(t, http.StatusCreated, code, body)
			var made struct {
				Token string `json:"token"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &made))
			return made.Token
		}
		for name, clients := range map[string][2]string{
			"web-first": {"web-client", "app-client"},
			"app-first": {"app-client", "web-client"},
		} {
			first := swap("sub-"+name, name, clients[0])
			id := s.identity(name).ID
			second := swap("sub-"+name, name, clients[1])
			require.Equal(t, id, s.identity(name).ID)
			for _, tok := range []string{first, second} {
				require.NoError(t, s.byToken(tok).work())
			}
		}

		// A session made before the upgrade, stored as earlier versions did.
		ident, err := s.store.CreateIdentityIfAbsent("sub-early", "early", "Early", "user", "user")
		require.NoError(t, err)
		raw := auth.SessionTokenPrefix + strings.Repeat("ab", 32)
		require.NoError(t, s.store.CreateSession(domain.Session{TokenHash: auth.HashToken(raw), IdentityID: ident.ID, AuthMethod: "oidc", ExpiresAt: time.Now().Add(time.Hour)}))
		require.NoError(t, s.byToken(raw).work())
		require.Equal(t, ident.ID, s.identity("early").ID)
	})
}
