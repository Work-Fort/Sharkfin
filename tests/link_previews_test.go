// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// fakeWeb answers for every site, without a network. A page whose path starts with
// /gated waits for open.
type fakeWeb struct {
	mu    sync.Mutex
	gates map[string]chan struct{}
	reads map[string]int
	now   int
}

func newFakeWeb() *fakeWeb {
	return &fakeWeb{gates: map[string]chan struct{}{}, reads: map[string]int{}}
}

func (w *fakeWeb) gate(path string) chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gates[path] == nil {
		w.gates[path] = make(chan struct{})
	}
	return w.gates[path]
}

func (w *fakeWeb) open(path string) { close(w.gate(path)) }

func (w *fakeWeb) count(path string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reads[path]
}

// busy is how many requests are waiting for an answer.
func (w *fakeWeb) busy() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *fakeWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	path := r.URL.Path
	w.mu.Lock()
	w.reads[path]++
	w.now++
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.now--
		w.mu.Unlock()
	}()
	if strings.HasPrefix(path, "/gated") {
		select {
		case <-w.gate(path):
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	rec := httptest.NewRecorder()
	switch {
	case path == "/og.png":
		_ = png.Encode(rec, image.NewRGBA(image.Rect(0, 0, 1200, 630)))
	case path == "/cup.svg":
		rec.Header().Set("Content-Type", "image/svg+xml")
		_, _ = rec.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="#fc3"/></svg>`)
	case strings.HasSuffix(path, "-empty"):
		rec.Header().Set("Content-Type", "text/html")
		_, _ = rec.WriteString("<p>nothing to show")
	case strings.HasSuffix(path, ".ico"):
		rec.WriteHeader(http.StatusNotFound)
	default:
		rec.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = rec.WriteString(`<title>Bolt Bikes: the new city bike</title><meta property="og:site_name" content="Bolt Bikes">
			<meta name="theme-color" content="#0c0b19"><meta name="twitter:card" content="summary_large_image">
			<meta property="og:image" content="/og.png"><link rel="icon" href="/cup.svg">`)
	}
	res := rec.Result()
	res.Request = r
	return res, nil
}

func startPreviewServer(t *testing.T, dsn string, configure ...configureServer) (*liveDesignServer, *fakeWeb) {
	w := newFakeWeb()
	s := startLiveDesignServer(t, dsn, append(configure, func(_ *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
		cfg.LinkPreviews = &pkgdaemon.LinkPreviewConfig{Transport: w, OwnURLs: []string{"https://chat.example.com/auth/callback"}}
	})...)
	return s, w
}

// post sends a message and returns its ID.
func (s *liveDesignServer) post(who, channel, body string) int64 {
	s.t.Helper()
	raw, err := json.Marshal(map[string]string{"body": body})
	require.NoError(s.t, err)
	var out struct {
		ID int64 `json:"id"`
	}
	require.NoError(s.t, json.Unmarshal([]byte(s.call(who, "POST", "/api/v1/channels/"+channel+"/messages", string(raw), 201)), &out))
	require.NotZero(s.t, out.ID)
	return out.ID
}

// previewState is how a message shows its previews, wherever it comes from.
type previewState struct {
	Previews []*sharkfinv1.LinkPreview
	Pending  bool
	Removed  bool
}

func (p previewState) String() string { raw, _ := json.Marshal(p); return string(raw) }

// history returns the previews of a message over REST.
func (s *liveDesignServer) history(who, channel string, id int64) previewState {
	s.t.Helper()
	return s.findPreviews(s.call(who, "GET", "/api/v1/channels/"+channel+"/messages?limit=100", "", 200), id)
}

func (s *liveDesignServer) findPreviews(raw string, id int64) previewState {
	s.t.Helper()
	if strings.HasPrefix(strings.TrimSpace(raw), "[") {
		raw = `{"messages":` + raw + `}`
	}
	var list sharkfinv1.ListMessagesResponse
	require.NoError(s.t, wire.Unmarshal([]byte(raw), &list))
	for _, m := range list.Messages {
		if m.Id == id {
			return previewState{m.LinkPreviews, m.LinkPreviewsPending, m.LinkPreviewsRemoved}
		}
	}
	require.FailNow(s.t, "message not found", "%d in %s", id, raw)
	return previewState{}
}

// previewSocket collects what a client sees of the previews of messages.
type previewSocket struct {
	s    *liveDesignServer
	conn *websocket.Conn
	seen []string // "new 1" and "previews 1", in order
	now  map[int64]previewState
}

func (s *liveDesignServer) previewSocket(who string) *previewSocket {
	s.t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+s.addr+"/ws", http.Header{"Authorization": {"Bearer " + s.who[who].token}})
	require.NoError(s.t, err)
	s.t.Cleanup(func() { conn.Close() })
	c := &previewSocket{s: s, conn: conn, now: map[int64]previewState{}}
	c.call("ping", `{}`) // registered once it answers
	return c
}

func (c *previewSocket) next() liveDesignFrame {
	c.s.t.Helper()
	require.NoError(c.s.t, c.conn.SetReadDeadline(time.Now().Add(15*time.Second)))
	var f liveDesignFrame
	require.NoError(c.s.t, c.conn.ReadJSON(&f))
	switch f.Type {
	case "message.new":
		var m sharkfinv1.NewMessage
		require.NoError(c.s.t, wire.Unmarshal(f.D, &m))
		c.seen = append(c.seen, fmt.Sprint("new ", m.Id))
		c.now[m.Id] = previewState{m.LinkPreviews, m.LinkPreviewsPending, m.LinkPreviewsRemoved}
	case "message.link_previews":
		var fields map[string]any
		require.NoError(c.s.t, json.Unmarshal(f.D, &fields))
		for _, k := range []string{"channel", "message_id", "seq", "link_previews", "link_previews_pending", "link_previews_removed"} {
			require.Contains(c.s.t, fields, k)
		}
		var m sharkfinv1.MessageLinkPreviewsUpdated
		require.NoError(c.s.t, wire.Unmarshal(f.D, &m))
		require.NotZero(c.s.t, m.Seq)
		require.NotEmpty(c.s.t, m.Channel)
		require.False(c.s.t, c.now[m.MessageId].Removed, "previews after their removal")
		c.seen = append(c.seen, fmt.Sprint("previews ", m.MessageId))
		c.now[m.MessageId] = previewState{m.LinkPreviews, m.LinkPreviewsPending, m.LinkPreviewsRemoved}
	}
	return f
}

// call sends a request and returns its answer, after reading what came before.
func (c *previewSocket) call(typ, d string) string {
	c.s.t.Helper()
	require.NoError(c.s.t, c.conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"`+typ+`","ref":"mine","d":`+d+`}`)))
	for {
		if f := c.next(); f.Ref == "mine" {
			return string(f.D)
		}
	}
}

