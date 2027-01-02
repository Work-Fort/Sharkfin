// SPDX-License-Identifier: Apache-2.0
package embed_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/backup"
	"github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/embed"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media/s3fake"
)

// issuer is an OIDC provider with its own signing key.
type issuer struct {
	url, audience string
	key           jwk.Key
	public        atomic.Value // the jwk.Set it serves
}

func newIssuer(t *testing.T, audience string) *issuer {
	t.Helper()
	i := &issuer{audience: audience}
	i.rotate(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(auth.DiscoveryDoc{Issuer: i.url, AuthorizationEndpoint: i.url + "/authorize", JWKSURI: i.url + "/jwks"})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(i.public.Load()) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	i.url = srv.URL
	return i
}

// rotate replaces the signing key.
func (i *issuer) rotate(t *testing.T) {
	t.Helper()
	raw, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	key, err := jwk.FromRaw(raw)
	require.NoError(t, err)
	// Both Forts use the same key ID, so only the key itself tells them apart.
	require.NoError(t, key.Set(jwk.KeyIDKey, "kid-1"))
	require.NoError(t, key.Set(jwk.AlgorithmKey, jwa.RS256))
	private := jwk.NewSet()
	require.NoError(t, private.AddKey(key))
	public, err := jwk.PublicSetOf(private)
	require.NoError(t, err)
	i.key = key
	i.public.Store(public)
}

func (i *issuer) token(t *testing.T, username string) string {
	t.Helper()
	return i.tokenFor(t, i.url, i.audience, username)
}

func (i *issuer) tokenFor(t *testing.T, iss, aud, username string) string {
	t.Helper()
	now := time.Now()
	tok, err := jwt.NewBuilder().Issuer(iss).Audience([]string{aud}).Subject("sub-"+username).
		IssuedAt(now).Expiration(now.Add(time.Hour)).
		Claim("preferred_username", username).Claim("name", username).Build()
	require.NoError(t, err)
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, i.key))
	require.NoError(t, err)
	return string(signed)
}

// config is a Fort where only admin may create channels.
func config(t *testing.T, i *issuer, admin string) embed.Config {
	t.Helper()
	dir := t.TempDir()
	policyFile := filepath.Join(dir, "policy.hujson")
	require.NoError(t, os.WriteFile(policyFile, []byte(`{
		"groups": {"admin": ["`+admin+`"]},
		"channels": [{"channel": "*", "read": ["*"], "write": ["*"], "manage": ["group:admin"]}]
	}`), 0o600))
	return embed.Config{
		DatabaseDSN: filepath.Join(dir, "sharkfin.db"),
		DataDir:     filepath.Join(dir, "data"),
		FortID:      "fort-" + admin,
		Version:     "v0.0.0-" + admin,
		OIDC:        &auth.OIDCConfig{Issuer: i.url, Audiences: []string{i.audience}},
		PolicyFile:  policyFile,
	}
}

func start(t *testing.T, cfg embed.Config) *embed.Module {
	t.Helper()
	mod, err := embed.Start(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = mod.Close(context.Background()) })
	return mod
}

func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func call(t *testing.T, method, target, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, string(data)
}

func requireStatus(t *testing.T, want int, method, target, token, body string) string {
	t.Helper()
	status, got := call(t, method, target, token, body)
	require.Equal(t, want, status, "%s %s: %s", method, target, got)
	return got
}

func TestEmbedStartServeAndClose(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	mod := start(t, config(t, iss, "alice"))

	require.Equal(t, "sharkfin", mod.Name())
	require.Equal(t, "/sharkfin", mod.Prefix())
	require.Nil(t, mod.MTLSHandler())
	require.Same(t, mod.Store(), mod.Server().Store())
	require.Empty(t, mod.Server().MTLSAddr())
	require.Empty(t, mod.Server().MetricsAddr())

	base := serve(t, mod.Handler())
	require.Contains(t, requireStatus(t, 200, "GET", base+"/ui/health", "", ""), `"v0.0.0-alice"`)
	requireStatus(t, 200, "GET", base+"/v1/health", "", "")
	requireStatus(t, 404, "GET", base+"/metrics", "", "")

	requireStatus(t, 401, "GET", base+"/api/v1/channels", "", "")
	alice := iss.token(t, "alice")
	requireStatus(t, 201, "POST", base+"/api/v1/channels", alice, `{"name":"embedded","public":true}`)
	require.Contains(t, requireStatus(t, 200, "GET", base+"/api/v1/channels", alice, ""), `"embedded"`)

	metrics := requireStatus(t, 200, "GET", serve(t, mod.MetricsHandler())+"/metrics", "", "")
	require.Contains(t, metrics, `sharkfin_build_info{version="v0.0.0-alice"} 1`)
	require.Contains(t, metrics, "sharkfin_database_up 1")

	ws := dialPresence(t, base, alice)

	require.NoError(t, mod.Close(t.Context()))
	require.NoError(t, mod.Close(t.Context()))
	require.NoError(t, mod.Server().Shutdown(t.Context()))
	require.Error(t, mod.Store().Ping(t.Context()), "the store is closed")

	requireEnded(t, ws) // the program goes on, so an open WebSocket must not
}

