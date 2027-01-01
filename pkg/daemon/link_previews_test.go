// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func page(r *http.Request, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r,
	}, nil
}

// announce stores a message and sends it to everyone, as all senders do.
func (f *mediaFixture) announce(t *testing.T, body string) int64 {
	t.Helper()
	ch, err := f.store.GetChannelByID(f.ids["open"])
	require.NoError(t, err)
	alice, err := f.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	id, seq, err := f.store.SendMessage(ch.ID, alice.ID, body, nil, nil, nil)
	require.NoError(t, err)
	f.rest.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{ID: id, Seq: seq, From: "alice", Body: body}, nil, nil, f.store)
	return id
}

func (f *mediaFixture) previews(t *testing.T, id int64) domain.LinkPreviews {
	t.Helper()
	p, err := f.store.GetLinkPreviews(id)
	require.NoError(t, err)
	return p
}

func (f *mediaFixture) startPreviews(t *testing.T, tr roundTrip) *linkPreviewer {
	p := newLinkPreviewer(t.Context(), f.store, f.rest.hub, f.media, LinkPreviewConfig{Transport: tr})
	t.Cleanup(p.Close)
	f.rest.hub.setLinkPreviews(p)
	return p
}

// The files of previews are deleted once no message shows them, and when a newer
// read replaces them, but never with the attachments.
func TestLinkPreviewFilesArePruned(t *testing.T) {
	blobs := newMemStore()
	f := newMediaFixture(t, blobs, MediaConfig{})
	f.startPreviews(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, ".svg") {
			return page(r, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="red"/></svg>`)
		}
		return page(r, `<title>T</title><link rel="icon" href="/i.svg">`)
	})
	files := func() (out []string) {
		blobs.mu.Lock()
		defer blobs.mu.Unlock()
		for k := range blobs.blobs {
			require.True(t, strings.HasPrefix(k, "link-previews/"), k)
			out = append(out, k)
		}
		return out
	}
	id := f.announce(t, "https://a.example/x")
	require.Eventually(t, func() bool { return len(f.previews(t, id).Items) == 1 }, 10*time.Second, 5*time.Millisecond)
	require.Len(t, files(), 1)

	f.media.now = func() time.Time { return time.Now().Add(1000 * time.Hour) }
	f.media.sweep(t.Context())
	require.Len(t, files(), 1, "a message shows it")
	changed, err := f.store.RemoveLinkPreviews(id, "idn", time.Now())
	require.NoError(t, err)
	require.True(t, changed)
	f.media.now = time.Now
	f.media.sweep(t.Context())
	require.Len(t, files(), 1, "not expired")
	f.media.now = func() time.Time { return time.Now().Add(1000 * time.Hour) }
	f.media.sweep(t.Context())
	require.Empty(t, files())
}

// A store that can't take the pictures costs only them, and leaves no row that
// names a missing file.
func TestLinkPreviewWithoutItsPicture(t *testing.T) {
	f := newMediaFixture(t, failingPuts{newMemStore()}, MediaConfig{})
	f.startPreviews(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, ".svg") {
			return page(r, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="red"/></svg>`)
		}
		return page(r, `<title>T</title><link rel="icon" href="/i.svg">`)
	})
	id := f.announce(t, "https://a.example/x")
	require.Eventually(t, func() bool { return len(f.previews(t, id).Items) == 1 }, 10*time.Second, 5*time.Millisecond)
	p := f.previews(t, id).Items[0]
	require.Equal(t, "T", p.Title)
	require.Equal(t, "text", p.CardType)
	require.Zero(t, p.Icon)
}

type failingPuts struct{ *memStore }

func (failingPuts) Put(context.Context, string, io.Reader, int64, string) error {
	return errors.New("disk full")
}

// More links than the queue holds neither block the senders nor stay pending.
func TestLinkPreviewQueueIsBounded(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	p := f.startPreviews(t, func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	const extra = 5
	var ids []int64
	for i := range linkPreviewQueue + linkPreviewWorkers + extra {
		ids = append(ids, f.announce(t, fmt.Sprintf("https://a.example/%d", i)))
		if i == linkPreviewWorkers-1 {
			require.Eventually(t, func() bool { return len(p.queue) == 0 }, 10*time.Second, time.Millisecond)
		}
	}
	for _, id := range ids[len(ids)-extra:] {
		require.Equal(t, domain.LinkPreviews{}, f.previews(t, id))
	}
	require.True(t, f.previews(t, ids[0]).Pending)
	p.Close()
	require.True(t, f.previews(t, ids[0]).Pending, "read after the next start")
	fresh, err := f.store.LinkPreviewFresh("x", time.Now())
	require.NoError(t, err)
	require.False(t, fresh)

	require.NoError(t, settlePendingLinkPreviews(f.store)) // a start without previews
	for _, id := range ids {
		require.Equal(t, domain.LinkPreviews{}, f.previews(t, id))
	}
}
