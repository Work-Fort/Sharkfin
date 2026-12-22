// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
)

const (
	internalHost = "chat.internal.example"
	testerHost   = "testers.example"
)

// testIdP is an identity provider that signs its one browser user in at once.
type testIdP struct {
	*httptest.Server
	key    jwk.Key
	client string
	user   map[string]any

	mu     sync.Mutex
	nonces map[string]string
}

func startTestIdP(t *testing.T, client string, user map[string]any) *testIdP {
	t.Helper()
	raw, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	key, err := jwk.FromRaw(raw)
	require.NoError(t, err)
	// Every provider uses the same key ID, so only the keys tell them apart.
	require.NoError(t, key.Set(jwk.KeyIDKey, "kid"))
	require.NoError(t, key.Set(jwk.AlgorithmKey, jwa.RS256))
	pub, err := key.PublicKey()
	require.NoError(t, err)
	set := jwk.NewSet()
	require.NoError(t, set.AddKey(pub))

	p := &testIdP{key: key, client: client, user: user, nonces: map[string]string{}}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, auth.DiscoveryDoc{
			Issuer: p.URL, AuthorizationEndpoint: p.URL + "/authorize", TokenEndpoint: p.URL + "/token",
			JWKSURI: p.URL + "/jwks", EndSessionEndpoint: p.URL + "/end-session",
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) { reply(w, set) })
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != p.client {
			http.Error(w, "unknown client", http.StatusBadRequest)
			return
		}
		code := rand.Text()
		p.mu.Lock()
		p.nonces[code] = q.Get("nonce")
		p.mu.Unlock()
		back := url.Values{"code": {code}, "state": {q.Get("state")}}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		nonce, ok := p.nonces[r.FormValue("code")]
		p.mu.Unlock()
		if !ok {
			http.Error(w, "unknown code", http.StatusBadRequest)
			return
		}
		claims := map[string]any{"nonce": nonce}
		for k, v := range p.user {
			claims[k] = v
		}
		reply(w, map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": p.sign(claims)})
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

// sign issues a token; claims may override any default, even the issuer.
func (p *testIdP) sign(claims map[string]any) string {
	b := jwt.NewBuilder().Issuer(p.URL).Audience([]string{p.client}).
		IssuedAt(time.Now()).Expiration(time.Now().Add(time.Hour))
	for k, v := range claims {
		b = b.Claim(k, v)
	}
	tok, err := b.Build()
	if err != nil {
		panic(err)
	}
	raw, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, p.key))
	if err != nil {
		panic(err)
	}
	return string(raw)
}

type twoIssuerServer struct {
	t                 *testing.T
	store             domain.Store
	addr              string
	internal, testers *testIdP
}

const twoIssuerPolicy = `{
	"groups": {"admin": ["kazw"], "human": ["kazw"]},
	"channels": [{"channel": "secret", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]}],
}`