func dialPresence(t *testing.T, base, token string) *websocket.Conn {
	t.Helper()
	ws, res, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(base, "http")+"/presence",
		http.Header{"Authorization": {"Bearer " + token}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ws.Close(); _ = res.Body.Close() })
	return ws
}

// requireEnded waits for the server to end ws, well before the next ping.
func requireEnded(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	err := ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	for err == nil {
		_, _, err = ws.ReadMessage()
	}
	var timeout net.Error
	require.False(t, errors.As(err, &timeout) && timeout.Timeout(), "the WebSocket is still open: %v", err)
}

// TestEmbedCancelAndRestart ends the parent context, closes the module and
// starts it again on the same database, in the same process.
func TestEmbedCancelAndRestart(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	cfg := config(t, iss, "alice")
	alice := iss.token(t, "alice")
	other := start(t, config(t, iss, "alice")) // has its own context
	otherBase := serve(t, other.Handler())

	for round := range 3 {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		mod, err := embed.Start(ctx, cfg)
		require.NoError(t, err)
		t.Cleanup(func() { _ = mod.Close(context.Background()) })
		base := serve(t, mod.Handler())
		name := fmt.Sprintf("round-%d", round)
		requireStatus(t, 201, "POST", base+"/api/v1/channels", alice, `{"name":"`+name+`","public":true}`)
		list := requireStatus(t, 200, "GET", base+"/api/v1/channels", alice, "")
		for earlier := range round {
			require.Contains(t, list, fmt.Sprintf(`"round-%d"`, earlier), "kept from before the restart")
		}
		ws := dialPresence(t, base, alice)

		cancel()
		if round < 2 {
			// Without Close, the cancel alone stops the work and the streams.
			requireEnded(t, ws)
			require.Eventually(t, func() bool {
				_, body := call(t, "GET", base+"/v1/health", "", "")
				return strings.Contains(body, "the WebSocket hub is shut down")
			}, 5*time.Second, 10*time.Millisecond)
			// Requests can still finish: only Close releases the database.
			requireStatus(t, 200, "GET", base+"/api/v1/channels", alice, "")
			require.NoError(t, mod.Store().Ping(t.Context()))
		} // else Close meets the cancel halfway

		errs := make(chan error, 2)
		for range 2 {
			go func() { errs <- mod.Close(context.Background()) }()
		}
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)
		require.Error(t, mod.Store().Ping(t.Context()), "the store is closed")
		requireEnded(t, ws)
	}

	requireStatus(t, 200, "GET", otherBase+"/api/v1/channels", alice, "")
	require.NotContains(t, requireStatus(t, 200, "GET", otherBase+"/v1/health", "", ""), "shut down")
}

