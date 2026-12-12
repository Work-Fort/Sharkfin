// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultTTSModelDir is the baked-in container path searched when --tts-model-dir is unset.
const DefaultTTSModelDir = "/opt/sharkfin/tts-models"

const (
	ttsModelFile     = "model_quantized.onnx"
	ttsVoiceFile     = "af_heart.bin"
	ttsTokenizerFile = "tokenizer.json"
	ttsLexiconFile   = "us_gold.json"
	ttsWasmFile      = "ort-wasm-simd-threaded.wasm"
	ttsWasmJsFile    = "ort-wasm-simd-threaded.mjs"
	ttsSampleRate    = 24000
)

var ttsAllowedFiles = map[string]string{
	ttsModelFile:     "application/octet-stream",
	ttsVoiceFile:     "application/octet-stream",
	ttsTokenizerFile: "application/json",
	ttsLexiconFile:   "application/json",
	ttsWasmFile:      "application/wasm",
	ttsWasmJsFile:    "text/javascript; charset=utf-8",
}

type ttsManifestResponse struct {
	Available  bool   `json:"available"`
	Model      string `json:"model,omitempty"`
	Voice      string `json:"voice,omitempty"`
	Tokenizer  string `json:"tokenizer,omitempty"`
	Lexicon    string `json:"lexicon,omitempty"`
	Wasm       string `json:"wasm,omitempty"`
	WasmJS     string `json:"wasm_js,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
	Version    string `json:"version,omitempty"`
}

func resolveTTSModelDir(configured string) string {
	dir := strings.TrimSpace(configured)
	if dir != "" {
		return dir
	}
	if _, ok := buildTTSManifest(DefaultTTSModelDir); ok {
		return DefaultTTSModelDir
	}
	return ""
}

func buildTTSManifest(dir string) (ttsManifestResponse, bool) {
	if dir == "" {
		return ttsManifestResponse{Available: false}, false
	}

	h := sha256.New()
	for _, name := range []string{ttsModelFile, ttsVoiceFile, ttsTokenizerFile} {
		fullPath := filepath.Join(dir, name)
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			return ttsManifestResponse{Available: false}, false
		}
		_, _ = fmt.Fprintf(h, "%s:%d:%d\n", name, info.Size(), info.ModTime().UnixNano())
	}

	// Include optional self-hosted misaki lexicon and ORT WASM runtime in manifest & version when present.
	var lexiconName string
	if info, err := os.Stat(filepath.Join(dir, ttsLexiconFile)); err == nil && !info.IsDir() {
		lexiconName = ttsLexiconFile
		_, _ = fmt.Fprintf(h, "%s:%d:%d\n", ttsLexiconFile, info.Size(), info.ModTime().UnixNano())
	}
	var wasmName string
	if info, err := os.Stat(filepath.Join(dir, ttsWasmFile)); err == nil && !info.IsDir() {
		wasmName = ttsWasmFile
		_, _ = fmt.Fprintf(h, "%s:%d:%d\n", ttsWasmFile, info.Size(), info.ModTime().UnixNano())
	}
	var wasmJsName string
	if info, err := os.Stat(filepath.Join(dir, ttsWasmJsFile)); err == nil && !info.IsDir() {
		wasmJsName = ttsWasmJsFile
		_, _ = fmt.Fprintf(h, "%s:%d:%d\n", ttsWasmJsFile, info.Size(), info.ModTime().UnixNano())
	}

	// Include tokenizer JSON content in the fingerprint so vocab edits bust browser caches.
	if f, err := os.Open(filepath.Join(dir, ttsTokenizerFile)); err == nil {
		_, _ = io.Copy(h, io.LimitReader(f, 1<<20))
		_ = f.Close()
	}

	return ttsManifestResponse{
		Available:  true,
		Model:      ttsModelFile,
		Voice:      ttsVoiceFile,
		Tokenizer:  ttsTokenizerFile,
		Lexicon:    lexiconName,
		Wasm:       wasmName,
		WasmJS:     wasmJsName,
		SampleRate: ttsSampleRate,
		Version:    hex.EncodeToString(h.Sum(nil))[:16],
	}, true
}

// registerTTSRoutes serves the optional self-hosted Kokoro TTS manifest and static weights.
func registerTTSRoutes(mux *http.ServeMux, modelDir string) {
	manifestHandler := func(w http.ResponseWriter, r *http.Request) {
		manifest, _ := buildTTSManifest(modelDir)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		_ = json.NewEncoder(w).Encode(manifest)
	}

	fileHandler := func(w http.ResponseWriter, r *http.Request) {
		if modelDir == "" {
			http.NotFound(w, r)
			return
		}
		name := r.PathValue("file")
		contentType, ok := ttsAllowedFiles[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fullPath := filepath.Join(modelDir, name)
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}

		// Clear the daemon's global WriteTimeout so large model downloads can stream on slow links.
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})

		w.Header().Set("Content-Type", contentType)
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		http.ServeFile(w, r, fullPath)
	}

	mux.HandleFunc("GET /tts/manifest.json", manifestHandler)
	mux.HandleFunc("GET /ui/tts/manifest.json", manifestHandler)
	mux.HandleFunc("GET /tts/{file}", fileHandler)
	mux.HandleFunc("GET /ui/tts/{file}", fileHandler)
}
