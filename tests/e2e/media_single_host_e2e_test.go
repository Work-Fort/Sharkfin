// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestE2E_MediaSingleHostFS runs the single-host setup: the fs media backend
// on a mounted directory, served by sharkfind itself. An attachment uploaded
// before a restart is still served, with Range, afterwards.
func TestE2E_MediaSingleHostFS(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()
	db := harness.AltDB(t)
	mediaDir := filepath.Join(dir, "mnt", "media")

	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"keys":[]}`))
	}))
	t.Cleanup(jwks.Close)

	key := "sfk_" + strings.Repeat("ef", 32)
	seedPath := filepath.Join(dir, "seed.json")
	if err := os.WriteFile(seedPath, localSeed(t, "http://127.0.0.1:1", jwks.URL, key), 0o400); err != nil {
		t.Fatal(err)
	}
	start := func() *localDaemon {
		d := startLocalDaemon(t, dir, db, "--seed-file", seedPath, "--media-backend", "fs", "--media-dir", mediaDir)
		d.waitHealthy(t)
		return d
	}

	data := make([]byte, 64<<10)
	for i := range data {
		data[i] = byte(i * 7)
	}

	d := start()

	// Upload and attach to a message.
	req, err := http.NewRequest(http.MethodPost, d.base+"/api/v1/channels/general/attachments?filename=blob.bin", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d %s", resp.StatusCode, raw)
	}
	var up struct {
		Attachment struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"attachment"`
	}
	if err := json.Unmarshal(raw, &up); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(up.Attachment.URL, "/media/") {
		t.Fatalf("fs backend should issue sharkfind URLs, got %q", up.Attachment.URL)
	}
	if code, raw := d.request(t, key, http.MethodPost, "/api/v1/channels/general/messages",
		fmt.Sprintf(`{"body":"file","attachment_ids":[%q]}`, up.Attachment.ID)); code != http.StatusCreated {
		t.Fatalf("send: %d %s", code, raw)
	}

	// The blob lives under the mounted media directory.
	var files int
	_ = filepath.WalkDir(mediaDir, func(_ string, e os.DirEntry, _ error) error {
		if e != nil && !e.IsDir() {
			files++
		}
		return nil
	})
	if files != 1 {
		t.Fatalf("want 1 blob under %s, got %d", mediaDir, files)
	}

	fetchRange := func(t *testing.T, d *localDaemon, u string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, d.base+u, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=1000-1999")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("range fetch: %d %s", resp.StatusCode, body)
		}
		if want := fmt.Sprintf("bytes 1000-1999/%d", len(data)); resp.Header.Get("Content-Range") != want {
			t.Fatalf("Content-Range = %q, want %q", resp.Header.Get("Content-Range"), want)
		}
		if !bytes.Equal(body, data[1000:2000]) {
			t.Fatal("range fetch returned the wrong bytes")
		}
	}
	fetchRange(t, d, up.Attachment.URL)

	// Restart on the same database and media directory.
	d.stop()
	d = start()

	// The URL issued before the restart still works (signing key persisted).
	fetchRange(t, d, up.Attachment.URL)

	// So does a freshly issued one.
	code, raw := d.request(t, key, http.MethodPost, "/api/v1/attachments/urls", fmt.Sprintf(`{"ids":[%q]}`, up.Attachment.ID))
	if code != http.StatusOK {
		t.Fatalf("refresh urls: %d %s", code, raw)
	}
	var refreshed struct {
		URLs map[string]struct {
			URL string `json:"url"`
		} `json:"urls"`
	}
	if err := json.Unmarshal(raw, &refreshed); err != nil {
		t.Fatal(err)
	}
	u := refreshed.URLs[up.Attachment.ID].URL
	if u == "" {
		t.Fatalf("no refreshed url in %s", raw)
	}
	fetchRange(t, d, u)
}
