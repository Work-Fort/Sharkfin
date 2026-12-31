// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// fakeIssuer signs tokens as an OIDC provider and as Passport, whose API key
// check accepts any key as the person kaz.
type fakeIssuer struct {
	url     string
	key     jwk.Key
	idToken atomic.Value // what the code exchange of a browser sign-in returns
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	raw, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	key, err := jwk.FromRaw(raw)
	require.NoError(t, err)
	require.NoError(t, key.Set(jwk.KeyIDKey, "kid-1"))
	require.NoError(t, key.Set(jwk.AlgorithmKey, jwa.RS256))
	private := jwk.NewSet()
	require.NoError(t, private.AddKey(key))
	public, err := jwk.PublicSetOf(private)
	require.NoError(t, err)

	f := &fakeIssuer{key: key}
	reply := func(value func() any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(value())
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/openid-configuration", reply(func() any {
		return auth.DiscoveryDoc{Issuer: f.url, AuthorizationEndpoint: f.url + "/authorize", TokenEndpoint: f.url + "/token", JWKSURI: f.url + "/v1/jwks"}
	}))
	mux.Handle("GET /v1/jwks", reply(func() any { return public }))
	mux.Handle("POST /token", reply(func() any {
		return map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": f.idToken.Load()}
	}))
	mux.Handle("POST /v1/verify-api-key", reply(func() any {
		return map[string]any{"valid": true, "key": map[string]any{
			"userId": "sub-kaz", "metadata": map[string]any{"username": "kaz", "name": "kaz", "type": "user"},
		}}
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

// token signs a token for a user; an empty kind leaves out the type claim.
func (f *fakeIssuer) token(t *testing.T, user, kind, nonce string) string {
	t.Helper()
	b := jwt.NewBuilder().Subject("sub-"+user).Issuer(f.url).Audience([]string{"sharkfin"}).
		IssuedAt(time.Now()).Expiration(time.Now().Add(time.Hour)).
		Claim("preferred_username", user).Claim("username", user).Claim("name", user)
	if kind != "" {
		b = b.Claim("type", kind)
	}
	if nonce != "" {
		b = b.Claim("nonce", nonce)
	}
	tok, err := b.Build()
	require.NoError(t, err)
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, f.key))
	require.NoError(t, err)
	return string(signed)
}

// browserSignIn signs kaz in through /auth/login and returns the session cookie's token.
func (fx *holdsFixture) browserSignIn(t *testing.T, kind string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	fx.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	fx.issuer.idToken.Store(fx.issuer.token(t, "kaz", kind, loc.Query().Get("nonce")))
	rec = httptest.NewRecorder()
	fx.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/callback?code=c&state="+url.QueryEscape(loc.Query().Get("state")), nil))
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value
		}
	}
	t.Fatal("no session cookie")
	return ""
}

// requireHoldsRefused checks that a credential can neither see, hold nor release.
func (fx *holdsFixture) requireHoldsRefused(t *testing.T, flow *fakeFlow, authorization string) {
	t.Helper()
	flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
	require.Equal(t, http.StatusForbidden, fx.doAs(authorization, http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)).Code)
	require.Equal(t, http.StatusForbidden, fx.doAs(authorization, http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1)).Code)
	require.Equal(t, http.StatusForbidden, fx.doAs(authorization, http.MethodGet, holdQuery(fx.work), "").Code)
	require.Empty(t, flow.requests(), "refused requests never reach Flow")
}

func (fx *holdsFixture) requireMayHold(t *testing.T, flow *fakeFlow, authorization string) {
	t.Helper()
	flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
	rec := fx.doAs(authorization, http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

// requireMayOnlyLook checks that a person can see a hold, but neither hold nor release.
func (fx *holdsFixture) requireMayOnlyLook(t *testing.T, flow *fakeFlow, authorization string) {
	t.Helper()
	flow.answer(http.StatusOK, `{"active":false}`)
	for path, body := range map[string]string{
		"/api/v1/agent-holds":               holdBody(fx.work),
		"/api/v1/agent-holds/hld_1/release": releaseBody(fx.work, 1),
	} {
		rec := fx.doAs(authorization, http.MethodPost, path, body)
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "sign in again")
	}
	require.Empty(t, flow.requests(), "refused requests never reach Flow")
	require.Equal(t, http.StatusOK, fx.doAs(authorization, http.MethodGet, holdQuery(fx.work), "").Code)
}

func TestAgentHoldRefusesAPIKeysAndTheirSessions(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, func(c *ServerConfig) {
		withFlow(flow)(c)
		c.PassportURL = "on"
	})
	const key = "ApiKey-v1 key-of-kaz"
	t.Run("API key", func(t *testing.T) { fx.requireHoldsRefused(t, flow, key) })
	t.Run("session from an API key", func(t *testing.T) {
		fx.requireHoldsRefused(t, flow, "Bearer "+fx.exchange(t, fx.handler, key, nil))
	})
	// Passport names no issuer, so a person may look but not act.
	t.Run("Passport token of a person", func(t *testing.T) {
		person := "Bearer " + fx.issuer.token(t, "kaz", "user", "")
		fx.requireMayOnlyLook(t, flow, person)
		fx.requireMayOnlyLook(t, flow, "Bearer "+fx.exchange(t, fx.handler, person, nil))
	})
	t.Run("Passport token without a type", func(t *testing.T) {
		fx.requireHoldsRefused(t, flow, "Bearer "+fx.issuer.token(t, "kaz", "", ""))
	})
}

