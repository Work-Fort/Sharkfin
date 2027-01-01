// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func cleanupFixture(t *testing.T, f *storageFixture) *cleanupServer {
	s := startCleanupServer(t, f.store)
	f.rest = s.rest
	return s
}

func (s *cleanupServer) uuid(f *storageFixture, channel string) string {
	ch, err := s.store.GetChannelByID(f.ids[channel])
	require.NoError(s.t, err)
	return ch.UUID
}

func channelScope(uuid string) string {
	return `{"kind":"ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL","channel_uuid":"` + uuid + `"}`
}

const fortScope = `{"kind":"ATTACHMENT_STORAGE_SCOPE_KIND_FORT"}`

func (s *cleanupServer) preview(user, scope string, want int) *sharkfinv1.PreviewAttachmentPruneResponse {
	s.t.Helper()
	rec := s.call(s.rest.handlePreviewAttachmentPrune, user, http.MethodPost, "/", `{"scope":`+scope+`}`, "")
	require.Equal(s.t, want, rec.Code, rec.Body)
	out := &sharkfinv1.PreviewAttachmentPruneResponse{}
	if want == http.StatusOK {
		require.NoError(s.t, wire.Unmarshal(rec.Body.Bytes(), out))
	}
	return out
}

func (s *cleanupServer) execute(user, token, key string) (int, string) {
	body, _ := json.Marshal(map[string]any{"preview_token": token, "confirm": true, "idempotency_key": key})
	rec := s.call(s.rest.handleExecuteAttachmentPrune, user, http.MethodPost, "/", string(body), "")
	return rec.Code, rec.Body.String()
}

func (s *cleanupServer) usePolicy(text string) {
	path := filepath.Join(s.t.TempDir(), "permissions.hujson")
	require.NoError(s.t, os.WriteFile(path, []byte(text), 0600))
	pol, err := policy.NewReloader(s.t.Context(), path, 0)
	require.NoError(s.t, err)
	s.t.Cleanup(func() { pol.Close() })
	s.rest.SetPolicy(pol)
}

// The stored permissions: a grant for one channel doesn't clean up the Fort, and
// totals are needed to learn the effect of hidden references.
func TestStorageCleanupPermissions(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		require.NoError(t, s.store.SetUserRole("alice", domain.RoleUser)) // the first one becomes an admin
		f.file("open", "", 100, false)
		f.file("secret", "", 200, false)
		f.file("dm-alice-bob", "", 300, false)
		open, secret, dm := s.uuid(f, "open"), s.uuid(f, "secret"), s.uuid(f, "dm-alice-bob")

		s.preview("alice", channelScope(open), http.StatusForbidden)
		s.preview("alice", fortScope, http.StatusForbidden)
		s.preview("eve", channelScope(secret), http.StatusNotFound)
		s.preview("root", channelScope(dm), http.StatusNotFound)
		s.preview("root", channelScope("nope"), http.StatusNotFound)
		require.Equal(t, int64(2), s.preview("root", fortScope, http.StatusOK).MatchingCount, "not the direct message of others")

		// An admin cleans up everywhere, like a super admin.
		require.NoError(t, s.store.SetUserRole("eve", domain.RoleAdmin))
		s.preview("eve", channelScope(secret), http.StatusOK)
		s.preview("eve", channelScope(dm), http.StatusNotFound)
		require.Equal(t, int64(2), s.preview("eve", fortScope, http.StatusOK).MatchingCount)
		require.NoError(t, s.store.SetUserRole("eve", domain.RoleUser))

		s.usePolicy(`{
			"groups": {"super_admin": ["root"]},
			"channels": [{"channel": "*", "read": ["alice", "bob", "eve", "root"]}],
			"sharkfin": [
				{"id": "one", "principals": ["alice"], "capabilities": [{"permission": "sharkfin:storage:prune", "scope": {"channel": "open"}}]},
				{"id": "all", "principals": ["bob"], "capabilities": ["sharkfin:storage:prune"]},
				{"id": "see", "principals": ["alice"], "capabilities": ["sharkfin:storage:view"]}
			]
		}`)
		got := s.preview("alice", channelScope(open), http.StatusOK)
		require.Equal(t, int64(100), got.GetEstimatedReclaimableBytes())
		s.preview("alice", channelScope(secret), http.StatusForbidden)
		s.preview("alice", fortScope, http.StatusForbidden)
		got = s.preview("bob", fortScope, http.StatusOK)
		require.Equal(t, int64(3), got.MatchingCount)
		require.Nil(t, got.EstimatedReclaimableBytes)

		rec := s.call(s.rest.handleListAttachmentStorage, "alice", http.MethodGet, "/", "", "")
		list := &sharkfinv1.ListAttachmentStorageResponse{}
		require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), list))
		require.Len(t, list.Channels, 3)
		require.Equal(t, "dm", list.Channels[0].ChannelType)
		require.Equal(t, "bob", list.Channels[0].Channel)
		for _, ch := range list.Channels {
			require.Equal(t, ch.ChannelUuid == open, ch.CanPrune, ch.Channel)
		}

		// Losing the permission between preview and execution.
		s.usePolicy(`{"groups": {"super_admin": ["root"]}, "channels": [{"channel": "*", "read": ["alice", "bob", "eve", "root"]}]}`)
		code, body := s.execute("bob", got.PreviewToken, "k")
		require.Equal(t, http.StatusForbidden, code)
		require.Contains(t, body, "PERMISSION_DENIED")

		s.usePolicy(`{"groups": {"super_admin": ["root"], "admin": ["eve"]}, "channels": [{"channel": "*", "read": ["alice", "bob"]}]}`)
		s.preview("eve", channelScope(secret), http.StatusOK)
		for user, want := range map[string]int{"root": http.StatusOK, "eve": http.StatusOK, "alice": http.StatusForbidden} {
			rec := s.call(s.rest.handleGetAttachmentRetention, user, http.MethodGet, "/?scope_kind=ATTACHMENT_STORAGE_SCOPE_KIND_FORT", "", "")
			require.Equal(t, want, rec.Code, rec.Body)
		}
	})
}

