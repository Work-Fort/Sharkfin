// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media/s3fake"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// fakeQuota is a Fort's quota, as the interface asks for it.
type fakeQuota struct {
	mu        sync.Mutex
	limit     int64
	reserved  map[string]int64
	committed map[string]int64
	fail      error
}

func newFakeQuota(limit int64) *fakeQuota {
	return &fakeQuota{limit: limit, reserved: map[string]int64{}, committed: map[string]int64{}}
}

func (q *fakeQuota) Reserve(_ context.Context, key string, size int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	used := size
	for _, m := range []map[string]int64{q.reserved, q.committed} {
		for _, n := range m {
			used += n
		}
	}
	if used > q.limit {
		return fmt.Errorf("fort: %w", media.ErrQuotaExceeded)
	}
	q.reserved[key] = size
	return q.fail
}

func (q *fakeQuota) Commit(_ context.Context, key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.fail != nil {
		return q.fail
	}
	if n, ok := q.reserved[key]; ok {
		q.committed[key] = n
		delete(q.reserved, key)
	}
	return nil
}

func (q *fakeQuota) Release(_ context.Context, key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.reserved, key)
	delete(q.committed, key)
	return nil
}

func (q *fakeQuota) setFail(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.fail = err
}

func (q *fakeQuota) usage() (reserved, committed int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for n := range maps.Values(q.reserved) {
		reserved += n
	}
	for n := range maps.Values(q.committed) {
		committed += n
	}
	return reserved, committed
}

// directFixture is a server whose files only pass between clients and the store.
type directFixture struct {
	*mediaFixture
	t     *testing.T
	s3    *s3fake.Server
	quota *fakeQuota
	clock time.Time
}

func newDirectFixture(t *testing.T) *directFixture {
	t.Helper()
	s3, quota := s3fake.New(t), newFakeQuota(1<<20)
	f := &directFixture{mediaFixture: newMediaFixture(t, s3.Store, MediaConfig{DirectOnly: true, Quota: quota}), t: t, s3: s3, quota: quota, clock: time.Now()}
	f.media.now = func() time.Time { return f.clock }
	// Any temporary file would fail.
	f.media.cfg.TempDir = filepath.Join(t.TempDir(), "missing")
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/attachments/direct-uploads", f.rest.handleInitDirectUpload)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/attachments/direct-uploads/{upload_id}/commit", f.rest.handleCommitDirectUpload)
	f.mux.HandleFunc("GET /api/v1/attachments/{id}", f.rest.handleGetAttachment)
	f.mux.HandleFunc("PUT /api/v1/channels/{channel}/attachments/{id}/poster", f.rest.handlePutAttachmentPoster)
	f.mux.HandleFunc("GET /media/{id}/html-preview", f.media.handleHTMLPreview)
	f.mux.HandleFunc("GET /media/{id}/poster", f.media.handleServePoster)
	return f
}

func (f *directFixture) post(user, path string, m proto.Message) *httptest.ResponseRecorder {
	f.t.Helper()
	body, err := wire.Marshal(m)
	require.NoError(f.t, err)
	return f.do(user, http.MethodPost, path, bytes.NewReader(body), nil)
}

func (f *directFixture) init(filename, contentType string, size int) *sharkfinv1.InitDirectUploadResponse {
	f.t.Helper()
	rec := f.post("alice", "/api/v1/channels/open/attachments/direct-uploads",
		&sharkfinv1.InitDirectUploadRequest{Filename: filename, DeclaredContentType: contentType, SizeBytes: int64(size)})
	require.Equal(f.t, http.StatusCreated, rec.Code, rec.Body.String())
	out := &sharkfinv1.InitDirectUploadResponse{}
	require.NoError(f.t, wire.Unmarshal(rec.Body.Bytes(), out))
	return out
}

