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

	for want, change := range map[string]func(*OIDCConfig){
		"configured twice":         func(c *OIDCConfig) { c.Issuer = "https://id.example/" },
		"shares its JWKS cache":    func(c *OIDCConfig) { c.CacheFile = "primary.json" },
		"no namespace":             func(c *OIDCConfig) { c.Namespace = nil },
		"principal prefix \"\"":    func(c *OIDCConfig) { c.Namespace.PrincipalPrefix = "" },
		"principal prefix \"key:":  func(c *OIDCConfig) { c.Namespace.PrincipalPrefix = "key:" },
		"username prefix":          func(c *OIDCConfig) { c.Namespace.UsernamePrefix = "" },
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
	require.Equal(t, &Namespace{PrincipalPrefix: "tester:", UsernamePrefix: "t-", GroupPrefix: "tester:"}, got[0].Namespace)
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