// Access that changes after it was checked makes the store refuse.
func TestStorageCleanupAccessChange(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		id := f.file("secret", "", 200, false)
		got := s.preview("root", fortScope, http.StatusOK)
		root, err := f.store.GetIdentityByUsername("root")
		require.NoError(t, err)
		p, err := f.store.GetPrunePreview(t.Context(), pruneTokenHash(got.PreviewToken), root.ID)
		require.NoError(t, err)
		access, err := f.store.PruneAccess(t.Context(), root.ID, p.Channels())
		require.NoError(t, err)
		key := &domain.PruneKey{IdentityID: root.ID, IdempotencyKey: "k", Access: access, Preview: p}
		require.NoError(t, f.store.SetUserRole("root", domain.RoleUser))
		_, err = f.store.RemoveAttachments(t.Context(), p.Plan, domain.RemovalPrune, key, s.now)
		require.ErrorIs(t, err, domain.ErrPruneRetry)
		a, err := f.store.GetAttachment(id)
		require.NoError(t, err)
		require.Nil(t, a.Removal)
		require.NoError(t, f.store.SetUserRole("root", domain.RoleSuperAdmin))
		code, body := s.execute("root", got.PreviewToken, "k")
		require.Equal(t, http.StatusOK, code, body)
	})
}

// Repeats that arrive together remove once and get the same answer.
func TestStorageCleanupConcurrentRepeats(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		for range 20 {
			f.file("open", "", 10, false)
		}
		token := s.preview("root", fortScope, http.StatusOK).PreviewToken
		bodies := make([]string, 8)
		var wg sync.WaitGroup
		for i := range bodies {
			wg.Go(func() {
				code, body := s.execute("root", token, "same")
				bodies[i] = fmt.Sprint(code, body)
			})
		}
		wg.Wait()
		for _, b := range bodies {
			require.Equal(t, bodies[0], b)
		}
		require.Contains(t, bodies[0], `"removed_count":"20"`)
		n, err := f.store.UnusedFileBytes(t.Context())
		require.NoError(t, err)
		require.Equal(t, int64(200), n)
	})
}

