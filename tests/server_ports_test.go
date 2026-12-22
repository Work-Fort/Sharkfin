// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// listenLocal opens a loopback listener for the daemon under test. It stays
// open until the daemon takes it over, so no other server can get its port.
func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	return ln
}

// startDaemon runs srv until the test ends and fails the test if srv stops with
// an error.
func startDaemon(t *testing.T, srv *pkgdaemon.Server) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Start(); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("daemon stopped: %v", err)
		}
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-done
	})
}

// waitHealthy waits until url answers 200, or fails the test. It stops early
// when the daemon has already failed.
func waitHealthy(t *testing.T, client *http.Client, url string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			err = errors.New(resp.Status)
		}
		if t.Failed() || time.Now().After(deadline) {
			t.Fatalf("daemon not healthy at %s: %v", url, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// takePorts plays another test server that is given the daemon's port between
// the helper choosing it and the daemon starting. It answers 404 to everything,
// as a test identity provider does.
func takePorts(t *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
	addrs := []string{cfg.Addr}
	if cfg.MTLS != nil {
		addrs = append(addrs, cfg.MTLS.Addr)
	}
	for _, addr := range addrs {
		ln, err := net.Listen("tcp4", addr)
		if !assert.Error(t, err, "%s is free for another server to take", addr) {
			srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.NotFoundHandler()}}
			srv.Start()
			t.Cleanup(srv.Close)
		}
	}
}

func TestTwoIssuerServerKeepsItsPort(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, twoIssuerPolicy, takePorts)
		s.session(http.MethodGet, s.internal.sign(map[string]any{"sub": "sub-1", "preferred_username": "kazw"}), http.StatusOK)
	})
}

func TestSignInServerKeepsItsPorts(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startSignInServer(t, dsn, takePorts)
		for _, c := range []credential{s.byKey("bot"), s.byCert("bot")} {
			code, body, err := c.do(http.MethodGet, "/api/v1/auth/session", "")
			assert.NoError(t, err)
			assert.Equal(t, http.StatusOK, code, "%s: %s", c.name, body)
		}
	})
}
