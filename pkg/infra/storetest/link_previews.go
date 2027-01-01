// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// LinkPreviews checks the previews of messages and the cache behind them. open
// returns an empty store.
func LinkPreviews(t *testing.T, open func(t *testing.T) domain.Store) {
	now := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	a, b := domain.PreviewURL{Hash: "ha", URL: "https://a.example/"}, domain.PreviewURL{Hash: "hb", URL: "https://b.example/"}
	ready := func(u domain.PreviewURL, key string) domain.CachedLinkPreview {
		return domain.CachedLinkPreview{
			LinkPreviewCard: domain.LinkPreviewCard{
				PreviewURL: u, SiteName: "Site", Title: "Title " + key, Description: "Text", ThemeColor: "#0c0b19", CardType: "large", ImageAlt: "Alt",
				Image: domain.PreviewAsset{Key: key + "-image", ContentType: "image/png", Width: 1200, Height: 630},
				Icon:  domain.PreviewAsset{Key: key + "-icon", ContentType: "image/x-icon", Width: 48, Height: 32},
			},
			Status: domain.LinkPreviewReady, FetchedAt: now, ExpiresAt: now.Add(24 * time.Hour),
		}
	}
	failed := func(u domain.PreviewURL, at time.Time) domain.CachedLinkPreview {
		return domain.CachedLinkPreview{LinkPreviewCard: domain.LinkPreviewCard{PreviewURL: u}, Status: domain.LinkPreviewError, FetchedAt: at, ExpiresAt: at.Add(time.Hour)}
	}
	type fixture struct {
		domain.Store
		user string
		ch   int64
		send func() int64
	}
	setup := func(t *testing.T) fixture {
		s := open(t)
		u, err := s.UpsertIdentity("sub-p", "person", "Person", "user", "user")
		require.NoError(t, err)
		ch, err := s.CreateChannel("previews", true, []string{u.ID}, "channel")
		require.NoError(t, err)
		return fixture{s, u.ID, ch, func() int64 {
			id, _, err := s.SendMessage(ch, u.ID, "hello", nil, nil, nil)
			require.NoError(t, err)
			return id
		}}
	}
	save := func(t *testing.T, s domain.Store, p domain.CachedLinkPreview) []string {
		t.Helper()
		unused, err := s.SaveLinkPreview(p)
		require.NoError(t, err)
		return unused
	}
	get := func(t *testing.T, s domain.Store, id int64) domain.LinkPreviews {
		t.Helper()
		p, err := s.GetLinkPreviews(id)
		require.NoError(t, err)
		m, err := s.GetMessageByID(id)
		require.NoError(t, err)
		require.Equal(t, p, m.LinkPreviews, "a message has the same previews")
		return p
	}

	t.Run("pending, then ready", func(t *testing.T) {
		f := setup(t)
		id := f.send()
		require.Zero(t, get(t, f, id))
		require.NoError(t, f.BeginLinkPreviews(id, []domain.PreviewURL{a, b}, now))
		require.Equal(t, domain.LinkPreviews{Pending: true}, get(t, f, id))
		urls, err := f.ListPreviewURLs(id)
		require.NoError(t, err)
		require.Equal(t, []domain.PreviewURL{a, b}, urls)

		save(t, f, failed(a, now))
		save(t, f, ready(b, "b"))
		require.Equal(t, domain.LinkPreviews{Pending: true}, get(t, f, id), "nothing shows while pending")
		for _, want := range []bool{true, false} {
			changed, err := f.SettleLinkPreviews(id)
			require.NoError(t, err)
			require.Equal(t, want, changed)
		}
		require.Equal(t, domain.LinkPreviews{Items: []domain.LinkPreview{{Position: 1, LinkPreviewCard: ready(b, "b").LinkPreviewCard}}}, get(t, f, id))

		// Everything is read now, so the next message has its previews at once.
		next := f.send()
		require.NoError(t, f.BeginLinkPreviews(next, []domain.PreviewURL{b}, now))
		require.Len(t, get(t, f, next).Items, 1)
		stale := f.send()
		require.NoError(t, f.BeginLinkPreviews(stale, []domain.PreviewURL{b}, now.Add(24*time.Hour)))
		require.True(t, get(t, f, stale).Pending)

		msgs, err := f.GetMessages(f.ch, nil, nil, 10, nil)
		require.NoError(t, err)
		require.Len(t, msgs, 3)
		require.Len(t, msgs[0].LinkPreviews.Items, 1)
		require.Len(t, msgs[1].LinkPreviews.Items, 1)
		require.True(t, msgs[2].LinkPreviews.Pending)
	})

	t.Run("removal is final", func(t *testing.T) {
		f := setup(t)
		id, early := f.send(), f.send()
		require.NoError(t, f.BeginLinkPreviews(id, []domain.PreviewURL{a}, now))
		for _, want := range []bool{true, false} {
			changed, err := f.RemoveLinkPreviews(id, f.user, now)
			require.NoError(t, err)
			require.Equal(t, want, changed)
		}
		save(t, f, ready(a, "a"))
		changed, err := f.SettleLinkPreviews(id)
		require.NoError(t, err)
		require.False(t, changed)
		require.Equal(t, domain.LinkPreviews{Removed: true}, get(t, f, id))
		urls, err := f.ListPreviewURLs(id)
		require.NoError(t, err)
		require.Empty(t, urls)

		// Removed before the server got to record the links.
		_, err = f.RemoveLinkPreviews(early, f.user, now)
		require.NoError(t, err)
		require.NoError(t, f.BeginLinkPreviews(early, []domain.PreviewURL{a}, now))
		require.Equal(t, domain.LinkPreviews{Removed: true}, get(t, f, early))
		ids, err := f.ListPendingLinkPreviews(0, 10)
		require.NoError(t, err)
		require.Empty(t, ids)
	})

	t.Run("pending list", func(t *testing.T) {
		f := setup(t)
		one, two := f.send(), f.send()
		for _, id := range []int64{one, two} {
			require.NoError(t, f.BeginLinkPreviews(id, []domain.PreviewURL{a}, now))
		}
		ids, err := f.ListPendingLinkPreviews(0, 1)
		require.NoError(t, err)
		require.Equal(t, []int64{one}, ids)
		ids, err = f.ListPendingLinkPreviews(one, 10)
		require.NoError(t, err)
		require.Equal(t, []int64{two}, ids)
	})

	t.Run("cache", func(t *testing.T) {
		f := setup(t)
		fresh := func(hash string, at time.Time) bool {
			ok, err := f.LinkPreviewFresh(hash, at)
			require.NoError(t, err)
			return ok
		}
		require.False(t, fresh("ha", now))
		require.Empty(t, save(t, f, ready(a, "one")))
		require.True(t, fresh("ha", now.Add(23*time.Hour)))
		require.False(t, fresh("ha", now.Add(24*time.Hour)))

		require.Equal(t, []string{"one-image", "one-icon"}, save(t, f, ready(a, "two")))
		// A failed read keeps what messages show.
		id := f.send()
		require.NoError(t, f.BeginLinkPreviews(id, []domain.PreviewURL{a}, now))
		later := now.Add(25 * time.Hour)
		require.Empty(t, save(t, f, failed(a, later)))
		require.Equal(t, "Title two", get(t, f, id).Items[0].Title)
		require.True(t, fresh("ha", later))
		require.False(t, fresh("ha", later.Add(time.Hour)))

		save(t, f, ready(b, "b"))
		save(t, f, failed(domain.PreviewURL{Hash: "hc", URL: "https://c.example/"}, now))
		prune := func(before time.Time, limit, want int) []string {
			n, unused, err := f.PruneLinkPreviews(before, limit)
			require.NoError(t, err)
			require.Equal(t, want, n)
			return unused
		}
		prune(now, 10, 0)
		far := now.Add(1000 * time.Hour)
		require.Empty(t, prune(far, 1, 1), "the one that expired first had no files")
		require.Equal(t, []string{"b-image", "b-icon"}, prune(far, 10, 1))
		require.Len(t, get(t, f, id).Items, 1, "a message still uses it")
		_, err := f.RemoveLinkPreviews(id, f.user, now)
		require.NoError(t, err)
		require.Equal(t, []string{"two-image", "two-icon"}, prune(far, 10, 1))
	})
}
