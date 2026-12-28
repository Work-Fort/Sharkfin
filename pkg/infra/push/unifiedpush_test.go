// SPDX-License-Identifier: Apache-2.0
package push

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestPublicAddr(t *testing.T) {
	for _, a := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		require.True(t, publicAddr(netip.MustParseAddr(a)), a)
	}
	for _, a := range []string{
		"127.0.0.1", "127.8.8.8", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.0", "100.64.0.1",
		"192.0.2.1", "198.18.0.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "fe80::1", "fe80::1%eth0", "fc00::1", "fd12::1", "ff02::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1",
		"64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1", "2001::1", "::127.0.0.1",
	} {
		require.False(t, publicAddr(netip.MustParseAddr(a)), a)
	}
	require.False(t, publicAddr(netip.Addr{}))
}

func TestCheckEndpoint(t *testing.T) {
	p := NewUnifiedPush()
	hosts := map[string][]string{
		"up.example.com":    {"8.8.8.8", "2606:4700:4700::1111"},
		"mixed.example.com": {"8.8.8.8", "10.0.0.1"},
		"local.example.com": {"127.0.0.1"},
	}
	p.resolve = func(_ context.Context, host string) (out []netip.Addr, err error) {
		for _, a := range hosts[host] {
			out = append(out, netip.MustParseAddr(a))
		}
		if out == nil {
			err = errors.New("lookup " + host + ": no such host")
		}
		return out, err
	}
	for _, ok := range []string{"https://up.example.com/secret-path?up=1", "https://up.example.com:8443/x", "https://8.8.8.8/x", "https://up.example.com./x"} {
		require.NoError(t, p.CheckEndpoint(t.Context(), ok), ok)
	}
	for _, bad := range []string{
		"", "nonsense", "http://up.example.com/secret-path", "https:///secret-path", "ftp://up.example.com/secret-path",
		"https://user:secret-path@up.example.com/", "https://up.example.com/#secret-path", "https://up.example.com/%zzsecret-path",
		"https://mixed.example.com/secret-path", "https://local.example.com/secret-path", "https://unknown.example.com/secret-path",
		"https://127.0.0.1/secret-path", "https://[::1]/secret-path", "https://169.254.169.254/secret-path", "https://[::ffff:10.0.0.1]/secret-path",
		"https://localhost/secret-path", "https://2130706433/secret-path",
	} {
		err := p.CheckEndpoint(t.Context(), bad)
		require.ErrorIs(t, err, domain.ErrPushEndpointNotAllowed, bad)
		require.NotContains(t, err.Error(), "secret-path")
	}
}

func TestUnifiedPushWake(t *testing.T) {
	var got *http.Request
	var body string
	status, location, hits := http.StatusCreated, "", 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	trusting := func(p *UnifiedPush) *UnifiedPush {
		p.client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
		return p
	}
	p := trusting(newUnifiedPush(func(netip.Addr) bool { return true }))
	reg := domain.PushRegistration{ID: "up_1", Transport: domain.PushTransportUnifiedPush, Target: domain.Secret(srv.URL + "/secret-path")}

	require.NoError(t, p.Wake(t.Context(), reg, domain.PushWake{High: true, IdempotencyKey: "k"}))
	require.JSONEq(t, `{"v":1,"route":"up_1"}`, body)
	require.Equal(t, "/secret-path", got.URL.Path)
	require.Equal(t, "high", got.Header.Get("Urgency"))
	require.NotEmpty(t, got.Header.Get("TTL"))
	require.Empty(t, got.Header.Get("Authorization")+got.Header.Get("DPoP"))

	hits, status, location = 0, http.StatusTemporaryRedirect, srv.URL+"/elsewhere"
	require.ErrorIs(t, p.Wake(t.Context(), reg, domain.PushWake{}), domain.ErrPushRejected)
	require.Equal(t, 1, hits, "redirects are not followed")

	// The address is checked when connecting too, whatever the name was
	// resolved to before, and also with a proxy in the environment.
	t.Setenv("HTTPS_PROXY", srv.URL)
	hits = 0
	guarded := trusting(NewUnifiedPush())
	err := guarded.Wake(t.Context(), reg, domain.PushWake{})
	require.ErrorIs(t, err, domain.ErrPushRejected)
	require.ErrorIs(t, err, domain.ErrPushEndpointNotAllowed)
	require.Zero(t, hits)

	srv.Close()
	err = p.Wake(t.Context(), reg, domain.PushWake{})
	require.Error(t, err)
	require.NotErrorIs(t, err, domain.ErrPushRejected)
	require.NotContains(t, err.Error(), "secret-path")
}
