// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIssuersThatCouldBeConfusedAreRefused(t *testing.T) {
	tester := func(change func(*OIDCConfig)) OIDCConfig {
		c := OIDCConfig{
			Issuer: "https://testers.example", ClientID: "c", CacheFile: "testers.json", Hosts: []string{"chat.testers.example"},
			Namespace: &Namespace{PrincipalPrefix: "tester:", UsernamePrefix: "t-", GroupPrefix: "tester:"},
		}
		if change != nil {
			change(&c)
		}
		return c
	}
	primary := OIDCConfig{Issuer: "https://id.example", CacheFile: "primary.json", RedirectURL: "https://chat.example/auth/callback"}
	require.NoError(t, checkIssuers([]OIDCConfig{primary}))
	require.NoError(t, checkIssuers([]OIDCConfig{primary, tester(nil)}))
	require.NoError(t, checkIssuers([]OIDCConfig{primary, tester(func(c *OIDCConfig) { c.Namespace.UsernamePrefix = "" })}))

	for want, change := range map[string]func(*OIDCConfig){
		"configured twice":         func(c *OIDCConfig) { c.Issuer = "https://id.example/" },
		"shares its JWKS cache":    func(c *OIDCConfig) { c.CacheFile = "primary.json" },
		"no namespace":             func(c *OIDCConfig) { c.Namespace = nil },
		"principal prefix \"\"":    func(c *OIDCConfig) { c.Namespace.PrincipalPrefix = "" },
		"principal prefix \"key:":  func(c *OIDCConfig) { c.Namespace.PrincipalPrefix = "key:" },
		"username prefix":          func(c *OIDCConfig) { c.Namespace.UsernamePrefix = "t." },
		"group prefix \"super_\"":  func(c *OIDCConfig) { c.Namespace.GroupPrefix = "super_" },
		"client ID or audiences":   func(c *OIDCConfig) { c.ClientID = "" },
		"no hosts":                 func(c *OIDCConfig) { c.Hosts = nil },
		"already belongs":          func(c *OIDCConfig) { c.Hosts = []string{"Chat.Example:443"} },
		"invalid host \"https://x": func(c *OIDCConfig) { c.Hosts = []string{"https://x.example/"} },
	} {
		require.ErrorContains(t, checkIssuers([]OIDCConfig{primary, tester(change)}), want)
	}

	second := tester(func(c *OIDCConfig) {
		c.Issuer, c.CacheFile, c.Hosts = "https://third.example", "third.json", []string{"third.example"}
		c.Namespace.PrincipalPrefix = "tester:third:"
	})
	require.ErrorContains(t, checkIssuers([]OIDCConfig{primary, tester(nil), second}), "overlapping")
}

// The token's own issuer and subject survive the namespace and the session.
func TestVerifiedIssuerAndSubjectAreKept(t *testing.T) {
	primary, testers := newMockOIDCServer(t), newMockOIDCServer(t)
	dir := t.TempDir()
	s, err := NewOIDCIssuers(t.Context(),
		OIDCConfig{Issuer: primary.issuer, ClientID: "c", CacheFile: filepath.Join(dir, "a.json")},
		OIDCConfig{
			Issuer: testers.issuer, ClientID: "c", CacheFile: filepath.Join(dir, "b.json"), Hosts: []string{"testers.example"},
			Namespace: &Namespace{PrincipalPrefix: "tester:", UsernamePrefix: "t-", GroupPrefix: "tester:"},
		})
	require.NoError(t, err)
	defer s.Close()
	store := openAuthTestStore(t)
	sessions := NewSessionManager(store, 0)

	for _, tc := range []struct {
		idp *mockOIDCServer
		id  string
	}{{primary, "sub-1"}, {testers, "tester:sub-1"}} {
		id, err := s.Validate(t.Context(), tc.idp.sign(t, "sub-1", "alice", "c", "", nil))
		require.NoError(t, err)
		require.Equal(t, tc.id, id.ID)
		require.Equal(t, tc.idp.issuer, id.OIDCIssuer)
		require.Equal(t, "sub-1", id.OIDCSubject)

		signInID, ok := s.SignInID(id.OIDCIssuer, id.OIDCSubject)
		require.True(t, ok)
		require.Equal(t, tc.id, signInID)

		stored, err := UpsertCaller(store, id, "user")
		require.NoError(t, err)
		raw, _, err := sessions.CreateFor(id, stored.ID, nil)
		require.NoError(t, err)
		again, _, err := sessions.Validate(raw)
		require.NoError(t, err)
		require.Equal(t, tc.idp.issuer, again.OIDCIssuer)
		require.Equal(t, "sub-1", again.OIDCSubject)

		// Only an OIDC sign-in is remembered.
		for _, method := range []string{AuthMethodPassportJWT, AuthMethodPassportAPIKey, AuthMethodMTLS} {
			id.AuthMethod = method
			raw, _, err = sessions.CreateFor(id, stored.ID, nil)
			require.NoError(t, err)
			again, _, err = sessions.Validate(raw)
			require.NoError(t, err)
			require.Empty(t, again.OIDCIssuer+again.OIDCSubject, method)
		}
	}

	id, err := s.ExternalSignInID(testers.issuer, " Sub/1 ")
	require.NoError(t, err)
	require.Equal(t, "tester: Sub/1 ", id, "the subject is opaque")
	_, err = s.ExternalSignInID(primary.issuer, "sub-1")
	require.ErrorIs(t, err, ErrPrimaryIssuer)
	for _, issuer := range []string{"", primary.issuer + "/", testers.issuer + "/", " " + testers.issuer, "https://other.example"} {
		_, err := s.ExternalSignInID(issuer, "sub-1")
		require.ErrorIs(t, err, ErrIssuerNotConfigured, issuer)
	}
	_, err = (*OIDCIssuers)(nil).ExternalSignInID(testers.issuer, "sub-1")
	require.ErrorIs(t, err, ErrIssuerNotConfigured)

	for _, issuer := range []string{"", primary.issuer + "/", "https://other.example"} {
		_, ok := s.SignInID(issuer, "sub-1")
		require.False(t, ok, issuer)
	}
	_, ok := s.SignInID(primary.issuer, "")
	require.False(t, ok)
	_, ok = (*OIDCIssuers)(nil).SignInID(primary.issuer, "sub-1")
	require.False(t, ok)
}

