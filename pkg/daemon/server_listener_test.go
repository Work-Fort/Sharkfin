// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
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
func startDaemon(t *testing.T, srv *Server) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Start(); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("daemon stopped: %v", err)
		}
	}()
	t.Cleanup(func() {
		// The default client may hold a connection it dialled but never used.
		// Shutdown waits about 5s for one of those unless the client closes it.
		http.DefaultClient.CloseIdleConnections()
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