func TestAgentHoldRefusesCertificatesAndTheirSessions(t *testing.T) {
	flow := newFakeFlow(t)
	ca := newTestCA(t, "step-b")
	certPEM, keyPEM := ca.issueClient(t, "cert-kaz")
	dir := t.TempDir()
	cf, kf := writePair(t, dir, certPEM, keyPEM)
	caFile := filepath.Join(dir, "ca.pem")
	require.NoError(t, os.WriteFile(caFile, ca.pem, 0o600))
	fx := newHoldsFixture(t, func(c *ServerConfig) {
		withFlow(flow)(c)
		c.MTLS = &auth.MTLSConfig{Addr: "127.0.0.1:0", CertFile: cf, KeyFile: kf, ClientCAFile: caFile}
	})
	pair, err := tls.LoadX509KeyPair(cf, kf)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf, ca.cert}}}
	mtls := fx.srv.mtlsServer.Handler

	token := fx.exchange(t, mtls, "", state)
	require.NoError(t, fx.store.SetUserRole("cert-kaz", "admin"))
	t.Run("session from a certificate", func(t *testing.T) { fx.requireHoldsRefused(t, flow, "Bearer "+token) })
	t.Run("session of a certificate stored as a person", func(t *testing.T) {
		ident, err := fx.store.GetIdentityByUsername("cert-kaz")
		require.NoError(t, err)
		_, err = fx.store.UpsertIdentity(ident.AuthID, "cert-kaz", "cert-kaz", domain.IdentityTypeUser, "admin")
		require.NoError(t, err)
		fx.requireHoldsRefused(t, flow, "Bearer "+token)
	})
	t.Run("mTLS listener", func(t *testing.T) {
		flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
		for _, call := range []struct{ method, path, body string }{
			{http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)},
			{http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1)},
			{http.MethodGet, holdQuery(fx.work), ""},
		} {
			req := httptest.NewRequest(call.method, call.path, strings.NewReader(call.body))
			req.TLS = state
			rec := httptest.NewRecorder()
			mtls.ServeHTTP(rec, req)
			require.Equal(t, http.StatusNotFound, rec.Code)
		}
		require.Empty(t, flow.requests())
	})
}

func TestAgentHoldNeedsAnAssertedPerson(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	for name, kind := range map[string]string{"no type": "", "unknown type": "robot"} {
		t.Run("token with "+name, func(t *testing.T) {
			token := "Bearer " + fx.issuer.token(t, "kaz", kind, "")
			fx.requireHoldsRefused(t, flow, token)
			fx.requireHoldsRefused(t, flow, "Bearer "+fx.exchange(t, fx.handler, token, nil))
		})
	}
	person := "Bearer " + fx.issuer.token(t, "kaz", "user", "")
	fx.requireMayHold(t, flow, person)
	fx.requireMayHold(t, flow, "Bearer "+fx.exchange(t, fx.handler, person, nil))

	// People sign in in a browser, also with providers that send no type.
	fx.requireMayHold(t, flow, "Bearer "+fx.browserSignIn(t, ""))
	fx.requireHoldsRefused(t, flow, "Bearer "+fx.browserSignIn(t, "agent"))
}

// withTesters adds an issuer whose people are kept apart by a prefix.
func withTesters(flow *fakeFlow, testers *fakeIssuer, cache string) func(*ServerConfig) {
	return func(c *ServerConfig) {
		withFlow(flow)(c)
		c.ExtraOIDC = []auth.OIDCConfig{{
			Issuer: testers.url, ClientID: "sharkfin", Hosts: []string{"testers.example"}, CacheFile: cache,
			Namespace: &auth.Namespace{PrincipalPrefix: "tester:", UsernamePrefix: "t-", GroupPrefix: "tester:"},
		}}
	}
}