func startTwoIssuerServer(t *testing.T, dsn, policyJSON string, configure ...configureServer) *twoIssuerServer {
	t.Helper()
	store, err := infra.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	if policyJSON != "" {
		_, err = store.SavePolicyRevision(policyJSON, "test", "")
		require.NoError(t, err)
	}
	same := map[string]any{"sub": "sub-1", "preferred_username": "kazw"}
	s := &twoIssuerServer{
		t: t, store: store, addr: freeTCPAddr(t),
		internal: startTestIdP(t, "internal-client", same),
		testers:  startTestIdP(t, "tester-client", same),
	}
	cfg := pkgdaemon.ServerConfig{
		Addr: s.addr, Store: store, PongTimeout: 20 * time.Second, Bus: domain.NewEventBus(), Version: "test",
		SessionTTL: time.Hour,
		OIDC:       &auth.OIDCConfig{Issuer: s.internal.URL, ClientID: s.internal.client},
		ExtraOIDC: []auth.OIDCConfig{{
			Issuer: s.testers.URL, ClientID: s.testers.client, Hosts: []string{testerHost},
			Namespace: &auth.Namespace{PrincipalPrefix: "tester:", UsernamePrefix: "t-", GroupPrefix: "tester:"},
		}},
	}
	for _, fn := range configure {
		fn(t, store, &cfg)
	}
	srv, err := pkgdaemon.NewServerWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	go func() { _ = srv.Start() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	require.Eventually(t, func() bool {
		resp, err := http.Get("http://" + s.addr + "/ui/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true
	}, 5*time.Second, 25*time.Millisecond)
	return s
}

func (s *twoIssuerServer) as(token string) credential {
	return credential{token: token, client: http.DefaultClient, base: s.addr}
}

type sessionInfo struct {
	Token    string `json:"token"`
	Identity struct {
		ID       string   `json:"id"`
		Username string   `json:"username"`
		Type     string   `json:"type"`
		Role     string   `json:"role"`
		Groups   []string `json:"groups"`
	} `json:"identity"`
}

func (s *twoIssuerServer) session(method, token string, want int) sessionInfo {
	s.t.Helper()
	code, body, err := s.as(token).do(method, "/api/v1/auth/session", "")
	require.NoError(s.t, err)
	require.Equal(s.t, want, code, body)
	var info sessionInfo
	require.NoError(s.t, json.Unmarshal([]byte(body), &info))
	return info
}

// visit is one browser request to Sharkfin on host, without following
// redirects.
func (s *twoIssuerServer) visit(host, pathAndQuery, session string) *http.Response {
	s.t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+s.addr+pathAndQuery, nil)
	require.NoError(s.t, err)
	req.Host = host
	if session != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: session})
	}
	return s.get(req)
}

func (s *twoIssuerServer) get(req *http.Request) *http.Response {
	s.t.Helper()
	c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	require.NoError(s.t, err)
	resp.Body.Close()
	return resp
}

func (s *twoIssuerServer) location(resp *http.Response) *url.URL {
	s.t.Helper()
	require.Equal(s.t, http.StatusFound, resp.StatusCode)
	u, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(s.t, err)
	return u
}

// browserSignIn follows the whole sign-in on host and returns the session.
func (s *twoIssuerServer) browserSignIn(host string, idp *testIdP) string {
	s.t.Helper()
	authorize := s.location(s.visit(host, "/auth/login", ""))
	require.Equal(s.t, idp.URL, authorize.Scheme+"://"+authorize.Host, "identity provider for "+host)
	require.Equal(s.t, "http://"+host+"/auth/callback", authorize.Query().Get("redirect_uri"))

	req, err := http.NewRequest(http.MethodGet, authorize.String(), nil)
	require.NoError(s.t, err)
	callback := s.location(s.get(req))
	require.Equal(s.t, host, callback.Host)

	done := s.visit(host, callback.RequestURI(), "")
	require.Equal(s.t, http.StatusFound, done.StatusCode)
	for _, c := range done.Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value
		}
	}
	s.t.Fatal("no session cookie")
	return ""
}

