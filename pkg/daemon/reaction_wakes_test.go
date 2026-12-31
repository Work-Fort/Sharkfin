// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const watchReactionsMeta = `{"watch_reactions":true}`

// reactionWakeFixture is an agent (bot) with a stream server, a person
// (kaz) and another agent (peer), all in #dev.
type reactionWakeFixture struct {
	store          domain.Store
	hub            *Hub
	wh             *WSHandler
	bot, kaz, peer *domain.Identity
	dev            int64
	srv            *httptest.Server
}

func newReactionWakeFixture(t *testing.T) *reactionWakeFixture {
	t.Helper()
	store, hub, wh := notifTestSetup(t)
	f := &reactionWakeFixture{store: store, hub: hub, wh: wh}
	var err error
	f.bot, err = store.UpsertIdentity("uuid-bot", "bot", "Bot", "agent", "agent")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("bot", "agent")) // the first one becomes an admin
	f.kaz, err = store.UpsertIdentity("uuid-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	f.peer, err = store.UpsertIdentity("uuid-peer", "peer", "Peer", "agent", "agent")
	require.NoError(t, err)
	f.dev, err = store.CreateChannel("dev", true, []string{f.bot.ID, f.kaz.ID, f.peer.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, f.dev, f.bot.ID, f.kaz.ID, f.peer.ID)

	rest := NewRESTHandler(store, hub, hub.bus)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /notifications/subscribe", wh.handleNotificationSubscribe)
	mux.HandleFunc("GET /api/v1/me/reaction-wakes", rest.handleGetMyReactionWakes)
	mux.HandleFunc("PUT /api/v1/me/reaction-wakes", rest.handlePutMyReactionWakes)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		as := f.bot
		if r.URL.Query().Get("as") == "kaz" {
			as = f.kaz
		}
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: as.AuthID, Username: as.Username, DisplayName: as.DisplayName, Type: as.Type})
		mux.ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *reactionWakeFixture) post(t *testing.T, chID int64, author *domain.Identity, body, meta string) int64 {
	t.Helper()
	var m *string
	if meta != "" {
		m = &meta
	}
	id, _, err := f.store.SendMessage(chID, author.ID, body, nil, nil, m)
	require.NoError(t, err)
	return id
}

func (f *reactionWakeFixture) react(t *testing.T, who *domain.Identity, msgID int64, emoji, mode string) {
	t.Helper()
	caller := auth.Identity{ID: who.AuthID, Username: who.Username, Type: who.Type}
	_, _, err := executeReactionMutation(f.store, f.hub, f.hub.bus, nil, caller, who, msgID, emoji, mode)
	require.NoError(t, err)
}

func (f *reactionWakeFixture) setMode(t *testing.T, body string, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, f.srv.URL+"/api/v1/me/reaction-wakes", strings.NewReader(body))
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	require.Equal(t, wantStatus, resp.StatusCode, string(buf[:n]))
	return string(buf[:n])
}

// latestReaction returns the ID of the last reaction added.
func (f *reactionWakeFixture) latestReaction(t *testing.T) int64 {
	t.Helper()
	id, err := f.store.LatestReactionID()
	require.NoError(t, err)
	return id
}

// readFrames splits a stream's frames into reaction frames, the last cursor
// and the ids of all other notifications. It waits until a reaction or cursor
// frame shows that the stream has handled the reaction upTo, and then until no
// frame arrives for a short while. upTo is -1 when no such frame is expected.
// A new stream sends its first cursor once it is ready for live reactions.
func readFrames(t *testing.T, s *notifStream, upTo int64) (reactions []map[string]any, cursor int64, others []string) {
	t.Helper()
	cursor = -1
	passed := int64(-1)
	deadline := time.After(10 * time.Second)
	for {
		var quiet <-chan time.Time
		if passed >= upTo {
			quiet = time.After(250 * time.Millisecond)
		}
		select {
		case raw, ok := <-s.frames:
			if !ok {
				return
			}
			var m map[string]any
			require.NoError(t, json.Unmarshal(raw, &m))
			meta, _ := m["metadata"].(map[string]any)
			switch {
			case m["type"] == "reaction_cursor":
				cursor = int64(m["reaction_id"].(float64))
				passed = max(passed, cursor)
			case meta["kind"] == "reaction":
				reactions = append(reactions, m)
				passed = max(passed, int64(meta["reaction_id"].(float64)))
			default:
				others = append(others, fmt.Sprint(m["id"]))
			}
		case <-quiet:
			return
		case <-deadline:
			t.Fatalf("the stream did not get to reaction %d, only to %d", upTo, passed)
		}
	}
}