// Two issuers have a person with the same subject. Flow gets the issuer and the
// raw subject of whoever asked, from a token as well as from a session cookie.
func TestAgentHoldNamesThePersonByIssuerAndSubject(t *testing.T) {
	flow, testers := newFakeFlow(t), newFakeIssuer(t)
	fx := newHoldsFixture(t, withTesters(flow, testers, filepath.Join(t.TempDir(), "testers.json")))
	flow.open = holdJSON(t, testHold("holding", 1))

	tester := "Bearer " + testers.token(t, "kaz", "user", "")
	testerSession := fx.exchange(t, fx.handler, tester, nil)
	require.NoError(t, fx.store.SetUserRole("t-kaz", "admin"))
	stored, err := fx.store.GetIdentityByUsername("t-kaz")
	require.NoError(t, err)
	require.Equal(t, "tester:sub-kaz", stored.AuthID)

	for name, tc := range map[string]struct{ header, value, issuer string }{
		"primary token":      {"Authorization", "Bearer " + fx.issuer.token(t, "kaz", "user", ""), fx.issuer.url},
		"primary session":    {"Cookie", auth.SessionCookieName + "=" + fx.tokens["kaz"], fx.issuer.url},
		"additional token":   {"Authorization", tester, testers.url},
		"additional session": {"Cookie", auth.SessionCookieName + "=" + testerSession, testers.url},
	} {
		t.Run(name, func(t *testing.T) {
			for path, body := range map[string]string{
				"/api/v1/agent-holds":               holdBody(fx.work),
				"/api/v1/agent-holds/hld_1/release": releaseBody(fx.work, 1),
			} {
				flow.answer(http.StatusOK, holdJSON(t, testHold("holding", 1)))
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req.Header.Set(tc.header, tc.value)
				rec := httptest.NewRecorder()
				fx.handler.ServeHTTP(rec, req)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				calls := flow.requests()
				var sent struct {
					Actor map[string]string `json:"actor"`
				}
				require.NoError(t, json.Unmarshal([]byte(calls[len(calls)-1].body), &sent))
				require.Equal(t, map[string]string{"actor_issuer": tc.issuer, "actor_subject": "sub-kaz"}, sent.Actor)
			}
		})
	}
}

// A session is only as good as what it was bound to when it was made.
func TestAgentHoldRefusesSessionsThatNoLongerProveThePerson(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	kaz, err := fx.store.GetIdentityByUsername("kaz")
	require.NoError(t, err)
	session := func(issuer, subject string) string {
		raw := auth.SessionTokenPrefix + rand.Text()
		require.NoError(t, fx.store.CreateSession(domain.Session{
			TokenHash: auth.HashToken(raw), IdentityID: kaz.ID, AuthMethod: "oidc", Issuer: fx.issuer.url,
			OIDCIssuer: issuer, OIDCSubject: subject, Person: true, ExpiresAt: time.Now().Add(time.Hour),
		}))
		return "Bearer " + raw
	}
	for name, bound := range map[string][2]string{
		"made before the migration": {"", ""},
		"no subject":                {fx.issuer.url, ""},
		"no issuer":                 {"", "sub-kaz"},
		"issuer no longer trusted":  {"https://removed.example", "sub-kaz"},
		"issuer with a slash":       {fx.issuer.url + "/", "sub-kaz"},
		"someone else's subject":    {fx.issuer.url, "sub-bob"},
	} {
		t.Run(name, func(t *testing.T) { fx.requireMayOnlyLook(t, flow, session(bound[0], bound[1])) })
	}

	bound := session(fx.issuer.url, "sub-kaz")
	fx.requireMayHold(t, flow, bound)
	t.Run("identity is no longer a person", func(t *testing.T) {
		_, err := fx.store.UpsertIdentity("sub-kaz", "kaz", "kaz", domain.IdentityTypeAgent, "admin")
		require.NoError(t, err)
		fx.requireHoldsRefused(t, flow, bound)
		_, err = fx.store.UpsertIdentity("sub-kaz", "kaz", "kaz", domain.IdentityTypeUser, "admin")
		require.NoError(t, err)
		fx.requireMayHold(t, flow, bound)
	})
	t.Run("deactivated", func(t *testing.T) {
		_, err := fx.store.SetIdentityDeactivated("kaz", true)
		require.NoError(t, err)
		flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
		require.Equal(t, http.StatusUnauthorized, fx.doAs(bound, http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)).Code)
		require.Empty(t, flow.requests())
	})
}