func TestTesterIssuerIsKeptApart(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, twoIssuerPolicy)
		claims := map[string]any{
			"sub": "sub-1", "preferred_username": "kazw", "type": "agent",
			"groups": []string{"admin", "super_admin", "human"},
		}
		tester := s.testers.sign(claims)

		// The primary issuer keeps deciding name, type and groups.
		internal := s.session(http.MethodGet, s.internal.sign(claims), http.StatusOK)
		require.Equal(t, "kazw", internal.Identity.Username)
		require.Equal(t, "agent", internal.Identity.Type)
		require.Equal(t, "super_admin", internal.Identity.Role)

		got := s.session(http.MethodGet, tester, http.StatusOK)
		require.Equal(t, "t-kazw", got.Identity.Username)
		require.Equal(t, "user", got.Identity.Type)
		require.Equal(t, "user", got.Identity.Role)
		require.Equal(t, []string{"tester:admin", "tester:human", "tester:super_admin"}, got.Identity.Groups)
		require.NotEqual(t, internal.Identity.ID, got.Identity.ID, "same sub, two identities")

		for name, subject := range map[string]string{"kazw": "sub-1", "t-kazw": "tester:sub-1"} {
			ident, err := s.store.GetIdentityByUsername(name)
			require.NoError(t, err)
			require.Equal(t, subject, ident.AuthID)
		}

		// The server created "secret", which the policy names.
		_, err := s.store.CreateChannel("open", true, nil, "channel")
		require.NoError(t, err)
		// The internal admin gets in, so a refusal below is about the tester.
		code, body, err := s.as(s.internal.sign(claims)).do(http.MethodPost, "/api/v1/channels/secret/join", "")
		require.NoError(t, err)
		require.Less(t, code, 300, body)
		code, body, err = s.as(s.internal.sign(claims)).do(http.MethodPost, "/api/v1/channels/secret/messages", `{"body":"hi"}`)
		require.NoError(t, err)
		require.Equal(t, http.StatusCreated, code, body)
		exchanged := s.session(http.MethodPost, tester, http.StatusCreated).Token
		for _, token := range []string{tester, exchanged} {
			for _, channel := range []string{"secret", "open"} {
				code, body, err := s.as(token).do(http.MethodPost, "/api/v1/channels/"+channel+"/messages", `{"body":"hi"}`)
				require.NoError(t, err)
				require.Equal(t, http.StatusForbidden, code, body)
			}
			code, body, err := s.as(token).do(http.MethodGet, "/api/v1/api-keys", "")
			require.NoError(t, err)
			require.Equal(t, http.StatusForbidden, code, body)
		}

		// Testers can't sign tokens for the internal issuer.
		claims["iss"], claims["aud"] = s.internal.URL, s.internal.client
		code, _, err = s.as(s.testers.sign(claims)).do(http.MethodGet, "/api/v1/auth/session", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusUnauthorized, code)
	})
}

func TestFirstTesterIsNotMadeAdmin(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, "")
		all, err := s.store.ListIdentities()
		require.NoError(t, err)
		require.Empty(t, all)
		got := s.session(http.MethodGet, s.testers.sign(s.testers.user), http.StatusOK)
		require.Equal(t, "user", got.Identity.Role)
	})
}

func TestBrowserSignInByHost(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, "")
		_, err := s.store.UpsertIdentity("sub-owner", "owner", "Owner", "user", "user")
		require.NoError(t, err)

		for _, tc := range []struct {
			host, otherHost, username string
			idp                       *testIdP
		}{
			{internalHost, testerHost, "kazw", s.internal},
			{testerHost, internalHost, "t-kazw", s.testers},
			{testerHost + ":8443", internalHost, "t-kazw", s.testers},
		} {
			cookie := s.browserSignIn(tc.host, tc.idp)
			require.Equal(t, tc.username, s.session(http.MethodGet, cookie, http.StatusOK).Identity.Username)
			bearer := s.session(http.MethodPost, tc.idp.sign(tc.idp.user), http.StatusCreated).Token

			// The session decides where logout goes, whichever host it is on.
			for host, session := range map[string]string{tc.host: cookie, tc.otherHost: bearer} {
				end := s.location(s.visit(host, "/auth/logout", session))
				require.Equal(t, tc.idp.URL+"/end-session", end.Scheme+"://"+end.Host+end.Path)
				require.Equal(t, tc.idp.client, end.Query().Get("client_id"))
				require.Equal(t, "http://"+host+"/auth/logout/callback", end.Query().Get("post_logout_redirect_uri"))
				code, _, err := s.as(session).do(http.MethodGet, "/api/v1/auth/session", "")
				require.NoError(t, err)
				require.Equal(t, http.StatusUnauthorized, code)
			}
			// Without a session, the host decides.
			end := s.location(s.visit(tc.host, "/auth/logout", ""))
			require.Equal(t, tc.idp.URL, end.Scheme+"://"+end.Host)
		}
	})
}
