// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/mark3labs/mcp-go/mcp"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newErrFx(t *testing.T) *cardFx {
	t.Helper()
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-updates", rest.handleCardUpdate)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-errors", rest.handleCardErrorReport)
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/card-errors", rest.handleCardErrors)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/card-errors", rest.handleCardErrorReport)
	f.mux.HandleFunc("GET /api/v1/messages/{id}/card-errors", rest.handleCardErrors)
	_, _, err := f.store.ClaimHandle("lead", f.agent.ID)
	require.NoError(t, err)
	c := &cardFx{promptFixture: f}
	return c.send(t, "design", map[string]any{"reply_to": []string{"lead"}})
}

func (c *cardFx) report(who *domain.Identity, body map[string]any) (int, string) {
	b, _ := json.Marshal(body)
	rec := c.doReq(who, http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-errors", c.seq), string(b))
	return rec.Code, rec.Body.String()
}

func (c *cardFx) errorsOf(who *domain.Identity, query string) (int, string) {
	rec := c.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-errors%s", c.seq, query), "")
	return rec.Code, rec.Body.String()
}

func TestCardErrors_AReaderReportsAndTheSenderAndSavedReadersRead(t *testing.T) {
	c := newErrFx(t)
	code, out := c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED", "component_id": "name", "path": "/components/1/label"})
	require.Equal(t, http.StatusAccepted, code, out)

	for _, who := range []*domain.Identity{c.asker, c.agent} { // the sender, and the holder of @lead when it was sent
		code, out := c.errorsOf(who, "")
		require.Equal(t, http.StatusOK, code, out)
		var res struct {
			Revision int               `json:"revision"`
			Errors   []json.RawMessage `json:"errors"`
		}
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		require.Equal(t, 1, res.Revision)
		require.Len(t, res.Errors, 1)
		require.NoError(t, a2uicard.ValidateRendererMessage(res.Errors[0]), string(res.Errors[0]))
		require.Contains(t, string(res.Errors[0]), `"code":"VALIDATION_FAILED"`)
		require.Contains(t, string(res.Errors[0]), `"surfaceId":"main"`)
		require.Contains(t, string(res.Errors[0]), `"path":"/components/1/label"`)
		require.Contains(t, string(res.Errors[0]), "name")
	}
	// The report holds no name, count or time.
	_, out = c.errorsOf(c.asker, "")
	require.NotContains(t, out, "bob")
	require.NotContains(t, out, "count")
	require.NotContains(t, out, "created")
	// Anyone else gets 404, the reporter and an admin-like reader included.
	for _, who := range []*domain.Identity{c.bob, c.kaz, c.svcAcct} {
		code, _ := c.errorsOf(who, "")
		require.Equal(t, http.StatusNotFound, code)
	}
}

func TestCardErrors_AReportIsOneRowAndHoldsNoText(t *testing.T) {
	c := newErrFx(t)
	for i := 0; i < 3; i++ {
		code, out := c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED", "component_id": "name"})
		require.Equal(t, http.StatusAccepted, code, out)
	}
	code, out := c.report(c.kaz, map[string]any{"revision": 1, "code": "VALIDATION_FAILED", "component_id": "name"})
	require.Equal(t, http.StatusAccepted, code, out)
	got, err := c.store.ListCardErrors(c.id, 1)
	require.NoError(t, err)
	require.Len(t, got, 1)
	// Text is not accepted at all, so what someone typed can't be passed on.
	code, _ = c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED", "message": secretInput})
	require.Equal(t, http.StatusBadRequest, code)
	_, out = c.errorsOf(c.asker, "")
	require.NotContains(t, out, secretInput)
}

func TestCardErrors_ComponentAndPathAreKeptOnlyWhenTheyExistInTheRevision(t *testing.T) {
	c := newErrFx(t)
	// What was typed can't be in a revision: a component or path the revision doesn't have is dropped.
	code, _ := c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED", "component_id": secretInput, "path": "/components/0/" + secretInput})
	require.Equal(t, http.StatusAccepted, code)
	got, err := c.store.ListCardErrors(c.id, 1)
	require.NoError(t, err)
	require.Equal(t, []domain.CardError{{Code: "VALIDATION_FAILED"}}, got)
}

func TestCardErrors_RefusedReports(t *testing.T) {
	c := newErrFx(t)
	code, _ := c.report(c.bob, map[string]any{"revision": 1, "code": "FUNCTION_FAILED"})
	require.Equal(t, http.StatusBadRequest, code, "a code outside the spec's list")
	code, _ = c.report(c.bob, map[string]any{"revision": 1, "code": "EXPRESSION_ERROR"})
	require.Equal(t, http.StatusAccepted, code, "EXPRESSION_ERROR is in the spec's list")
	code, _ = c.report(c.bob, map[string]any{"revision": 1})
	require.Equal(t, http.StatusBadRequest, code)
	code, _ = c.report(c.bob, map[string]any{"revision": 7, "code": "VALIDATION_FAILED"})
	require.Equal(t, http.StatusConflict, code, "only the latest revision")

	// After an update, revision 1 is no longer the latest.
	b, _ := json.Marshal(map[string]any{"a2ui": json.RawMessage(updTextLabel)})
	rec := c.doReq(c.asker, http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-updates", c.seq), string(b))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	code, _ = c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED"})
	require.Equal(t, http.StatusConflict, code)
	code, _ = c.report(c.bob, map[string]any{"revision": 2, "code": "VALIDATION_FAILED"})
	require.Equal(t, http.StatusAccepted, code)

	// A message that is no card, and someone who can't read the channel.
	plain, _, err := c.store.SendMessage(c.chID, c.asker.ID, "plain", nil, nil, nil)
	require.NoError(t, err)
	b, _ = json.Marshal(map[string]any{"revision": 1, "code": "VALIDATION_FAILED"})
	rec = c.doReq(c.bob, http.MethodPost, fmt.Sprintf("/api/v1/messages/%d/card-errors", plain), string(b))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	priv, _, err := c.store.SendMessage(c.privID, c.asker.ID, "x", nil, nil, nil)
	require.NoError(t, err)
	rec = c.doReq(c.outsider, http.MethodPost, fmt.Sprintf("/api/v1/messages/%d/card-errors", priv), string(b))
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestCardErrors_AtMostTwentyARevisionAndLimitedPerPerson(t *testing.T) {
	c := newErrFx(t)
	old := cardErrorLimiter
	cardErrorLimiter = newActionLimiter(1000, time.Minute)
	t.Cleanup(func() { cardErrorLimiter = old })
	for _, comp := range []string{"name", "ok", "no", "bound", "plain", "md", "root", "t_ok", "t_no", "t_bound", "t_plain", "t_md"} {
		for _, code := range []string{"VALIDATION_FAILED", "UNALLOWED_PARENT", "UNALLOWED_CHILD"} {
			c.report(c.bob, map[string]any{"revision": 1, "code": code, "component_id": comp})
		}
	}
	got, err := c.store.ListCardErrors(c.id, 1)
	require.NoError(t, err)
	require.Len(t, got, domain.MaxCardErrorsPerRevision)

	cardErrorLimiter = newActionLimiter(2, time.Minute)
	for i := 0; i < 2; i++ {
		code, _ := c.report(c.kaz, map[string]any{"revision": 1, "code": "VALIDATION_FAILED"})
		require.Equal(t, http.StatusAccepted, code)
	}
	code, _ := c.report(c.kaz, map[string]any{"revision": 1, "code": "VALIDATION_FAILED"})
	require.Equal(t, http.StatusTooManyRequests, code)
	code, _ = c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED"})
	require.Equal(t, http.StatusAccepted, code, "the limit is per person")
}

func TestCardErrors_WakeNobodyAndPostNothing(t *testing.T) {
	c := newErrFx(t)
	before, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	code, _ := c.report(c.bob, map[string]any{"revision": 1, "code": "VALIDATION_FAILED", "component_id": "name"})
	require.Equal(t, http.StatusAccepted, code)
	after, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	require.Len(t, after, len(before))
	require.Equal(t, mustMessage(t, c.store, c.id).Metadata, before[len(before)-1].Metadata, "the card message is unchanged")
}

func TestCardErrors_MCPTool(t *testing.T) {
	c := newErrFx(t)
	code, out := c.report(c.bob, map[string]any{"revision": 1, "code": "UNALLOWED_CHILD", "component_id": "ok"})
	require.Equal(t, http.StatusAccepted, code, out)
	mcpSrv := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	call := func(who *domain.Identity) (string, bool) {
		ctx := context.WithValue(t.Context(), usernameKey, who.Username)
		ctx = context.WithValue(ctx, callerKey, c.authOf(who))
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]any{"channel": "design", "seq": float64(c.seq)}
		res, err := mcpSrv.handleCardErrors(ctx, req)
		require.NoError(t, err)
		return res.Content[0].(mcp.TextContent).Text, res.IsError
	}
	text, isErr := call(c.asker)
	require.False(t, isErr, text)
	require.Contains(t, text, "UNALLOWED_CHILD")
	_, isErr = call(c.bob)
	require.True(t, isErr, "only the sender and the saved readers")
}