// until reads until the client has this in seen, and returns the message's state.
func (c *previewSocket) until(what string, id int64) previewState {
	c.s.t.Helper()
	want := fmt.Sprint(what, " ", id)
	for !strings.Contains("|"+strings.Join(c.seen, "|")+"|", "|"+want+"|") {
		c.next()
	}
	return c.now[id]
}

// eventsOf returns what the client saw of a message until now.
func (c *previewSocket) eventsOf(id int64) []string {
	c.s.t.Helper()
	c.call("ping", `{}`)
	var out []string
	for _, e := range c.seen {
		if what, of, _ := strings.Cut(e, " "); of == fmt.Sprint(id) {
			out = append(out, what)
		}
	}
	return out
}

func previewPath(id int64) string { return fmt.Sprintf("/api/v1/messages/%d/link-previews", id) }

func TestPreviewHistoryLiveRemoveRace(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s, web := startPreviewServer(t, dsn)
		ann, bob, eve := s.previewSocket("ann"), s.previewSocket("bob"), s.previewSocket("eve")
		same := func(id int64, want previewState) {
			t.Helper()
			require.Equal(t, want.String(), s.history("bob", "studio", id).String(), "history and the live event agree")
			ws := s.findPreviews(bob.call("history", `{"channel":"studio"}`), id)
			require.Equal(t, want.String(), ws.String())
			require.Equal(t, want.String(), s.findPreviews(s.previewSocket("bob").call("history", `{"channel":"studio"}`), id).String(), "after connecting again")
		}

		// Pending, then ready.
		id := s.post("ann", "studio", "look: https://bikes.example/gated-1")
		require.Equal(t, previewState{Pending: true}, bob.until("new", id))
		same(id, previewState{Pending: true})
		web.open("/gated-1")
		ready := bob.until("previews", id)
		require.False(t, ready.Pending)
		require.Len(t, ready.Previews, 1)
		p := ready.Previews[0]
		require.Equal(t, "https://bikes.example/gated-1", p.Url)
		require.Equal(t, "Bolt Bikes: the new city bike", p.Title)
		require.Equal(t, "large", p.CardType)
		require.Equal(t, "#0c0b19", p.ThemeColor)
		require.Equal(t, previewPath(id)+"/0/image", p.ImageUrl)
		require.Equal(t, previewPath(id)+"/0/icon", p.IconUrl)
		require.EqualValues(t, 1200, p.ImageWidth)
		require.EqualValues(t, 630, p.ImageHeight)
		same(id, ready)
		ann.until("previews", id)
		ok, out := s.who["bob"].mcp(t)("history", map[string]any{"channel": "studio"})
		require.True(t, ok, out)
		require.Contains(t, out, "bikes.example/gated-1")
		require.NotContains(t, out, "link_previews", "agents get no text of strangers")

		// All links read already: the previews come with the message.
		hit := s.post("ann", "studio", "again https://bikes.example/gated-1")
		got := bob.until("new", hit)
		require.False(t, got.Pending)
		require.Len(t, got.Previews, 1)
		same(hit, got)
		require.Equal(t, []string{"new"}, bob.eventsOf(hit))
		require.Equal(t, 1, web.count("/gated-1"))

		// Pending, then nothing to show.
		empty := s.post("ann", "studio", "https://bikes.example/gated-empty")
		require.True(t, bob.until("new", empty).Pending)
		web.open("/gated-empty")
		require.Equal(t, previewState{}, bob.until("previews", empty))
		same(empty, previewState{})

		// A page without a preview keeps its place among others.
		mixed := s.post("ann", "studio", "https://bikes.example/x-empty https://bikes.example/two")
		got = bob.until("previews", mixed)
		require.Len(t, got.Previews, 1)
		require.Equal(t, previewPath(mixed)+"/1/image", got.Previews[0].ImageUrl)

		// Nothing to preview.
		for _, body := range []string{"plain", "<https://bikes.example/no>", "`https://bikes.example/no`", "https://chat.example.com/s/abc"} {
			none := s.post("ann", "studio", body)
			require.Equal(t, previewState{}, bob.until("new", none))
		}
		require.Zero(t, web.count("/no"))

		// Removed while the page is read: the result never arrives.
		late := s.post("ann", "studio", "https://bikes.example/gated-late")
		require.True(t, bob.until("new", late).Pending)
		s.call("ann", "DELETE", previewPath(late), "", 204)
		require.Equal(t, previewState{Removed: true}, bob.until("previews", late))
		waiting := s.post("ann", "studio", "https://bikes.example/gated-late") // settles after the same read
		web.open("/gated-late")
		require.Len(t, bob.until("previews", waiting).Previews, 1)
		for range 2 {
			s.call("ann", "DELETE", previewPath(late), "", 204)
		}
		require.Equal(t, []string{"new", "previews"}, bob.eventsOf(late), "one event, for the removal")
		same(late, previewState{Removed: true})
		// Others with the same link keep theirs.
		require.Len(t, s.history("bob", "studio", waiting).Previews, 1)

		// Removed once they show.
		s.call("ann", "DELETE", previewPath(hit), "", 204)
		require.Equal(t, previewState{Removed: true}, bob.until("previews", hit))
		same(hit, previewState{Removed: true})

		// Removed at the very moment that the page arrives.
		var ids []int64
		for i := range 8 {
			ids = append(ids, s.post("ann", "studio", fmt.Sprintf("https://bikes.example/gated-race-%d", i)))
		}
		var wg sync.WaitGroup
		codes := make([]int, len(ids))
		for i, id := range ids {
			wg.Go(func() { web.open(fmt.Sprintf("/gated-race-%d", i)) })
			wg.Go(func() { codes[i], _, _ = s.who["ann"].do("DELETE", previewPath(id), "") })
		}
		wg.Wait()
		last := s.post("ann", "studio", "https://bikes.example/last https://bikes.example/gated-race-7")
		for bob.until("new", last).Pending {
			bob.next()
		}
		for i, id := range ids {
			require.Equal(t, 204, codes[i])
			bob.until("previews", id)
			bob.eventsOf(id)
			require.Equal(t, previewState{Removed: true}, bob.now[id])
			require.Equal(t, previewState{Removed: true}, s.history("bob", "studio", id))
		}

		eve.call("ping", `{}`)
		require.Empty(t, eve.seen, "not in the channel")
	})
}