// A public link and a prune of the same attachment: exactly one of them wins.
func TestStorageCleanupShareRace(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		alice, err := f.store.GetIdentityByUsername("alice")
		require.NoError(t, err)
		for i := range 25 {
			id := f.file("open", "", 10, false)
			token := s.preview("root", channelScope(s.uuid(f, "open")), http.StatusOK).PreviewToken
			var shared error
			var code int
			var wg sync.WaitGroup
			start := make(chan struct{})
			wg.Go(func() {
				<-start
				_, shared = f.store.CreateMediaShareLink(domain.MediaShareLink{Token: fmt.Sprintf("s%d", i), AttachmentID: id,
					ChannelID: f.ids["open"], CreatedBy: alice.ID, CreatedAt: s.now, ExpiresAt: s.now.Add(time.Hour)}, false)
			})
			wg.Go(func() { <-start; code, _ = s.execute("root", token, fmt.Sprint("k", i)) })
			close(start)
			wg.Wait()
			a, err := f.store.GetAttachment(id)
			require.NoError(t, err)
			if shared == nil {
				require.Equal(t, http.StatusConflict, code)
				require.Nil(t, a.Removal)
			} else {
				require.ErrorIs(t, shared, domain.ErrAttachmentUnavailable)
				require.Equal(t, http.StatusOK, code)
				require.NotNil(t, a.Removal)
			}
		}
	})
}

// Writers with the same expected revision: one wins.
func TestStorageRetentionConcurrentWrites(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		codes := make([]int, 6)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				codes[i] = s.call(s.rest.handlePutAttachmentRetention, "root", http.MethodPut, "/",
					`{"scope":`+fortScope+`,"mode":"ATTACHMENT_RETENTION_MODE_TTL","ttl_seconds":"60","expected_revision":"0"}`, "").Code
			})
		}
		wg.Wait()
		won := 0
		for _, c := range codes {
			if c == http.StatusOK {
				won++
			} else {
				require.Equal(t, http.StatusConflict, c)
			}
		}
		require.Equal(t, 1, won)
	})
}

// failingStore can't delete while broken.
type failingStore struct {
	*media.FSStore
	broken bool
}

func (s *failingStore) Delete(ctx context.Context, key string) error {
	if s.broken {
		return errors.New("storage is down")
	}
	return s.FSStore.Delete(ctx, key)
}

// Tombstones over every way to the file, and what happens to the file.
func TestStorageCleanupTombstone(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		files := &failingStore{FSStore: s.media.cfg.Store.(*media.FSStore), broken: true}
		s.media.cfg.Store = files
		id := f.file("secret", "", 200, false)
		a, err := f.store.GetAttachment(id)
		require.NoError(t, err)
		require.NoError(t, files.Put(t.Context(), a.ObjectKey, strings.NewReader("x"), 1, "video/mp4"))
		signed, _, err := s.media.URL(t.Context(), *a, "inline")
		require.NoError(t, err)

		token := s.preview("root", fortScope, http.StatusOK).PreviewToken
		code, body := s.execute("root", token, "k")
		require.Equal(t, http.StatusOK, code, body)

		alice, err := f.store.GetIdentityByUsername("alice")
		require.NoError(t, err)
		caller := auth.Identity{ID: "uuid-alice", Username: "alice", DisplayName: "alice", Type: "user"}
		urls, err := s.media.RefreshURLs(t.Context(), nil, caller, alice.ID, []string{id}, "inline", false)
		require.NoError(t, err)
		require.Empty(t, urls, "the WebSocket's attachment_urls and REST")
		rec := s.call(s.rest.handleGetAttachment, "alice", http.MethodGet, "/", "", id)
		require.Contains(t, rec.Body.String(), `"status":"removed"`)
		require.NotContains(t, rec.Body.String(), `"url"`)
		require.Equal(t, http.StatusNotFound, s.call(s.rest.handleGetAttachment, "eve", http.MethodGet, "/", "", id).Code)
		require.Equal(t, http.StatusGone, s.call(s.rest.handleCreateAttachmentShare, "alice", http.MethodPost, "/", `{"ttl_seconds":3600}`, id).Code)
		require.Equal(t, http.StatusForbidden, s.call(s.rest.handleCreateAttachmentShare, "eve", http.MethodPost, "/", `{"ttl_seconds":3600}`, id).Code)
		rec = s.call(s.rest.handleGetAttachmentShare, "root", http.MethodGet, "/", "", id)
		require.NotContains(t, rec.Body.String(), "true")
		require.Equal(t, http.StatusNotFound, s.call(s.media.handleServe, "alice", http.MethodGet, signed, "", id).Code)

		usage := f.usage("root", "")
		require.Zero(t, usage.FortTotals.GetLiveBytes())
		require.Equal(t, int64(200), usage.FortTotals.GetPendingGcBytes())
		s.media.sweep(t.Context())
		require.Equal(t, int64(200), f.usage("root", "").FortTotals.GetPendingGcBytes(), "the deletion failed")
		files.broken = false
		s.media.sweep(t.Context())
		require.Zero(t, f.usage("root", "").FortTotals.GetPendingGcBytes())
		_, err = s.media.readBlob(t.Context(), a.ObjectKey, 10)
		require.ErrorIs(t, err, media.ErrNotFound)
	})
}

