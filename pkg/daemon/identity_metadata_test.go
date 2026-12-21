// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
)

// metadataEnv drives one sender over REST, WS and MCP against one store.
type metadataEnv struct {
	*wsTestEnv
	t    *testing.T
	mux  *http.ServeMux
	mcp  *SharkfinMCP
	conn *websocket.Conn
	refs int
}

func newMetadataEnv(t *testing.T) *metadataEnv {
	t.Helper()
	ws := newWSTestEnv(t)
	e := &metadataEnv{wsTestEnv: ws, t: t, conn: connectUser(t, ws, "alice")}
	grantAdmin(t, ws, "alice")
	rest := NewRESTHandler(ws.store, ws.hub, nil)
	e.mux = http.NewServeMux()
	e.mux.HandleFunc("GET /api/v1/me/metadata", rest.handleGetMyMetadata)
	e.mux.HandleFunc("PUT /api/v1/me/metadata", rest.handlePutMyMetadata)
	e.mux.HandleFunc("PATCH /api/v1/me/metadata", rest.handlePatchMyMetadata)
	e.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	e.mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	e.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", rest.handleAsk)
	e.mcp = NewSharkfinMCP(ws.store, ws.hub, ws.presence, "test")
	e.ws("channel_create", map[string]any{"name": "dev", "public": true})
	return e
}

func (e *metadataEnv) identity() auth.Identity {
	e.t.Helper()
	u, err := e.store.GetIdentityByUsername("alice")
	require.NoError(e.t, err)
	return auth.Identity{ID: u.AuthID, Username: u.Username, DisplayName: u.DisplayName, Type: u.Type}
}

func (e *metadataEnv) http(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), e.identity()))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *metadataEnv) ws(typ string, d map[string]any) wsEnvelope {
	e.t.Helper()
	e.refs++
	return wsReq(e.t, e.conn, typ, d, fmt.Sprintf("m%d", e.refs))
}

