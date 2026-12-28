// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type shareReply struct {
	Active    bool      `json:"active"`
	Token     string    `json:"token"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	CanShare  bool      `json:"can_share"`
}

func (f *mediaFixture) routeShare() {
	f.mux.HandleFunc("GET /api/v1/attachments/{id}/share", f.rest.handleGetAttachmentShare)
	f.mux.HandleFunc("POST /api/v1/attachments/{id}/share", f.rest.handleCreateAttachmentShare)
	f.mux.HandleFunc("DELETE /api/v1/attachments/{id}/share", f.rest.handleRevokeAttachmentShare)
	f.mux.HandleFunc("GET /api/v1/media/share-config", f.rest.handleShareConfig)
	f.mux.HandleFunc("GET /s/{token}", f.rest.handlePublicShare)
}

// share calls the share endpoint of an attachment; body "" sends none.
func (f *mediaFixture) share(t *testing.T, user, method, id, body string) (int, shareReply) {
	t.Helper()
	rec := f.do(user, method, "/api/v1/attachments/"+id+"/share", strings.NewReader(body), nil)
	var out shareReply
	if strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	}
	return rec.Code, out
}

// sent uploads a file as alice and sends it in the channel.
func (f *mediaFixture) sent(t *testing.T, channel, name, contentType string, data []byte) string {
	t.Helper()
	code, att := f.upload(t, "alice", channel, name, contentType, data)
	require.Equal(t, http.StatusCreated, code)
	payload, _ := json.Marshal(map[string]any{"body": "", "attachment_ids": []string{att.Id}})
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/"+channel+"/messages", bytes.NewReader(payload), nil)
	require.Equal(t, http.StatusCreated, rec.Code)
	return att.Id
}

func path(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u.Path
}

func TestShareLifecycleWithoutPolicy(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{PublicShareURL: "https://chat.example.com"})
	f.routeShare()
	data := testPNG(t, 8, 8)
	id := f.sent(t, "open", "shot.png", "image/png", data)

	// bob reads the channel but has no share_media; root (super_admin) does.
	code, got := f.share(t, "bob", http.MethodGet, id, "")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, shareReply{}, got)
	code, _ = f.share(t, "bob", http.MethodPost, id, `{"ttl_seconds":3600}`)
	require.Equal(t, http.StatusForbidden, code)
	code, _ = f.share(t, "", http.MethodPost, id, `{"ttl_seconds":3600}`)
	require.Equal(t, http.StatusUnauthorized, code)

	for _, body := range []string{`{"ttl_seconds":299}`, `{"ttl_seconds":7776001}`, `{"ttl_seconds":9223372036854775807}`, `{"ttl_seconds":"x"}`, `{}`, ``} {
		code, _ = f.share(t, "root", http.MethodPost, id, body)
		require.Equal(t, http.StatusBadRequest, code, body)
	}

	code, made := f.share(t, "root", http.MethodPost, id, `{"ttl_seconds":300}`)
	require.Equal(t, http.StatusCreated, code)
	require.GreaterOrEqual(t, len(made.Token), 32)
	require.Equal(t, "https://chat.example.com/s/"+made.Token, made.URL)
	require.Equal(t, 5*time.Minute, made.ExpiresAt.Sub(made.CreatedAt))

	// Any reader sees the link; only those who may share are told so.
	code, got = f.share(t, "bob", http.MethodGet, id, "")
	require.Equal(t, http.StatusOK, code)
	require.True(t, got.Active)
	require.Equal(t, made.URL, got.URL)
	require.False(t, got.CanShare)
	_, got = f.share(t, "root", http.MethodGet, id, "")
	require.True(t, got.CanShare)

	code, dup := f.share(t, "root", http.MethodPost, id, `{"ttl_seconds":3600}`)
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, made.URL, dup.URL)
	require.True(t, dup.ExpiresAt.Equal(made.ExpiresAt))

	// Public, without a session.
	rec := f.do("", http.MethodGet, "/s/"+made.Token, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, data, rec.Body.Bytes())
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, "noindex, nofollow", rec.Header().Get("X-Robots-Tag"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline"))
	rec = f.do("", http.MethodGet, "/s/"+made.Token+"?download=1", nil, map[string]string{"Range": "bytes=2-5"})
	require.Equal(t, http.StatusPartialContent, rec.Code)
	require.Equal(t, data[2:6], rec.Body.Bytes())
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"))

	// Replacing revokes the old link.
	code, second := f.share(t, "root", http.MethodPost, id, `{"ttl_seconds":7776000,"replace":true}`)
	require.Equal(t, http.StatusCreated, code)
	require.NotEqual(t, made.Token, second.Token)
	gone := f.do("", http.MethodGet, "/s/"+made.Token, nil, nil)
	require.Equal(t, http.StatusNotFound, gone.Code)

	code, _ = f.share(t, "bob", http.MethodDelete, id, "")
	require.Equal(t, http.StatusForbidden, code)
	code, _ = f.share(t, "root", http.MethodDelete, id, "")
	require.Equal(t, http.StatusNoContent, code)
	code, _ = f.share(t, "root", http.MethodDelete, id, "")
	require.Equal(t, http.StatusNotFound, code)

	// Revoked, expired and unknown links answer alike.
	revoked := f.do("", http.MethodGet, "/s/"+second.Token, nil, nil)
	unknown := f.do("", http.MethodGet, "/s/nope", nil, nil)
	_, third := f.share(t, "root", http.MethodPost, id, `{"ttl_seconds":300}`)
	f.media.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	expired := f.do("", http.MethodGet, "/s/"+third.Token, nil, nil)
	for _, rec := range []*httptest.ResponseRecorder{revoked, unknown, expired} {
		require.Equal(t, http.StatusNotFound, rec.Code)
		require.Equal(t, gone.Body.String(), rec.Body.String())
		require.Equal(t, gone.Header(), rec.Header())
		require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	}
	_, got = f.share(t, "root", http.MethodGet, id, "")
	require.False(t, got.Active)

	links, err := f.store.ListMediaShareLinks()
	require.NoError(t, err)
	require.Len(t, links, 3, "every link stays on record")
}

func TestShareChannelAccess(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{PublicShareURL: "https://chat.example.com"})
	f.routeShare()
	require.NoError(t, f.store.SetUserRole("eve", "admin"))
	id := f.sent(t, "secret", "a.txt", "text/plain", []byte("hello"))
	_, pending := f.upload(t, "alice", "open", "b.txt", "text/plain", []byte("hello"))

	// eve has share_media but can't read the channel.
	for method, body := range map[string]string{"GET": "", "POST": `{"ttl_seconds":3600}`, "DELETE": ""} {
		code, _ := f.share(t, "eve", method, id, body)
		require.Equal(t, http.StatusForbidden, code, method)
		code, _ = f.share(t, "eve", method, media.NewAttachmentID(), body)
		require.Equal(t, http.StatusNotFound, code, method)
		code, _ = f.share(t, "eve", method, "bad", body)
		require.Equal(t, http.StatusBadRequest, code, method)
		code, _ = f.share(t, "eve", method, pending.Id, body)
		require.Equal(t, http.StatusNotFound, code, "%s of an upload that was not sent", method)
	}
}

func TestShareWithPolicy(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{PublicShareURL: "https://chat.example.com"})
	f.routeShare()
	id := f.sent(t, "open", "a.txt", "text/plain", []byte("hello"))
	require.NoError(t, f.store.SetUserRole("eve", "admin"))
	_, err := f.store.UpsertIdentity("uuid-zed", "zed", "zed", "user", "user")
	require.NoError(t, err)

	file := filepath.Join(t.TempDir(), "permissions.hujson")
	require.NoError(t, os.WriteFile(file, []byte(`{
		"channels": [{"channel": "open", "read": ["alice", "bob", "eve"], "share": ["bob", "zed"], "manage": ["alice"]}]
	}`), 0o600))
	rel, err := policy.NewReloader(t.Context(), file, 0)
	require.NoError(t, err)
	t.Cleanup(func() { rel.Close() })
	f.rest.SetPolicy(rel)

	// The policy decides, not the role: eve's admin role gives no share here.
	// alice's manage doesn't include share. zed may share but not read.
	for user, want := range map[string]int{"alice": 403, "bob": 201, "eve": 403, "zed": 403} {
		code, _ := f.share(t, user, http.MethodPost, id, `{"ttl_seconds":3600,"replace":true}`)
		require.Equal(t, want, code, user)
	}
}

func TestSharePublicURL(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{PublicShareURL: "https://flag.example/base/"})
	f.routeShare()
	id := f.sent(t, "open", "a.txt", "text/plain", []byte("hello"))
	_, made := f.share(t, "root", http.MethodPost, id, `{"ttl_seconds":3600}`)
	require.Equal(t, "https://flag.example/base/s/"+made.Token, made.URL)

	// The setting wins over the flag, also for links made before.
	stored, err := SetServerSetting(f.store, domain.SettingPublicShareURL, " https://fort.example/ ")
	require.NoError(t, err)
	require.Equal(t, "https://fort.example", stored)
	_, got := f.share(t, "bob", http.MethodGet, id, "")
	require.Equal(t, "https://fort.example/s/"+made.Token, got.URL)

	for _, bad := range []string{"fort.example", "ftp://fort.example", "https://", "https://x.example/?a=1", "https://x.example/#a", "https://u:p@x.example"} {
		_, err := SetServerSetting(f.store, domain.SettingPublicShareURL, bad)
		require.Error(t, err, bad)
	}
	_, err = SetServerSetting(f.store, domain.SettingPublicShareURL, "")
	require.NoError(t, err)
	_, got = f.share(t, "bob", http.MethodGet, id, "")
	require.Equal(t, "https://flag.example/base/s/"+made.Token, got.URL)
}

func TestShareWithoutPublicURL(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	f.routeShare()
	id := f.sent(t, "open", "a.txt", "text/plain", []byte("hello"))
	configured := func(user string) (configured, canConfigure bool) {
		var cfg struct {
			Configured   *bool `json:"configured"`
			CanConfigure *bool `json:"can_configure"`
		}
		rec := f.do(user, http.MethodGet, "/api/v1/media/share-config", nil, nil)
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
		require.NotNil(t, cfg.Configured)
		require.NotNil(t, cfg.CanConfigure)
		return *cfg.Configured, *cfg.CanConfigure
	}
	refused := func() {
		t.Helper()
		for _, body := range []string{`{"ttl_seconds":3600}`, `{"ttl_seconds":3600,"replace":true}`} {
			rec := f.do("root", http.MethodPost, "/api/v1/attachments/"+id+"/share", strings.NewReader(body), nil)
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			require.Equal(t, errShareNotConfigured, strings.TrimSpace(rec.Body.String()))
		}
	}
	set := func(value string) {
		t.Helper()
		_, err := SetServerSetting(f.store, domain.SettingPublicShareURL, value)
		require.NoError(t, err)
	}

	refused()
	links, err := f.store.ListMediaShareLinks()
	require.NoError(t, err)
	require.Empty(t, links)
	code, _ := f.share(t, "bob", http.MethodPost, id, `{"ttl_seconds":3600}`)
	require.Equal(t, http.StatusForbidden, code, "who may not share learns only that")

	// Only a super admin may set the address; an admin may not.
	require.NoError(t, f.store.SetUserRole("eve", "admin"))
	for user, can := range map[string]bool{"root": true, "eve": false, "bob": false} {
		on, canConfigure := configured(user)
		require.False(t, on, user)
		require.Equal(t, can, canConfigure, user)
	}

	set("https://chat.example.com")
	on, _ := configured("bob")
	require.True(t, on)
	code, made := f.share(t, "root", http.MethodPost, id, `{"ttl_seconds":3600}`)
	require.Equal(t, http.StatusCreated, code)
	require.Equal(t, "https://chat.example.com/s/"+made.Token, made.URL)

	// Cleared later: the link stays on show without an address, isn't replaced, and can be revoked.
	set("")
	refused()
	code, got := f.share(t, "root", http.MethodGet, id, "")
	require.Equal(t, http.StatusOK, code)
	require.True(t, got.Active)
	require.Equal(t, made.Token, got.Token)
	require.Empty(t, got.URL)
	code, _ = f.share(t, "root", http.MethodDelete, id, "")
	require.Equal(t, http.StatusNoContent, code)
	require.Equal(t, http.StatusNotFound, f.do("", http.MethodGet, "/s/"+made.Token, nil, nil).Code)
}

func TestShareFromS3(t *testing.T) {
	backend := s3mem.New()
	require.NoError(t, backend.CreateBucket("media"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	s3store, err := s3media.NewS3Store(s3media.S3Config{Config: s3util.Config{
		Bucket: "media", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "AKIATEST", SecretKey: "secret",
	}})
	require.NoError(t, err)

	for _, proxy := range []bool{false, true} {
		t.Run(fmt.Sprintf("proxy=%v", proxy), func(t *testing.T) {
			f := newMediaFixture(t, s3store, MediaConfig{S3Proxy: proxy, PublicShareURL: "https://chat.example.com"})
			f.routeShare()
			png := f.sent(t, "open", "shot.png", "image/png", testPNG(t, 8, 8))
			apk := f.sent(t, "open", "app.apk", "application/vnd.android.package-archive", []byte("PK\x03\x04apk"))
			_, img := f.share(t, "root", http.MethodPost, png, `{"ttl_seconds":300}`)
			_, app := f.share(t, "root", http.MethodPost, apk, `{"ttl_seconds":3600}`)

			location := func(target string) url.Values {
				rec := f.do("", http.MethodGet, target, nil, nil)
				require.Equal(t, http.StatusFound, rec.Code)
				require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
				require.Equal(t, "noindex, nofollow", rec.Header().Get("X-Robots-Tag"))
				require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
				loc := rec.Header().Get("Location")
				require.True(t, strings.HasPrefix(loc, srv.URL), loc)
				u, err := url.Parse(loc)
				require.NoError(t, err)
				return u.Query()
			}
			q := location(path(t, img.URL))
			require.True(t, strings.HasPrefix(q.Get("response-content-disposition"), "inline"), q)
			q = location(path(t, img.URL) + "?download=1")
			require.True(t, strings.HasPrefix(q.Get("response-content-disposition"), "attachment"), q)
			q = location(path(t, app.URL) + "?inline=1")
			require.Contains(t, q.Get("response-content-disposition"), "app.apk")
			require.True(t, strings.HasPrefix(q.Get("response-content-disposition"), "attachment"), "an APK always downloads")
			require.Equal(t, "300", q.Get("X-Amz-Expires"))

			// The store's link never outlives the share link.
			f.media.now = func() time.Time { return time.Now().Add(4 * time.Minute) }
			secs, err := strconv.Atoi(location(path(t, img.URL)).Get("X-Amz-Expires"))
			require.NoError(t, err)
			require.LessOrEqual(t, secs, 60)
			require.GreaterOrEqual(t, secs, 1)
		})
	}
}
