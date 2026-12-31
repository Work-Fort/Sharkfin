// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type moveEnv struct {
	t     *testing.T
	store domain.Store
	hub   *Hub
	rest  *RESTHandler
	mux   *http.ServeMux
	alice *domain.Identity // admin
	bob   *domain.Identity // user
}

func newMoveEnv(t *testing.T) *moveEnv {
	t.Helper()
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	e := &moveEnv{t: t, store: store, hub: NewHub(nil), mux: http.NewServeMux()}
	e.alice, err = store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))
	e.bob, err = store.UpsertIdentity("auth-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("bob", "user"))
	e.rest = NewRESTHandler(store, e.hub, nil)
	e.mux.HandleFunc("PATCH /api/v1/channels/{channel}", e.rest.handleUpdateChannel)
	return e
}

func (e *moveEnv) create(name string, public bool) int64 {
	e.t.Helper()
	id, err := e.store.CreateChannel(name, public, []string{e.alice.ID, e.bob.ID}, "channel")
	require.NoError(e.t, err)
	return id
}

func (e *moveEnv) createSub(parentID int64, name, display string, public bool) int64 {
	e.t.Helper()
	id, err := e.store.CreateSubChannel(parentID, name, display, public, e.alice.ID, nil)
	require.NoError(e.t, err)
	return id
}

func (e *moveEnv) channel(id int64) *domain.Channel {
	e.t.Helper()
	ch, err := e.store.GetChannelByID(id)
	require.NoError(e.t, err)
	return ch
}

