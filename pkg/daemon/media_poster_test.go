// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const testOBJ = "o Part\nv 0 0 0\nv 10 0 0\nv 0 10 0\nf 1 2 3\n"

func newPosterFixture(t *testing.T, blobs media.Store) *mediaFixture {
	t.Helper()
	f := newMediaFixture(t, blobs, MediaConfig{})
	f.mux.HandleFunc("PUT /api/v1/channels/{channel}/attachments/{id}/poster", f.rest.handlePutAttachmentPoster)
	f.mux.HandleFunc("GET /media/{id}/poster", f.media.handleServePoster)
	return f
}

func (f *mediaFixture) putPoster(user, channel, id string, data []byte) int {
	return f.do(user, http.MethodPut, "/api/v1/channels/"+channel+"/attachments/"+id+"/poster", bytes.NewReader(data), nil).Code
}

// posterURL is what the web app makes of a file's own link.
func posterURL(link string) string { return strings.Replace(link, "?", "/poster?", 1) }

func TestModelUploadKeepsItsType(t *testing.T) {
	f := newPosterFixture(t, nil)
	code, att := f.upload(t, "alice", "open", "part.obj", "", []byte(testOBJ))
	require.Equal(t, http.StatusCreated, code)
	require.Equal(t, "model/obj", att.ContentType)
	require.False(t, att.Inline)

	// The original downloads unchanged, whatever its link asks for.
	rec := f.do("", http.MethodGet, att.Url, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, testOBJ, rec.Body.String())
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"))

	// Content that is not a model gets no model's type, and neither does a picture.
	_, att = f.upload(t, "alice", "open", "part.stl", "model/stl", []byte("<html><script>alert(1)</script></html>"))
	require.Equal(t, media.OctetStream, att.ContentType)
	_, att = f.upload(t, "alice", "open", "part.stl", "model/stl", testPNG(t, 4, 4))
	require.Equal(t, "image/png", att.ContentType)
}

// A 3MF file beyond the limits is kept as the archive it is.
func TestZipBombIsStoredAsZip(t *testing.T) {
	f := newPosterFixture(t, nil)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("3D/3dmodel.model")
	require.NoError(t, err)
	_, err = w.Write([]byte("<model>"))
	require.NoError(t, err)
	_, err = w.Write(make([]byte, 32<<20))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	code, att := f.upload(t, "alice", "open", "bomb.3mf", "model/3mf", buf.Bytes())
	require.Equal(t, http.StatusCreated, code)
	require.Equal(t, "application/zip", att.ContentType)
}