// put sends a file as a browser does: with the signed headers, the length from the
// body, and no credentials.
func (f *directFixture) put(up *sharkfinv1.InitDirectUploadResponse, data []byte) int {
	f.t.Helper()
	req, err := http.NewRequest(up.Method, up.UploadUrl, bytes.NewReader(data))
	require.NoError(f.t, err)
	for k, v := range up.Headers {
		if k != "Content-Length" {
			req.Header.Set(k, v)
		}
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(f.t, err)
	require.NoError(f.t, res.Body.Close())
	return res.StatusCode
}

func (f *directFixture) commitAs(user, channel, id string) *httptest.ResponseRecorder {
	return f.post(user, "/api/v1/channels/"+channel+"/attachments/direct-uploads/"+id+"/commit", &sharkfinv1.CommitDirectUploadRequest{})
}

func (f *directFixture) commit(up *sharkfinv1.InitDirectUploadResponse) (int, *sharkfinv1.Attachment) {
	f.t.Helper()
	rec := f.commitAs("alice", "open", up.UploadId)
	out := &sharkfinv1.UploadAttachmentResponse{}
	if rec.Code < 300 {
		require.NoError(f.t, json.Unmarshal(rec.Body.Bytes(), out))
	}
	return rec.Code, out.Attachment
}

func (f *directFixture) directUpload(filename, contentType string, data []byte) (*sharkfinv1.InitDirectUploadResponse, *sharkfinv1.Attachment) {
	f.t.Helper()
	up := f.init(filename, contentType, len(data))
	require.Equal(f.t, http.StatusOK, f.put(up, data))
	code, a := f.commit(up)
	require.Equal(f.t, http.StatusCreated, code)
	return up, a
}

func (f *directFixture) fetch(link string) (*http.Response, []byte) {
	f.t.Helper()
	res, err := http.Get(link)
	require.NoError(f.t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	require.NoError(f.t, err)
	return res, data
}

func (f *directFixture) requireUsage(reserved, committed int) {
	f.t.Helper()
	r, c := f.quota.usage()
	require.EqualValues(f.t, reserved, r, "reserved")
	require.EqualValues(f.t, committed, c, "committed")
}

// serverBytes adds up the file bytes that passed between Sharkfin and the store.
func serverBytes(calls []s3fake.Call) (sent, read int64) {
	for _, c := range calls {
		if !c.Presigned {
			sent += c.In
			if c.Method == http.MethodGet {
				read += c.Out
			}
		}
	}
	return sent, read
}

func stagingKey(up *sharkfinv1.InitDirectUploadResponse) string { return stagingPrefix + up.UploadId }

func TestDirectObjectUploadContract(t *testing.T) {
	t.Run("init, put, commit, get, delete", func(t *testing.T) {
		f := newDirectFixture(t)
		html := []byte("<!DOCTYPE html><script>alert(1)</script>" + strings.Repeat(" ", 20_000))
		video := bytes.Repeat([]byte("v"), 30_000)
		picture := append(testPNG(t, 64, 32), make([]byte, 20_000)...)
		require.Contains(t, f.do("alice", http.MethodGet, "/api/v1/media/config", nil, nil).Body.String(), `"direct_upload":true`)
		for _, c := range []struct {
			name, declared string
			data           []byte
			wantType       string
			wantDisp       string
			reads          int64 // what Sharkfin reads of it
		}{
			{"page.html", "text/html", html, "application/octet-stream", "attachment", 0},
			{"clip.mp4", "video/mp4", video, "video/mp4", "attachment", 0},
			{"notes.md", "", []byte("# Notes"), "text/plain", "attachment", 0},
			{"shot.png", "image/png", picture, "image/png", "inline", 4096},
		} {
			f.s3.Calls()
			up := f.init(c.name, c.declared, len(c.data))
			require.Equal(t, map[string]string{
				"Content-Length": fmt.Sprint(len(c.data)), "Content-Type": "application/octet-stream", "If-None-Match": "*",
			}, up.Headers)
			require.Equal(t, http.MethodPut, up.Method)
			require.NotContains(t, up.UploadUrl, c.name, "the key says nothing about the file")
			require.Equal(t, http.StatusOK, f.put(up, c.data))
			f.requireUsage(len(c.data), 0)
			code, a := f.commit(up)
			require.Equal(t, http.StatusCreated, code)
			f.requireUsage(0, len(c.data))
			require.Equal(t, c.wantType, a.ContentType, c.name)
			require.EqualValues(t, len(c.data), a.SizeBytes)
			row, err := f.store.GetAttachment(a.Id)
			require.NoError(t, err)
			require.Empty(t, row.SHA256, "nobody checked a digest")
			require.Equal(t, []string{blobPrefix + a.Id}, f.s3.Keys())
			if c.reads > 0 {
				require.EqualValues(t, 64, a.GetWidth())
			}

			// Every link leads to the store, those to this server by a redirect.
			proxied := &sharkfinv1.AttachmentDetails{}
			rec := f.do("alice", http.MethodGet, "/api/v1/attachments/"+a.Id+"?proxy=true", nil, nil)
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), proxied))
			link := proxied.Url
			if c.name == "page.html" {
				require.NotContains(t, link, "/media/", "an HTML file has no page here")
			} else {
				rec = f.do("", http.MethodGet, link, nil, nil)
				require.Equal(t, http.StatusFound, rec.Code)
				require.Empty(t, rec.Body.Bytes())
				link = rec.Header().Get("Location")
			}
			for _, u := range []string{a.Url, link} {
				res, data := f.fetch(u)
				require.Equal(t, http.StatusOK, res.StatusCode)
				require.True(t, bytes.Equal(c.data, data))
				require.Equal(t, c.wantType, res.Header.Get("Content-Type"))
				require.True(t, strings.HasPrefix(res.Header.Get("Content-Disposition"), c.wantDisp), c.name)
			}
			sent, read := serverBytes(f.s3.Calls())
			require.Zero(t, sent)
			require.Equal(t, c.reads, read, c.name)

			require.Equal(t, http.StatusNoContent, f.do("alice", http.MethodDelete, "/api/v1/channels/open/attachments/"+a.Id, nil, nil).Code)
			require.Empty(t, f.s3.Keys())
			f.requireUsage(0, 0)
		}
		left, err := filepath.Glob(filepath.Join(os.TempDir(), "sharkfin-upload-*"))
		require.NoError(t, err)
		require.Empty(t, left)
	})

	t.Run("nothing else relays bytes", func(t *testing.T) {
		f := newDirectFixture(t)
		_, a := f.directUpload("page.html", "text/html", []byte("<html>hi"))
		signed := f.media.signer.Path(a.Id, f.clock.Add(time.Hour), "attachment")
		rec := f.do("", http.MethodGet, strings.Replace(signed, "?", "/html-preview?", 1), nil, map[string]string{"Sec-Fetch-Dest": "iframe"})
		require.Equal(t, http.StatusFound, rec.Code)
		require.Empty(t, rec.Body.Bytes())
		res, _ := f.fetch(rec.Header().Get("Location"))
		require.True(t, strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment"))

		code, _ := f.upload(t, "alice", "open", "a.txt", "text/plain", []byte("hi"))
		require.Equal(t, http.StatusConflict, code, "the other upload would pass through here")

		// A poster is small and stays in memory.
		_, model := f.directUpload("part.stl", "", bytes.Repeat([]byte("s"), 200))
		require.Equal(t, "model/stl", model.ContentType)
		poster := testPNG(t, 8, 8)
		require.Equal(t, http.StatusNoContent, f.do("alice", http.MethodPut, "/api/v1/channels/open/attachments/"+model.Id+"/poster", bytes.NewReader(poster), nil).Code)
		signed = f.media.signer.Path(model.Id, f.clock.Add(time.Hour), "attachment")
		rec = f.do("", http.MethodGet, strings.Replace(signed, "?", "/poster?", 1), nil, nil)
		require.Equal(t, http.StatusFound, rec.Code)
		_, data := f.fetch(rec.Header().Get("Location"))
		require.Equal(t, poster, data)
		_, zip := f.directUpload("part.3mf", "model/3mf", []byte("PK"))
		require.Equal(t, "application/octet-stream", zip.ContentType, "the app would unpack it unchecked")
	})

	t.Run("a tampered or repeated put is refused", func(t *testing.T) {
		f := newDirectFixture(t)
		up := f.init("a.txt", "text/plain", 5)
		require.Equal(t, http.StatusForbidden, f.put(up, []byte("123456")))
		require.Equal(t, http.StatusForbidden, f.put(up, []byte("1234")))
		code, _ := f.commit(up)
		require.Equal(t, http.StatusConflict, code, "nothing is there yet")
		require.Equal(t, http.StatusOK, f.put(up, []byte("first")))
		require.Equal(t, http.StatusPreconditionFailed, f.put(up, []byte("other")), "of the same size")
		code, a := f.commit(up)
		require.Equal(t, http.StatusCreated, code)
		// Late, the staging key is free again, but the file isn't there any more.
		require.Equal(t, http.StatusOK, f.put(up, []byte("other")))
		code, again := f.commit(up)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, a.Id, again.Id)
		data, _ := f.s3.Object(blobPrefix + a.Id)
		require.Equal(t, "first", string(data))
	})

	t.Run("only the checked object is copied", func(t *testing.T) {
		f := newDirectFixture(t)
		picture := testPNG(t, 4, 4)
		evil := append([]byte("<html><script>"), make([]byte, len(picture)-14)...)
		up := f.init("a.png", "image/png", len(picture))
		require.Equal(t, http.StatusOK, f.put(up, picture))
		f.s3.Before(func(c s3fake.Call) int {
			if c.Method == "COPY" {
				f.s3.SetObject(stagingKey(up), evil)
			}
			return 0
		})
		// The first copy is refused, and the second commit checks what is there now.
		code, a := f.commit(up)
		require.Equal(t, http.StatusCreated, code)
		require.Equal(t, "application/octet-stream", a.ContentType)
		require.False(t, a.Inline)
		res, _ := f.fetch(a.Url)
		require.True(t, strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment"))
	})

	t.Run("a spoofed picture is a download", func(t *testing.T) {
		f := newDirectFixture(t)
		for _, body := range []string{"<!DOCTYPE html><script>1</script>", `<svg xmlns="http://www.w3.org/2000/svg" onload="x()"/>`} {
			_, a := f.directUpload("a.png", "image/png", []byte(body))
			require.Equal(t, "application/octet-stream", a.ContentType)
			require.False(t, a.Inline)
			res, _ := f.fetch(a.Url)
			require.True(t, strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment"))
			require.Equal(t, "application/octet-stream", res.Header.Get("Content-Type"))
		}
	})

	t.Run("commits are repeatable, and not after a delete", func(t *testing.T) {
		f := newDirectFixture(t)
		up := f.init("a.png", "image/png", len(testPNG(t, 4, 4)))
		require.Equal(t, http.StatusOK, f.put(up, testPNG(t, 4, 4)))
		var wg sync.WaitGroup
		var mu sync.Mutex
		ids, codes := map[string]bool{}, map[int]int{}
		for range 8 {
			wg.Go(func() {
				rec := f.commitAs("alice", "open", up.UploadId)
				out := &sharkfinv1.UploadAttachmentResponse{}
				_ = json.Unmarshal(rec.Body.Bytes(), out)
				mu.Lock()
				defer mu.Unlock()
				codes[rec.Code]++
				ids[out.GetAttachment().GetId()] = true
			})
		}
		wg.Wait()
		require.Equal(t, map[int]int{http.StatusCreated: 1, http.StatusOK: 7}, codes)
		require.Len(t, ids, 1)
		_, a := f.commit(up)
		require.Equal(t, http.StatusNoContent, f.do("alice", http.MethodDelete, "/api/v1/channels/open/attachments/"+a.Id, nil, nil).Code)
		code, _ := f.commit(up)
		require.Equal(t, http.StatusNotFound, code, "a deleted file doesn't come back")
		f.requireUsage(0, 0)
		f.clock = f.clock.Add(time.Hour)
		f.media.sweep(t.Context())
		require.Empty(t, f.s3.Keys())
	})

	t.Run("a storage failure loses nothing", func(t *testing.T) {
		f := newDirectFixture(t)
		up := f.init("a.txt", "", 5)
		require.Equal(t, http.StatusOK, f.put(up, []byte("hello")))
		for _, method := range []string{http.MethodHead, "COPY"} {
			for _, status := range []int{http.StatusForbidden, http.StatusNotImplemented} {
				f.s3.Before(func(c s3fake.Call) int {
					if c.Method == method {
						return status
					}
					return 0
				})
				code, _ := f.commit(up)
				require.Equal(t, http.StatusServiceUnavailable, code)
				f.media.sweep(t.Context())
				require.Equal(t, []string{stagingKey(up)}, f.s3.Keys())
				f.requireUsage(5, 0)
			}
		}
		f.s3.Before(nil)
		code, _ := f.commit(up)
		require.Equal(t, http.StatusCreated, code)
	})

	t.Run("an interrupted copy is finished", func(t *testing.T) {
		for _, stagingGone := range []bool{false, true} {
			f := newDirectFixture(t)
			up := f.init("a.png", "image/png", len(testPNG(t, 4, 4)))
			require.Equal(t, http.StatusOK, f.put(up, testPNG(t, 4, 4)))
			u, err := f.store.GetDirectUpload(t.Context(), up.UploadId)
			require.NoError(t, err)
			_, _, _, err = f.media.promoteUpload(t.Context(), u) // and then the server stopped
			require.NoError(t, err)
			if stagingGone {
				require.NoError(t, f.s3.Store.Delete(t.Context(), u.StagingKey))
			}
			code, a := f.commit(up)
			require.Equal(t, http.StatusCreated, code)
			require.Equal(t, "image/png", a.ContentType)
			require.Equal(t, []string{u.ObjectKey}, f.s3.Keys())
			f.requireUsage(0, int(u.SizeBytes))
		}
	})

	t.Run("who may upload and commit", func(t *testing.T) {
		f := newDirectFixture(t)
		init := func(user, channel string) int {
			return f.post(user, "/api/v1/channels/"+channel+"/attachments/direct-uploads", &sharkfinv1.InitDirectUploadRequest{Filename: "a", SizeBytes: 1}).Code
		}
		require.Equal(t, http.StatusForbidden, init("eve", "secret"))
		require.Equal(t, http.StatusNotFound, init("alice", "nowhere"))
		up := f.init("a.txt", "", 5)
		require.Equal(t, http.StatusOK, f.put(up, []byte("hello")))
		f.s3.Calls()
		require.Equal(t, http.StatusNotFound, f.commitAs("bob", "open", up.UploadId).Code, "not theirs")
		require.Equal(t, http.StatusNotFound, f.commitAs("alice", "secret", up.UploadId).Code, "to another channel")
		require.Equal(t, http.StatusNotFound, f.commitAs("alice", "open", "upl_x").Code)
		require.Equal(t, http.StatusNotFound, f.commitAs("alice", "open", "..%2Fblobs%2Fatt_1").Code)
		require.Empty(t, f.s3.Calls(), "nothing is asked of the store")
		// The URL of one key works for no other.
		other := proto.Clone(up).(*sharkfinv1.InitDirectUploadResponse)
		for _, key := range []string{"pending/other", "blobs/att_1"} {
			other.UploadUrl = strings.Replace(up.UploadUrl, stagingKey(up), key, 1)
			require.Equal(t, http.StatusForbidden, f.put(other, []byte("hello")))
		}
		other.UploadUrl = strings.Replace(up.UploadUrl, "/fort-a/", "/fort-b/", 1)
		require.Equal(t, http.StatusForbidden, f.put(other, []byte("hello")))

		// Write access counts at the commit too.
		_, err := f.store.SetChannelArchived(f.ids["open"], true, mustIdentity(t, f.store, "root"))
		require.NoError(t, err)
		require.Equal(t, http.StatusConflict, f.commitAs("alice", "open", up.UploadId).Code)
	})

	t.Run("bad requests", func(t *testing.T) {
		f := newDirectFixture(t)
		for want, reqs := range map[int][]*sharkfinv1.InitDirectUploadRequest{
			http.StatusBadRequest: {
				{Filename: "a"}, {Filename: "a", SizeBytes: -1}, {Filename: "a", SizeBytes: 1, Sha256: "abc"},
				{Filename: "a", SizeBytes: 1, Width: proto.Int32(0)}, {Filename: "a", SizeBytes: 1, DurationMs: proto.Int64(-1)},
				{Filename: "a", SizeBytes: 1, DeclaredContentType: strings.Repeat("a", 256)},
			},
			http.StatusRequestEntityTooLarge: {{Filename: "a", SizeBytes: f.media.MaxUpload() + 1}},
		} {
			for _, req := range reqs {
				require.Equal(t, want, f.post("alice", "/api/v1/channels/open/attachments/direct-uploads", req).Code, req)
			}
		}
		f.requireUsage(0, 0)
		f.clock = f.clock.Add(time.Hour)
		for range mediaUploadsPerMinute {
			f.init("a", "", 1)
		}
		rec := f.post("alice", "/api/v1/channels/open/attachments/direct-uploads", &sharkfinv1.InitDirectUploadRequest{Filename: "a", SizeBytes: 1})
		require.Equal(t, http.StatusTooManyRequests, rec.Code)
	})

	t.Run("concurrent uploads share the quota", func(t *testing.T) {
		f := newDirectFixture(t)
		f.quota.limit = 350
		var wg sync.WaitGroup
		var mu sync.Mutex
		codes := map[int]int{}
		for range 10 {
			wg.Go(func() {
				rec := f.post("alice", "/api/v1/channels/open/attachments/direct-uploads", &sharkfinv1.InitDirectUploadRequest{Filename: "a", SizeBytes: 100})
				mu.Lock()
				defer mu.Unlock()
				codes[rec.Code]++
			})
		}
		wg.Wait()
		require.Equal(t, map[int]int{http.StatusCreated: 3, http.StatusInsufficientStorage: 7}, codes)
		f.requireUsage(300, 0)
		f.clock = f.clock.Add(time.Hour)
		f.media.sweep(t.Context())
		f.requireUsage(0, 0)

		// An answer that was lost may have reserved: the end of the upload releases it.
		f.quota.setFail(errors.New("timeout"))
		rec := f.post("alice", "/api/v1/channels/open/attachments/direct-uploads", &sharkfinv1.InitDirectUploadRequest{Filename: "a", SizeBytes: 100})
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		f.requireUsage(100, 0)
		f.quota.setFail(nil)
		f.clock = f.clock.Add(time.Hour)
		f.media.sweep(t.Context())
		f.requireUsage(0, 0)
	})

	t.Run("the quota hears of a commit later", func(t *testing.T) {
		f := newDirectFixture(t)
		f.quota.setFail(nil)
		up := f.init("a.txt", "", 5)
		require.Equal(t, http.StatusOK, f.put(up, []byte("hello")))
		f.quota.setFail(errors.New("down"))
		code, _ := f.commit(up)
		require.Equal(t, http.StatusCreated, code)
		f.requireUsage(5, 0)
		f.clock = f.clock.Add(48 * time.Hour)
		f.media.sweepDirectUploads(t.Context())
		f.requireUsage(5, 0)
		f.quota.setFail(nil)
		f.media.sweepDirectUploads(t.Context())
		f.requireUsage(0, 5)
	})

	t.Run("the reaper takes pending keys and no others", func(t *testing.T) {
		f := newDirectFixture(t)
		kept, a := f.directUpload("keep.txt", "", []byte("keep"))
		_, _, err := f.store.SendMessageWithAttachments(f.ids["open"], mustIdentity(t, f.store, "alice"), "hi", nil, nil, nil, []string{a.Id})
		require.NoError(t, err)
		abandoned := f.init("a.txt", "", 5)
		require.Equal(t, http.StatusOK, f.put(abandoned, []byte("hello")))
		f.media.sweep(t.Context())
		require.Len(t, f.s3.Keys(), 2, "it still has time")

		f.clock = f.clock.Add(35 * time.Minute)
		code, _ := f.commit(abandoned)
		require.Equal(t, http.StatusNotFound, code, "too late to commit")
		f.clock = f.clock.Add(25 * time.Minute)
		f.s3.Before(func(c s3fake.Call) int {
			if c.Method == http.MethodDelete {
				return http.StatusForbidden
			}
			return 0
		})
		f.media.sweep(t.Context())
		require.Len(t, f.s3.Keys(), 2)
		f.requireUsage(5, 4)
		f.s3.Before(nil)
		f.media.sweep(t.Context())
		require.Equal(t, []string{blobPrefix + a.Id}, f.s3.Keys())
		f.requireUsage(0, 4)

		// Uploads that began in time and arrived after that.
		f.s3.SetObject(stagingKey(abandoned), []byte("hello"))
		f.s3.SetObject(stagingKey(kept), []byte("late"))
		f.clock = f.clock.Add(directLateAfter)
		f.media.sweep(t.Context())
		require.Equal(t, []string{blobPrefix + a.Id}, f.s3.Keys())
	})

	t.Run("a deletion survives a failure", func(t *testing.T) {
		f := newDirectFixture(t)
		_, a := f.directUpload("a.txt", "", []byte("hello"))
		f.s3.Before(func(c s3fake.Call) int {
			if c.Method == http.MethodDelete {
				return http.StatusForbidden
			}
			return 0
		})
		require.Equal(t, http.StatusNoContent, f.do("alice", http.MethodDelete, "/api/v1/channels/open/attachments/"+a.Id, nil, nil).Code)
		f.requireUsage(0, 5)
		f.s3.Before(nil)
		f.media.sweep(t.Context())
		require.Empty(t, f.s3.Keys())
		f.requireUsage(0, 0)
	})

	t.Run("other storage takes the file itself", func(t *testing.T) {
		for name, cfg := range map[string]MediaConfig{"fs": {}, "db": {Database: true}, "s3 proxy": {S3Proxy: true}} {
			var blobs media.Store
			if cfg.S3Proxy {
				blobs = s3fake.New(t).Store
			}
			f := newMediaFixture(t, blobs, cfg)
			if cfg.Database {
				cfg.TempDir = t.TempDir()
				m, err := NewMediaService(f.store, cfg)
				require.NoError(t, err)
				require.Equal(t, "db", m.cfg.Store.Backend())
				*f.media = *m
			}
			f.mux.HandleFunc("POST /api/v1/channels/{channel}/attachments/direct-uploads", f.rest.handleInitDirectUpload)
			require.Contains(t, f.do("alice", http.MethodGet, "/api/v1/media/config", nil, nil).Body.String(), `"direct_upload":false`, name)
			rec := f.do("alice", http.MethodPost, "/api/v1/channels/open/attachments/direct-uploads", strings.NewReader(`{"filename":"a","size_bytes":"1"}`), nil)
			require.Equal(t, http.StatusNotImplemented, rec.Code, name)
			data := testPNG(t, 4, 4)
			code, a := f.upload(t, "alice", "open", "a.png", "image/png", data)
			require.Equal(t, http.StatusCreated, code, name)
			rec = f.do("", http.MethodGet, a.Url, nil, map[string]string{"Range": "bytes=0-3"})
			require.Equal(t, http.StatusPartialContent, rec.Code, name)
			require.Equal(t, data[:4], rec.Body.Bytes(), name)
			rec = f.do("", http.MethodGet, a.Url, nil, nil)
			require.Equal(t, data, rec.Body.Bytes(), name)
		}
	})

	t.Run("configuration", func(t *testing.T) {
		store, _, _ := notifTestSetup(t)
		s3 := s3fake.New(t).Store
		for _, cfg := range []MediaConfig{
			{Store: newMemStore(), DirectOnly: true}, {Store: s3, DirectOnly: true, S3Proxy: true}, {Store: s3, Quota: newFakeQuota(1)},
		} {
			_, err := NewMediaService(store, cfg)
			require.Error(t, err)
		}
	})
}

func mustIdentity(t *testing.T, store domain.Store, username string) string {
	t.Helper()
	i, err := store.GetIdentityByUsername(username)
	require.NoError(t, err)
	return i.ID
}