// A slash at the end makes another issuer, however the setting is written.
func TestTokenIssuerIsComparedExactly(t *testing.T) {
	mock := newMockOIDCServer(t)
	configured := mock.issuer
	p, err := NewOIDCProvider(t.Context(), OIDCConfig{Issuer: configured + "/", ClientID: "c", CacheFile: filepath.Join(t.TempDir(), "c.json")})
	require.NoError(t, err)
	defer p.Close()
	id, err := p.Validate(t.Context(), mock.sign(t, "sub-1", "alice", "c", "", nil))
	require.NoError(t, err)
	require.Equal(t, configured, id.OIDCIssuer, "the token's issuer, not the setting")

	mock.issuer += "/"
	_, err = p.Validate(t.Context(), mock.sign(t, "sub-1", "alice", "c", "", nil))
	require.ErrorContains(t, err, "different provider")
}

func TestCachedKeysOfAnotherIssuerAreIgnored(t *testing.T) {
	testers := newMockOIDCServer(t)
	cache := filepath.Join(t.TempDir(), "cache.json")
	p, err := NewOIDCProvider(t.Context(), OIDCConfig{Issuer: testers.issuer, ClientID: "c", CacheFile: cache})
	require.NoError(t, err)
	p.Close()
	require.FileExists(t, cache)

	down := newMockOIDCServer(t)
	down.srv.Close()
	p, err = NewOIDCProvider(t.Context(), OIDCConfig{Issuer: down.issuer, ClientID: "c", CacheFile: cache})
	require.NoError(t, err)
	defer p.Close()
	require.False(t, p.hasKeys())
}

func TestLoadIssuersFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0600))
		return path
	}
	secret := write("secret", "s3cret\n")

	got, err := LoadIssuersFile(write("ok.hujson", `{
		// defaults
		"issuers": [{"issuer": "https://testers.example/", "client_id": "c", "client_secret_file": "`+secret+`", "hosts": ["chat.example"]},
			{"issuer": "https://b.example", "audiences": ["b"], "jwks_cache_file": "/b.json",
			 "principal_prefix": "b:", "username_prefix": "b-", "group_prefix": "bg:"}],
	}`), dir)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "https://testers.example", got[0].Issuer)
	require.Equal(t, "s3cret", got[0].ClientSecret)
	require.Equal(t, []string{"chat.example"}, got[0].Hosts)
	require.Equal(t, &Namespace{PrincipalPrefix: "tester:", GroupPrefix: "tester:"}, got[0].Namespace)
	require.Equal(t, dir, filepath.Dir(got[0].CacheFile))
	require.NotEqual(t, "oidc-cache.json", filepath.Base(got[0].CacheFile))
	require.Equal(t, "/b.json", got[1].CacheFile)
	require.Equal(t, &Namespace{PrincipalPrefix: "b:", UsernamePrefix: "b-", GroupPrefix: "bg:"}, got[1].Namespace)

	for want, body := range map[string]string{
		"unknown field":    `{"issuers": [{"issuer": "https://a.example", "username_prefx": "x-"}]}`,
		"no issuers":       `{}`,
		"client secret of": `{"issuers": [{"issuer": "https://a.example", "client_secret_file": "/nonexistent"}]}`,
	} {
		_, err := LoadIssuersFile(write("bad.hujson", body), dir)
		require.ErrorContains(t, err, want)
	}
}