func TestCardErrors_WebSocketReport(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	env := &wsTestEnv{store: store, hub: hub, servers: make(map[string]*httptest.Server), wh: wh}
	aliceConn := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	_, err := store.CreateChannel("ws-card-err", true, nil, "channel")
	require.NoError(t, err)
	resp := wsReq(t, aliceConn, "send_message", map[string]any{
		"channel": "ws-card-err", "body": "Please review",
		"a2ui": json.RawMessage(`[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"one"}]}}]`),
	}, "s1")
	require.True(t, *resp.OK, fmt.Sprint(resp.D))
	var sent struct{ ID, Seq int64 }
	rb, _ := json.Marshal(resp.D)
	require.NoError(t, json.Unmarshal(rb, &sent))
	ok := wsReq(t, bobConn, "a2ui_card_error", map[string]any{"message_id": sent.ID, "revision": 1, "code": "VALIDATION_FAILED", "component_id": "root"}, "e1")
	require.True(t, *ok.OK, fmt.Sprint(ok.D))
	bad := wsReq(t, bobConn, "a2ui_card_error", map[string]any{"message_id": sent.ID, "revision": 1, "code": "VALIDATION_FAILED", "message": "typed text"}, "e2")
	require.False(t, *bad.OK)
	got, err := store.ListCardErrors(sent.ID, 1)
	require.NoError(t, err)
	require.Equal(t, []domain.CardError{{Code: "VALIDATION_FAILED", ComponentID: "root"}}, got)
}
