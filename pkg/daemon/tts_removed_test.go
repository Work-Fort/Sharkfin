// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
)

// Browser-local TTS was removed: the daemon no longer serves a TTS manifest or model files.
func TestTTSRoutesRemoved(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	srv, err := NewServerWithConfig(t.Context(), ServerConfig{
		Addr:        "127.0.0.1:0",
		Store:       store,
		PongTimeout: 20 * time.Second,
		Version:     "test",
		UIDir:       t.TempDir(),
		OIDC:        &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
	})
	require.NoError(t, err)
	defer func() {
		if srv.PolicyReloader() != nil {
			srv.PolicyReloader().Close()
		}
	}()

	for _, path := range []string{
		"/tts/manifest.json",
		"/tts/model_quantized.onnx",
		"/ui/tts/manifest.json",
		"/ui/tts/af_heart.bin",
		"/api/v1/tts/manifest.json",
	} {
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusNotFound, rec.Code, path)
	}
}