// directStore is a file store that also hands out direct links, as S3 does.
type directStore struct{ media.Store }

func (directStore) Presign(_ context.Context, key string, ttl time.Duration, contentType, disposition string) (string, error) {
	return fmt.Sprintf("https://files.example.test/%s?ttl=%s&type=%s", key, ttl, contentType), nil
}

func (s directStore) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	return s.Store.(media.SeekOpener).Open(ctx, key)
}

func TestPreviewMessageAccessAndSignedMedia(t *testing.T) {
	// fetch requests a picture, without following redirects.
	fetch := func(s *liveDesignServer, who, path string) (*http.Response, []byte) {
		s.t.Helper()
		req, err := http.NewRequest("GET", "http://"+s.addr+path, nil)
		require.NoError(s.t, err)
		if who != "" {
			req.Header.Set("Authorization", "Bearer "+s.who[who].token)
		}
		res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		require.NoError(s.t, err)
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		require.NoError(s.t, err)
		return res, raw
	}
	// preview posts a link and waits for its preview.
	preview := func(s *liveDesignServer, who, channel string) int64 {
		s.t.Helper()
		id := s.post(who, channel, "https://bikes.example/page")
		require.Eventually(s.t, func() bool { return len(s.history(who, channel, id).Previews) == 1 }, 10*time.Second, 10*time.Millisecond)
		return id
	}

	forEachDSN(t, func(t *testing.T, dsn string) {
		s, _ := startPreviewServer(t, dsn)
		dm, _, err := s.store.OpenDM(s.ids["ann"], s.ids["bob"], "bob")
		require.NoError(t, err)
		id, dmID := preview(s, "ann", "studio"), preview(s, "ann", dm)
		image, icon := previewPath(id)+"/0/image", previewPath(id)+"/0/icon"

		for path, size := range map[string][2]int{image: {1200, 630}, icon: {64, 64}, previewPath(dmID) + "/0/image": {1200, 630}} {
			res, raw := fetch(s, "bob", path)
			require.Equal(t, 200, res.StatusCode, string(raw))
			require.Equal(t, "image/png", res.Header.Get("Content-Type"))
			require.Equal(t, "nosniff", res.Header.Get("X-Content-Type-Options"))
			require.Equal(t, "default-src 'none'; sandbox", res.Header.Get("Content-Security-Policy"))
			require.Equal(t, "private, max-age=3600", res.Header.Get("Cache-Control"))
			c, err := png.DecodeConfig(bytes.NewReader(raw))
			require.NoError(t, err)
			require.Equal(t, size, [2]int{c.Width, c.Height})
		}

		// Whoever can't read the message learns nothing, not even that it exists.
		missing, body := fetch(s, "eve", previewPath(99999999)+"/0/image")
		require.Equal(t, 404, missing.StatusCode)
		for _, path := range []string{image, icon, previewPath(id) + "/7/image", previewPath(id) + "/0/other", previewPath(dmID) + "/0/image", previewPath(0) + "/0/image", "/api/v1/messages/x/link-previews/0/image"} {
			res, raw := fetch(s, "eve", path)
			require.Equal(t, 404, res.StatusCode, path)
			require.Equal(t, string(body), string(raw), path)
			require.Equal(t, missing.Header.Get("Cache-Control"), res.Header.Get("Cache-Control"))
		}
		res, _ := fetch(s, "", image)
		require.Equal(t, 401, res.StatusCode)
		// boss is an admin, but not in the direct messages of others.
		res, _ = fetch(s, "boss", previewPath(dmID)+"/0/image")
		require.Equal(t, 404, res.StatusCode)
		for _, path := range []string{previewPath(id) + "/1/image", previewPath(id) + "/-1/image", previewPath(id) + "/00/image", previewPath(id) + "/0/svg"} {
			res, _ := fetch(s, "bob", path)
			require.Equal(t, 404, res.StatusCode, path)
		}

		// Only the author removes them. max manages the channel.
		for who, want := range map[string]int{"bob": 403, "max": 403, "cad-dev": 403, "eve": 404} {
			s.call(who, "DELETE", previewPath(id), "", want)
		}
		s.call("bob", "DELETE", previewPath(dmID), "", 403)
		s.call("eve", "DELETE", previewPath(dmID), "", 404)
		s.call("ann", "DELETE", previewPath(99999999), "", 404)
		require.Len(t, s.history("bob", "studio", id).Previews, 1)
		for path, other := range map[string]string{previewPath(id): image, previewPath(dmID): previewPath(dmID) + "/0/image"} {
			s.call("ann", "DELETE", path, "", 204)
			s.call("ann", "DELETE", path, "", 204)
			for _, who := range []string{"ann", "bob"} {
				res, _ := fetch(s, who, other)
				require.Equal(t, 404, res.StatusCode, "gone with its removal")
				require.NotContains(t, res.Header.Get("Cache-Control"), "max-age")
			}
		}

		// An author who can't read the channel any more.
		mine := preview(s, "bob", "studio")
		s.removeMember("bob")
		s.call("bob", "DELETE", previewPath(mine), "", 404)
		res, _ = fetch(s, "bob", previewPath(mine)+"/0/image")
		require.Equal(t, 404, res.StatusCode)
	})

	for name, proxy := range map[string]bool{"direct links": false, "direct links, but proxied": true} {
		t.Run(name, func(t *testing.T) {
			s, _ := startPreviewServer(t, t.TempDir()+"/sharkfin.db", func(t *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
				files, err := media.NewFSStore(t.TempDir())
				require.NoError(t, err)
				cfg.Media = &pkgdaemon.MediaConfig{Store: directStore{files}, S3Proxy: proxy}
			})
			id := preview(s, "ann", "studio")
			res, raw := fetch(s, "bob", previewPath(id)+"/0/icon")
			if proxy {
				require.Equal(t, 200, res.StatusCode)
				require.Equal(t, "private, max-age=3600", res.Header.Get("Cache-Control"))
				require.True(t, bytes.HasPrefix(raw, []byte("\x89PNG")))
				return
			}
			require.Equal(t, http.StatusTemporaryRedirect, res.StatusCode)
			require.Equal(t, "private, no-store", res.Header.Get("Cache-Control"))
			require.Regexp(t, `^https://files\.example\.test/link-previews/\w+\?ttl=5m0s&type=image/png$`, res.Header.Get("Location"))
			require.NotContains(t, s.call("bob", "GET", "/api/v1/channels/studio/messages", "", 200), "files.example.test", "only asked for when shown")
			res, _ = fetch(s, "eve", previewPath(id)+"/0/icon")
			require.Equal(t, 404, res.StatusCode)
			require.Empty(t, res.Header.Get("Location"))
			s.call("ann", "DELETE", previewPath(id), "", 204)
			res, _ = fetch(s, "ann", previewPath(id)+"/0/icon")
			require.Equal(t, 404, res.StatusCode)
		})
	}
}
