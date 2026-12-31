// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newDisplayNameEnv(t *testing.T) *moveEnv {
	e := newMoveEnv(t)
	e.mux.HandleFunc("POST /api/v1/channels", e.rest.handleCreateChannel)
	e.mux.HandleFunc("GET /api/v1/channels", e.rest.handleListChannels)
	return e
}

func (e *moveEnv) do(method, user, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "auth-" + user, Username: user, Type: "user"}))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *moveEnv) named(name string) *domain.Channel {
	e.t.Helper()
	ch, err := e.store.GetChannelByName(name)
	require.NoError(e.t, err)
	return ch
}

func TestCreateChannelWithDisplayName(t *testing.T) {
	e := newDisplayNameEnv(t)
	rec := e.do(http.MethodPost, "alice", "/api/v1/channels", `{"name":"tangledcubed","public":true,"display_name":"  Tangled³ "}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"display_name":"Tangled³"`)
	require.Equal(t, "Tangled³", e.named("tangledcubed").DisplayName)

	rec = e.do(http.MethodGet, "bob", "/api/v1/channels", "")
	require.Contains(t, rec.Body.String(), `"name":"tangledcubed","display_name":"Tangled³"`)

	// Without one, nothing changes.
	rec = e.do(http.MethodPost, "alice", "/api/v1/channels", `{"name":"plain","public":true}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "display_name")
}

func TestCreateChannelDisplayNameWrongType(t *testing.T) {
	e := newDisplayNameEnv(t)
	for _, bad := range []string{`3`, `true`, `["Fresh"]`, `{"text":"Fresh"}`} {
		rec := e.do(http.MethodPost, "alice", "/api/v1/channels", `{"name":"fresh","public":true,"display_name":`+bad+`}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, bad)
		require.Contains(t, rec.Body.String(), `"display_name" has the wrong type`, bad)
		_, err := e.store.GetChannelByName("fresh")
		require.ErrorIs(t, err, domain.ErrChannelNotFound, bad)
	}
}

func TestEditAndClearChannelDisplayName(t *testing.T) {
	e := newDisplayNameEnv(t)
	id := e.create("tangledcubed", true)
	events := e.listen(e.bob)

	rec := e.patch("alice", "tangledcubed", `{"display_name":"Tangled³"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"display_name":"Tangled³"`)
	require.Equal(t, "Tangled³", e.channel(id).DisplayName)
	require.Equal(t, "tangledcubed", e.channel(id).Name)
	evs := events()
	require.Len(t, evs, 1)
	require.Equal(t, domain.EventChannelUpdated, evs[0].Type)
	require.Equal(t, "Tangled³", evs[0].D.(map[string]any)["display_name"])

	// Setting the same name again tells nobody.
	require.Equal(t, http.StatusOK, e.patch("alice", "tangledcubed", `{"display_name":"Tangled³"}`).Code)
	require.Empty(t, events())

	// A rename changes the address only.
	require.Equal(t, http.StatusOK, e.patch("alice", "tangledcubed", `{"name":"tangled3"}`).Code)
	require.Equal(t, "Tangled³", e.channel(id).DisplayName)
	events()

	rec = e.patch("alice", "tangled3", `{"display_name":""}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Empty(t, e.channel(id).DisplayName)
	require.Len(t, events(), 1)
}

func TestBadChannelDisplayName(t *testing.T) {
	e := newDisplayNameEnv(t)
	id := e.create("ops", true)
	for label, bad := range map[string]string{
		"too long": strings.Repeat("³", 65),
		"newline":  "one\ntwo",
		"control":  "a\u0007b",
		"line sep": "a\u2028b",
		"bidi":     "a\u202eb",
		"unseen":   "\u200b",
	} {
		value, _ := json.Marshal(bad)
		rec := e.patch("alice", "ops", `{"display_name":`+string(value)+`}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, label)
		require.Contains(t, rec.Body.String(), "display_name", label)
		rec = e.do(http.MethodPost, "alice", "/api/v1/channels", `{"name":"fresh","display_name":`+string(value)+`}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, label)
		require.Contains(t, rec.Body.String(), "display_name", label)
	}
	_, err := e.store.GetChannelByName("fresh")
	require.ErrorIs(t, err, domain.ErrChannelNotFound)
	require.Empty(t, e.channel(id).DisplayName)

	// 64 characters fit, however many bytes they take, and so do joined emoji.
	for _, good := range []string{strings.Repeat("³", 64), "Family 👨‍👩‍👧", "فريق"} {
		rec := e.patch("alice", "ops", `{"display_name":"`+good+`"}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, good, e.channel(id).DisplayName)
	}

	// One change per request, as for the other channel settings.
	rec := e.patch("alice", "ops", `{"name":"x","display_name":"X"}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "ops", e.channel(id).Name)
}

func TestDisplayNameNeedsRenamePermission(t *testing.T) {
	e := newDisplayNameEnv(t)
	id := e.create("ops", true) // bob is a member, without rename_channel
	rec := e.patch("bob", "ops", `{"display_name":"Bob's"}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "rename_channel")
	require.Empty(t, e.channel(id).DisplayName)

	// An active policy must allow managing the channel too.
	e.letUsers("rename_channel")
	e.usePolicy(`{"groups": {"admin": ["alice"]}, "channels": [{"channel": "other", "manage": ["bob"]}]}`)
	require.Equal(t, http.StatusForbidden, e.patch("bob", "ops", `{"display_name":"Ops"}`).Code)

	require.Equal(t, http.StatusNotFound, e.patch("alice", "missing", `{"display_name":"X"}`).Code)
}

