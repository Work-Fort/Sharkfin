// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// soundKeys are the notification sound keys Sharkfin advertises in
// ServiceManifest.notification_sounds.
var soundKeys = []string{"default", "urgent", "critical"}

const (
	maxSoundBytes   = 256 << 10
	maxSoundSeconds = 3.0
	minSoundSeconds = 0.05
)

type wavInfo struct {
	audioFormat   uint16
	channels      uint16
	sampleRate    uint32
	bitsPerSample uint16
	dataLen       uint32
	peak          float64
	rms           float64
}

// parseWAV validates a RIFF/WAVE container and returns its fmt chunk and
// the peak absolute sample and RMS level (0..1) of 16-bit PCM data.
func parseWAV(t *testing.T, b []byte) wavInfo {
	t.Helper()
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("not a RIFF/WAVE file (%d bytes)", len(b))
	}
	if got := binary.LittleEndian.Uint32(b[4:8]); int(got) != len(b)-8 {
		t.Fatalf("RIFF size = %d, want %d", got, len(b)-8)
	}
	var info wavInfo
	var haveFmt, haveData bool
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		size := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		body := off + 8
		if body+size > len(b) {
			t.Fatalf("chunk %q overruns file", id)
		}
		switch id {
		case "fmt ":
			if size < 16 {
				t.Fatalf("fmt chunk too small: %d", size)
			}
			info.audioFormat = binary.LittleEndian.Uint16(b[body:])
			info.channels = binary.LittleEndian.Uint16(b[body+2:])
			info.sampleRate = binary.LittleEndian.Uint32(b[body+4:])
			info.bitsPerSample = binary.LittleEndian.Uint16(b[body+14:])
			haveFmt = true
		case "data":
			info.dataLen = uint32(size)
			var sumSquares float64
			for i := body; i+1 < body+size; i += 2 {
				v := math.Abs(float64(int16(binary.LittleEndian.Uint16(b[i:]))) / 32768)
				if v > info.peak {
					info.peak = v
				}
				sumSquares += v * v
			}
			if n := size / 2; n > 0 {
				info.rms = math.Sqrt(sumSquares / float64(n))
			}
			haveData = true
		}
		off = body + size + size%2
	}
	if !haveFmt || !haveData {
		t.Fatalf("missing fmt (%v) or data (%v) chunk", haveFmt, haveData)
	}
	return info
}

func soundsDir() string { return filepath.Join("..", "..", "web", "public", "sounds") }

// TestNotificationSoundAssetsFormat validates the committed sound assets
// against the v1 notification_sounds audio contract: 16-bit signed PCM mono
// WAV, <= 256 KiB, <= 3.0 s, non-silent and not clipped.
func TestNotificationSoundAssetsFormat(t *testing.T) {
	for _, key := range soundKeys {
		t.Run(key, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(soundsDir(), key+".wav"))
			if err != nil {
				t.Fatalf("read asset: %v", err)
			}
			if len(b) > maxSoundBytes {
				t.Fatalf("size %d > %d", len(b), maxSoundBytes)
			}
			w := parseWAV(t, b)
			if w.audioFormat != 1 || w.channels != 1 || w.bitsPerSample != 16 {
				t.Fatalf("format=%d channels=%d bits=%d, want PCM(1) mono 16-bit", w.audioFormat, w.channels, w.bitsPerSample)
			}
			if w.sampleRate != 44100 {
				t.Fatalf("sample rate %d, want 44100", w.sampleRate)
			}
			dur := float64(w.dataLen) / float64(w.sampleRate*uint32(w.channels)*uint32(w.bitsPerSample/8))
			if dur <= minSoundSeconds || dur > maxSoundSeconds {
				t.Fatalf("duration %.3fs outside (%.2f, %.1f]", dur, minSoundSeconds, maxSoundSeconds)
			}
			// The dense critical bell peaks 9 dB lower to match urgent's loudness.
			minPeak, maxPeak := 0.5, 0.8
			if key == "critical" {
				minPeak, maxPeak = 0.18, 0.29
			}
			if w.peak < minPeak || w.peak > maxPeak {
				t.Fatalf("peak %.3f outside %.2f..%.2f", w.peak, minPeak, maxPeak)
			}
		})
	}
}

// TestNotificationSoundCriticalLoudnessMatchesUrgent guards against the bell
// going back to -15.5 dBFS RMS, almost 9 dB louder than urgent.
func TestNotificationSoundCriticalLoudnessMatchesUrgent(t *testing.T) {
	const toleranceDB = 2.0
	assets := readSoundAssets(t)
	dBFS := func(key string) float64 { return 20 * math.Log10(parseWAV(t, assets[key]).rms) }
	critical, urgent := dBFS("critical"), dBFS("urgent")
	t.Logf("RMS: critical %.1f dBFS, urgent %.1f dBFS", critical, urgent)
	if diff := critical - urgent; !(math.Abs(diff) <= toleranceDB) {
		t.Errorf("critical RMS %.1f dBFS is %+.1f dB from urgent's %.1f dBFS, want within %.0f dB", critical, diff, urgent, toleranceDB)
	}
}

