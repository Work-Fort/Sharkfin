// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// storageFixture has the channels and people of membershipFixture: alice and bob
// are in "secret" and share a direct message, root is a super admin.
type storageFixture struct {
	t     *testing.T
	store domain.Store
	rest  *RESTHandler
	ids   map[string]int64
	n     int
}

func storageBackends(t *testing.T, run func(t *testing.T, f *storageFixture)) {
	start := func(t *testing.T, store domain.Store) {
		run(t, &storageFixture{t: t, store: store, rest: NewRESTHandler(store, NewHub(nil), nil), ids: membershipFixture(t, store)})
	}
	t.Run("sqlite", func(t *testing.T) { start(t, openStatsSQLite(t)) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		s, err := infra.Open(postgresSchema(t, dsn))
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		start(t, s)
	})
}

// file stores an attachment of alice's in the channel; key "" gives it a file of
// its own. It is sent unless pending.
func (f *storageFixture) file(channel, key string, size int64, pending bool) string {
	f.t.Helper()
	alice, err := f.store.GetIdentityByUsername("alice")
	require.NoError(f.t, err)
	f.n++
	id := fmt.Sprintf("att_%032x", f.n)
	if key == "" {
		key = "media/" + id
	}
	require.NoError(f.t, f.store.CreateAttachment(&domain.Attachment{
		ID: id, UploaderIdentityID: alice.ID, ChannelID: f.ids[channel], Backend: "fs", ObjectKey: key,
		Filename: "a.mp4", ContentType: "video/mp4", SizeBytes: size, SHA256: "x",
	}))
	if !pending {
		_, _, err = f.store.SendMessageWithAttachments(f.ids[channel], alice.ID, "", nil, nil, nil, []string{id})
		require.NoError(f.t, err)
	}
	return id
}

func (f *storageFixture) get(user, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/v1/storage/usage"+query, nil)
	if user != "" {
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
			ID: "uuid-" + user, Username: user, DisplayName: user, Type: "user",
		}))
	}
	rec := httptest.NewRecorder()
	f.rest.handleStorageUsage(rec, req)
	return rec
}

func (f *storageFixture) usage(user, query string) *commonv1.StorageUsage {
	f.t.Helper()
	rec := f.get(user, query)
	require.Equal(f.t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(f.t, "private, no-store", rec.Header().Get("Cache-Control"))
	out := &commonv1.StorageUsage{}
	require.NoError(f.t, wire.Unmarshal(rec.Body.Bytes(), out))
	require.Equal(f.t, "sharkfin", out.Service)
	require.NotNil(f.t, out.AsOf)
	return out
}

func TestStorageUsageVisibility(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		f.file("open", "", 400, false)
		f.file("secret", "", 800, false)
		f.file("dm-alice-bob", "", 1200, false)
		f.file("open", "", 40, true)

		// root reads every channel, but no direct message of others.
		root := f.usage("root", "")
		require.False(t, root.Incomplete)
		require.False(t, root.FortTotalsWithheld)
		require.Equal(t, int64(2440), root.FortTotals.GetLiveBytes())
		require.Equal(t, int64(2400), root.FortTotals.GetEstimatedReclaimableBytes())
		require.Nil(t, root.FortTotals.PendingGcBytes, "unknown isn't zero")
		require.Nil(t, root.FortTotals.LockedBackupBytes, "unknown isn't zero")
		require.Equal(t, int64(1200), root.GetVisibleLiveBytes())
		require.Len(t, root.Buckets, 2)
		require.Equal(t, "secret", root.Buckets[0].Name)
		require.Equal(t, int64(800), root.Buckets[0].GetEstimatedReclaimableBytes())

		bob := f.usage("bob", "")
		require.True(t, bob.FortTotalsWithheld)
		require.Nil(t, bob.FortTotals)
		require.Equal(t, int64(2400), bob.GetVisibleLiveBytes())
		require.Len(t, bob.Buckets, 3)
		require.Equal(t, "dm", bob.Buckets[0].Kind)
		require.Equal(t, "alice", bob.Buckets[0].Name)
		for _, b := range bob.Buckets {
			require.Nil(t, b.EstimatedReclaimableBytes)
		}

		// eve is in neither the private channel nor the direct message.
		require.NotContains(t, f.get("eve", "").Body.String(), "secret")
		eve := f.usage("eve", "")
		require.Equal(t, int64(400), eve.GetVisibleLiveBytes())
		require.Len(t, eve.Buckets, 1)
		require.Empty(t, f.usage("eve", "?bucket_kind=dm").Buckets)
		require.Equal(t, http.StatusUnauthorized, f.get("", "").Code)
	})
}