func TestSubChannelDisplayNameUnchanged(t *testing.T) {
	e := newDisplayNameEnv(t)
	parentID := e.create("show", true)
	require.Equal(t, http.StatusOK, e.patch("alice", "show", `{"display_name":"The Show"}`).Code)
	rec := e.do(http.MethodPost, "alice", "/api/v1/channels", `{"name":"editor","parent":"show"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	sub := e.named("show-editor")
	require.Equal(t, "editor", sub.DisplayName)

	for _, rec := range []*httptest.ResponseRecorder{
		e.patch("alice", "show-editor", `{"display_name":"Cutter"}`),
		e.do(http.MethodPost, "alice", "/api/v1/channels", `{"name":"sound","parent":"show","display_name":"Sound"}`),
	} {
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "display_name")
	}
	// Renamed alone or with its parent, it follows its own name.
	require.Equal(t, http.StatusOK, e.patch("alice", "show-editor", `{"name":"show-cutter"}`).Code)
	require.Equal(t, "cutter", e.channel(sub.ID).DisplayName)
	require.Equal(t, http.StatusOK, e.patch("alice", "show", `{"name":"studio"}`).Code)
	require.Equal(t, "studio-cutter", e.channel(sub.ID).Name)
	require.Equal(t, "cutter", e.channel(sub.ID).DisplayName)
	require.Equal(t, "The Show", e.channel(parentID).DisplayName)
}

func TestMCPChannelDisplayName(t *testing.T) {
	e := newMoveEnv(t)
	s := NewSharkfinMCP(e.store, e.hub, NewPresenceHandler(0), "test")
	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: "auth-alice", Username: "alice", Type: "user"})
	call := func(args map[string]any) mcp.CallToolRequest {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = args
		return req
	}
	res, err := s.handleChannelCreate(ctx, call(map[string]any{"name": "tangledcubed", "public": true, "display_name": "Tangled³"}))
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Equal(t, "Tangled³", e.named("tangledcubed").DisplayName)
	list, err := s.handleChannelList(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	require.Contains(t, list.Content[0].(mcp.TextContent).Text, `"display_name":"Tangled³"`)

	res, err = s.handleChannelRename(ctx, call(map[string]any{"channel": "tangledcubed", "display_name": "Cubed"}))
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Equal(t, "Cubed", e.named("tangledcubed").DisplayName)
	res, err = s.handleChannelRename(ctx, call(map[string]any{"channel": "tangledcubed", "display_name": ""}))
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Empty(t, e.named("tangledcubed").DisplayName)
	res, err = s.handleChannelRename(ctx, call(map[string]any{"channel": "tangledcubed"}))
	require.NoError(t, err)
	require.True(t, res.IsError)
}

func TestWSChannelDisplayName(t *testing.T) {
	e := newMoveEnv(t)
	h := &WSHandler{store: e.store, hub: e.hub}
	caller := auth.Identity{ID: "auth-alice", Username: "alice", Type: "user"}
	reply := make(chan []byte, 8)
	h.handleWSChannelCreate(reply, "1", json.RawMessage(`{"name":"tangledcubed","public":true,"display_name":"Tangled³"}`), caller, "alice", e.alice.ID)
	require.Contains(t, string(<-reply), `"display_name":"Tangled³"`)
	h.handleWSChannelRename(reply, "2", json.RawMessage(`{"channel":"tangledcubed","display_name":"Cubed"}`), caller, "alice")
	require.Contains(t, string(<-reply), `"display_name":"Cubed"`)
	h.handleWSChannelRename(reply, "3", json.RawMessage(`{"channel":"tangledcubed","display_name":"a\nb"}`), caller, "alice")
	require.Contains(t, string(<-reply), "display_name must")
	require.Equal(t, "Cubed", e.named("tangledcubed").DisplayName)
}

func TestNotificationTitleUsesDisplayName(t *testing.T) {
	e := newDisplayNameEnv(t)
	parentID := e.create("tangledcubed", true)
	e.createSub(parentID, "tangledcubed-ci", "ci", true)
	require.Equal(t, http.StatusOK, e.patch("alice", "tangledcubed", `{"display_name":"Tangled³"}`).Code)
	for name, title := range map[string]string{"tangledcubed": "Mention in #Tangled³", "tangledcubed-ci": "Mention in #tangledcubed-ci"} {
		n, _ := classifyNotificationForMode(e.store, domain.MessageEvent{
			ChannelName: name, ChannelType: "channel", From: "alice", Body: "hi @bob", MessageID: 1, Mentions: []string{"bob"},
		}, "bob", e.bob.ID, domain.NotifyModeAll, false)
		require.NotNil(t, n, name)
		require.Equal(t, title, n.Title)
		require.Equal(t, name, n.Channel)
	}
}