func reactionTargets(frames []map[string]any) []string {
	out := []string{}
	for _, m := range frames {
		meta := m["metadata"].(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v", meta["target_id"], meta["emoji"]))
	}
	return out
}

func target(id int64, emoji string) string { return fmt.Sprintf("%d:%s", id, emoji) }

func TestReactionWakes_OptedInMessageWakesAuthor(t *testing.T) {
	f := newReactionWakeFixture(t)
	// Reactions reach the author at the mentions level too.
	require.NoError(t, f.store.SetChannelNotifyLevel(f.dev, f.bot.ID, domain.NotifyMentions))
	plain := f.post(t, f.dev, f.bot, "plain", "")
	opted := f.post(t, f.dev, f.bot, "Ready to ship?\nSay yes", watchReactionsMeta)
	falsy := f.post(t, f.dev, f.bot, "no", `{"watch_reactions":"true"}`)
	theirs := f.post(t, f.dev, f.peer, "peer", watchReactionsMeta)

	s := dialNotif(t, f.srv, "?include_reactions=1")
	readFrames(t, s, 0)
	for _, id := range []int64{plain, falsy, theirs, opted} {
		f.react(t, f.kaz, id, "👍", "add")
	}
	last := f.latestReaction(t)
	f.react(t, f.peer, opted, "👍", "add") // agents never wake anyone

	got, _, others := readFrames(t, s, last)
	require.Empty(t, others)
	require.Equal(t, []string{target(opted, "👍")}, reactionTargets(got))
	n := got[0]
	meta := n["metadata"].(map[string]any)
	require.Equal(t, fmt.Sprintf("rxn:%v", meta["reaction_id"]), n["id"])
	require.Equal(t, "active", n["urgency"])
	require.Equal(t, "kaz", n["from"])
	require.Equal(t, "user", n["from_type"])
	require.Equal(t, "dev", n["channel"])
	require.EqualValues(t, 2, meta["target_seq"])
	require.Equal(t, "Ready to ship? Say yes", meta["target_excerpt"])
	require.Len(t, meta, 6)

	// Removed only now: the stream reads reactions from the store after the
	// event, so one that is removed at once may be gone before it wakes anyone.
	f.react(t, f.kaz, opted, "👍", "remove")
	got, _, others = readFrames(t, s, -1)
	require.Empty(t, got)
	require.Empty(t, others)
}

func TestReactionWakes_OnlyWhenAsked(t *testing.T) {
	f := newReactionWakeFixture(t)
	opted := f.post(t, f.dev, f.bot, "opted", watchReactionsMeta)
	own := f.post(t, f.dev, f.kaz, "from a person", watchReactionsMeta)
	old := dialNotif(t, f.srv, "")
	person := dialNotif(t, f.srv, "?include_reactions=1&as=kaz")
	f.react(t, f.kaz, opted, "👍", "add")
	f.react(t, f.peer, own, "👍", "add")
	for _, s := range []*notifStream{old, person} {
		got, cursor, others := readFrames(t, s, -1)
		require.Empty(t, got)
		require.Empty(t, others)
		require.EqualValues(t, -1, cursor)
	}
}

func TestReactionWakes_Modes(t *testing.T) {
	f := newReactionWakeFixture(t)
	ops, err := f.store.CreateChannel("ops", true, []string{f.bot.ID, f.kaz.ID}, "channel")
	require.NoError(t, err)
	plain := f.post(t, f.dev, f.bot, "plain", "")
	opted := f.post(t, f.dev, f.bot, "opted", watchReactionsMeta)
	opsOpted := f.post(t, ops, f.bot, "ops", watchReactionsMeta)

	s := dialNotif(t, f.srv, "?include_reactions=1")
	readFrames(t, s, 0)
	round := func(emoji string) []string {
		for _, id := range []int64{plain, opted, opsOpted} {
			f.react(t, f.kaz, id, emoji, "add")
		}
		got, _, _ := readFrames(t, s, f.latestReaction(t))
		return reactionTargets(got)
	}

	// Changes apply to the open stream.
	require.JSONEq(t, `{"mode":"all","channels":{}}`, f.setMode(t, `{"mode":"all"}`, 200))
	require.Equal(t, []string{target(plain, "👍"), target(opted, "👍"), target(opsOpted, "👍")}, round("👍"))
	require.JSONEq(t, `{"mode":"all","channels":{"ops":"none"}}`, f.setMode(t, `{"mode":"none","channel":"ops"}`, 200))
	require.Equal(t, []string{target(plain, "🎉"), target(opted, "🎉")}, round("🎉"))
	f.setMode(t, `{"mode":"none"}`, 200)
	require.JSONEq(t, `{"mode":"none","channels":{}}`, f.setMode(t, `{"mode":"default","channel":"ops"}`, 200))
	require.Empty(t, round("🔥"))
	f.setMode(t, `{"mode":"opted_in","channel":"dev"}`, 200)
	require.Equal(t, []string{target(opted, "🚀")}, round("🚀"))

	f.setMode(t, `{"mode":"loud"}`, 400)
	f.setMode(t, `{"mode":"default"}`, 400)
	f.setMode(t, `{"mode":"all","channel":"nope"}`, 404)

	// Muting the channel mutes its reactions.
	require.NoError(t, f.store.SetChannelNotifyLevel(f.dev, f.bot.ID, domain.NotifyNone))
	require.Empty(t, round("❤️"))
}

func TestReactionWakes_CursorReplay(t *testing.T) {
	f := newReactionWakeFixture(t)
	plain := f.post(t, f.dev, f.bot, "plain", "")
	opted := f.post(t, f.dev, f.bot, "opted", watchReactionsMeta)
	f.react(t, f.kaz, opted, "👀", "add")

	// No cursor yet: nothing is replayed, and the stream says where to resume.
	s := dialNotif(t, f.srv, "?include_reactions=1")
	got, cursor, _ := readFrames(t, s, f.latestReaction(t))
	require.Empty(t, got)
	require.EqualValues(t, 1, cursor)
	s.Close()

	f.react(t, f.kaz, opted, "👍", "add")
	f.react(t, f.kaz, opted, "🎉", "add")
	f.react(t, f.kaz, opted, "🎉", "remove")
	f.react(t, f.kaz, plain, "🔥", "add")
	f.post(t, f.dev, f.peer, "hello", "")

	s = dialNotif(t, f.srv, fmt.Sprintf("?include_reactions=1&since=%d&since_reaction_id=%d", opted, cursor))
	got, cursor, others := readFrames(t, s, f.latestReaction(t))
	require.Equal(t, []string{target(opted, "👍")}, reactionTargets(got))
	require.Len(t, others, 1)
	require.EqualValues(t, 4, cursor, "the cursor also passes reactions that don't wake")
	s.Close()

	// Resuming there repeats nothing, even after the mode is widened.
	f.setMode(t, `{"mode":"all"}`, 200)
	s = dialNotif(t, f.srv, fmt.Sprintf("?include_reactions=1&since_reaction_id=%d", cursor))
	got, _, _ = readFrames(t, s, f.latestReaction(t))
	require.Empty(t, got)
	s.Close()

	// ?since= alone replays messages only.
	s = dialNotif(t, f.srv, "?include_reactions=1&since=0")
	got, _, others = readFrames(t, s, f.latestReaction(t))
	require.Empty(t, got)
	require.Len(t, others, 1)
	s.Close()

	// A cursor from another database (a restore) is corrected.
	s = dialNotif(t, f.srv, "?include_reactions=1&since_reaction_id=9999")
	_, cursor, _ = readFrames(t, s, f.latestReaction(t))
	require.EqualValues(t, 4, cursor)
	f.react(t, f.kaz, plain, "👍", "add")
	got, _, _ = readFrames(t, s, f.latestReaction(t))
	require.Equal(t, []string{target(plain, "👍")}, reactionTargets(got))
}

func TestReactionWakes_ReplayBeyondOnePage(t *testing.T) {
	f := newReactionWakeFixture(t)
	want := []string{}
	for i := range reactionWakePage + 5 {
		id := f.post(t, f.dev, f.bot, fmt.Sprint(i), watchReactionsMeta)
		_, err := f.store.AddReaction(id, f.kaz.ID, "👍")
		require.NoError(t, err)
		want = append(want, target(id, "👍"))
	}
	s := dialNotif(t, f.srv, "?include_reactions=1&since_reaction_id=0")
	got, _, _ := readFrames(t, s, f.latestReaction(t))
	require.Equal(t, want, reactionTargets(got))
}

func TestReactionWakes_NeedsReadAccess(t *testing.T) {
	f := newReactionWakeFixture(t)
	joined, err := f.store.CreateChannel("priv", false, []string{f.bot.ID, f.kaz.ID}, "channel")
	require.NoError(t, err)
	left, err := f.store.CreateChannel("left", false, []string{f.kaz.ID}, "channel")
	require.NoError(t, err)
	open, err := f.store.CreateChannel("open", true, []string{f.kaz.ID}, "channel")
	require.NoError(t, err)
	s := dialNotif(t, f.srv, "?include_reactions=1")
	readFrames(t, s, 0)
	want := []string{}
	for _, ch := range []int64{joined, left, open} {
		id := f.post(t, ch, f.bot, "hi", watchReactionsMeta)
		f.react(t, f.kaz, id, "👍", "add")
		if ch != left {
			want = append(want, target(id, "👍"))
		}
	}
	got, _, _ := readFrames(t, s, f.latestReaction(t))
	require.Equal(t, want, reactionTargets(got))
	f.setMode(t, `{"mode":"all","channel":"left"}`, 403)
}

// A message an agent sent for its claimed handle also wakes whoever holds the
// handle now, such as its successor.
func TestReactionWakes_ClaimedHandle(t *testing.T) {
	f := newReactionWakeFixture(t)
	const meta = `{"watch_reactions":true,"reply_to":["proj"]}`
	byPeer := f.post(t, f.dev, f.peer, "handed over", meta)
	own := f.post(t, f.dev, f.bot, "own", "")
	byKaz := f.post(t, f.dev, f.kaz, "from a person", meta)
	_, err := f.store.CreateMentionGroupWithMode("proj", f.kaz.ID, domain.MentionGroupModeExclusive)
	require.NoError(t, err)
	s := dialNotif(t, f.srv, "?include_reactions=1")
	readFrames(t, s, 0)
	f.react(t, f.kaz, byPeer, "👀", "add")
	f.react(t, f.kaz, own, "👀", "add") // moves the cursor past the one before
	got, _, _ := readFrames(t, s, f.latestReaction(t))
	require.Empty(t, got, "bot doesn't hold the handle")

	_, _, err = f.store.ClaimHandle("proj", f.bot.ID)
	require.NoError(t, err)
	f.react(t, f.kaz, byPeer, "👍", "add")
	last := f.latestReaction(t)
	f.react(t, f.kaz, byKaz, "👍", "add")
	got, _, _ = readFrames(t, s, last)
	require.Equal(t, []string{target(byPeer, "👍")}, reactionTargets(got))
}

func TestSendMessage_WatchReactions(t *testing.T) {
	e := newMetadataEnv(t)
	last := func() *string {
		ch, err := e.store.GetChannelByName("dev")
		require.NoError(t, err)
		msgs, err := e.store.GetMessages(ch.ID, nil, nil, 1, nil)
		require.NoError(t, err)
		return msgs[len(msgs)-1].Metadata
	}
	mcpSend := func(args map[string]any) (string, bool) {
		args["channel"], args["message"] = "dev", "hi"
		return e.mcpCall(e.mcp.handleSendMessage, args)
	}

	mcpSend(map[string]any{"watch_reactions": false})
	require.False(t, domain.WatchesReactions(last()))
	mcpSend(map[string]any{"watch_reactions": true})
	require.True(t, domain.WatchesReactions(last()))
	mcpSend(map[string]any{"watch_reactions": true, "metadata": `{"a":1}`})
	require.JSONEq(t, `{"a":1,"watch_reactions":true}`, *last())
	text, _ := mcpSend(map[string]any{"watch_reactions": true, "metadata": `[1]`})
	require.Contains(t, text, "metadata must be a JSON object")

	rec := e.http(http.MethodPost, "/api/v1/channels/dev/messages", `{"body":"hi","metadata":{"watch_reactions":true}}`)
	require.Equal(t, http.StatusCreated, rec.Code)
	require.True(t, domain.WatchesReactions(last()))
}

// flakyStore fails the next calls of the methods in fail, as a busy database does.
type flakyStore struct {
	domain.Store
	mu   sync.Mutex
	fail map[string]int
}

func (s *flakyStore) set(method string, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = map[string]int{method: times}
}

func (s *flakyStore) left(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fail[method]
}

func (s *flakyStore) err(method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail[method] == 0 {
		return nil
	}
	s.fail[method]--
	return errors.New("database is locked")
}

func (s *flakyStore) GetIdentityByID(id string) (*domain.Identity, error) {
	if err := s.err("GetIdentityByID"); err != nil {
		return nil, err
	}
	return s.Store.GetIdentityByID(id)
}

func (s *flakyStore) ListHeldHandles(id string) ([]string, error) {
	if err := s.err("ListHeldHandles"); err != nil {
		return nil, err
	}
	return s.Store.ListHeldHandles(id)
}

func (s *flakyStore) GetReactionWakePreferences(id string) (domain.ReactionWakePreferences, error) {
	if err := s.err("GetReactionWakePreferences"); err != nil {
		return domain.ReactionWakePreferences{}, err
	}
	return s.Store.GetReactionWakePreferences(id)
}

func (s *flakyStore) LatestReactionID() (int64, error) {
	if err := s.err("LatestReactionID"); err != nil {
		return 0, err
	}
	return s.Store.LatestReactionID()
}

func (s *flakyStore) ListReactionWakes(id string, since int64, withReplyTo bool, limit int) ([]domain.ReactionWake, error) {
	if err := s.err("ListReactionWakes"); err != nil {
		return nil, err
	}
	return s.Store.ListReactionWakes(id, since, withReplyTo, limit)
}

func (s *flakyStore) GetChannelByID(id int64) (*domain.Channel, error) {
	if err := s.err("GetChannelByID"); err != nil {
		return nil, err
	}
	return s.Store.GetChannelByID(id)
}

func (s *flakyStore) GetChannelNotifyLevel(chID int64, id string) (bool, string, error) {
	if err := s.err("GetChannelNotifyLevel"); err != nil {
		return false, "", err
	}
	return s.Store.GetChannelNotifyLevel(chID, id)
}

func (s *flakyStore) IsChannelMember(chID int64, id string) (bool, error) {
	if err := s.err("IsChannelMember"); err != nil {
		return false, err
	}
	return s.Store.IsChannelMember(chID, id)
}

func newFlakyReactionWakeFixture(t *testing.T) (*reactionWakeFixture, *flakyStore) {
	t.Helper()
	f := newReactionWakeFixture(t)
	flaky := &flakyStore{Store: f.store}
	f.wh.store = flaky
	return f, flaky
}

// A failed read must not lose the only reaction to a message.
func TestReactionWakes_LiveReadFailsOnce(t *testing.T) {
	for _, method := range []string{
		"GetIdentityByID", "ListHeldHandles", "GetReactionWakePreferences", "LatestReactionID",
		"ListReactionWakes", "GetChannelByID", "GetChannelNotifyLevel", "IsChannelMember",
	} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			f, flaky := newFlakyReactionWakeFixture(t)
			priv, err := f.store.CreateChannel("priv", false, []string{f.bot.ID, f.kaz.ID}, "channel")
			require.NoError(t, err)
			msg := f.post(t, priv, f.bot, "Ship it?", watchReactionsMeta)
			s := dialNotif(t, f.srv, "?include_reactions=1")
			_, cursor, _ := readFrames(t, s, f.latestReaction(t))
			require.EqualValues(t, 0, cursor)

			flaky.set(method, 1)
			f.react(t, f.kaz, msg, "👍", "add")
			got, _, _ := readFrames(t, s, f.latestReaction(t))
			require.Zero(t, flaky.left(method), "the read failed")
			require.Equal(t, []string{target(msg, "👍")}, reactionTargets(got))
		})
	}
}

