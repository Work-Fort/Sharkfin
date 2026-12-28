// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

type mediaFixture struct {
	store domain.Store
	media *MediaService
	rest  *RESTHandler
	mux   *http.ServeMux
	ids   map[string]int64
}

func newMediaFixture(t *testing.T, blobs media.Store, cfg MediaConfig) *mediaFixture {
	t.Helper()
	store, hub, _ := notifTestSetup(t)
	ids := membershipFixture(t, store)
	if blobs == nil {
		fs, err := media.NewFSStore(t.TempDir())
		require.NoError(t, err)
		blobs = fs
	}
	cfg.Store = blobs
	cfg.TempDir = t.TempDir()
	m, err := NewMediaService(store, cfg)
	require.NoError(t, err)
	hub.SetMedia(m)

	rest := NewRESTHandler(store, hub, nil)
	rest.SetMedia(m)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/attachments", rest.handleUploadAttachment)
	mux.HandleFunc("DELETE /api/v1/channels/{channel}/attachments/{id}", rest.handleDeletePendingAttachment)
	mux.HandleFunc("POST /api/v1/attachments/urls", rest.handleAttachmentURLs)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	mux.HandleFunc("GET /api/v1/media/config", rest.handleMediaConfig)
	mux.HandleFunc("GET /media/{id}", m.handleServe)
	return &mediaFixture{store: store, media: m, rest: rest, mux: mux, ids: ids}
}

func (f *mediaFixture) do(user, method, target string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if user != "" {
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
			ID: "uuid-" + user, Username: user, DisplayName: user, Type: "user",
		}))
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *mediaFixture) upload(t *testing.T, user, channel, filename, contentType string, data []byte) (int, *sharkfinv1.Attachment) {
	t.Helper()
	rec := f.do(user, http.MethodPost, "/api/v1/channels/"+channel+"/attachments?filename="+url.QueryEscape(filename),
		bytes.NewReader(data), map[string]string{"Content-Type": contentType})
	var resp struct {
		Attachment sharkfinv1.Attachment `json:"attachment"`
	}
	if rec.Code == http.StatusCreated {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	}
	return rec.Code, &resp.Attachment
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestMediaUploadServeAndSend(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	pngBytes := testPNG(t, 64, 32)

	code, att := f.upload(t, "alice", "open", "../../shot.png", "image/png", pngBytes)
	require.Equal(t, http.StatusCreated, code)
	require.True(t, media.ValidAttachmentID(att.Id))
	require.Equal(t, "shot.png", att.Filename)
	require.Equal(t, "image/png", att.ContentType)
	require.True(t, att.Inline)
	require.EqualValues(t, 64, *att.Width)
	require.EqualValues(t, 32, *att.Height)
	require.True(t, strings.HasPrefix(att.Url, "/media/"+att.Id+"?"), att.Url)
	exp, err := time.Parse(time.RFC3339, att.UrlExpiresAt)
	require.NoError(t, err)
	require.Greater(t, time.Until(exp), DefaultMediaImageTTL-time.Minute)

	// Serving: signed URL, no session, safe headers, Range support.
	rec := f.do("", http.MethodGet, att.Url, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, pngBytes, rec.Body.Bytes())
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "sandbox")
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline"))
	require.Contains(t, rec.Header().Get("Cache-Control"), "private")
	etag := rec.Header().Get("ETag")
	require.NotEmpty(t, etag)

	rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"Range": "bytes=0-3"})
	require.Equal(t, http.StatusPartialContent, rec.Code)
	require.Equal(t, pngBytes[:4], rec.Body.Bytes())
	require.Equal(t, fmt.Sprintf("bytes 0-3/%d", len(pngBytes)), rec.Header().Get("Content-Range"))

	rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"If-None-Match": etag})
	require.Equal(t, http.StatusNotModified, rec.Code)

	// Tampered signature, swapped id and forged disposition are rejected.
	require.Equal(t, http.StatusForbidden, f.do("", http.MethodGet, att.Url+"x", nil, nil).Code)
	require.Equal(t, http.StatusForbidden, f.do("", http.MethodGet, strings.Replace(att.Url, "disp=inline", "disp=attachment", 1), nil, nil).Code)

	// Expired URLs are rejected.
	f.media.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	require.Equal(t, http.StatusForbidden, f.do("", http.MethodGet, att.Url, nil, nil).Code)
	f.media.now = time.Now

	// Attachment-only message; the same upload can't be sent twice.
	send := func(user, body string, ids ...string) int {
		payload, _ := json.Marshal(map[string]any{"body": body, "attachment_ids": ids})
		return f.do(user, http.MethodPost, "/api/v1/channels/open/messages", bytes.NewReader(payload), nil).Code
	}
	require.Equal(t, http.StatusBadRequest, send("bob", "", att.Id), "someone else's upload")
	require.Equal(t, http.StatusBadRequest, send("alice", "", "not-an-id"))
	require.Equal(t, http.StatusBadRequest, send("alice", ""), "empty body and no attachments")
	require.Equal(t, http.StatusCreated, send("alice", "", att.Id))
	require.Equal(t, http.StatusBadRequest, send("alice", "again", att.Id))

	rec = f.do("bob", http.MethodGet, "/api/v1/channels/open/messages", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var msgs []struct {
		Body        string                   `json:"body"`
		Attachments []*sharkfinv1.Attachment `json:"attachments"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &msgs))
	require.Len(t, msgs, 1)
	require.Empty(t, msgs[0].Body)
	require.Len(t, msgs[0].Attachments, 1)
	require.Equal(t, att.Id, msgs[0].Attachments[0].Id)
	require.NotEmpty(t, msgs[0].Attachments[0].Url)

	// Stable URLs within the expiry window keep browser caches warm.
	rec2 := f.do("bob", http.MethodGet, "/api/v1/channels/open/messages", nil, nil)
	var msgs2 []struct {
		Attachments []*sharkfinv1.Attachment `json:"attachments"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &msgs2))
	require.Equal(t, msgs[0].Attachments[0].Url, msgs2[0].Attachments[0].Url)
}