// After a restart without the additional issuer, its sessions still sign in but
// can no longer hold or release.
func TestAgentHoldRefusesSessionsOfARemovedIssuer(t *testing.T) {
	flow, testers := newFakeFlow(t), newFakeIssuer(t)
	fx := newHoldsFixture(t, withTesters(flow, testers, filepath.Join(t.TempDir(), "testers.json")))
	session := "Bearer " + fx.exchange(t, fx.handler, "Bearer "+testers.token(t, "kaz", "user", ""), nil)
	require.NoError(t, fx.store.SetUserRole("t-kaz", "admin"))
	fx.requireMayHold(t, flow, session)

	cfg := ServerConfig{
		Addr: "127.0.0.1:0", Store: fx.store, PongTimeout: 20 * time.Second, Bus: domain.NewEventBus(), Version: "test",
		OIDC: &auth.OIDCConfig{Issuer: fx.issuer.url, ClientID: "sharkfin", CacheFile: filepath.Join(t.TempDir(), "c.json")},
	}
	withFlow(flow)(&cfg)
	srv, err := NewServerWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	fx.handler = srv.httpServer.Handler
	fx.requireMayOnlyLook(t, flow, session)
}

func TestAgentHoldTargetComesFromAReadableMessage(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	makeOperator(t, fx.store, "kaz") // an admin reads every private channel
	private := fx.say(t, "secret", false, testHoldTarget)
	other := fx.say(t, "work", true, "worker:wkr_wi_2")
	plain := fx.say(t, "work", true, "")

	for name, tc := range map[string]struct {
		message int64
		want    int
	}{
		"private channel":          {private, http.StatusNotFound},
		"no such message":          {99999, http.StatusNotFound},
		"message without a target": {plain, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
			require.Equal(t, tc.want, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", holdBody(tc.message)).Code)
			require.Equal(t, tc.want, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(tc.message, 1)).Code)
			require.Equal(t, tc.want, fx.do("kaz", http.MethodGet, holdQuery(tc.message), "").Code)
			require.Empty(t, flow.requests())
		})
	}

	t.Run("forged target is ignored", func(t *testing.T) {
		theirs := testHold("accepted", 1)
		theirs.Target.Id = "wkr_wi_2"
		flow.answer(http.StatusCreated, holdJSON(t, theirs))
		rec := fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", holdBody(other)) // also names worker:wkr_wi_1
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		require.Contains(t, flow.requests()[0].body, "wkr_wi_2")
		require.NotContains(t, flow.requests()[0].body, "wkr_wi_1")
	})
	t.Run("release of another target's hold", func(t *testing.T) {
		flow.open = holdJSON(t, testHold("holding", 1)) // on wkr_wi_1
		flow.answer(http.StatusOK, holdJSON(t, testHold("released", 1)))
		require.Equal(t, http.StatusForbidden, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(other, 1)).Code)
		for _, c := range flow.requests() {
			require.Equal(t, http.MethodGet, c.method, "nothing is released")
		}
	})
}

// lockProbe fails the test when permissions are looked up while the hub is locked.
type lockProbe struct {
	domain.Store
	t   *testing.T
	hub *Hub
}

func (p lockProbe) HasPermission(username, permission string) (bool, error) {
	if !p.hub.mu.TryLock() {
		p.t.Error("permission query while the hub is locked")
	} else {
		p.hub.mu.Unlock()
	}
	return username == "kaz", nil
}

func (p lockProbe) ListChannelsByHoldTarget(string) ([]domain.Channel, error) {
	if !p.hub.mu.TryLock() {
		p.t.Error("channel query while the hub is locked")
	} else {
		p.hub.mu.Unlock()
	}
	return []domain.Channel{{ID: 1, Name: "work", Type: "channel", Public: true}}, nil
}

func TestBroadcastHoldQueriesPermissionsUnlocked(t *testing.T) {
	hub := NewHub(nil)
	client := func(username string, person bool) *WSClient {
		c := &WSClient{username: username, person: person, send: make(chan []byte, 8), hub: hub}
		hub.Register(c)
		return c
	}
	kaz, script, bob := client("kaz", true), client("kaz", false), client("bob", true)
	hub.BroadcastHold(testHold("holding", 1), lockProbe{t: t, hub: hub})
	got := func(c *WSClient) (n int) {
		for len(c.send) > 0 {
			if strings.Contains(string(<-c.send), "hold.changed") {
				n++
			}
		}
		return n
	}
	require.Equal(t, 1, got(kaz))
	require.Zero(t, got(script))
	require.Zero(t, got(bob))
}