func TestEmbedTwoFortsInProcessIsolationAndWrongFortDenial(t *testing.T) {
	t.Parallel()
	type fort struct {
		iss  *issuer
		mod  *embed.Module
		base string
	}
	defaultGatherer := prometheus.DefaultGatherer
	before, err := defaultGatherer.Gather()
	require.NoError(t, err)

	issA, issB := newIssuer(t, "sharkfin-a"), newIssuer(t, "sharkfin-b")
	configs := []embed.Config{config(t, issA, "alice"), config(t, issB, "bob")}
	mods, errs := make([]*embed.Module, 2), make(chan error, 2)
	for i := range configs {
		go func() {
			var err error
			mods[i], err = embed.Start(t.Context(), configs[i])
			errs <- err
		}()
	}
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	for _, m := range mods {
		t.Cleanup(func() { _ = m.Close(context.Background()) })
	}
	a := fort{issA, mods[0], serve(t, mods[0].Handler())}
	b := fort{issB, mods[1], serve(t, mods[1].Handler())}

	// Everyone may read, but only each Fort's own admin may create channels.
	aliceA, bobA, aliceB, bobB := a.iss.token(t, "alice"), a.iss.token(t, "bob"), b.iss.token(t, "alice"), b.iss.token(t, "bob")
	requireStatus(t, 201, "POST", a.base+"/api/v1/channels", aliceA, `{"name":"only-a","public":true}`)
	requireStatus(t, 403, "POST", a.base+"/api/v1/channels", bobA, `{"name":"nope","public":true}`)
	requireStatus(t, 201, "POST", b.base+"/api/v1/channels", bobB, `{"name":"only-b","public":true}`)
	requireStatus(t, 403, "POST", b.base+"/api/v1/channels", aliceB, `{"name":"nope","public":true}`)

	// The other Fort's tokens don't work, whatever they claim.
	for name, tok := range map[string]string{
		"as issued":              aliceA,
		"with Fort B's audience": a.iss.tokenFor(t, a.iss.url, b.iss.audience, "bob"),
		"with Fort B's issuer":   a.iss.tokenFor(t, b.iss.url, b.iss.audience, "bob"),
		"B's for another app":    b.iss.tokenFor(t, b.iss.url, a.iss.audience, "bob"),
	} {
		t.Run(name, func(t *testing.T) {
			requireStatus(t, 401, "GET", b.base+"/api/v1/channels", tok, "")
			requireStatus(t, 401, "POST", b.base+"/api/v1/channels", tok, `{"name":"stolen","public":true}`)
		})
	}
	requireStatus(t, 401, "GET", a.base+"/api/v1/channels", bobB, "")

	requireStatus(t, 201, "POST", a.base+"/api/v1/channels/only-a/messages", aliceA, `{"body":"secret of A"}`)
	require.Contains(t, requireStatus(t, 200, "GET", a.base+"/api/v1/channels/only-a/messages", aliceA, ""), "secret of A")
	requireStatus(t, 404, "GET", b.base+"/api/v1/channels/only-a/messages", bobB, "")
	listA := requireStatus(t, 200, "GET", a.base+"/api/v1/channels", bobA, "")
	require.Contains(t, listA, `"only-a"`)
	require.NotContains(t, listA, `"only-b"`)
	listB := requireStatus(t, 200, "GET", b.base+"/api/v1/channels", aliceB, "")
	require.Contains(t, listB, `"only-b"`)
	require.NotContains(t, listB, `"only-a"`)

	metricsA := requireStatus(t, 200, "GET", serve(t, a.mod.MetricsHandler()), "", "")
	metricsB := requireStatus(t, 200, "GET", serve(t, b.mod.MetricsHandler()), "", "")
	require.Contains(t, metricsA, `sharkfin_messages_total{transport="rest"} 1`)
	require.Contains(t, metricsB, `sharkfin_messages_total{transport="rest"} 0`)
	after, err := defaultGatherer.Gather()
	require.NoError(t, err)
	require.Len(t, after, len(before), "nothing is added to the process-wide metrics")
	for _, family := range after {
		require.NotContains(t, family.GetName(), "sharkfin")
	}

	// Stopping one leaves the other running.
	require.NoError(t, a.mod.Close(t.Context()))
	requireStatus(t, 200, "GET", b.base+"/api/v1/channels", bobB, "")
}