func (e *moveEnv) patch(user, channel, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/channels/"+channel, strings.NewReader(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "auth-" + user, Username: user, Type: "user"}))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

// letUsers gives the user role, which bob has, a permission of the admin role.
func (e *moveEnv) letUsers(permission string) {
	e.t.Helper()
	require.NoError(e.t, e.store.GrantPermission("user", permission))
}

func (e *moveEnv) usePolicy(hujson string) {
	e.t.Helper()
	path := filepath.Join(e.t.TempDir(), "policy.hujson")
	require.NoError(e.t, os.WriteFile(path, []byte(hujson), 0o600))
	polRel, err := policy.NewReloader(e.t.Context(), path, 0)
	require.NoError(e.t, err)
	e.t.Cleanup(func() { polRel.Close() })
	e.hub.SetPolicy(polRel)
	e.rest.SetPolicy(polRel)
}

// listen registers a connected client for the user and returns its events.
func (e *moveEnv) listen(ident *domain.Identity) func() []wsEnvelope {
	e.t.Helper()
	c := &WSClient{
		username:     ident.Username,
		identityID:   ident.ID,
		authIdentity: auth.Identity{ID: ident.AuthID, Username: ident.Username, Type: "user"},
		send:         make(chan []byte, 64),
	}
	e.hub.Register(c)
	return func() []wsEnvelope {
		var out []wsEnvelope
		for {
			select {
			case raw := <-c.send:
				var env wsEnvelope
				require.NoError(e.t, json.Unmarshal(raw, &env))
				if strings.HasPrefix(env.Type, "channel.") {
					out = append(out, env)
				}
			default:
				return out
			}
		}
	}
}

// The case from #infrastructure#4917: a top-level channel with five messages
// belongs under its parent.
func TestMoveWritersChannelUnderItsParent(t *testing.T) {
	e := newMoveEnv(t)
	parentID := e.create("kazatronics-showrunner", true)
	id := e.create("kazatronics-showrunner-writers", true)
	for i := 1; i <= 5; i++ {
		_, _, err := e.store.SendMessage(id, e.alice.ID, fmt.Sprintf("message %d", i), nil, nil, nil)
		require.NoError(t, err)
	}
	require.NoError(t, e.store.SetChannelNotifyLevel(id, e.bob.ID, domain.NotifyAll))
	require.NoError(t, e.store.AddChannelAlias(id, "writers"))
	require.NoError(t, e.store.SetChannelStarred(id, e.bob.ID, true))
	msgs, err := e.store.GetMessages(id, nil, nil, 10, nil)
	require.NoError(t, err)
	require.NoError(t, e.store.MarkRead(e.bob.ID, id, &msgs[2].ID))
	before := e.channel(id)
	unread, err := e.store.GetUnreadCounts(e.bob.ID)
	require.NoError(t, err)
	events := e.listen(e.bob)

	rec := e.patch("alice", "kazatronics-showrunner-writers", `{"parent":"kazatronics-showrunner"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, "kazatronics-showrunner-writers", res["name"])
	require.Equal(t, "writers", res["display_name"])
	require.Equal(t, "kazatronics-showrunner", res["parent_name"])

	after := e.channel(id)
	require.Equal(t, before.UUID, after.UUID)
	require.Equal(t, before.Name, after.Name)
	require.Equal(t, before.Aliases, after.Aliases)
	require.NotNil(t, after.ParentID)
	require.Equal(t, parentID, *after.ParentID)
	require.Equal(t, "writers", after.DisplayName)
	kept, err := e.store.GetMessages(id, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, kept, 5)
	require.Equal(t, msgs, kept)
	member, level, err := e.store.GetChannelNotifyLevel(id, e.bob.ID)
	require.NoError(t, err)
	require.True(t, member)
	require.Equal(t, domain.NotifyAll, level)
	starred, err := e.store.IsChannelStarred(id, e.bob.ID)
	require.NoError(t, err)
	require.True(t, starred)
	unreadAfter, err := e.store.GetUnreadCounts(e.bob.ID)
	require.NoError(t, err)
	require.Equal(t, unread, unreadAfter)

	got := events()
	require.Len(t, got, 1)
	require.Equal(t, "channel.updated", got[0].Type)
	d := got[0].D.(map[string]any)
	require.Equal(t, "kazatronics-showrunner", d["parent_name"])
	require.Equal(t, "writers", d["display_name"])

	// The same move again succeeds without another event.
	require.Equal(t, http.StatusOK, e.patch("alice", before.UUID, `{"parent":"kazatronics-showrunner"}`).Code)
	require.Empty(t, events())

	// And back to the top level.
	rec = e.patch("alice", "kazatronics-showrunner-writers", `{"parent":""}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	top := e.channel(id)
	require.Nil(t, top.ParentID)
	require.Empty(t, top.DisplayName)
	require.Equal(t, before.Name, top.Name)
	require.Len(t, events(), 1)
}

func TestMoveChannelRules(t *testing.T) {
	e := newMoveEnv(t)
	parentID := e.create("parent", true)
	subID := e.createSub(parentID, "parent-sub", "sub", true)
	e.create("open", true)
	privateID := e.create("closed", false)
	require.NoError(t, e.store.SetChannelNotifyLevel(privateID, e.alice.ID, domain.NotifyAll))
	oldID := e.create("old", true)
	_, err := e.store.SetChannelArchived(oldID, true, "alice")
	require.NoError(t, err)
	dm, _, err := e.store.OpenDM(e.alice.ID, e.bob.ID, "bob")
	require.NoError(t, err)

	for _, tc := range []struct {
		name, user, channel, body string
		status                    int
		message                   string
	}{
		{"no permission", "bob", "open", `{"parent":"parent"}`, http.StatusForbidden, "move_channel"},
		{"unknown channel", "alice", "nope", `{"parent":"parent"}`, http.StatusNotFound, "channel not found"},
		{"unknown parent", "alice", "open", `{"parent":"nope"}`, http.StatusNotFound, "parent channel not found"},
		{"under a sub-channel", "alice", "open", `{"parent":"parent-sub"}`, http.StatusBadRequest, "2 levels"},
		{"has sub-channels", "alice", "parent", `{"parent":"open"}`, http.StatusBadRequest, "has sub-channels"},
		{"under itself", "alice", "open", `{"parent":"open"}`, http.StatusBadRequest, "itself"},
		{"public under private", "alice", "open", `{"parent":"closed"}`, http.StatusBadRequest, "private channel cannot be public"},
		{"archived parent", "alice", "open", `{"parent":"old"}`, http.StatusConflict, "archived"},
		{"archived channel", "alice", "old", `{"parent":"parent"}`, http.StatusConflict, "archived"},
		{"direct message", "alice", dm, `{"parent":"parent"}`, http.StatusBadRequest, "direct message"},
		{"under a direct message", "alice", "open", `{"parent":"` + dm + `"}`, http.StatusBadRequest, "non-DM"},
		{"two changes", "alice", "open", `{"parent":"parent","public":true}`, http.StatusBadRequest, "separate requests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.patch(tc.user, tc.channel, tc.body)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), tc.message)
		})
	}

	// A private channel may go under a public parent, and a sub-channel under another parent.
	require.Equal(t, http.StatusOK, e.patch("alice", "closed", `{"parent":"parent"}`).Code)
	require.False(t, e.channel(privateID).Public)
	require.Equal(t, http.StatusOK, e.patch("alice", "parent-sub", `{"parent":"open"}`).Code)
	moved := e.channel(subID)
	require.Equal(t, "open", moved.ParentName)
	require.Equal(t, "parent-sub", moved.Name)
	require.Equal(t, "parent-sub", moved.DisplayName)
}

func TestMoveChannelNeedsManageOnBothParents(t *testing.T) {
	e := newMoveEnv(t)
	fromID := e.create("from", true)
	e.createSub(fromID, "loose", "loose", true)
	e.create("to", true)
	rule := func(names ...string) string {
		var rules []string
		for _, n := range names {
			rules = append(rules, `{"channel": "`+n+`", "manage": ["bob"]}`)
		}
		return `{"groups": {"admin": ["alice"]}, "channels": [` + strings.Join(rules, ",") + `]}`
	}
	e.letUsers("move_channel")
	for missing, allowed := range map[string][]string{"loose": {"from", "to"}, "from": {"loose", "to"}, "to": {"loose", "from"}} {
		e.usePolicy(rule(allowed...))
		rec := e.patch("bob", "loose", `{"parent":"to"}`)
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "manage "+missing)
	}
	e.usePolicy(rule("loose", "from", "to"))
	rec := e.patch("bob", "loose", `{"parent":"to"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// An admin needs no channel rule.
	e.usePolicy(rule())
	rec = e.patch("alice", "loose", `{"parent":"from"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// Only members of a private parent, or role managers, may put channels in it.
func TestMoveChannelUnderPrivateParentNeedsMembership(t *testing.T) {
	e := newMoveEnv(t)
	require.NoError(t, e.store.CreateRole("mover"))
	require.NoError(t, e.store.GrantPermission("mover", "move_channel"))
	require.NoError(t, e.store.SetUserRole("bob", "mover"))
	_, err := e.store.CreateChannel("vault", false, []string{e.alice.ID}, "channel")
	require.NoError(t, err)
	e.create("notes", false)
	rec := e.patch("bob", "notes", `{"parent":"vault"}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "not a member of parent channel")
}

// Being able to move channels is not enough to change a channel's team.
func TestMoveChannelToAnotherTeamNeedsSetChannelTeam(t *testing.T) {
	e := newMoveEnv(t)
	require.NoError(t, e.store.CreateRole("mover"))
	require.NoError(t, e.store.GrantPermission("mover", "move_channel"))
	require.NoError(t, e.store.SetUserRole("bob", "mover"))
	parentID := e.create("parent", true)
	plainID := e.create("plain", true)
	otherID := e.create("other", true)
	id := e.create("loose", true)
	require.NoError(t, e.store.SetChannelTeam(parentID, "tm-parent"))
	require.NoError(t, e.store.SetChannelTeam(otherID, "tm-parent"))
	require.NoError(t, e.store.SetChannelTeam(id, "tm-old"))
	refused := func(channel, parent string) {
		t.Helper()
		rec := e.patch("bob", channel, `{"parent":"`+parent+`"}`)
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "set_channel_team")
	}

	refused("loose", "parent") // another team
	refused("loose", "plain")  // no team
	require.Nil(t, e.channel(id).ParentID)
	require.Equal(t, "tm-old", e.channel(id).TeamID)
	refused("plain", "parent") // a team where it had none
	require.Empty(t, e.channel(plainID).TeamID)

	// Within one team a mover needs nothing more, and the team stays.
	require.Equal(t, http.StatusOK, e.patch("bob", "other", `{"parent":"parent"}`).Code)
	require.Equal(t, "tm-parent", e.channel(otherID).TeamID)
	refused("other", "plain")
	require.Equal(t, http.StatusOK, e.patch("bob", "other", `{"parent":""}`).Code)
	require.Equal(t, "tm-parent", e.channel(otherID).TeamID)

	// alice may set teams, so the channel takes its parent's and keeps it at the top level.
	require.Equal(t, http.StatusOK, e.patch("alice", "loose", `{"parent":"parent"}`).Code)
	require.Equal(t, "tm-parent", e.channel(id).TeamID)
	require.Equal(t, http.StatusOK, e.patch("alice", "loose", `{"parent":""}`).Code)
	require.Equal(t, "tm-parent", e.channel(id).TeamID)
}

func TestRenameParentRenamesSubChannels(t *testing.T) {
	e := newMoveEnv(t)
	parentID := e.create("show", true)
	editorID := e.createSub(parentID, "show-editor", "editor", true)
	looseID := e.createSub(parentID, "loose", "loose", true)
	oldID := e.createSub(parentID, "show-old", "old", true)
	_, err := e.store.SetChannelArchived(oldID, true, "alice")
	require.NoError(t, err)
	otherID := e.create("show-other", true) // same prefix, not a sub-channel
	events := e.listen(e.bob)

	rec := e.patch("alice", "show", `{"name":"studio"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"studio-editor"`)

	require.Equal(t, "studio-editor", e.channel(editorID).Name)
	require.Equal(t, "editor", e.channel(editorID).DisplayName)
	require.Equal(t, []string{"show-editor"}, e.channel(editorID).Aliases)
	require.Equal(t, "studio-old", e.channel(oldID).Name)
	require.Equal(t, "loose", e.channel(looseID).Name)
	require.Equal(t, "show-other", e.channel(otherID).Name)
	for ref, id := range map[string]int64{"show": parentID, "show-editor": editorID, "show-old": oldID} {
		ch, err := e.store.GetChannelByRef(ref)
		require.NoError(t, err, ref)
		require.Equal(t, id, ch.ID, ref)
	}
	renamed := map[string]any{}
	for _, ev := range events() {
		require.Equal(t, "channel.renamed", ev.Type)
		d := ev.D.(map[string]any)
		renamed[d["old_name"].(string)] = d["new_name"]
	}
	require.Equal(t, map[string]any{"show": "studio", "show-editor": "studio-editor", "show-old": "studio-old"}, renamed)

	// Renaming back works although the old names are aliases now.
	require.Equal(t, http.StatusOK, e.patch("alice", "studio", `{"name":"show"}`).Code)
	require.Equal(t, "show-editor", e.channel(editorID).Name)
}

func TestRenameParentIsAllOrNothing(t *testing.T) {
	e := newMoveEnv(t)
	parentID := e.create("show", true)
	editorID := e.createSub(parentID, "show-editor", "editor", true)
	e.create("studio-editor", true)
	rec := e.patch("alice", "show", `{"name":"studio"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "studio-editor")
	require.Equal(t, "show", e.channel(parentID).Name)
	require.Equal(t, "show-editor", e.channel(editorID).Name)

	// A sub-channel name that would get too long stops the rename as well.
	rec = e.patch("alice", "show", `{"name":"`+strings.Repeat("s", 60)+`"}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Equal(t, "show", e.channel(parentID).Name)

	// So does a sub-channel the caller may not manage.
	e.letUsers("rename_channel")
	e.usePolicy(`{"channels": [{"channel": "show", "manage": ["bob"]}, {"channel": "film*", "manage": ["bob"]}]}`)
	rec = e.patch("bob", "show", `{"name":"film"}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "manage show-editor")
	require.Equal(t, "show", e.channel(parentID).Name)
}

// lateSubStore adds a sub-channel right before the store starts the rename.
type lateSubStore struct {
	domain.Store
	beforeRename func()
}

func (s lateSubStore) RenameChannelFamily(id int64, newName string, check func(domain.ChannelRename) error) ([]domain.ChannelRename, error) {
	s.beforeRename()
	return s.Store.RenameChannelFamily(id, newName, check)
}

// A sub-channel added while its parent is being renamed is checked like the others.
func TestRenameParentChecksSubChannelAddedMeanwhile(t *testing.T) {
	e := newMoveEnv(t)
	parentID := e.create("show", true)
	e.letUsers("rename_channel")
	e.usePolicy(`{"channels": [{"channel": "show", "manage": ["bob"]}, {"channel": "film*", "manage": ["bob"]}]}`)
	var lateID int64
	store := lateSubStore{e.store, func() { lateID = e.createSub(parentID, "show-late", "late", true) }}
	events := e.listen(e.bob)

	_, err := executeChannelRename(store, e.hub, e.rest.policy, auth.Identity{ID: "auth-bob", Username: "bob", Type: "user"}, "bob", "show", "film")
	require.ErrorContains(t, err, "manage show-late")
	require.Equal(t, "show", e.channel(parentID).Name)
	require.Equal(t, "show-late", e.channel(lateID).Name)
	require.Empty(t, events())
}

func TestMCPMoveAndArchive(t *testing.T) {
	e := newMoveEnv(t)
	e.create("parent", true)
	id := e.create("parent-loose", true)
	s := NewSharkfinMCP(e.store, e.hub, nil, "test")
	call := func(user, tool string, args map[string]any) (string, bool) {
		t.Helper()
		ctx := auth.ContextWithIdentity(t.Context(), auth.Identity{ID: "auth-" + user, Username: user, Type: "user"})
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		require.NoError(t, err)
		reply, err := json.Marshal(s.mcpServer.HandleMessage(ctx, raw))
		require.NoError(t, err)
		var env struct {
			Error  *struct{ Message string } `json:"error"`
			Result *struct {
				Content []mcp.TextContent `json:"content"`
				IsError bool              `json:"isError"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal(reply, &env))
		if env.Error != nil {
			return env.Error.Message, false
		}
		return env.Result.Content[0].Text, !env.Result.IsError
	}

	out, ok := call("alice", "channel_move", map[string]any{"channel": "parent-loose", "parent": "parent"})
	require.True(t, ok, out)
	require.Equal(t, "parent", e.channel(id).ParentName)
	// A forgotten parent must not move the channel to the top level.
	out, ok = call("alice", "channel_move", map[string]any{"channel": "parent-loose"})
	require.False(t, ok, out)
	require.Equal(t, "parent", e.channel(id).ParentName)

	out, ok = call("alice", "channel_archive", map[string]any{"channel": "parent-loose"})
	require.True(t, ok, out)
	require.True(t, e.channel(id).IsArchived())
	out, ok = call("alice", "channel_unarchive", map[string]any{"channel": "parent-loose"})
	require.True(t, ok, out)
	require.False(t, e.channel(id).IsArchived())

	for _, tool := range []string{"channel_move", "channel_archive", "channel_unarchive"} {
		out, ok = call("bob", tool, map[string]any{"channel": "parent-loose", "parent": ""})
		require.False(t, ok, tool)
		require.Contains(t, out, "permission denied", tool)
	}
}

func TestWSChannelMove(t *testing.T) {
	env := newWSTestEnv(t)
	conn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	for i, name := range []string{"parent", "loose"} {
		created := wsReq(t, conn, "channel_create", map[string]any{"name": name, "public": true}, fmt.Sprintf("c%d", i))
		require.True(t, created.OK != nil && *created.OK, "%+v", created)
	}
	// A forgotten parent must not move the channel to the top level.
	missing := wsReq(t, conn, "channel_move", map[string]any{"channel": "loose"}, "m1")
	require.False(t, *missing.OK)
	require.Contains(t, fmt.Sprint(missing.D), "parent is required")

	raw, _ := json.Marshal(wsRequest{Type: "channel_move", D: json.RawMessage(`{"channel":"loose","parent":"parent"}`), Ref: "m2"})
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, raw))
	seen := map[string]string{}
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	for len(seen) < 2 {
		msg := readWSEnvelope(t, conn)
		if msg.Ref == "m2" || msg.Type == "channel.updated" {
			d, _ := msg.D.(map[string]any)
			seen[msg.Type] = fmt.Sprint(d["parent_name"])
		}
	}
	require.Equal(t, "parent", seen["channel.updated"])
	for _, parent := range seen {
		require.Equal(t, "parent", parent)
	}
}