func TestMediaKindOf(t *testing.T) {
	for file, want := range map[[2]string]string{
		{"application/vnd.android.package-archive", "app.apk"}: "ARCHIVE",
		{"application/zip", "app.apk"}:                         "ARCHIVE",
		{"application/zip", "report.docx"}:                     "DOCUMENT",
		{"application/gzip", "src.tar.gz"}:                     "ARCHIVE",
		{"text/plain; charset=utf-8", "a"}:                     "DOCUMENT",
		{"application/octet-stream", "CLIP.MP4"}:               "VIDEO",
		{"application/octet-stream", "blob"}:                   "OTHER",
		{"model/stl", "part.stl"}:                              "OTHER",
		{"audio/ogg", "a.zip"}:                                 "AUDIO",
	} {
		require.Equal(t, "ATTACHMENT_MEDIA_KIND_"+want, mediaKindOf(file[0], file[1]).String(), file)
	}
}

// A card keeps its text and place when its picture is removed; later updates can't
// show the picture again.
func TestStorageCleanupCard(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}", f.rest.handleCardRevision)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-updates", f.rest.handleCardUpdate)
	code, att := f.upload(t, "alice", "open", "pic.png", "image/png", testPNG(t, 8, 8))
	require.Equal(t, http.StatusCreated, code)
	card := `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[
		{"id":"root","component":"Column","children":["pic","text"]},{"id":"pic","component":"Image","url":"attachment:pic.png"},{"id":"text","component":"Text","text":"one"}]}}]`
	payload, err := json.Marshal(map[string]any{"body": "a card", "a2ui": json.RawMessage(card), "attachment_ids": []string{att.Id}})
	require.NoError(t, err)
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/open/messages", bytes.NewReader(payload), nil)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body)
	var sent struct{ Seq int64 }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sent))

	a, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	ch, err := f.store.GetChannelByID(a.ChannelID)
	require.NoError(t, err)
	_, err = f.store.RemoveAttachments(t.Context(), domain.RemovalPlan{AttachmentIDs: []string{att.Id}, ChannelRevisions: map[string]int64{ch.UUID: 0}},
		domain.RemovalRetention, nil, time.Now())
	require.NoError(t, err)

	update := func(components string) (int, string) {
		body := `{"a2ui":[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[` + components + `]}}]}`
		rec := f.do("alice", http.MethodPost, "/api/v1/channels/open/messages/"+itoa(sent.Seq)+"/card-updates", strings.NewReader(body), nil)
		return rec.Code, rec.Body.String()
	}
	for name, want := range map[string]int{"pic.png": http.StatusBadRequest, att.Id: http.StatusUnprocessableEntity} {
		code, body := update(`{"id":"pic","component":"Image","url":"attachment:` + name + `"}`)
		require.Equal(t, want, code, body)
	}
	code, body := update(`{"id":"text","component":"Text","text":"two"}`)
	require.Equal(t, http.StatusOK, code, body)
	rec = f.do("bob", http.MethodGet, "/api/v1/channels/open/messages/"+itoa(sent.Seq)+"/card-revisions/2", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body)
	require.Contains(t, rec.Body.String(), "ATTACHMENT_REMOVAL_REASON_RETENTION")
	require.NotContains(t, rec.Body.String(), "/media/")
}

func (s *cleanupServer) list(user, query string, want int) *sharkfinv1.ListAttachmentStorageResponse {
	s.t.Helper()
	rec := s.call(s.rest.handleListAttachmentStorage, user, http.MethodGet, "/"+query, "", "")
	require.Equal(s.t, want, rec.Code, rec.Body)
	out := &sharkfinv1.ListAttachmentStorageResponse{}
	if want == http.StatusOK {
		require.NoError(s.t, wire.Unmarshal(rec.Body.Bytes(), out))
	}
	return out
}