func TestEmbedPortableExportIntoStandaloneStore(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	mod := start(t, config(t, iss, "alice"))
	base := serve(t, mod.Handler())
	alice, bob := iss.token(t, "alice"), iss.token(t, "bob")
	requireStatus(t, 200, "GET", base+"/api/v1/channels", bob, "") // signs bob in
	requireStatus(t, 201, "POST", base+"/api/v1/channels", alice, `{"name":"portable","public":false,"members":["bob"]}`)
	requireStatus(t, 201, "POST", base+"/api/v1/channels/portable/messages", alice, `{"body":"first @bob"}`)
	requireStatus(t, 201, "POST", base+"/api/v1/channels/portable/messages", bob, `{"body":"second"}`)
	require.NoError(t, mod.Store().CreateRole("moderator"))
	require.NoError(t, mod.Store().GrantPermission("moderator", "send_message"))
	require.NoError(t, mod.Store().SetUserRole("bob", "moderator"))

	exported, err := backup.ExportData(mod.Store())
	require.NoError(t, err)
	data, err := json.Marshal(exported) // as in an archive
	require.NoError(t, err)
	var read backup.Backup
	require.NoError(t, json.Unmarshal(data, &read))

	opened, err := infra.Open(filepath.Join(t.TempDir(), "standalone.db"))
	require.NoError(t, err)
	defer opened.Close()
	standalone := opened.(domain.BackupStore)
	require.NoError(t, backup.ImportData(standalone, &read, true))

	ch, err := standalone.GetChannelByName("portable")
	require.NoError(t, err)
	require.False(t, ch.Public)
	again, err := backup.ExportData(standalone)
	require.NoError(t, err)
	require.ElementsMatch(t, exported.Users, again.Users)
	require.ElementsMatch(t, exported.Roles, again.Roles)
	require.ElementsMatch(t, exported.RolePermissions["moderator"], again.RolePermissions["moderator"])
	require.ElementsMatch(t, []string{"alice", "bob"}, again.ChannelMembers["portable"])
	require.Len(t, again.Messages, 2)
	for i, want := range exported.Messages {
		got := again.Messages[i]
		require.Equal(t, want.Body, got.Body)
		require.Equal(t, want.From, got.From)
		require.Equal(t, want.Channel, got.Channel)
		require.Equal(t, want.Mentions, got.Mentions)
		require.True(t, want.CreatedAt.Equal(got.CreatedAt))
	}
}

func TestEmbedPostgresLeastPrivilegeRole(t *testing.T) {
	t.Parallel()
	dsn := os.Getenv("SHARKFIN_DB")
	if !strings.HasPrefix(dsn, "postgres") {
		t.Skip("SHARKFIN_DB is not a Postgres DSN")
	}
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	exec := func(db *sql.DB, query string) {
		t.Helper()
		_, err := db.Exec(query)
		require.NoError(t, err)
	}
	withUser := func(user, database, schema string) string {
		u, err := url.Parse(dsn)
		require.NoError(t, err)
		u.User = url.UserPassword(user, "scratch")
		u.Path = "/" + database
		if schema != "" {
			q := u.Query()
			q.Set("search_path", schema)
			u.RawQuery = q.Encode()
		}
		return u.String()
	}
	current, err := url.Parse(dsn)
	require.NoError(t, err)
	shared := strings.TrimPrefix(current.Path, "/")
	suffix := time.Now().UnixNano()

	for name, setup := range map[string]func(t *testing.T, role string) string{
		"own database": func(t *testing.T, role string) string {
			exec(admin, "CREATE DATABASE "+role+" OWNER "+role)
			t.Cleanup(func() { exec(admin, "DROP DATABASE "+role+" WITH (FORCE)") })
			return withUser(role, role, "")
		},
		"own schema": func(t *testing.T, role string) string {
			exec(admin, "CREATE SCHEMA "+role+" AUTHORIZATION "+role)
			t.Cleanup(func() { exec(admin, "DROP SCHEMA "+role+" CASCADE") })
			return withUser(role, shared, role)
		},
	} {
		t.Run("postgres/"+name, func(t *testing.T) {
			t.Parallel()
			role := fmt.Sprintf("embed_%s_%d", strings.TrimPrefix(name, "own "), suffix)
			exec(admin, "CREATE ROLE "+role+" LOGIN PASSWORD 'scratch' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION NOINHERIT")
			t.Cleanup(func() { exec(admin, "DROP ROLE "+role) })

			iss := newIssuer(t, "sharkfin")
			cfg := config(t, iss, "alice")
			cfg.DatabaseDSN = setup(t, role)
			for range 2 { // the second start finds the migrated database
				mod, err := embed.Start(t.Context(), cfg)
				require.NoError(t, err)
				t.Cleanup(func() { _ = mod.Close(context.Background()) }) // before the role is dropped
				base := serve(t, mod.Handler())
				alice := iss.token(t, "alice")
				if status, body := call(t, "POST", base+"/api/v1/channels", alice, `{"name":"least","public":true}`); status != 201 {
					require.Equal(t, 409, status, body)
				}
				requireStatus(t, 201, "POST", base+"/api/v1/channels/least/messages", alice, `{"body":"hello"}`)
				require.Contains(t, requireStatus(t, 200, "GET", base+"/api/v1/channels/least/messages", alice, ""), "hello")
				require.NoError(t, mod.Close(t.Context()))
			}
		})
	}
}