func TestMediaActiveContentIsForcedDownload(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	code, att := f.upload(t, "alice", "open", "evil.png", "image/png", []byte("<html><script>alert(1)</script></html>"))
	require.Equal(t, http.StatusCreated, code)
	require.Equal(t, media.OctetStream, att.ContentType)
	require.False(t, att.Inline)
	require.Contains(t, att.Url, "disp=attachment")

	rec := f.do("", http.MethodGet, att.Url, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, media.OctetStream, rec.Header().Get("Content-Type"))
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"))

	// Even a URL signed for inline can't inline a non-allowlisted type.
	exp := time.Now().Add(time.Minute)
	rec = f.do("", http.MethodGet, f.media.signer.Path(att.Id, exp, "inline"), nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"))

	code, svg := f.upload(t, "alice", "open", "x.svg", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	require.Equal(t, http.StatusCreated, code)
	require.False(t, svg.Inline)
}

// TestMediaAPKUploadIsInstallableDownload keeps Android packages typed as
// APKs so Android DownloadManager/WebView saves them as installable .apk files.
func TestMediaAPKUploadIsInstallableDownload(t *testing.T) {
	const apk = "application/vnd.android.package-archive"
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range []string{"AndroidManifest.xml", "classes.dex", "resources.arsc"} {
		w, err := z.Create(name)
		require.NoError(t, err)
		_, _ = w.Write([]byte("x"))
	}
	require.NoError(t, z.Close())
	apkBytes := buf.Bytes()

	f := newMediaFixture(t, nil, MediaConfig{})
	for _, declared := range []string{media.OctetStream, apk} {
		code, att := f.upload(t, "alice", "open", "scope-v1.0.0.apk", declared, apkBytes)
		require.Equal(t, http.StatusCreated, code, declared)
		require.Equal(t, "scope-v1.0.0.apk", att.Filename)
		require.Equal(t, apk, att.ContentType, declared)
		require.False(t, att.Inline)
		require.Contains(t, att.Url, "disp=attachment")

		rec := f.do("", http.MethodGet, att.Url, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, apkBytes, rec.Body.Bytes())
		require.Equal(t, apk, rec.Header().Get("Content-Type"))
		disp, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		require.NoError(t, err)
		require.Equal(t, "attachment", disp)
		require.Equal(t, "scope-v1.0.0.apk", params["filename"])
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
}

func TestMediaUploadAccessAndLimits(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{MaxUpload: 1024})
	pngBytes := testPNG(t, 4, 4)

	// Same guards as sending: eve is outside the DM and the private channel.
	for _, ch := range []string{"secret", "dm-alice-bob"} {
		code, _ := f.upload(t, "eve", ch, "a.png", "image/png", pngBytes)
		require.Equal(t, http.StatusForbidden, code, ch)
	}
	code, _ := f.upload(t, "alice", "nope", "a.png", "image/png", pngBytes)
	require.Equal(t, http.StatusNotFound, code)

	_, err := f.store.SetChannelArchived(f.ids["open"], true, "uuid-alice")
	require.NoError(t, err)
	code, _ = f.upload(t, "alice", "open", "a.png", "image/png", pngBytes)
	require.Equal(t, http.StatusConflict, code)

	code, _ = f.upload(t, "alice", "secret", "big.bin", "application/octet-stream", bytes.Repeat([]byte{1}, 2048))
	require.Equal(t, http.StatusRequestEntityTooLarge, code)
	code, _ = f.upload(t, "alice", "secret", "empty.bin", "application/octet-stream", nil)
	require.Equal(t, http.StatusBadRequest, code)

	// Upload permission is enforced.
	err = f.store.CreateRole("noupload")
	require.NoError(t, err)
	require.NoError(t, f.store.SetUserRole("bob", "noupload"))
	code, _ = f.upload(t, "bob", "secret", "a.png", "image/png", pngBytes)
	require.Equal(t, http.StatusForbidden, code)

	// Rate limit.
	f.media.limiter = newUploadLimiter(2, time.Minute)
	for i := 0; i < 2; i++ {
		code, _ = f.upload(t, "alice", "secret", "a.png", "image/png", pngBytes)
		require.Equal(t, http.StatusCreated, code)
	}
	code, _ = f.upload(t, "alice", "secret", "a.png", "image/png", pngBytes)
	require.Equal(t, http.StatusTooManyRequests, code)
}

func TestMediaRefreshURLsAndPendingDelete(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	pngBytes := testPNG(t, 4, 4)
	_, inDM := f.upload(t, "alice", "dm-alice-bob", "dm.png", "image/png", pngBytes)
	_, pending := f.upload(t, "alice", "open", "pending.png", "image/png", pngBytes)

	payload, _ := json.Marshal(map[string]any{"body": "", "attachment_ids": []string{inDM.Id}})
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/dm-alice-bob/messages", bytes.NewReader(payload), nil)
	require.Equal(t, http.StatusCreated, rec.Code)

	refresh := func(user string, ids ...string) map[string]*sharkfinv1.AttachmentUrl {
		body, _ := json.Marshal(map[string]any{"ids": ids})
		rec := f.do(user, http.MethodPost, "/api/v1/attachments/urls", bytes.NewReader(body), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			URLs map[string]*sharkfinv1.AttachmentUrl `json:"urls"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		return resp.URLs
	}
	all := []string{inDM.Id, pending.Id, "att_00000000000000000000000000000000", "garbage"}
	require.Len(t, refresh("alice", all...), 2)
	bobs := refresh("bob", all...)
	require.Len(t, bobs, 1, "bob reads the DM but not alice's pending upload")
	require.Contains(t, bobs, inDM.Id)
	_, err := time.Parse(time.RFC3339, bobs[inDM.Id].UrlExpiresAt)
	require.NoError(t, err)
	require.Empty(t, refresh("eve", all...), "eve is outside the DM")
	require.Empty(t, refresh("root", all...), "super_admin can't read a DM")

	body, _ := json.Marshal(map[string]any{"ids": make([]string, maxURLRefreshIDs+1)})
	require.Equal(t, http.StatusBadRequest, f.do("alice", http.MethodPost, "/api/v1/attachments/urls", bytes.NewReader(body), nil).Code)

	// Pending delete: uploader only, pending only.
	del := func(user, ch, id string) int {
		return f.do(user, http.MethodDelete, "/api/v1/channels/"+ch+"/attachments/"+id, nil, nil).Code
	}
	require.Equal(t, http.StatusNotFound, del("bob", "open", pending.Id))
	require.Equal(t, http.StatusNotFound, del("alice", "dm-alice-bob", inDM.Id), "already sent")
	require.Equal(t, http.StatusNoContent, del("alice", "open", pending.Id))
	require.Equal(t, http.StatusNotFound, f.do("", http.MethodGet, pending.Url, nil, nil).Code)
}

func TestMediaSweepRemovesStalePending(t *testing.T) {
	blobs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	f := newMediaFixture(t, blobs, MediaConfig{PendingTTL: time.Hour})
	_, fresh := f.upload(t, "alice", "open", "fresh.png", "image/png", testPNG(t, 2, 2))
	_, old := f.upload(t, "alice", "open", "old.png", "image/png", testPNG(t, 2, 2))
	oldRow, err := f.store.GetAttachment(old.Id)
	require.NoError(t, err)

	f.media.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	_, err = f.store.GetAttachment(fresh.Id)
	require.NoError(t, err)
	// Both are older than the TTL from the shifted clock's view.
	require.Equal(t, 2, f.media.sweepPending(context.Background()))
	_, err = f.store.GetAttachment(old.Id)
	require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)
	_, err = blobs.Open(context.Background(), oldRow.ObjectKey)
	require.Error(t, err)
}

// bindOnListStore binds the stale rows to a message right after the sweeper
// lists them, simulating a send that races with the sweep.
type bindOnListStore struct {
	domain.Store
	bind func([]domain.Attachment)
}

func (s bindOnListStore) ListStalePendingAttachments(cutoff time.Time, limit int) ([]domain.Attachment, error) {
	rows, err := s.Store.ListStalePendingAttachments(cutoff, limit)
	if err == nil && len(rows) > 0 && s.bind != nil {
		s.bind(rows)
	}
	return rows, err
}

func TestMediaSweepSkipsRowBoundConcurrently(t *testing.T) {
	blobs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	f := newMediaFixture(t, blobs, MediaConfig{PendingTTL: time.Hour})
	_, att := f.upload(t, "alice", "open", "race.png", "image/png", testPNG(t, 2, 2))
	row, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)

	bound := false
	f.media.store = bindOnListStore{Store: f.store, bind: func(rows []domain.Attachment) {
		if bound {
			return
		}
		bound = true
		_, _, err := f.store.SendMessageWithAttachments(row.ChannelID, row.UploaderIdentityID, "", nil, nil, nil, []string{row.ID})
		require.NoError(t, err)
	}}
	f.media.now = func() time.Time { return time.Now().Add(2 * time.Hour) }

	require.Equal(t, 0, f.media.sweepPending(context.Background()))
	require.True(t, bound)
	got, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	require.NotNil(t, got.MessageID, "row stays bound to the message")
	rc, err := blobs.Open(context.Background(), row.ObjectKey)
	require.NoError(t, err, "blob of a bound attachment must survive the sweep")
	_ = rc.Close()
}

func TestMediaServeCacheControlUsesInjectedClock(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	_, att := f.upload(t, "alice", "open", "c.png", "image/png", testPNG(t, 2, 2))
	// Serving with a clock 10 minutes behind wall time leaves ~TTL+10m.
	f.media.now = func() time.Time { return time.Now().Add(-10 * time.Minute) }
	rec := f.do("", http.MethodGet, att.Url, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var maxAge int
	_, err := fmt.Sscanf(rec.Header().Get("Cache-Control"), "private, max-age=%d", &maxAge)
	require.NoError(t, err)
	require.Greater(t, maxAge, int((DefaultMediaImageTTL + 5*time.Minute).Seconds()))
}

func TestMediaSigningKeyIsSecret(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	key, err := f.store.GetSetting(domain.SettingMediaSigningKey)
	require.NoError(t, err)
	require.Len(t, key, 64)

	// Reloading reuses the stored key, so issued URLs survive restarts.
	_, att := f.upload(t, "alice", "open", "a.png", "image/png", testPNG(t, 2, 2))
	m2, err := NewMediaService(f.store, f.media.cfg)
	require.NoError(t, err)
	exp, err := time.Parse(time.RFC3339, att.UrlExpiresAt)
	require.NoError(t, err)
	u, err := url.Parse(att.Url)
	require.NoError(t, err)
	require.NoError(t, m2.signer.Verify(att.Id, exp.Unix(), u.Query().Get("disp"), u.Query().Get("sig"), time.Now()))

	// Rotation: the previous key still verifies.
	require.NoError(t, f.store.SetSetting(domain.SettingMediaSigningKeyPrevious, key))
	require.NoError(t, f.store.SetSetting(domain.SettingMediaSigningKey, strings.Repeat("ab", 32)))
	m3, err := NewMediaService(f.store, f.media.cfg)
	require.NoError(t, err)
	require.NoError(t, m3.signer.Verify(att.Id, exp.Unix(), u.Query().Get("disp"), u.Query().Get("sig"), time.Now()))

	_, err = validateAndNormalizeSetting(domain.SettingMediaSigningKey, "00")
	require.Error(t, err)
	_, err = validateAndNormalizeSetting(domain.SettingMediaSigningKeyPrevious, "00")
	require.Error(t, err)

	require.NoError(t, f.store.SetUserRole("alice", "admin"))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/settings", f.rest.handleAdminGetSettings)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), "media_signing_key")
}

func TestMediaConfigEndpoint(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{MaxUpload: 4096})
	rec := f.do("alice", http.MethodGet, "/api/v1/media/config", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var cfg struct {
		Enabled        bool  `json:"enabled"`
		MaxUploadBytes int64 `json:"max_upload_bytes"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
	require.True(t, cfg.Enabled)
	require.EqualValues(t, 4096, cfg.MaxUploadBytes)
}

func TestMediaS3ProxyServesRanges(t *testing.T) {
	backend := s3mem.New()
	require.NoError(t, backend.CreateBucket("media"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	s3store, err := s3media.NewS3Store(s3media.S3Config{Config: s3util.Config{
		Bucket: "media", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "AKIATEST", SecretKey: "secret",
	}})
	require.NoError(t, err)

	t.Run("proxy", func(t *testing.T) {
		f := newMediaFixture(t, s3store, MediaConfig{S3Proxy: true})
		data := testPNG(t, 8, 8)
		code, att := f.upload(t, "alice", "open", "s3.png", "image/png", data)
		require.Equal(t, http.StatusCreated, code)
		require.True(t, strings.HasPrefix(att.Url, "/media/"), "proxied URLs stay relative")

		rec := f.do("", http.MethodGet, att.Url, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, data, rec.Body.Bytes())
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		etag := rec.Header().Get("ETag")

		rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"Range": "bytes=2-5"})
		require.Equal(t, http.StatusPartialContent, rec.Code)
		require.Equal(t, data[2:6], rec.Body.Bytes())
		require.NotEmpty(t, rec.Header().Get("Content-Range"))

		if etag != "" {
			rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"If-None-Match": etag})
			require.Equal(t, http.StatusNotModified, rec.Code)
		}
		rec = f.do("", http.MethodGet, att.Url, nil, map[string]string{"Range": "bytes=999999-"})
		require.Equal(t, http.StatusRequestedRangeNotSatisfiable, rec.Code)
	})

	t.Run("presigned", func(t *testing.T) {
		f := newMediaFixture(t, s3store, MediaConfig{})
		code, att := f.upload(t, "alice", "open", "s3.png", "image/png", testPNG(t, 8, 8))
		require.Equal(t, http.StatusCreated, code)
		require.True(t, strings.HasPrefix(att.Url, srv.URL), att.Url)
		require.Contains(t, att.Url, "X-Amz-Expires")
	})
}

func TestMediaUploadTimeout(t *testing.T) {
	m := &MediaService{cfg: MediaConfig{MaxUpload: 500 << 20}}
	require.Equal(t, media.TransferTimeout(1024), m.uploadTimeout(1024))
	require.Equal(t, media.TransferTimeout(500<<20), m.uploadTimeout(-1), "unknown length uses the configured maximum")
	require.Equal(t, media.TransferTimeout(500<<20), m.uploadTimeout(1<<40), "a declared length can't exceed the maximum")
	m.cfg.MaxUpload = 10 << 30
	require.Equal(t, 2*time.Hour, m.uploadTimeout(-1))
}

func TestMediaServeTimeout(t *testing.T) {
	require.Equal(t, time.Hour, serveTimeout(1024))
	require.Greater(t, serveTimeout(500<<20), 70*time.Minute)
	require.Equal(t, 2*time.Hour, serveTimeout(10<<30))
}

// deadlineRecorder captures the deadlines handlers set on the connection.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read, write time.Time
}

func (d *deadlineRecorder) SetReadDeadline(t time.Time) error  { d.read = t; return nil }
func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error { d.write = t; return nil }

func TestMediaHandlersSetDeadlines(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{MaxUpload: 500 << 20})
	upload := func(body io.Reader) *deadlineRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/channels/open/attachments?filename=a.bin", body)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"}))
		rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		f.mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusCreated, rec.Code)
		return rec
	}
	check := func(rec *deadlineRecorder, want time.Duration) {
		t.Helper()
		require.WithinDuration(t, time.Now().Add(want), rec.read, 30*time.Second)
		require.Equal(t, media.ResponseGrace, rec.write.Sub(rec.read), "the response must fit after the read deadline")
	}
	check(upload(strings.NewReader("known length")), 15*time.Minute)
	rec := upload(io.MultiReader(strings.NewReader("unknown length")))
	check(rec, media.TransferTimeout(500<<20))

	var resp struct {
		Attachment sharkfinv1.Attachment `json:"attachment"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	// Pretend the stored file is large: only the row's size matters here.
	f.media.store = sizedStore{Store: f.store, size: 500 << 20}
	get := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	f.mux.ServeHTTP(get, httptest.NewRequest(http.MethodGet, resp.Attachment.Url, nil))
	require.Equal(t, http.StatusOK, get.Code)
	require.WithinDuration(t, time.Now().Add(media.TransferTimeout(500<<20)), get.write, 30*time.Second)
}

type sizedStore struct {
	domain.Store
	size int64
}

func (s sizedStore) GetAttachment(id string) (*domain.Attachment, error) {
	a, err := s.Store.GetAttachment(id)
	if err == nil {
		a.SizeBytes = s.size
	}
	return a, err
}

// putHookStore runs hook before each Put; an error from hook fails the Put.
type putHookStore struct {
	*media.FSStore
	hook func() error
}

func (s putHookStore) Put(ctx context.Context, key string, r io.Reader, size int64, ct string) error {
	if err := s.hook(); err != nil {
		return err
	}
	return s.FSStore.Put(ctx, key, r, size, ct)
}

func TestMediaUploadRemovesTempFile(t *testing.T) {
	blobs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	var f *mediaFixture
	var putErr error
	puts := 0
	tempFiles := func() int {
		entries, err := os.ReadDir(f.media.cfg.TempDir)
		require.NoError(t, err)
		return len(entries)
	}
	f = newMediaFixture(t, putHookStore{FSStore: blobs, hook: func() error {
		puts++
		if n := tempFiles(); n != 1 {
			return fmt.Errorf("want 1 temp file while storing, got %d", n)
		}
		return putErr
	}}, MediaConfig{MaxUpload: 1 << 20})
	const target = "/api/v1/channels/open/attachments?filename=a.bin"

	t.Run("success", func(t *testing.T) {
		rec := f.do("alice", http.MethodPost, target, strings.NewReader("data"), nil)
		require.Equal(t, http.StatusCreated, rec.Code)
		require.Equal(t, 1, puts)
		require.Zero(t, tempFiles())
	})
	t.Run("storage failure", func(t *testing.T) {
		putErr = errors.New("storage down")
		defer func() { putErr = nil }()
		rec := f.do("alice", http.MethodPost, target, strings.NewReader("data"), nil)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.Equal(t, 2, puts)
		require.Zero(t, tempFiles())
	})
	t.Run("oversized with unknown length", func(t *testing.T) {
		body := io.MultiReader(bytes.NewReader(make([]byte, 1<<20+1)))
		rec := f.do("alice", http.MethodPost, target, body, nil)
		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		require.Equal(t, 2, puts)
		require.Zero(t, tempFiles())
	})
	t.Run("aborted connection", func(t *testing.T) {
		done := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(done)
			f.mux.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"})))
		}))
		defer srv.Close()
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		require.NoError(t, err)
		_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nContent-Length: 1000000\r\n\r\npartial", target)
		require.NoError(t, err)
		require.Eventually(t, func() bool { return tempFiles() == 1 }, 10*time.Second, 5*time.Millisecond)
		require.NoError(t, conn.Close())
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("handler did not return after the client disconnected")
		}
		require.Equal(t, 2, puts)
		require.Zero(t, tempFiles())
	})
}

func TestMediaNonImageAttachmentsUseAVTTL(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}
	for _, tc := range []struct {
		name, ct string
		data     []byte
	}{
		{"blob.bin", "application/octet-stream", binary},
		{"notes.txt", "text/plain", bytes.Repeat([]byte("sharkfin "), 64)},
	} {
		code, att := f.upload(t, "alice", "open", tc.name, tc.ct, tc.data)
		require.Equal(t, http.StatusCreated, code, tc.name)
		exp, err := time.Parse(time.RFC3339, att.UrlExpiresAt)
		require.NoError(t, err)
		require.GreaterOrEqual(t, time.Until(exp), DefaultMediaAVTTL-time.Minute, "%s (%s)", tc.name, att.ContentType)
	}
	_, img := f.upload(t, "alice", "open", "a.png", "image/png", testPNG(t, 2, 2))
	exp, err := time.Parse(time.RFC3339, img.UrlExpiresAt)
	require.NoError(t, err)
	require.Less(t, time.Until(exp), DefaultMediaAVTTL, "images stay on the short TTL")

	m := &MediaService{cfg: MediaConfig{ImageTTL: DefaultMediaImageTTL, AVTTL: DefaultMediaAVTTL}}
	for _, ct := range []string{"application/octet-stream", "application/pdf", "application/zip",
		"application/vnd.android.package-archive", "text/plain", "video/mp4", "audio/ogg", ""} {
		require.Equal(t, DefaultMediaAVTTL, m.ttlFor(ct), ct)
	}
	for _, ct := range []string{"image/png", "image/jpeg", "image/gif", "image/webp"} {
		require.Equal(t, DefaultMediaImageTTL, m.ttlFor(ct), ct)
	}
}

// checkIfRange exercises Range/If-Range/If-None-Match against a served URL.
func checkIfRange(t *testing.T, f *mediaFixture, u string, data []byte) {
	t.Helper()
	rec := f.do("", http.MethodGet, u, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	etag := rec.Header().Get("ETag")
	lastMod := rec.Header().Get("Last-Modified")
	require.True(t, strings.HasPrefix(etag, `"`), "strong ETag, got %q", etag)
	require.NotEmpty(t, lastMod, "Last-Modified")

	partial := func(name string, hdr map[string]string) {
		t.Helper()
		rec := f.do("", http.MethodGet, u, nil, hdr)
		require.Equal(t, http.StatusPartialContent, rec.Code, name)
		require.Equal(t, data[2:6], rec.Body.Bytes(), name)
		require.Equal(t, fmt.Sprintf("bytes 2-5/%d", len(data)), rec.Header().Get("Content-Range"), name)
		require.Equal(t, etag, rec.Header().Get("ETag"), name)
	}
	full := func(name string, hdr map[string]string) {
		t.Helper()
		rec := f.do("", http.MethodGet, u, nil, hdr)
		require.Equal(t, http.StatusOK, rec.Code, name)
		require.Equal(t, data, rec.Body.Bytes(), name)
		require.Empty(t, rec.Header().Get("Content-Range"), name)
		require.Equal(t, etag, rec.Header().Get("ETag"), name)
	}

	partial("range only", map[string]string{"Range": "bytes=2-5"})
	partial("matching etag", map[string]string{"Range": "bytes=2-5", "If-Range": etag})
	full("stale etag", map[string]string{"Range": "bytes=2-5", "If-Range": `"stale"`})
	full("weak etag", map[string]string{"Range": "bytes=2-5", "If-Range": "W/" + etag})
	partial("matching date", map[string]string{"Range": "bytes=2-5", "If-Range": lastMod})
	full("stale date", map[string]string{"Range": "bytes=2-5", "If-Range": "Mon, 02 Jan 2006 15:04:05 GMT"})
	full("garbage", map[string]string{"Range": "bytes=2-5", "If-Range": "not-a-validator"})

	rec = f.do("", http.MethodGet, u, nil, map[string]string{"If-None-Match": etag})
	require.Equal(t, http.StatusNotModified, rec.Code)
	require.Equal(t, etag, rec.Header().Get("ETag"))
	require.Empty(t, rec.Header().Get("Content-Type"))
	require.Empty(t, rec.Body.Bytes())
}