// The totals are of everything the caller can read, each file once, whatever the
// page and the filter. They never tell of a channel or DM that is hidden.
func TestListAttachmentStorageTotalsDedupAndHiddenChannelIsolation(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		require.NoError(t, s.store.SetUserRole("alice", domain.RoleUser)) // the first one becomes an admin
		// One file in two channels that alice and bob read, and in their DM.
		f.file("open", "media/shared", 100, false)
		f.file("secret", "media/shared", 100, false)
		f.file("secret", "", 20, false)
		f.file("dm-alice-bob", "media/shared", 100, false)
		f.file("dm-alice-bob", "", 3000, false)
		f.file("open", "", 50_000, true) // not sent yet
		open, secret, dm := s.uuid(f, "open"), s.uuid(f, "secret"), s.uuid(f, "dm-alice-bob")

		const video, image = sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_VIDEO, "media_kinds=ATTACHMENT_MEDIA_KIND_IMAGE"
		check := func(got *sharkfinv1.ListAttachmentStorageResponse, count, bytes int64) {
			t.Helper()
			require.Equal(t, count, got.TotalAttachmentCount)
			require.NotNil(t, got.TotalLiveBytes)
			require.Equal(t, bytes, got.GetTotalLiveBytes())
			require.Len(t, got.TotalMediaKinds, 1)
			require.Equal(t, video, got.TotalMediaKinds[0].MediaKind)
			require.Equal(t, count, got.TotalMediaKinds[0].AttachmentCount)
			require.Equal(t, bytes, got.TotalMediaKinds[0].GetLiveBytes())
		}

		// eve reads only the public channel, root every channel but not the DM of others.
		check(s.list("eve", "", http.StatusOK), 1, 100)
		got := s.list("root", "", http.StatusOK)
		require.Len(t, got.Channels, 2)
		check(got, 3, 120)
		check(s.list("alice", "", http.StatusOK), 5, 3120)
		two := s.list("root", "", http.StatusOK)
		require.Equal(t, int64(220), two.Channels[0].GetLiveBytes()+two.Channels[1].GetLiveBytes(), "the channels share a file")

		// Neither the filter nor the page changes them.
		got = s.list("alice", "?"+image, http.StatusOK)
		require.Empty(t, got.Channels)
		check(got, 5, 3120)
		check(s.list("alice", "?media_kinds=ATTACHMENT_MEDIA_KIND_VIDEO", http.StatusOK), 5, 3120)
		first := s.list("alice", "?page_size=1", http.StatusOK)
		check(first, 5, 3120)
		second := s.list("alice", "?page_size=1&page_token="+first.NextPageToken, http.StatusOK)
		require.Len(t, second.Channels, 1)
		require.NotEqual(t, first.Channels[0].ChannelUuid, second.Channels[0].ChannelUuid)
		check(second, 5, 3120)

		// One channel.
		check(s.list("alice", "?channel_uuid="+secret, http.StatusOK), 2, 120)
		check(s.list("alice", "?channel_uuid="+secret+"&"+image, http.StatusOK), 2, 120)
		s.list("eve", "?channel_uuid="+secret, http.StatusNotFound)
		s.list("root", "?channel_uuid="+dm, http.StatusNotFound)

		// A grant for one channel isn't one for the Fort.
		s.usePolicy(`{
			"groups": {"super_admin": ["root"]},
			"channels": [{"channel": "*", "read": ["alice", "bob", "eve", "root"]}],
			"sharkfin": [
				{"id": "one", "principals": ["alice"], "capabilities": [{"permission": "sharkfin:storage:prune", "scope": {"channel": "open"}}]},
				{"id": "all", "principals": ["bob"], "capabilities": ["sharkfin:storage:prune"]}
			]
		}`)
		got = s.list("alice", "", http.StatusOK)
		require.False(t, got.CanPruneFort)
		for _, ch := range got.Channels {
			require.Equal(t, ch.ChannelUuid == open, ch.CanPrune, ch.Channel)
		}
		require.True(t, s.list("bob", "", http.StatusOK).CanPruneFort)
		require.True(t, s.list("root", "", http.StatusOK).CanPruneFort)
		require.False(t, s.list("eve", "", http.StatusOK).CanPruneFort)
	})
}