// TestEmbedMTLSHandler uses a TLS listener of the program, not of the module.
func TestEmbedMTLSHandler(t *testing.T) {
	t.Parallel()
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	template := func(serial int64, name string) *x509.Certificate {
		return &x509.Certificate{
			SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
	}
	caTemplate := template(1, "ca")
	caTemplate.IsCA, caTemplate.BasicConstraintsValid, caTemplate.KeyUsage = true, true, x509.KeyUsageCertSign
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	ca, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)
	leaf := template(2, "ignored")
	leaf.DNSNames = []string{"helper.agents.example.com"}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &caKey.PublicKey, caKey)
	require.NoError(t, err)

	cfg := config(t, newIssuer(t, "sharkfin"), "helper")
	cfg.OIDC = nil // certificates alone are enough
	cfg.MTLS = &auth.MTLSConfig{SANSuffix: ".agents.example.com"}
	mod := start(t, cfg)

	srv := httptest.NewUnstartedServer(mod.MTLSHandler())
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	srv.TLS = &tls.Config{ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: pool}
	srv.StartTLS()
	defer srv.Close()
	get := func(certs ...tls.Certificate) int {
		transport := srv.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.Certificates = certs
		defer transport.CloseIdleConnections()
		res, err := (&http.Client{Transport: transport}).Get(srv.URL + "/api/v1/channels")
		require.NoError(t, err)
		defer res.Body.Close()
		return res.StatusCode
	}
	require.Equal(t, 401, get())
	require.Equal(t, 200, get(tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: caKey}))
	_, err = mod.Store().GetIdentityByUsername("helper")
	require.NoError(t, err)
}

func TestEmbedLocalMode(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	dir := t.TempDir()
	seed := filepath.Join(dir, "seed.json")
	require.NoError(t, os.WriteFile(seed, []byte(`{"schema":"workfort.local-seed/v1","service":"sharkfin",
		"oidc":{"issuer":"`+iss.url+`","jwks_url":"`+iss.url+`/jwks","audience":"sharkfin"},
		"human":{"sub":"sub-alice","username":"alice","display_name":"Alice","role":"super_admin"},
		"worker_policy":{"principal_prefix":"local-worker-","role":"local-worker"}}`), 0o600))
	cfg := embed.Config{DatabaseDSN: filepath.Join(dir, "s.db"), LocalMode: true, SeedFile: seed}
	for range 2 {
		mod := start(t, cfg)
		base := serve(t, mod.Handler())
		requireStatus(t, 200, "GET", base+"/api/v1/admin/policy", iss.token(t, "alice"), "")
		requireStatus(t, 401, "GET", base+"/api/v1/channels", "", "")
		require.NoError(t, mod.Close(t.Context()))
		require.NoError(t, os.RemoveAll(seed)) // only the first start needs it
	}
}

func TestEmbedEmbeddedUI(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	cfg := config(t, iss, "alice")
	cfg.EmbeddedUI = fstest.MapFS{"dist/index.html": {Data: []byte("<title>embedded</title>")}}
	require.Contains(t, requireStatus(t, 200, "GET", serve(t, start(t, cfg).Handler())+"/", "", ""), "embedded")

	cfg = config(t, iss, "alice")
	cfg.EmbeddedUI = fstest.MapFS{} // built without a UI
	requireStatus(t, 200, "GET", serve(t, start(t, cfg).Handler())+"/ui/health", "", "")
}

// noQuota is a media.UploadQuota without a limit that keeps what it was asked.
type noQuota struct{ reserved *atomic.Int64 }

func (q noQuota) Reserve(_ context.Context, _ string, size int64) error {
	q.reserved.Add(size)
	return nil
}
func (noQuota) Commit(context.Context, string) error  { return nil }
func (noQuota) Release(context.Context, string) error { return nil }

// A Fort without a disk: files go to the object store, and its quota hook is asked.
func TestEmbedDirectUploads(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	cfg := config(t, iss, "alice")
	cfg.Media = &daemon.MediaConfig{Store: s3fake.New(t).Store, DirectOnly: true}
	quota := noQuota{new(atomic.Int64)}
	cfg.UploadQuota = quota
	base := serve(t, start(t, cfg).Handler())
	alice := iss.token(t, "alice")
	requireStatus(t, 201, "POST", base+"/api/v1/channels", alice, `{"name":"files","public":true}`)
	require.Contains(t, requireStatus(t, 200, "GET", base+"/api/v1/media/config", alice, ""), `"direct_upload":true`)
	requireStatus(t, 201, "POST", base+"/api/v1/channels/files/attachments/direct-uploads", alice, `{"filename":"a","size_bytes":5}`)
	require.EqualValues(t, 5, quota.reserved.Load())
}