func (e *metadataEnv) mcpCall(h func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) (string, bool) {
	e.t.Helper()
	ctx := context.WithValue(e.t.Context(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, e.identity())
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	res, err := h(ctx, req)
	require.NoError(e.t, err)
	return res.Content[0].(mcp.TextContent).Text, res.IsError
}

// publish sets the sender's metadata and requires success.
func (e *metadataEnv) publish(body string) {
	e.t.Helper()
	rec := e.http(http.MethodPut, "/api/v1/me/metadata", body)
	require.Equal(e.t, http.StatusOK, rec.Code, rec.Body.String())
}

// sendPaths sends body with optional metadata (a JSON object) on each path,
// returning an error text or "".
func (e *metadataEnv) sendPaths() map[string]func(body, metadata string) string {
	args := func(key, body, metadata string) map[string]any {
		d := map[string]any{"channel": "dev", key: body}
		if metadata != "" {
			d["metadata"] = metadata
		}
		return d
	}
	return map[string]func(body, metadata string) string{
		"REST": func(body, metadata string) string {
			payload := `{"body":"` + body + `"}`
			if metadata != "" {
				payload = `{"body":"` + body + `","metadata":` + metadata + `}`
			}
			rec := e.http(http.MethodPost, "/api/v1/channels/dev/messages", payload)
			if rec.Code == http.StatusCreated {
				return ""
			}
			require.Equal(e.t, http.StatusBadRequest, rec.Code)
			return rec.Body.String()
		},
		"WS": func(body, metadata string) string {
			resp := e.ws("send_message", args("body", body, metadata))
			if *resp.OK {
				return ""
			}
			return fmt.Sprint(resp.D)
		},
		"MCP": func(body, metadata string) string {
			text, isErr := e.mcpCall(e.mcp.handleSendMessage, args("message", body, metadata))
			if isErr {
				return text
			}
			return ""
		},
	}
}

// stored maps each stored message body in #dev to its metadata.
func (e *metadataEnv) stored() map[string]*string {
	e.t.Helper()
	ch, err := e.store.GetChannelByName("dev")
	require.NoError(e.t, err)
	msgs, err := e.store.GetMessages(ch.ID, nil, nil, 100, nil)
	require.NoError(e.t, err)
	out := map[string]*string{}
	for _, m := range msgs {
		out[m.Body] = m.Metadata
	}
	return out
}

func nextEvent(t *testing.T, conn *websocket.Conn, typ string) map[string]any {
	t.Helper()
	for {
		env := readWSEnvelope(t, conn)
		if env.Type == typ {
			return env.D.(map[string]any)
		}
	}
}

func TestMyMetadataREST(t *testing.T) {
	e := newMetadataEnv(t)
	bob := connectUser(t, e.wsTestEnv, "bob")

	check := func(method, body, want string) {
		t.Helper()
		rec := e.http(method, "/api/v1/me/metadata", body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.JSONEq(t, `{"username":"alice","metadata":`+want+`}`, rec.Body.String())
		if method == http.MethodGet {
			return
		}
		ev := nextEvent(t, bob, "user.updated")
		require.Equal(t, "alice", ev["username"])
		require.Contains(t, ev, "metadata")
		if want == `{}` {
			require.Nil(t, ev["metadata"])
		} else {
			raw, _ := json.Marshal(ev["metadata"])
			require.JSONEq(t, want, string(raw))
		}
	}

	check(http.MethodGet, "", `{}`)
	check(http.MethodPut, `{"model":"m1","label":"x"}`, `{"model":"m1","label":"x"}`)
	check(http.MethodPatch, `{"model":"m2","label":null,"runtime":"r"}`, `{"model":"m2","runtime":"r"}`)
	check(http.MethodGet, "", `{"model":"m2","runtime":"r"}`)

	// user_list carries it for alice and omits it for bob.
	raw, _ := json.Marshal(e.ws("user_list", nil).D)
	var list struct {
		Users []map[string]any `json:"users"`
	}
	require.NoError(t, json.Unmarshal(raw, &list))
	require.Len(t, list.Users, 2)
	for _, u := range list.Users {
		if u["username"] == "alice" {
			require.Equal(t, map[string]any{"model": "m2", "runtime": "r"}, u["metadata"])
		} else {
			require.NotContains(t, u, "metadata")
		}
	}

	// Invalid updates name the field and change nothing.
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		for body, want := range map[string]string{
			`{"foo":"x"}`: `"foo"`,
			`{"model":1}`: `"model"`,
			`[]`:          "JSON object",
			`null`:        "JSON object",
			`not json`:    "JSON object",
			`{"label":"` + strings.Repeat("x", 129) + `"}`:   `"label"`,
			`{"label":"` + strings.Repeat("x", 20000) + `"}`: "too large",
		} {
			rec := e.http(method, "/api/v1/me/metadata", body)
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s %.40s", method, body)
			require.Contains(t, rec.Body.String(), want)
		}
	}
	require.Equal(t, http.StatusBadRequest, e.http(http.MethodPut, "/api/v1/me/metadata", `{"model":null}`).Code)
	check(http.MethodGet, "", `{"model":"m2","runtime":"r"}`)

	check(http.MethodPatch, `{"model":null,"runtime":null}`, `{}`)
	check(http.MethodPut, `{}`, `{}`)
	u, err := e.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	require.Nil(t, u.Metadata)
}

func TestMyMetadataConcurrentPatches(t *testing.T) {
	e := newMetadataEnv(t)
	var wg sync.WaitGroup
	for _, f := range []string{"model", "provider", "harness", "runtime", "label"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.http(http.MethodPatch, "/api/v1/me/metadata", `{"`+f+`":"v"}`)
		}()
	}
	wg.Wait()
	require.JSONEq(t, `{"username":"alice","metadata":{"model":"v","provider":"v","harness":"v","runtime":"v","label":"v"}}`,
		e.http(http.MethodGet, "/api/v1/me/metadata", "").Body.String())
}

func TestSendSnapshotsSenderMetadata(t *testing.T) {
	e := newMetadataEnv(t)
	for name, send := range e.sendPaths() {
		t.Run(name, func(t *testing.T) {
			body := func(s string) string { return name + "-" + s }
			e.publish(`{}`)
			require.Empty(t, send(body("unset"), ""))
			require.Empty(t, send(body("unset-own"), `{"a":1}`))

			e.publish(`{"model":"m1"}`)
			require.Empty(t, send(body("m1"), ""))
			require.Empty(t, send(body("merged"), `{"source":"alertmanager","n":{"k":[1]}}`))
			require.Empty(t, send(body("override"), `{"a":1,"sender_metadata":{"model":"mine"}}`))

			e.publish(`{"model":"m2"}`)
			require.Empty(t, send(body("m2"), ""))

			for _, bad := range []string{
				`null`, `"x"`, `[]`, `{"foo":"x"}`, `{"model":1}`, `{"model":null}`,
				`{"model":"` + strings.Repeat("x", 129) + `"}`,
			} {
				require.Contains(t, send(body("bad"), `{"sender_metadata":`+bad+`}`), "sender_metadata", bad)
			}

			got := e.stored()
			require.Nil(t, got[body("unset")])
			require.JSONEq(t, `{"a":1}`, *got[body("unset-own")])
			require.JSONEq(t, `{"sender_metadata":{"model":"m1"}}`, *got[body("m1")], "history keeps the old model")
			require.JSONEq(t, `{"source":"alertmanager","n":{"k":[1]},"sender_metadata":{"model":"m1"}}`, *got[body("merged")])
			require.JSONEq(t, `{"a":1,"sender_metadata":{"model":"mine"}}`, *got[body("override")])
			require.JSONEq(t, `{"sender_metadata":{"model":"m2"}}`, *got[body("m2")])
			require.NotContains(t, got, body("bad"))
		})
	}
}

