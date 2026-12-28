// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type attachmentMeta struct {
	ID           string `json:"id"`
	Filename     string `json:"filename"`
	ContentType  string `json:"content_type"`
	SizeBytes    int64  `json:"size_bytes"`
	Width        *int   `json:"width"`
	Height       *int   `json:"height"`
	DurationMS   *int64 `json:"duration_ms"`
	Inline       bool   `json:"inline"`
	URL          string `json:"url"`
	URLExpiresAt string `json:"url_expires_at"`
	Status       string `json:"status"`
	Channel      string `json:"channel"`
	ChannelUUID  string `json:"channel_uuid"`
}

func (f *mediaFixture) routeGetAttachment() {
	f.mux.HandleFunc("GET /api/v1/attachments/{id}", f.rest.handleGetAttachment)
}

func (f *mediaFixture) getAttachment(t *testing.T, user, id, query string) (int, attachmentMeta) {
	t.Helper()
	target := "/api/v1/attachments/" + id
	if query != "" {
		target += "?" + query
	}
	rec := f.do(user, http.MethodGet, target, nil, nil)
	var m attachmentMeta
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m))
		var raw map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
		if m.Status != "attached" {
			_, hasCh := raw["channel"]
			require.False(t, hasCh, "pending uploads carry no channel")
		}
	}
	return rec.Code, m
}

func TestGetAttachmentMetadata(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	f.routeGetAttachment()
	pngBytes := testPNG(t, 6, 3)
	_, inDM := f.upload(t, "alice", "dm-alice-bob", "dm.png", "image/png", pngBytes)
	_, pending := f.upload(t, "alice", "open", "pending.png", "image/png", pngBytes)
	payload, _ := json.Marshal(map[string]any{"body": "", "attachment_ids": []string{inDM.Id}})
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/dm-alice-bob/messages", bytes.NewReader(payload), nil)
	require.Equal(t, http.StatusCreated, rec.Code)

	// A member reads metadata of an attached file, with a signed URL.
	code, m := f.getAttachment(t, "bob", inDM.Id, "")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, inDM.Id, m.ID)
	require.Equal(t, "dm.png", m.Filename)
	require.Equal(t, "image/png", m.ContentType)
	require.EqualValues(t, len(pngBytes), m.SizeBytes)
	require.Equal(t, 6, *m.Width)
	require.Equal(t, 3, *m.Height)
	require.Nil(t, m.DurationMS)
	require.True(t, m.Inline)
	require.Equal(t, "attached", m.Status)
	require.Equal(t, "dm-alice-bob", m.Channel)
	require.NotEmpty(t, m.ChannelUUID)
	require.True(t, strings.HasPrefix(m.URL, "/media/"+inDM.Id+"?"), m.URL)
	exp, err := time.Parse(time.RFC3339, m.URLExpiresAt)
	require.NoError(t, err)
	require.True(t, exp.After(time.Now()))
	rec = f.do("", http.MethodGet, m.URL, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline"))

	// disposition=attachment is signed into the URL.
	code, m = f.getAttachment(t, "bob", inDM.Id, "disposition=attachment")
	require.Equal(t, http.StatusOK, code)
	rec = f.do("", http.MethodGet, m.URL, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"), rec.Header().Get("Content-Disposition"))

	// The uploader reads its own pending upload; others don't see it.
	code, m = f.getAttachment(t, "alice", pending.Id, "")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "pending", m.Status)
	require.Empty(t, m.Channel)
	code, _ = f.getAttachment(t, "bob", pending.Id, "")
	require.Equal(t, http.StatusNotFound, code)

	// Non-members, super admins outside a DM and unknown IDs get 404.
	for _, user := range []string{"eve", "root"} {
		code, _ = f.getAttachment(t, user, inDM.Id, "")
		require.Equal(t, http.StatusNotFound, code, user)
	}
	code, _ = f.getAttachment(t, "alice", "att_00000000000000000000000000000000", "")
	require.Equal(t, http.StatusNotFound, code)

	// Invalid IDs and dispositions are bad requests.
	code, _ = f.getAttachment(t, "alice", "garbage", "")
	require.Equal(t, http.StatusBadRequest, code)
	code, _ = f.getAttachment(t, "alice", inDM.Id, "disposition=evil")
	require.Equal(t, http.StatusBadRequest, code)

	// Unauthenticated callers are refused.
	rec = f.do("", http.MethodGet, "/api/v1/attachments/"+inDM.Id, nil, nil)
	require.NotEqual(t, http.StatusOK, rec.Code)
}

func TestGetAttachmentPolicyDenied(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	_, att := f.upload(t, "alice", "open", "a.png", "image/png", testPNG(t, 2, 2))
	payload, _ := json.Marshal(map[string]any{"body": "", "attachment_ids": []string{att.Id}})
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/open/messages", bytes.NewReader(payload), nil)
	require.Equal(t, http.StatusCreated, rec.Code)

	path := filepath.Join(t.TempDir(), "permissions.hujson")
	require.NoError(t, os.WriteFile(path, []byte(`{
		"groups": {"human": ["alice", "bob"]},
		"channels": [{"channel": "open", "read": ["alice"], "write": ["alice"]}]
	}`), 0o600))
	rel, err := policy.NewReloader(t.Context(), path, 0)
	require.NoError(t, err)
	t.Cleanup(func() { rel.Close() })
	f.rest.SetPolicy(rel)
	f.routeGetAttachment()

	code, _ := f.getAttachment(t, "alice", att.Id, "")
	require.Equal(t, http.StatusOK, code)
	code, _ = f.getAttachment(t, "bob", att.Id, "")
	require.Equal(t, http.StatusNotFound, code, "policy-denied reads must not leak")
}

func TestGetAttachmentProxy(t *testing.T) {
	backend := s3mem.New()
	require.NoError(t, backend.CreateBucket("media"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	s3store, err := s3media.NewS3Store(s3media.S3Config{Config: s3util.Config{
		Bucket: "media", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "AKIATEST", SecretKey: "secret",
	}})
	require.NoError(t, err)
	f := newMediaFixture(t, s3store, MediaConfig{})
	f.routeGetAttachment()
	_, att := f.upload(t, "alice", "open", "s3.png", "image/png", testPNG(t, 4, 4))

	code, m := f.getAttachment(t, "alice", att.Id, "")
	require.Equal(t, http.StatusOK, code)
	require.True(t, strings.HasPrefix(m.URL, srv.URL), m.URL)
	for _, q := range []string{"proxy=true", "proxy=1"} {
		code, m = f.getAttachment(t, "alice", att.Id, q)
		require.Equal(t, http.StatusOK, code)
		require.True(t, strings.HasPrefix(m.URL, "/media/"+att.Id+"?"), m.URL)
	}
}

func TestGetAttachmentMediaDisabled(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	membershipFixture(t, store)
	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/attachments/{id}", rest.handleGetAttachment)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/attachments/"+media.NewAttachmentID(), nil)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}