func TestEmbedRefusesBadConfig(t *testing.T) {
	t.Parallel()
	iss := newIssuer(t, "sharkfin")
	for name, tc := range map[string]struct {
		change func(*embed.Config)
		want   string
	}{
		"no database":       {func(c *embed.Config) { c.DatabaseDSN = " " }, "DatabaseDSN is required"},
		"no sign-in":        {func(c *embed.Config) { c.OIDC = nil }, "authentication provider"},
		"OIDC no issuer":    {func(c *embed.Config) { c.OIDC = &auth.OIDCConfig{} }, "no issuer"},
		"required policy":   {func(c *embed.Config) { c.PolicyFile, c.RequirePolicy = "", true }, "no policy is loaded"},
		"bad policy":        {func(c *embed.Config) { c.PolicyFile = "/nonexistent/policy" }, "policy"},
		"local and policy":  {func(c *embed.Config) { c.LocalMode = true }, "PolicyFile"},
		"seed, not local":   {func(c *embed.Config) { c.SeedFile = "seed.json" }, "LocalMode"},
		"public URL":        {func(c *embed.Config) { c.PublicURL = "chat.example.com" }, "PublicURL"},
		"media, no store":   {func(c *embed.Config) { c.DataDir, c.Media = "", &daemon.MediaConfig{} }, "Media needs"},
		"quota, no direct":  {func(c *embed.Config) { c.UploadQuota = noQuota{} }, "Quota needs DirectOnly"},
		"direct to disk":    {func(c *embed.Config) { c.Media = &daemon.MediaConfig{DirectOnly: true} }, "DirectOnly needs"},
		"relay origin":      {func(c *embed.Config) { c.Push = &daemon.PushConfig{RelayOrigin: "http://push.example.com"} }, "RelayOrigin"},
		"stateless, SQLite": {func(c *embed.Config) { c.Stateless, c.DataDir = true, "" }, "Stateless needs"},
		"stateless, data":   {func(c *embed.Config) { c.Stateless, c.DatabaseDSN = true, "postgres://db.invalid/x" }, "DataDir"},
		"stateless, cache": {func(c *embed.Config) {
			c.Stateless, c.DatabaseDSN, c.DataDir, c.OIDC.CacheFile = true, "postgres://db.invalid/x", "", "/keys.json"
		}, "CacheFile"},
		"UI without dist": {func(c *embed.Config) { c.EmbeddedUI = fstest.MapFS{"index.html": {}} }, "EmbeddedUI"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := config(t, iss, "alice")
			tc.change(&cfg)
			mod, err := embed.Start(t.Context(), cfg)
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, mod)
		})
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := embed.Start(ctx, config(t, iss, "alice"))
	require.ErrorIs(t, err, context.Canceled)
}

// TestEmbedTouchesNoProcessWideState looks for uses of it in all code of this
// module that embed can reach. pkg/ports_test.go checks the imports.
func TestEmbedTouchesNoProcessWideState(t *testing.T) {
	t.Parallel()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f",
		`{{if .Module}}{{if .Module.Main}}{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}{{end}}`, ".").Output()
	require.NoError(t, err)
	files := strings.Fields(string(out))
	require.Greater(t, len(files), 50)
	forbidden := map[string]bool{
		"os.Exit": true, "os.Setenv": true, "signal.Notify": true,
		"log.Fatal": true, "log.Fatalf": true, "log.SetDefault": true, "log.SetOutput": true, "log.SetLevel": true, "slog.SetDefault": true,
		"flag.CommandLine": true, "flag.Parse": true,
		"http.DefaultServeMux": true, "http.Handle": true, "http.HandleFunc": true, "http.ListenAndServe": true,
		"prometheus.DefaultRegisterer": true, "prometheus.MustRegister": true, "prometheus.Register": true,
		"goose.SetBaseFS": true, "goose.SetDialect": true, "goose.AddMigration": true,
	}
	fset := token.NewFileSet()
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && forbidden[pkg.Name+"."+sel.Sel.Name] {
					t.Errorf("%s uses %s.%s", fset.Position(sel.Pos()), pkg.Name, sel.Sel.Name)
				}
			}
			return true
		})
	}
}