func TestSendIdempotentRepeatKeepsSnapshot(t *testing.T) {
	e := newMetadataEnv(t)
	const payload = `{"body":"once","idempotency_key":"k1"}`
	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		e.publish(fmt.Sprintf(`{"model":"m%d"}`, i+1))
		rec := e.http(http.MethodPost, "/api/v1/channels/dev/messages", payload)
		require.Equal(t, want, rec.Code)
		var resp struct {
			Metadata json.RawMessage `json:"metadata"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.JSONEq(t, `{"sender_metadata":{"model":"m1"}}`, string(resp.Metadata))
	}
	require.JSONEq(t, `{"sender_metadata":{"model":"m1"}}`, *e.stored()["once"])
}

// Every read path returns the snapshot, as a JSON string.
func TestReadsIncludeMessageMetadata(t *testing.T) {
	e := newMetadataEnv(t)
	bob := connectUser(t, e.wsTestEnv, "bob")
	e.ws("channel_invite", map[string]any{"channel": "dev", "username": "bob"})
	e.publish(`{"model":"m1"}`)
	const want = `{"sender_metadata":{"model":"m1"}}`

	for name, send := range e.sendPaths() {
		require.Empty(t, send("live-"+name, ""))
		ev := nextEvent(t, bob, "message.new")
		require.Equal(t, "live-"+name, ev["body"])
		require.Equal(t, want, ev["metadata"], name)
	}

	checkAll := func(name string, raw []byte) {
		t.Helper()
		var msgs []struct {
			Metadata *string `json:"metadata"`
		}
		require.NoError(t, json.Unmarshal(raw, &msgs), name)
		require.Len(t, msgs, 3, name)
		for _, m := range msgs {
			require.NotNil(t, m.Metadata, name)
			require.Equal(t, want, *m.Metadata, name)
		}
	}
	messages := func(raw []byte) []byte {
		var d struct {
			Messages json.RawMessage `json:"messages"`
		}
		require.NoError(t, json.Unmarshal(raw, &d))
		return d.Messages
	}
	for _, typ := range []string{"history", "feed", "unread_messages"} {
		raw, _ := json.Marshal(wsReq(t, bob, typ, map[string]any{"channel": "dev"}, typ).D)
		checkAll("ws "+typ, messages(raw))
	}
	checkAll("rest", func() []byte {
		raw := e.http(http.MethodGet, "/api/v1/channels/dev/messages", "").Body.Bytes()
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
			return raw
		}
		return messages(raw)
	}())
	text, isErr := e.mcpCall(e.mcp.handleHistory, map[string]any{"channel": "dev"})
	require.False(t, isErr, text)
	checkAll("mcp history", []byte(text))
}

// requested_model and resolved_model are published beside model (#sharkfin#2528)
// and copied into each message's sender_metadata like the other keys.
func TestModelVersionMetadata(t *testing.T) {
	e := newMetadataEnv(t)
	put := `{"model":"opus","requested_model":"claude-opus-5-5"}`
	rec := e.http(http.MethodPut, "/api/v1/me/metadata", put)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = e.http(http.MethodPatch, "/api/v1/me/metadata", `{"resolved_model":"claude-opus-5-5-20261201"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	all := `{"model":"opus","requested_model":"claude-opus-5-5","resolved_model":"claude-opus-5-5-20261201"}`
	require.JSONEq(t, `{"username":"alice","metadata":`+all+`}`, rec.Body.String())

	for name, send := range e.sendPaths() {
		t.Run(name, func(t *testing.T) {
			require.Empty(t, send(name+"-live", ""))
			require.Empty(t, send(name+"-own", `{"sender_metadata":{"model":"sonnet","requested_model":"claude-sonnet-5-5"}}`))
			got := e.stored()
			require.JSONEq(t, `{"sender_metadata":`+all+`}`, *got[name+"-live"])
			require.JSONEq(t, `{"sender_metadata":{"model":"sonnet","requested_model":"claude-sonnet-5-5"}}`, *got[name+"-own"])
		})
	}
}