// The query selects buckets only: the totals are the same in every answer.
func TestStorageUsagePages(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		f.file("open", "", 400, false)
		f.file("secret", "", 400, false)
		all := f.usage("root", "")
		for _, q := range []string{"?page_size=1", "?bucket_kind=dm", "?bucket_kind=unknown", "?page_size=1&page_token=" + f.usage("root", "?page_size=1").NextPageToken} {
			got := f.usage("root", q)
			require.True(t, proto.Equal(all.FortTotals, got.FortTotals), q)
			require.Equal(t, all.GetVisibleLiveBytes(), got.GetVisibleLiveBytes(), q)
		}

		f.file("dm-alice-bob", "", 1200, false)
		seen := map[string]bool{}
		token := ""
		for range 3 {
			page := f.usage("bob", "?page_size=1&page_token="+token)
			require.Len(t, page.Buckets, 1)
			seen[page.Buckets[0].Id] = true
			token = page.NextPageToken
		}
		require.Empty(t, token)
		require.Len(t, seen, 3)

		first := f.usage("bob", "?page_size=1").NextPageToken
		for _, q := range []string{"?page_size=-1", "?page_size=x", "?page_token=nope", "?bucket_kind=dm&page_token=" + first} {
			require.Equal(t, http.StatusBadRequest, f.get("bob", q).Code, q)
		}
	})
}

// A file in "open" gets a second reference from a direct message. Whoever lacks
// one of the two permissions gets the same answer as before, byte for byte.
func TestStorageUsageHiddenReference(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		pol, err := policy.Parse([]byte(`{
			"groups": {"staff": ["alice", "bob", "eve", "viewer", "cleaner", "both"]},
			"channels": [{"channel": "*", "read": ["group:staff"]}],
			"sharkfin": [
				{"id": "view", "principals": ["viewer", "both"], "capabilities": ["sharkfin:storage:view"]},
				{"id": "clean", "principals": ["cleaner", "both"], "capabilities": ["sharkfin:storage:prune"]}]}`))
		require.NoError(t, err)
		f.rest.SetPolicy(policy.NewDynamicReloader(pol, nil))
		f.file("open", "media/shared", 400, false)
		f.file("open", "", 40, false)

		restricted := []string{"eve", "viewer", "cleaner"}
		answer := func(user string) string {
			out := f.usage(user, "")
			require.Len(t, out.Buckets, 1)
			require.Equal(t, int64(440), out.Buckets[0].GetLiveBytes())
			require.Equal(t, int64(440), out.GetVisibleLiveBytes())
			if user != "both" {
				require.Nil(t, out.Buckets[0].EstimatedReclaimableBytes, user)
			}
			require.Equal(t, user != "viewer" && user != "both", out.FortTotalsWithheld, user)
			out.AsOf = nil
			body, err := wire.Marshal(out)
			require.NoError(t, err)
			return string(body)
		}
		before := map[string]string{}
		for _, user := range restricted {
			before[user] = answer(user)
		}
		require.Equal(t, int64(440), f.usage("both", "").Buckets[0].GetEstimatedReclaimableBytes())

		f.file("dm-alice-bob", "media/shared", 400, false)
		for _, user := range restricted {
			require.Equal(t, before[user], answer(user), user)
		}
		both := f.usage("both", "")
		require.Equal(t, int64(40), both.Buckets[0].GetEstimatedReclaimableBytes())
		require.Equal(t, int64(440), both.FortTotals.GetLiveBytes(), "the shared file counts once")
		require.Equal(t, int64(440), f.usage("bob", "").GetVisibleLiveBytes(), "also for who sees both references")
	})
}

func TestStorageUsagePinned(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		id := f.file("open", "", 400, false)
		root, err := f.store.GetIdentityByUsername("root")
		require.NoError(t, err)
		now := time.Now().UTC()
		_, err = f.store.CreateMediaShareLink(domain.MediaShareLink{Token: "t", AttachmentID: id, ChannelID: f.ids["open"], CreatedBy: root.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, false)
		require.NoError(t, err)
		got := f.usage("root", "")
		require.Equal(t, int64(400), got.FortTotals.GetLiveBytes())
		require.NotNil(t, got.FortTotals.EstimatedReclaimableBytes)
		require.Zero(t, got.FortTotals.GetEstimatedReclaimableBytes())
		require.Zero(t, got.Buckets[0].GetEstimatedReclaimableBytes())
	})
}

// The size of a poster from before sizes were recorded is unknown until the
// sweeper has measured it.
func TestStorageUsageUnmeasured(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	s := &storageFixture{t: t, store: f.store, rest: f.rest, ids: f.ids}
	alice, err := f.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	now := time.Now().UTC()
	a := domain.Attachment{
		ID: "att_000000000000000000000000000000ff", UploaderIdentityID: alice.ID, ChannelID: f.ids["secret"], Backend: "fs", ObjectKey: "media/m",
		Filename: "part.stl", ContentType: "model/stl", SizeBytes: 100, SHA256: "x", CreatedAt: now, AttachedAt: &now,
	}
	require.NoError(t, f.store.(domain.BackupStore).ImportAttachment(a))
	require.NoError(t, f.media.cfg.Store.Put(t.Context(), posterKey(a), bytes.NewReader(make([]byte, 7)), 7, "image/webp"))

	got := s.usage("root", "")
	require.True(t, got.Incomplete)
	require.Equal(t, commonv1.StorageIncompleteReason_STORAGE_INCOMPLETE_REASON_NOT_MEASURED, got.IncompleteReason)
	require.False(t, s.usage("eve", "").Incomplete, "no sign of a file in a hidden channel")

	f.media.sweep(t.Context())
	got = s.usage("root", "")
	require.False(t, got.Incomplete)
	require.Equal(t, int64(107), got.FortTotals.GetLiveBytes())
}