// toneLevel returns the magnitude of samples at freq (one DFT bin).
func toneLevel(samples []float64, sampleRate, freq float64) float64 {
	var re, im float64
	for i, v := range samples {
		a := 2 * math.Pi * freq * float64(i) / sampleRate
		re += v * math.Cos(a)
		im += v * math.Sin(a)
	}
	return math.Hypot(re, im) / float64(len(samples))
}

// TestNotificationSoundCriticalIsBrassBell checks that critical.wav is the
// brass alarm bell: each hammer strike rings at the bell's 740 Hz base, not at
// the 880 / 1318.51 Hz of the pulse alarm it replaced.
func TestNotificationSoundCriticalIsBrassBell(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(soundsDir(), "critical.wav"))
	if err != nil {
		t.Fatalf("read asset: %v", err)
	}
	const rate, spacing = 44100, 0.052
	strikeLen := int(math.Floor(spacing * rate))
	info := parseWAV(t, b)
	if want := uint32(math.Ceil(1.15*rate)) * 2; info.dataLen != want {
		t.Errorf("data length %d, want %d (1.15 s)", info.dataLen, want)
	}
	pcm := b[len(b)-int(info.dataLen):]
	samples := make([]float64, len(pcm)/2)
	for i := range samples {
		samples[i] = float64(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
	}
	for ring, ringStart := range []float64{0.02, 0.54} {
		for k := range 7 {
			from := int((ringStart + float64(k)*spacing) * rate)
			strike := samples[from : from+strikeLen]
			bell := toneLevel(strike, rate, 740)
			for _, old := range []float64{880, 1318.51} {
				if got := toneLevel(strike, rate, old); bell < 3*got {
					t.Errorf("ring %d strike %d: 740 Hz level %.4f, want at least 3x the %.2f Hz level %.4f", ring+1, k+1, bell, old, got)
				}
			}
		}
	}
}

func readSoundAssets(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, key := range soundKeys {
		b, err := os.ReadFile(filepath.Join(soundsDir(), key+".wav"))
		if err != nil {
			t.Fatalf("read asset: %v", err)
		}
		out[key] = b
	}
	return out
}

func assertServesSounds(t *testing.T, mux *http.ServeMux, want map[string][]byte) {
	t.Helper()
	for key, data := range want {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/ui/sounds/"+key+".wav", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", key, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "audio/wav" && ct != "audio/wave" {
			t.Fatalf("%s: Content-Type %q, want audio/wav or audio/wave", key, ct)
		}
		body := rec.Body.Bytes()
		if string(body) != string(data) {
			t.Fatalf("%s: body differs from asset", key)
		}
		parseWAV(t, body)
	}
}

func TestUIServesNotificationSoundsFromDir(t *testing.T) {
	assets := readSoundAssets(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sounds"), 0o755); err != nil {
		t.Fatal(err)
	}
	for key, b := range assets {
		if err := os.WriteFile(filepath.Join(dir, "sounds", key+".wav"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	registerUIRoutes(mux, dir, nil, "")
	assertServesSounds(t, mux, assets)
}

func TestUIServesNotificationSoundsFromEmbeddedFS(t *testing.T) {
	assets := readSoundAssets(t)
	fsys := fstest.MapFS{"dist/index.html": {Data: []byte("<html></html>")}}
	for key, b := range assets {
		fsys["dist/sounds/"+key+".wav"] = &fstest.MapFile{Data: b}
	}
	mux := http.NewServeMux()
	registerUIRoutes(mux, "", fsys, "")
	assertServesSounds(t, mux, assets)
}

// TestComputeUIHashIncludesSounds verifies a changed sound asset changes
// ui_hash, so Scope's ServiceEntry diffing picks up new sounds.
func TestComputeUIHashIncludesSounds(t *testing.T) {
	base := func() fstest.MapFS {
		return fstest.MapFS{
			"dist/index.html":          {Data: []byte("<html></html>")},
			"dist/remoteEntry.js":      {Data: []byte("export {}")},
			"dist/sounds/default.wav":  {Data: []byte("RIFF-default-v1")},
			"dist/sounds/urgent.wav":   {Data: []byte("RIFF-urgent-v1")},
			"dist/sounds/critical.wav": {Data: []byte("RIFF-critical-v1")},
		}
	}
	h0 := computeUIHash("", base())
	if h0 == "" {
		t.Fatal("empty hash")
	}
	for _, key := range soundKeys {
		fsys := base()
		fsys["dist/sounds/"+key+".wav"] = &fstest.MapFile{Data: []byte("RIFF-" + key + "-v2")}
		if h := computeUIHash("", fsys); h == h0 {
			t.Fatalf("changing sounds/%s.wav did not change ui_hash", key)
		}
	}

	// Same for --ui-dir.
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "sounds"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "sounds", "urgent.wav"), []byte("a"), 0o644)
	d1 := computeUIHash(dir, nil)
	_ = os.WriteFile(filepath.Join(dir, "sounds", "urgent.wav"), []byte("b"), 0o644)
	if d2 := computeUIHash(dir, nil); d1 == d2 {
		t.Fatal("changing --ui-dir sounds/urgent.wav did not change ui_hash")
	}

	if h := computeUIHash("", nil); h != "" {
		t.Fatalf("no UI source must yield empty hash, got %q", h)
	}
}
