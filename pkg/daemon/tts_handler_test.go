// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTTSRoutes_UnavailableWhenEmpty(t *testing.T) {
	mux := http.NewServeMux()
	registerTTSRoutes(mux, "")

	for _, path := range []string{"/tts/manifest.json", "/ui/tts/manifest.json"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		mux.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, path)
		require.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))

		var body ttsManifestResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.False(t, body.Available)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tts/model_quantized.onnx", nil))
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestTTSRoutes_ServesAllowlistedModelFilesAndManifest(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ttsModelFile), []byte("fake-onnx-bytes"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ttsVoiceFile), []byte("fake-voice-bytes"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ttsTokenizerFile), []byte(`{"model":{"vocab":{" ":16}}}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ttsLexiconFile), []byte(`{"hello":"həlˈO"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ttsWasmFile), []byte("fake-wasm-bytes"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ttsWasmJsFile), []byte("export default {};"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("do-not-serve"), 0o600))

	mux := http.NewServeMux()
	registerTTSRoutes(mux, dir)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tts/manifest.json", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var manifest ttsManifestResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &manifest))
	require.True(t, manifest.Available)
	require.Equal(t, ttsModelFile, manifest.Model)
	require.Equal(t, ttsVoiceFile, manifest.Voice)
	require.Equal(t, ttsTokenizerFile, manifest.Tokenizer)
	require.Equal(t, ttsLexiconFile, manifest.Lexicon)
	require.Equal(t, ttsWasmFile, manifest.Wasm)
	require.Equal(t, ttsWasmJsFile, manifest.WasmJS)
	require.Equal(t, ttsSampleRate, manifest.SampleRate)
	require.Len(t, manifest.Version, 16)

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tts/model_quantized.onnx?v="+manifest.Version, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "fake-onnx-bytes", rec.Body.String())
	require.Equal(t, "application/octet-stream", rec.Header().Get("Content-Type"))
	require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/tts/af_heart.bin", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "fake-voice-bytes", rec.Body.String())
	require.Equal(t, "public, max-age=86400", rec.Header().Get("Cache-Control"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/tts/tokenizer.json", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tts/ort-wasm-simd-threaded.wasm?v="+manifest.Version, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "fake-wasm-bytes", rec.Body.String())
	require.Equal(t, "application/wasm", rec.Header().Get("Content-Type"))
	require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tts/ort-wasm-simd-threaded.mjs?v="+manifest.Version, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "export default {};", rec.Body.String())
	require.Equal(t, "text/javascript; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tts/us_gold.json?v="+manifest.Version, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, `{"hello":"həlˈO"}`, rec.Body.String())
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	for _, bad := range []string{"/tts/secret.txt", "/tts/unknown.bin", "/ui/tts/..%2Fsecret.txt"} {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bad, nil))
		require.Equal(t, http.StatusNotFound, rec.Code, bad)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/tts/../secret.txt", nil))
	require.NotEqual(t, http.StatusOK, rec.Code)
}
