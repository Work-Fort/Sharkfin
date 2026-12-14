// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOIDCExplicitJWKSURLSkipsDiscovery(t *testing.T) {
	mock := newMockOIDCServer(t)
	jwksURL := mock.srv.URL + "/jwks"
	// The expected issuer is an address nothing listens on, as when Pylon is
	// published on a host port the container cannot reach.
	mock.issuer = "http://127.0.0.1:1"
	ctx := context.Background()
	cache := filepath.Join(t.TempDir(), "oidc.json")

	p, err := NewOIDCProvider(ctx, OIDCConfig{
		Issuer: mock.issuer, JWKSURL: jwksURL, ClientID: "web",
		Audiences: []string{"workfort-local"}, CacheFile: cache,
	})
	require.NoError(t, err)
	t.Cleanup(p.Close)

	id, err := p.Validate(ctx, mock.sign(t, "sub-1", "localuser", "workfort-local", "", nil))
	require.NoError(t, err)
	require.Equal(t, "sub-1", id.ID)

	_, err = p.Validate(ctx, mock.sign(t, "sub-1", "localuser", "other", "", nil))
	require.Error(t, err, "audience outside the allow list")

	expected := mock.issuer
	mock.issuer = "http://elsewhere.invalid"
	_, err = p.Validate(ctx, mock.sign(t, "sub-1", "localuser", "workfort-local", "", nil))
	require.Error(t, err, "issuer mismatch")
	mock.issuer = expected

	for _, target := range []string{"/auth/login", "/auth/callback?state=a&code=b"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if req.URL.Path == "/auth/login" {
			p.HandleLogin(rec, req)
		} else {
			p.HandleCallback(nil, nil, nil)(rec, req)
		}
		require.Equal(t, http.StatusServiceUnavailable, rec.Code, target)
	}

	// Keys cached for one JWKS URL are not trusted for another.
	other, err := NewOIDCProvider(ctx, OIDCConfig{
		Issuer: mock.issuer, JWKSURL: "http://127.0.0.1:1/jwks",
		Audiences: []string{"workfort-local"}, CacheFile: cache,
	})
	require.NoError(t, err)
	t.Cleanup(other.Close)
	_, err = other.Validate(ctx, mock.sign(t, "sub-1", "localuser", "workfort-local", "", nil))
	require.Error(t, err)
}