func TestMediaIfRangeFS(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	data := bytes.Repeat([]byte("0123456789"), 50)
	code, att := f.upload(t, "alice", "open", "big.bin", "application/octet-stream", data)
	require.Equal(t, http.StatusCreated, code)
	checkIfRange(t, f, att.Url, data)
}

func TestMediaIfRangeS3(t *testing.T) {
	backend := s3mem.New()
	require.NoError(t, backend.CreateBucket("media"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	s3store, err := s3media.NewS3Store(s3media.S3Config{Config: s3util.Config{
		Bucket: "media", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "AKIATEST", SecretKey: "secret",
	}})
	require.NoError(t, err)

	t.Run("proxy", func(t *testing.T) {
		f := newMediaFixture(t, s3store, MediaConfig{S3Proxy: true})
		data := bytes.Repeat([]byte("0123456789"), 50)
		code, att := f.upload(t, "alice", "open", "big.bin", "application/octet-stream", data)
		require.Equal(t, http.StatusCreated, code)
		require.True(t, strings.HasPrefix(att.Url, "/media/"))
		checkIfRange(t, f, att.Url, data)
	})

	t.Run("presigned non-image uses AV TTL", func(t *testing.T) {
		f := newMediaFixture(t, s3store, MediaConfig{})
		code, att := f.upload(t, "alice", "open", "app.bin", "application/octet-stream", bytes.Repeat([]byte("x"), 100))
		require.Equal(t, http.StatusCreated, code)
		u, err := url.Parse(att.Url)
		require.NoError(t, err)
		var secs int
		_, err = fmt.Sscanf(u.Query().Get("X-Amz-Expires"), "%d", &secs)
		require.NoError(t, err)
		require.GreaterOrEqual(t, secs, int(DefaultMediaAVTTL/time.Second))
	})
}
