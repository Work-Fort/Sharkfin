// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRateLimiter(t *testing.T) {
	now := time.Now()
	l := newRateLimiter(2, nil)
	l.now = func() time.Time { return now }
	h := l.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	do := func(from string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/auth/login", nil)
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 204, do("192.0.2.1:1").Code)
	require.Equal(t, 204, do("192.0.2.1:2").Code)
	w := do("192.0.2.1:3")
	require.Equal(t, 429, w.Code)
	require.Equal(t, "30", w.Header().Get("Retry-After"))
	require.Equal(t, 204, do("192.0.2.2:1").Code, "other addresses have their own limit")

	now = now.Add(31 * time.Second)
	require.Equal(t, 204, do("192.0.2.1:4").Code)
	require.Equal(t, 429, do("192.0.2.1:5").Code)

	now = now.Add(2 * time.Minute)
	do("192.0.2.3:1")
	require.Len(t, l.buckets, 1, "idle addresses are forgotten")

	require.Nil(t, newRateLimiter(0, nil))
}

func TestRateLimiter_ClientAddr(t *testing.T) {
	trusted, err := ParseTrustedProxies("10.0.0.0/8, 2001:db8::1")
	require.NoError(t, err)
	l := newRateLimiter(1, trusted)
	for _, tc := range []struct{ name, remote, forwarded, want string }{
		{"direct", "192.0.2.1:9", "", "192.0.2.1"},
		{"untrusted peer cannot forward", "192.0.2.1:9", "198.51.100.7", "192.0.2.1"},
		{"trusted proxy", "10.0.0.1:9", "198.51.100.7", "198.51.100.7"},
		{"spoofed prefix is ignored", "10.0.0.1:9", "1.1.1.1, 198.51.100.7", "198.51.100.7"},
		{"proxy chain", "10.0.0.1:9", "198.51.100.7, 10.0.0.2", "198.51.100.7"},
		{"garbage", "10.0.0.1:9", "nonsense", "10.0.0.1"},
		{"ipv6 network", "[2001:db8:1:2:3::4]:9", "", "2001:db8:1:2::"},
		{"mapped ipv4", "[::ffff:192.0.2.1]:9", "", "192.0.2.1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		require.Equal(t, tc.want, l.clientAddr(r).String(), tc.name)
	}
	_, err = ParseTrustedProxies("10.0.0.0/33")
	require.Error(t, err)
}
