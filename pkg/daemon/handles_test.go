// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestHandles_ClaimReleaseNoticesAndWarnings(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	// Past the post-start optimism window so listening state is real.
	hub.startedAt = time.Now().Add(-time.Hour)

	claude, err := store.UpsertIdentity("uuid-claude", "agent-sharkfin-claude", "Claude", "agent", "user")
	require.NoError(t, err)
	agy, err := store.UpsertIdentity("uuid-agy", "agent-sharkfin-antigravity", "Antigravity", "agent", "user")
	require.NoError(t, err)
	kaz, err := store.UpsertIdentity("uuid-kaz", "kazw", "Kaz", "user", "user")
	require.NoError(t, err)
	oncall, err := store.UpsertIdentity("uuid-oncall", "pager", "Pager", "user", "user")
	require.NoError(t, err)

	members := []string{claude.ID, agy.ID, kaz.ID, oncall.ID}
	sfID, err := store.CreateChannel("sharkfin", true, members, "channel")
	require.NoError(t, err)
	_, err = store.CreateMentionGroup("team", kaz.ID)
	require.NoError(t, err)

	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {"everyone": ["agent-sharkfin-claude", "agent-sharkfin-antigravity", "kazw", "pager"], "oncall": ["pager"]},
		"channels": [{"channel": "*", "read": ["group:everyone"], "write": ["group:everyone"]}],
		"handles": [{"handle": "ops", "claim": ["group:oncall"]}]
	}`), 0600))
	rel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer rel.Close()

	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(rel)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/handles", rest.handleListHandles)
	mux.HandleFunc("GET /api/v1/handles/{slug}", rest.handleGetHandle)
	mux.HandleFunc("POST /api/v1/handles/{slug}/claim", rest.handleClaimHandle)
	mux.HandleFunc("POST /api/v1/handles/{slug}/release", rest.handleReleaseHandle)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)

	as := func(i *domain.Identity) auth.Identity {
		return auth.Identity{ID: i.AuthID, Username: i.Username, DisplayName: i.DisplayName, Type: i.Type}
	}
	do := func(caller *domain.Identity, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), as(caller)))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	change := func(rec *httptest.ResponseRecorder) HandleChange {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var c handleChangeJSON
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &c))
		return HandleChange(c)
	}
	botMessages := func(channelID int64) []string {
		t.Helper()
		msgs, err := store.GetMessages(channelID, nil, nil, 200, nil)
		require.NoError(t, err)
		var out []string
		for _, m := range msgs {
			if m.From == handlesBotUsername {
				out = append(out, m.Body)
			}
		}
		return out
	}
	send := func(sender *domain.Identity, body string) {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"body": body})
		rec := do(sender, http.MethodPost, "/api/v1/channels/sharkfin/messages", string(b))
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}

	// Mentioning an unheld (nonexistent) handle is ignored: not a handle yet.
	send(kaz, "@sharkfin hello?")
	require.Empty(t, botMessages(sfID))

	// First claim creates the exclusive handle and announces it in #sharkfin.
	c := change(do(claude, http.MethodPost, "/api/v1/handles/sharkfin/claim", ""))
	require.True(t, c.Changed)
	require.Equal(t, "agent-sharkfin-claude", c.Holder)
	require.Empty(t, c.PreviousHolder)
	require.Equal(t, []string{"**agent-sharkfin-claude** claimed `@sharkfin`."}, botMessages(sfID))
	bot, err := store.GetIdentityByUsername(handlesBotUsername)
	require.NoError(t, err)
	require.Equal(t, "Chat", bot.DisplayName)

	// Re-claim on restart is a silent no-op.
	c = change(do(claude, http.MethodPost, "/api/v1/handles/@sharkfin/claim", ""))
	require.False(t, c.Changed)
	require.Len(t, botMessages(sfID), 1)

	// Mentions of the handle resolve to the holder.
	ids, names := resolveMentions(store, sfID, kaz.ID, "@sharkfin ping")
	require.Equal(t, []string{claude.ID}, ids)
	require.Contains(t, names, "sharkfin")

	// Not in agent-sharkfin-*: denied. Username collision and broadcast groups: conflict.
	require.Equal(t, http.StatusForbidden, do(kaz, http.MethodPost, "/api/v1/handles/sharkfin/claim", "").Code)
	require.Equal(t, http.StatusConflict, do(kaz, http.MethodPost, "/api/v1/handles/kazw/claim", "").Code)
	require.Equal(t, http.StatusBadRequest, do(claude, http.MethodPost, "/api/v1/handles/all/claim", "").Code)

	// Policy rule overrides the default pattern.
	require.Equal(t, http.StatusOK, do(oncall, http.MethodPost, "/api/v1/handles/ops/claim", "").Code)
	require.Equal(t, http.StatusForbidden, do(agy, http.MethodPost, "/api/v1/handles/ops/claim", "").Code)

	// Handoff: Antigravity takes over and the notice names the previous holder.
	c = change(do(agy, http.MethodPost, "/api/v1/handles/sharkfin/claim", ""))
	require.True(t, c.Changed)
	require.Equal(t, "agent-sharkfin-claude", c.PreviousHolder)
	require.Contains(t, botMessages(sfID)[1], "**agent-sharkfin-antigravity** claimed `@sharkfin` (previously agent-sharkfin-claude).")

	// Holder has never had a watcher: offline, but a mention gets no notice:
	// sleeping holders are normal.
	rec := do(kaz, http.MethodGet, "/api/v1/handles/sharkfin", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var v sharkfinv1.Handle
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v))
	require.EqualExportedValues(t, &sharkfinv1.Handle{Slug: "sharkfin", Mode: "exclusive", Holder: "agent-sharkfin-antigravity", CreatedBy: "agent-sharkfin-claude"}, &v)

	send(kaz, "@sharkfin are you there?")
	require.Len(t, botMessages(sfID), 2)

	// With a live watcher: online, no notice. After disconnect it stays
	// online through the grace window, then goes offline.
	untrack := hub.TrackWatcher("agent-sharkfin-antigravity")
	send(kaz, "@sharkfin now?")
	require.Len(t, botMessages(sfID), 2)
	untrack()
	require.True(t, hub.IsListening("agent-sharkfin-antigravity", handleListenGrace))
	hub.mu.Lock()
	hub.lastWatcher["agent-sharkfin-antigravity"] = time.Now().Add(-2 * handleListenGrace)
	hub.mu.Unlock()
	require.False(t, hub.IsListening("agent-sharkfin-antigravity", handleListenGrace))
	send(kaz, "@sharkfin still there?")
	require.Len(t, botMessages(sfID), 2)

	// List: exclusive only by default, broadcast groups with ?all=true.
	rec = do(kaz, http.MethodGet, "/api/v1/handles", "")
	var list []*sharkfinv1.Handle
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list, 2)
	require.Equal(t, "ops", list[0].Slug)
	require.Equal(t, "sharkfin", list[1].Slug)
	rec = do(kaz, http.MethodGet, "/api/v1/handles?all=true", "")
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list, 3)
	require.Equal(t, http.StatusConflict, do(claude, http.MethodPost, "/api/v1/handles/team/claim", "").Code)
	require.Equal(t, http.StatusConflict, do(kaz, http.MethodPost, "/api/v1/handles/team/release", "").Code)

	// Release: only the holder (or an admin); releases are silent and
	// releasing again is unchanged.
	require.Equal(t, http.StatusForbidden, do(claude, http.MethodPost, "/api/v1/handles/sharkfin/release", "").Code)
	c = change(do(agy, http.MethodPost, "/api/v1/handles/sharkfin/release", ""))
	require.True(t, c.Changed)
	require.Equal(t, "agent-sharkfin-antigravity", c.PreviousHolder)
	require.Len(t, botMessages(sfID), 2)
	c = change(do(agy, http.MethodPost, "/api/v1/handles/sharkfin/release", ""))
	require.False(t, c.Changed)
	require.Equal(t, http.StatusNotFound, do(agy, http.MethodPost, "/api/v1/handles/nope/release", "").Code)

	// Unheld handle mention: warning instead of silence; bot notices never warn.
	send(kaz, "@sharkfin anyone?")
	notices := botMessages(sfID)
	require.Len(t, notices, 3)
	require.Contains(t, notices[2], "@kazw `@sharkfin` has no holder, so nobody was notified.")
	rest.handles().WarnUnattended(&domain.Channel{ID: sfID, Name: "sharkfin", Public: true, Type: "channel"}, nil, handlesBotUsername, []string{"sharkfin"})
	require.Len(t, botMessages(sfID), 3)

	// Runner restart: release on shutdown then re-claim on boot is silent.
	c = change(do(agy, http.MethodPost, "/api/v1/handles/sharkfin/claim", ""))
	require.True(t, c.Changed)
	require.Equal(t, "agent-sharkfin-antigravity", c.PreviousHolder)
	require.Len(t, botMessages(sfID), 3)

	// A different runtime taking over after a release is announced as a
	// handoff from the last holder.
	change(do(agy, http.MethodPost, "/api/v1/handles/sharkfin/release", ""))
	c = change(do(claude, http.MethodPost, "/api/v1/handles/sharkfin/claim", ""))
	require.Equal(t, "agent-sharkfin-antigravity", c.PreviousHolder)
	notices = botMessages(sfID)
	require.Len(t, notices, 4)
	require.Equal(t, "**agent-sharkfin-claude** claimed `@sharkfin` (previously agent-sharkfin-antigravity).", notices[3])
}

func TestPolicy_CanClaimHandle(t *testing.T) {
	var nilPol *policy.Policy
	require.True(t, nilPol.CanClaimHandle(policy.Person{Username: "agent-hive-claude"}, "hive"))
	require.False(t, nilPol.CanClaimHandle(policy.Person{Username: "agent-hivemind-claude"}, "hive"))
	require.False(t, nilPol.CanClaimHandle(policy.Person{Username: "kazw"}, "hive"))

	pol, err := policy.Parse([]byte(`{
		"groups": {"leads": ["kazw"]},
		"handles": [
			{"handle": "voidable", "claim": ["agent-voidable-*", "agent-design-*"]},
			{"handle": "lead-*", "claim": ["group:leads"]}
		]
	}`))
	require.NoError(t, err)
	require.True(t, pol.CanClaimHandle(policy.Person{Username: "agent-design-claude"}, "voidable"))
	require.True(t, pol.CanClaimHandle(policy.Person{Username: "agent-voidable-antigravity"}, "voidable"))
	require.True(t, pol.CanClaimHandle(policy.Person{Username: "kazw"}, "lead-ops"))
	require.False(t, pol.CanClaimHandle(policy.Person{Username: "agent-lead-ops-claude"}, "lead-ops"))
	require.True(t, pol.CanClaimHandle(policy.Person{Username: "agent-flow-claude"}, "flow"))

	_, err = policy.Parse([]byte(`{"handles": [{"handle": ""}]}`))
	require.Error(t, err)
	_, err = policy.Parse([]byte(`{"handles": [{"handle": "x", "claim": ["agent-["]}]}`))
	require.Error(t, err)
}

// Claims and releases push handle.changed to every connected client so web
// UIs refresh mention highlighting without a reload (#sharkfin#3210).
func TestHandles_BroadcastHandleChanged(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	claude, err := store.UpsertIdentity("uuid-claude", "agent-sharkfin-claude", "Claude", "agent", "user")
	require.NoError(t, err)
	_, err = store.UpsertIdentity("uuid-kaz", "kazw", "Kaz", "user", "user")
	require.NoError(t, err)

	kazConn := &WSClient{username: "kazw", send: make(chan []byte, 8), hub: hub}
	hub.Register(kazConn)
	defer hub.Unregister(kazConn)

	next := func() (string, HandleChange) {
		t.Helper()
		select {
		case raw := <-kazConn.send:
			var env struct {
				Type string           `json:"type"`
				D    handleChangeJSON `json:"d"`
			}
			require.NoError(t, json.Unmarshal(raw, &env))
			return env.Type, HandleChange(env.D)
		case <-time.After(time.Second):
			t.Fatal("no handle.changed broadcast")
			return "", HandleChange{}
		}
	}
	none := func() {
		t.Helper()
		select {
		case raw := <-kazConn.send:
			t.Fatalf("unexpected broadcast: %s", raw)
		default:
		}
	}

	svc := &handleService{store: store, hub: hub}
	caller := auth.Identity{ID: claude.AuthID, Username: claude.Username, Type: "agent"}
	_, err = svc.Claim(caller, claude, "sharkfin")
	require.NoError(t, err)
	typ, ch := next()
	require.Equal(t, "handle.changed", typ)
	require.Equal(t, HandleChange{Slug: "sharkfin", Holder: "agent-sharkfin-claude", Changed: true}, ch)

	_, err = svc.Claim(caller, claude, "sharkfin") // same-holder re-claim: no-op
	require.NoError(t, err)
	none()

	_, err = svc.Release(caller, claude, "sharkfin")
	require.NoError(t, err)
	typ, ch = next()
	require.Equal(t, "handle.changed", typ)
	require.Equal(t, HandleChange{Slug: "sharkfin", PreviousHolder: "agent-sharkfin-claude", Changed: true}, ch)
}

func TestMentionCandidates_IgnoresScopedPackages(t *testing.T) {
	for _, body := range []string{
		"@voidable/ui",
		"use @workfort/auth now",
		"bump @voidable/ui@0.23.0",
		"bumped @voidable/ui.",
		"see @voidable.com",
		"@sharkfin/@flow",
	} {
		require.Empty(t, mentionCandidates(body), "body=%q", body)
	}
	require.Equal(t, []string{"voidable"}, mentionCandidates("update @voidable/ui, @voidable"))
	for _, body := range []string{"@voidable", "@voidable,", "@voidable.", "@voidable:", "(@voidable)", "@voidable's", "@voidable..."} {
		require.Equal(t, []string{"voidable"}, mentionCandidates(body), "body=%q", body)
	}
}