// Everybody sees how long the files of their channels are kept. Only an
// administrator reads and writes the policies.
func TestListAttachmentStorageEffectiveRetentionVisibilityAndWriteGate(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		s := cleanupFixture(t, f)
		require.NoError(t, s.store.SetUserRole("alice", domain.RoleUser)) // the first one becomes an admin
		f.file("open", "", 100, false)
		f.file("secret", "", 200, false)
		open, secret := s.uuid(f, "open"), s.uuid(f, "secret")

		const (
			off         = sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_DISABLED
			ttl         = sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_TTL
			fromFort    = sharkfinv1.AttachmentStorageScopeKind_ATTACHMENT_STORAGE_SCOPE_KIND_FORT
			fromChannel = sharkfinv1.AttachmentStorageScopeKind_ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL
		)
		check := func(got *sharkfinv1.EffectiveAttachmentRetention, mode sharkfinv1.AttachmentRetentionMode, seconds int64, source sharkfinv1.AttachmentStorageScopeKind) {
			t.Helper()
			require.NotNil(t, got)
			require.Equal(t, mode, got.Mode)
			require.Equal(t, seconds, got.TtlSeconds)
			require.Equal(t, source, got.Source)
		}
		put := func(user, scope, mode string, want int) {
			t.Helper()
			rec := s.call(s.rest.handlePutAttachmentRetention, user, http.MethodPut, "/",
				`{"scope":`+scope+`,"mode":"ATTACHMENT_RETENTION_MODE_`+mode+`,"expected_revision":"0"}`, "")
			require.Equal(t, want, rec.Code, rec.Body)
		}
		get := func(user, query string, want int) {
			t.Helper()
			rec := s.call(s.rest.handleGetAttachmentRetention, user, http.MethodGet, "/?scope_kind=ATTACHMENT_STORAGE_SCOPE_KIND_"+query, "", "")
			require.Equal(t, want, rec.Code, rec.Body)
		}

		got := s.list("eve", "", http.StatusOK)
		check(got.FortEffectiveRetention, off, 0, fromFort)
		require.Len(t, got.Channels, 1)
		check(got.Channels[0].EffectiveRetention, off, 0, fromFort)

		put("root", fortScope, `TTL","ttl_seconds":"86400"`, http.StatusOK)
		put("root", channelScope(secret), `DISABLED"`, http.StatusOK)

		got = s.list("alice", "", http.StatusOK)
		check(got.FortEffectiveRetention, ttl, 86400, fromFort)
		require.Len(t, got.Channels, 2)
		for _, ch := range got.Channels {
			if ch.ChannelUuid == secret {
				check(ch.EffectiveRetention, off, 0, fromChannel)
			} else {
				check(ch.EffectiveRetention, ttl, 86400, fromFort)
			}
		}
		// The Fort's stays the Fort's when asked for one channel, and with no rows.
		got = s.list("alice", "?channel_uuid="+secret+"&media_kinds=ATTACHMENT_MEDIA_KIND_IMAGE", http.StatusOK)
		require.Empty(t, got.Channels)
		check(got.FortEffectiveRetention, ttl, 86400, fromFort)

		got = s.list("eve", "", http.StatusOK)
		require.Len(t, got.Channels, 1)
		require.Equal(t, open, got.Channels[0].ChannelUuid)
		s.list("eve", "?channel_uuid="+secret, http.StatusNotFound)

		for _, user := range []string{"alice", "eve"} {
			get(user, "FORT", http.StatusForbidden)
			get(user, "CHANNEL&channel_uuid="+open, http.StatusForbidden)
			put(user, fortScope, `DISABLED"`, http.StatusForbidden)
			put(user, channelScope(open), `DISABLED"`, http.StatusForbidden)
		}
		require.NoError(t, s.store.SetUserRole("eve", domain.RoleAdmin))
		get("eve", "FORT", http.StatusOK)
		put("eve", channelScope(open), `TTL","ttl_seconds":"60"`, http.StatusOK)
		for _, ch := range s.list("alice", "", http.StatusOK).Channels {
			if ch.ChannelUuid == open {
				check(ch.EffectiveRetention, ttl, 60, fromChannel)
			}
		}
	})
}