func TestReactionWakes_ReplayReadFailsOnce(t *testing.T) {
	f, flaky := newFlakyReactionWakeFixture(t)
	msg := f.post(t, f.dev, f.bot, "Ship it?", watchReactionsMeta)
	f.react(t, f.kaz, msg, "👍", "add")

	flaky.set("ListReactionWakes", 1)
	s := dialNotif(t, f.srv, "?include_reactions=1&since_reaction_id=0")
	got, cursor, _ := readFrames(t, s, f.latestReaction(t))
	require.Zero(t, flaky.left("ListReactionWakes"), "the read failed")
	require.Equal(t, []string{target(msg, "👍")}, reactionTargets(got))
	require.EqualValues(t, 1, cursor)
}

// While the store keeps failing the stream closes, so that the watcher
// reconnects and replays from its cursor.
func TestReactionWakes_ClosesWhenReadsKeepFailing(t *testing.T) {
	f, flaky := newFlakyReactionWakeFixture(t)
	msg := f.post(t, f.dev, f.bot, "Ship it?", watchReactionsMeta)
	s := dialNotif(t, f.srv, "?include_reactions=1")
	_, cursor, _ := readFrames(t, s, f.latestReaction(t))

	flaky.set("ListReactionWakes", 1000)
	f.react(t, f.kaz, msg, "👍", "add")
	select {
	case raw, open := <-s.frames:
		require.False(t, open, "unexpected frame %s", raw)
	case <-time.After(10 * time.Second):
		t.Fatal("the stream stayed open")
	}

	flaky.set("ListReactionWakes", 0)
	s = dialNotif(t, f.srv, fmt.Sprintf("?include_reactions=1&since_reaction_id=%d", cursor))
	got, _, _ := readFrames(t, s, f.latestReaction(t))
	require.Equal(t, []string{target(msg, "👍")}, reactionTargets(got))
}
