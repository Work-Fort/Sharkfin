// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type mockOIDCServer struct {
	srv     *httptest.Server
	privJWK jwk.Key
	issuer  string
}

func newMockOIDCServer(t *testing.T) *mockOIDCServer {
	t.Helper()
	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	privJWK, err := jwk.FromRaw(rawKey)
	require.NoError(t, err)
	require.NoError(t, privJWK.Set(jwk.KeyIDKey, "kid-1"))
	require.NoError(t, privJWK.Set(jwk.AlgorithmKey, jwa.RS256))

	privSet := jwk.NewSet()
	require.NoError(t, privSet.AddKey(privJWK))
	pubSet, err := jwk.PublicSetOf(privSet)
	require.NoError(t, err)
	jwksBytes, err := json.Marshal(pubSet)
	require.NoError(t, err)

	m := &mockOIDCServer{privJWK: privJWK}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(DiscoveryDoc{
			Issuer:                m.issuer,
			AuthorizationEndpoint: m.issuer + "/authorize",
			TokenEndpoint:         m.issuer + "/token",
			JWKSURI:               m.issuer + "/jwks",
			EndSessionEndpoint:    m.issuer + "/end-session",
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

func (m *mockOIDCServer) sign(t *testing.T, sub, username, aud, nonce string, groups []string) string {
	t.Helper()
	now := time.Now()
	b := jwt.NewBuilder().
		Subject(sub).
		Issuer(m.issuer).
		Audience([]string{aud}).
		IssuedAt(now).
		Expiration(now.Add(1*time.Hour)).
		Claim("preferred_username", username).
		Claim("name", username).
		Claim("groups", groups)
	if nonce != "" {
		b = b.Claim("nonce", nonce)
	}
	tok, err := b.Build()
	require.NoError(t, err)
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, m.privJWK))
	require.NoError(t, err)
	return string(signed)
}

func TestOIDCDiskCacheResilienceAndAudiences(t *testing.T) {
	mock := newMockOIDCServer(t)
	cacheFile := filepath.Join(t.TempDir(), "oidc-cache.json")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p1, err := NewOIDCProvider(ctx, OIDCConfig{
		Issuer:    mock.issuer,
		ClientID:  "client-sharkfin",
		Audiences: []string{"client-scope"},
		CacheFile: cacheFile,
	})
	require.NoError(t, err)

	// Valid for Sharkfin client audience and Scope client audience
	tok1 := mock.sign(t, "sub-1", "alice", "client-sharkfin", "", []string{"admin"})
	id1, err := p1.Validate(ctx, tok1)
	require.NoError(t, err)
	require.Equal(t, "alice", id1.Username)
	require.Equal(t, []string{"admin"}, id1.Groups)

	tok2 := mock.sign(t, "sub-1", "alice", "client-scope", "", nil)
	_, err = p1.Validate(ctx, tok2)
	require.NoError(t, err)

	// Wrong audience rejected
	tokBadAud := mock.sign(t, "sub-1", "alice", "other-app", "", nil)
	_, err = p1.Validate(ctx, tokBadAud)
	require.Error(t, err)

	p1.Close()

	// Stop the mock OIDC server completely — a new provider must start and
	// validate tokens from the disk cache even while the IdP is unreachable.
	mock.srv.Close()

	p2, err := NewOIDCProvider(ctx, OIDCConfig{
		Issuer:    mock.issuer,
		ClientID:  "client-sharkfin",
		Audiences: []string{"client-scope"},
		CacheFile: cacheFile,
	})
	require.NoError(t, err)
	defer p2.Close()

	idOffline, err := p2.Validate(ctx, tok1)
	require.NoError(t, err)
	require.Equal(t, "alice", idOffline.Username)
}

func TestOIDCWebPKCEFlow(t *testing.T) {
	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privJWK, err := jwk.FromRaw(rawKey)
	require.NoError(t, err)
	require.NoError(t, privJWK.Set(jwk.KeyIDKey, "kid-1"))
	require.NoError(t, privJWK.Set(jwk.AlgorithmKey, jwa.RS256))
	privSet := jwk.NewSet()
	require.NoError(t, privSet.AddKey(privJWK))
	pubSet, err := jwk.PublicSetOf(privSet)
	require.NoError(t, err)
	jwksBytes, err := json.Marshal(pubSet)
	require.NoError(t, err)

	var issuer string
	var expectedNonce string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(DiscoveryDoc{
			Issuer:                issuer,
			AuthorizationEndpoint: issuer + "/authorize",
			TokenEndpoint:         issuer + "/token",
			JWKSURI:               issuer + "/jwks",
			EndSessionEndpoint:    issuer + "/end-session",
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jwksBytes)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		user, pass, ok := r.BasicAuth()
		require.True(t, ok)
		require.Equal(t, "client-sharkfin", user)
		require.Equal(t, "top-secret", pass)
		require.NoError(t, r.ParseForm())
		require.NotEmpty(t, r.Form.Get("code_verifier"))

		now := time.Now()
		tok, err := jwt.NewBuilder().
			Subject("sub-alice").
			Issuer(issuer).
			Audience([]string{"client-sharkfin"}).
			IssuedAt(now).
			Expiration(now.Add(1*time.Hour)).
			Claim("preferred_username", "alice").
			Claim("nonce", expectedNonce).
			Build()
		require.NoError(t, err)
		signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, privJWK))
		require.NoError(t, err)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "mock-access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
			"id_token":     string(signed),
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	issuer = srv.URL

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p, err := NewOIDCProvider(ctx, OIDCConfig{
		Issuer:       issuer,
		ClientID:     "client-sharkfin",
		ClientSecret: "top-secret",
	})
	require.NoError(t, err)
	defer p.Close()

	store := openAuthTestStore(t)
	sessions := NewSessionManager(store, 24*time.Hour)

	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{"groups":{"admin":["alice"]},"channels":[{"channel":"*","read":["group:admin"]}]}`), 0600))
	rel, err := policy.NewReloader(ctx, polPath, time.Hour)
	require.NoError(t, err)
	defer rel.Close()

	// Step 1: Login redirect
	req := httptest.NewRequest(http.MethodGet, "http://chat.example.com/auth/login", nil)
	rec := httptest.NewRecorder()
	p.HandleLogin(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)

	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	state := loc.Query().Get("state")
	expectedNonce = loc.Query().Get("nonce")
	require.NotEmpty(t, state)
	require.NotEmpty(t, expectedNonce)
	require.Equal(t, "S256", loc.Query().Get("code_challenge_method"))

	// Step 2: Callback exchanges code and sets session cookie
	cbReq := httptest.NewRequest(http.MethodGet, "http://chat.example.com/auth/callback?code=abc&state="+url.QueryEscape(state), nil)
	cbRec := httptest.NewRecorder()
	p.HandleCallback(store, sessions, rel)(cbRec, cbReq)
	require.Equal(t, http.StatusFound, cbRec.Code)
	require.Equal(t, "/ui/", cbRec.Header().Get("Location"))

	var sessCookie *http.Cookie
	for _, c := range cbRec.Result().Cookies() {
		if c.Name == SessionCookieName {
			sessCookie = c
		}
	}
	require.NotNil(t, sessCookie)
	id, _, err := sessions.Validate(sessCookie.Value)
	require.NoError(t, err)
	require.Equal(t, "alice", id.Username)

	localIdent, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	require.Equal(t, "admin", localIdent.Role)

	// Step 3: Logout revokes the session
	loReq := httptest.NewRequest(http.MethodGet, "http://chat.example.com/auth/logout?local=1", nil)
	loReq.AddCookie(sessCookie)
	loRec := httptest.NewRecorder()
	p.HandleLogout(sessions)(loRec, loReq)
	require.Equal(t, http.StatusFound, loRec.Code)

	_, _, err = sessions.Validate(sessCookie.Value)
	require.ErrorIs(t, err, ErrInvalidSession)

	// Step 4: the username now belongs to another sign-in, which also makes it
	// an admin. The callback is refused and starts no session.
	_, err = store.RebindIdentity("alice", "sub-someone-else")
	require.NoError(t, err)
	before, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	p.HandleLogin(rec, httptest.NewRequest(http.MethodGet, "http://chat.example.com/auth/login", nil))
	loc, err = url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	expectedNonce = loc.Query().Get("nonce")
	cbRec = httptest.NewRecorder()
	p.HandleCallback(store, sessions, rel)(cbRec, httptest.NewRequest(http.MethodGet,
		"http://chat.example.com/auth/callback?code=abc&state="+url.QueryEscape(loc.Query().Get("state")), nil))
	require.Equal(t, http.StatusConflict, cbRec.Code)
	require.Equal(t, "username is already in use by another account\n", cbRec.Body.String())
	require.Empty(t, cbRec.Result().Cookies())
	after, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestNormalizeIdentityType(t *testing.T) {
	require.Equal(t, TypeUser, normalizeIdentityType("id-token"))
	require.Equal(t, TypeUser, normalizeIdentityType(""))
	require.Equal(t, TypeUser, normalizeIdentityType("user"))
	require.Equal(t, TypeAgent, normalizeIdentityType("agent"))
	require.Equal(t, TypeService, normalizeIdentityType("service"))
	require.Equal(t, TypeService, normalizeIdentityType("bot"))
	require.Equal(t, TypeUser, normalizeIdentityType("admin"))
	require.Equal(t, TypeUser, normalizeIdentityType("super_admin"))
}