func TestAttachmentPoster(t *testing.T) {
	f := newPosterFixture(t, nil)
	poster := testPNG(t, 64, 48)
	_, att := f.upload(t, "alice", "open", "part.obj", "", []byte(testOBJ))

	rec := f.do("", http.MethodGet, posterURL(att.Url), nil, nil)
	require.Equal(t, http.StatusNotFound, rec.Code, "no poster yet")

	require.Equal(t, http.StatusNotFound, f.putPoster("bob", "open", att.Id, poster), "someone else's upload")
	require.Equal(t, http.StatusBadRequest, f.putPoster("alice", "open", "nope", poster))
	require.Equal(t, http.StatusUnsupportedMediaType, f.putPoster("alice", "open", att.Id, []byte("<svg onload='x'/>")))
	require.Equal(t, http.StatusUnsupportedMediaType, f.putPoster("alice", "open", att.Id, testPNG(t, maxPosterDimension+1, 1)))
	require.Equal(t, http.StatusRequestEntityTooLarge, f.putPoster("alice", "open", att.Id, make([]byte, maxPosterBytes+1)))
	require.Equal(t, http.StatusNoContent, f.putPoster("alice", "open", att.Id, poster))

	rec = f.do("", http.MethodGet, posterURL(att.Url), nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, poster, rec.Body.Bytes())
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "sandbox")
	require.Contains(t, rec.Header().Get("Cache-Control"), "private")

	// Only with the signature of this file's link.
	require.Equal(t, http.StatusForbidden, f.do("", http.MethodGet, "/media/"+att.Id+"/poster", nil, nil).Code)
	require.Equal(t, http.StatusForbidden, f.do("", http.MethodGet, posterURL(att.Url)+"0", nil, nil).Code)
	_, other := f.upload(t, "alice", "open", "other.obj", "", []byte(testOBJ))
	swapped := strings.Replace(posterURL(other.Url), other.Id, att.Id, 1)
	require.Equal(t, http.StatusForbidden, f.do("", http.MethodGet, swapped, nil, nil).Code)

	// Sent, the file and its poster no longer change.
	body, err := json.Marshal(map[string]any{"body": "", "attachment_ids": []string{att.Id}})
	require.NoError(t, err)
	rec = f.do("alice", http.MethodPost, "/api/v1/channels/open/messages", bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
	require.Less(t, rec.Code, 300, rec.Body.String())
	require.Equal(t, http.StatusNotFound, f.putPoster("alice", "open", att.Id, poster))
	require.Equal(t, http.StatusOK, f.do("", http.MethodGet, posterURL(att.Url), nil, nil).Code)

	// Only models have one.
	_, pic := f.upload(t, "alice", "open", "shot.png", "image/png", poster)
	require.Equal(t, http.StatusUnprocessableEntity, f.putPoster("alice", "open", pic.Id, poster))
	require.Equal(t, http.StatusNotFound, f.do("", http.MethodGet, posterURL(pic.Url), nil, nil).Code)
}

func TestPosterGoesWithItsFile(t *testing.T) {
	blobs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	f := newPosterFixture(t, blobs)
	poster := testPNG(t, 8, 8)
	key := func(id string) string {
		a, err := f.store.GetAttachment(id)
		require.NoError(t, err)
		return posterKey(*a)
	}
	gone := func(key string) {
		t.Helper()
		_, err := blobs.Open(context.Background(), key)
		require.ErrorIs(t, err, media.ErrNotFound)
	}

	_, removed := f.upload(t, "alice", "open", "a.obj", "", []byte(testOBJ))
	require.Equal(t, http.StatusNoContent, f.putPoster("alice", "open", removed.Id, poster))
	k := key(removed.Id)
	require.Equal(t, http.StatusNoContent, f.do("alice", http.MethodDelete, "/api/v1/channels/open/attachments/"+removed.Id, nil, nil).Code)
	gone(k)

	_, stale := f.upload(t, "alice", "open", "b.obj", "", []byte(testOBJ))
	require.Equal(t, http.StatusNoContent, f.putPoster("alice", "open", stale.Id, poster))
	k = key(stale.Id)
	f.media.now = func() time.Time { return time.Now().Add(2 * DefaultMediaPendingTTL) }
	require.Equal(t, 1, f.media.sweepPending(context.Background()))
	gone(k)
}

// With object storage the poster still comes from the daemon.
func TestPosterOnS3(t *testing.T) {
	backend := s3mem.New()
	require.NoError(t, backend.CreateBucket("media"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	s3store, err := s3media.NewS3Store(s3media.S3Config{Config: s3util.Config{
		Bucket: "media", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "AKIATEST", SecretKey: "secret",
	}})
	require.NoError(t, err)
	f := newPosterFixture(t, s3store)
	_, att := f.upload(t, "alice", "open", "part.obj", "", []byte(testOBJ))
	a, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	link, _, err := f.media.url(context.Background(), *a, "attachment", true)
	require.NoError(t, err)

	require.Equal(t, http.StatusNotFound, f.do("", http.MethodGet, posterURL(link), nil, nil).Code)
	poster := testPNG(t, 8, 8)
	require.Equal(t, http.StatusNoContent, f.putPoster("alice", "open", att.Id, poster))
	rec := f.do("", http.MethodGet, posterURL(link), nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, poster, rec.Body.Bytes())
}
