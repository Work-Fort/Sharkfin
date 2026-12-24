// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/media"
)

// memStore is a third storage adapter the daemon knows nothing about. It
// keeps blobs in memory and serves them as seekable streams.
type memStore struct {
	mu    sync.Mutex
	blobs map[string][]byte
}

func newMemStore() *memStore { return &memStore{blobs: map[string][]byte{}} }

func (s *memStore) Backend() string { return "mem" }

func (s *memStore) Put(_ context.Context, key string, r io.Reader, _ int64, _ string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blobs[key] = b
	return nil
}

func (s *memStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.blobs, key)
	return nil
}

func (s *memStore) Open(_ context.Context, key string) (io.ReadSeekCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[key]
	if !ok {
		return nil, fmt.Errorf("%w: %q", media.ErrNotFound, key)
	}
	return nopSeekCloser{bytes.NewReader(b)}, nil
}

type nopSeekCloser struct{ *bytes.Reader }

func (nopSeekCloser) Close() error { return nil }

// presigningMemStore also hands out direct URLs, like a CDN-backed store.
type presigningMemStore struct{ *memStore }

func (presigningMemStore) Presign(_ context.Context, key string, _ time.Duration, _, _ string) (string, error) {
	return "https://cdn.example.test/" + key, nil
}

// TestMediaServesAnyStorePort serves attachments from an adapter the daemon
// has never heard of, through the storage port alone.
func TestMediaServesAnyStorePort(t *testing.T) {
	blobs := newMemStore()
	f := newMediaFixture(t, blobs, MediaConfig{})
	data := []byte("0123456789abcdef")

	code, att := f.upload(t, "alice", "open", "notes.txt", "text/plain", data)
	require.Equal(t, http.StatusCreated, code)

	rec := f.do("", http.MethodGet, att.Url, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, data, rec.Body.Bytes())
	etag := rec.Header().Get("ETag")
	require.NotEmpty(t, etag)

	rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"Range": "bytes=4-7"})
	require.Equal(t, http.StatusPartialContent, rec.Code)
	require.Equal(t, data[4:8], rec.Body.Bytes())
	require.Equal(t, fmt.Sprintf("bytes 4-7/%d", len(data)), rec.Header().Get("Content-Range"))

	rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"If-None-Match": etag})
	require.Equal(t, http.StatusNotModified, rec.Code)

	// A blob missing from the store is a 404, not a server error.
	a, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	require.NoError(t, blobs.Delete(context.Background(), a.ObjectKey))
	rec = f.do("", http.MethodGet, att.Url, nil, nil)
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// TestMediaURLUsesStorePresigner issues direct URLs from any store that can
// presign, and signed /media URLs when proxying is asked for.
func TestMediaURLUsesStorePresigner(t *testing.T) {
	blobs := presigningMemStore{newMemStore()}
	f := newMediaFixture(t, blobs, MediaConfig{})
	code, att := f.upload(t, "alice", "open", "notes.txt", "text/plain", []byte("hello"))
	require.Equal(t, http.StatusCreated, code)
	a, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	require.Equal(t, "https://cdn.example.test/"+a.ObjectKey, att.Url)

	f.media.cfg.S3Proxy = true
	u, _, err := f.media.URL(context.Background(), *a, "")
	require.NoError(t, err)
	require.Contains(t, u, "/media/"+att.Id+"?")
	rec := f.do("", http.MethodGet, u, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "hello", rec.Body.String())
}

// TestMediaRejectsUnservableStore fails fast for a store with no read path.
func TestMediaRejectsUnservableStore(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	_, err := NewMediaService(store, MediaConfig{Store: writeOnlyStore{}})
	require.Error(t, err)
}

type writeOnlyStore struct{}

func (writeOnlyStore) Backend() string { return "wo" }
func (writeOnlyStore) Put(context.Context, string, io.Reader, int64, string) error {
	return nil
}
func (writeOnlyStore) Delete(context.Context, string) error { return nil }

// TestMediaRefreshURLsProxy hands out same-origin /media URLs on request even
// when the store presigns, so the web app can fetch a document's bytes without
// relying on the bucket's CORS. The proxied response keeps the sandbox headers
// and the read check still applies.
func TestMediaRefreshURLsProxy(t *testing.T) {
	blobs := presigningMemStore{newMemStore()}
	f := newMediaFixture(t, blobs, MediaConfig{})
	_, att := f.upload(t, "alice", "dm-alice-bob", "notes.md", "text/markdown", []byte("# Notes"))
	payload, _ := json.Marshal(map[string]any{"body": "", "attachment_ids": []string{att.Id}})
	require.Equal(t, http.StatusCreated, f.do("alice", http.MethodPost, "/api/v1/channels/dm-alice-bob/messages", bytes.NewReader(payload), nil).Code)

	refresh := func(user string, proxy bool) map[string]*sharkfinv1.AttachmentUrl {
		body, _ := json.Marshal(map[string]any{"ids": []string{att.Id}, "disposition": "attachment", "proxy": proxy})
		rec := f.do(user, http.MethodPost, "/api/v1/attachments/urls", bytes.NewReader(body), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			URLs map[string]*sharkfinv1.AttachmentUrl `json:"urls"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		return resp.URLs
	}

	require.Contains(t, refresh("bob", false)[att.Id].Url, "https://cdn.example.test/")
	u := refresh("bob", true)[att.Id].Url
	require.True(t, strings.HasPrefix(u, "/media/"+att.Id+"?"), u)
	require.Empty(t, refresh("eve", true), "eve is outside the DM")

	rec := f.do("", http.MethodGet, u, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "# Notes", rec.Body.String())
	require.Equal(t, "default-src 'none'; sandbox", rec.Header().Get("Content-Security-Policy"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
}
