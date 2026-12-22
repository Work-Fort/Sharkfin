// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// respondEnv answers cards as alice over REST, WS and MCP.
type respondEnv struct {
	*metadataEnv
	clicks int
}

func newRespondEnv(t *testing.T) *respondEnv {
	t.Helper()
	e := &respondEnv{metadataEnv: newMetadataEnv(t)}
	rest := NewRESTHandler(e.store, e.hub, nil)
	e.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-respond", rest.handleAnswer)
	e.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-checklist", rest.handleChecklistToggle)
	e.mux.HandleFunc("POST /api/v1/messages/{id}/card-actions", rest.handleCardAction)
	return e
}

// post sends a message or question and returns its ID.
func (e *respondEnv) post(path, body string) int64 {
	e.t.Helper()
	rec := e.http(http.MethodPost, "/api/v1/channels/dev/"+path, body)
	require.Equal(e.t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct{ ID int64 }
	require.NoError(e.t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.ID
}

// respondKind is one way of answering a card that posts a message.
type respondKind struct {
	create   func(e *respondEnv) int64
	args     func(e *respondEnv) map[string]any
	restPath string
	wsType   string
	mcpTool  func(e *respondEnv) func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

func respondKinds() map[string]respondKind {
	answer := func(e *respondEnv) func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return e.mcp.handleAnswer
	}
	checklist := func(e *respondEnv) int64 {
		return e.post("ask", `{"question":"steps","checklist":true,"other":true,"for":["alice"],"options":[{"label":"x"},{"label":"y"}]}`)
	}
	return map[string]respondKind{
		"answer": {
			create: func(e *respondEnv) int64 {
				return e.post("ask", `{"question":"q","for":["alice"],"options":[{"label":"x"},{"label":"y"}]}`)
			},
			args:     func(*respondEnv) map[string]any { return map[string]any{"choices": []any{"A"}} },
			restPath: "a2ui-respond", wsType: "a2ui_respond", mcpTool: answer,
		},
		"note": {
			create:   checklist,
			args:     func(*respondEnv) map[string]any { return map[string]any{"other_text": "slow"} },
			restPath: "a2ui-respond", wsType: "a2ui_respond", mcpTool: answer,
		},
		"tick": {
			create:   checklist,
			args:     func(*respondEnv) map[string]any { return map[string]any{"item_id": "A", "checked": true} },
			restPath: "a2ui-checklist", wsType: "a2ui_checklist_toggle",
			mcpTool: func(e *respondEnv) func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return e.mcp.handleChecklistToggle
			},
		},
		"card": {
			create: func(e *respondEnv) int64 { return e.post("messages", `{"body":"card","a2ui":`+formCard+`}`) },
			args: func(e *respondEnv) map[string]any {
				e.clicks++
				return actionBody(fmt.Sprintf("click-%d", e.clicks), "ok", "approve", nil)
			},
			restPath: "card-actions", wsType: "a2ui_card_action",
		},
	}
}

// respond answers message id on a path with an optional sender_metadata (a
// JSON object, or "" for none), returning an error text or "".
func (e *respondEnv) respond(path string, k respondKind, id int64, senderMetadata string) string {
	e.t.Helper()
	args := k.args(e)
	switch path {
	case "MCP":
		if senderMetadata != "" {
			args["sender_metadata"] = senderMetadata
		}
		args["message_id"] = float64(id)
		text, isErr := e.mcpCall(k.mcpTool(e), args)
		if isErr {
			return text
		}
		return ""
	case "WS":
		if senderMetadata != "" {
			args["sender_metadata"] = json.RawMessage(senderMetadata)
		}
		args["message_id"] = id
		resp := e.ws(k.wsType, args)
		if *resp.OK {
			return ""
		}
		return fmt.Sprint(resp.D)
	}
	if senderMetadata != "" {
		args["sender_metadata"] = json.RawMessage(senderMetadata)
	}
	b, err := json.Marshal(args)
	require.NoError(e.t, err)
	rec := e.http(http.MethodPost, fmt.Sprintf("/api/v1/messages/%d/%s", id, k.restPath), string(b))
	if rec.Code == http.StatusOK {
		return ""
	}
	require.Equal(e.t, http.StatusBadRequest, rec.Code, rec.Body.String())
	return rec.Body.String()
}

// last returns the newest message in #dev and its sender_metadata.
func (e *respondEnv) last() (domain.Message, string) {
	e.t.Helper()
	ch, err := e.store.GetChannelByName("dev")
	require.NoError(e.t, err)
	msgs, err := e.store.GetMessages(ch.ID, nil, nil, 100, nil)
	require.NoError(e.t, err)
	newest := msgs[0]
	for _, m := range msgs {
		if m.ID > newest.ID {
			newest = m
		}
	}
	var obj map[string]json.RawMessage
	if newest.Metadata != nil {
		require.NoError(e.t, json.Unmarshal([]byte(*newest.Metadata), &obj))
	}
	return newest, string(obj["sender_metadata"])
}

func TestAnswersCarrySenderMetadata(t *testing.T) {
	const own = `{"model":"worker-model","account":"claude-work","profile_revision":"13"}`
	for kind, k := range respondKinds() {
		for _, path := range []string{"REST", "WS", "MCP"} {
			if path == "MCP" && k.mcpTool == nil {
				continue // people press buttons in the app: there is no MCP tool
			}
			t.Run(kind+"/"+path, func(t *testing.T) {
				e := newRespondEnv(t)
				e.publish(`{"model":"identity-model","account":"claude-live","profile_revision":"9"}`)

				for _, none := range []string{"", "null"} {
					id := k.create(e)
					require.Empty(t, e.respond(path, k, id, none))
					reply, sender := e.last()
					require.NotEqual(t, id, reply.ID)
					require.JSONEq(t, `{"model":"identity-model"}`, sender, "no record sent means no account")
				}

				id := k.create(e)
				for _, bad := range []string{`"x"`, `[]`, `{"foo":"x"}`, `{"model":1}`, `{"account":null}`} {
					require.Contains(t, e.respond(path, k, id, bad), "sender_metadata", bad)
					newest, _ := e.last()
					require.Equal(t, id, newest.ID, "nothing is posted")
					require.Empty(t, newest.PromptResponses)
					require.Empty(t, newest.ChecklistState)
				}

				require.Empty(t, e.respond(path, k, id, own), "still unanswered after the refusals")
				reply, sender := e.last()
				require.NotEqual(t, id, reply.ID)
				require.JSONEq(t, own, sender)
			})
		}
	}
}

// A repeated click returns the first result: its reply keeps its account.
func TestCardActionRepeatKeepsAccount(t *testing.T) {
	e := newRespondEnv(t)
	k := respondKinds()["card"]
	id := k.create(e)
	k.args = func(*respondEnv) map[string]any { return actionBody("same", "ok", "approve", nil) }
	require.Empty(t, e.respond("REST", k, id, `{"account":"claude-work"}`))
	first, _ := e.last()
	require.Empty(t, e.respond("REST", k, id, `{"account":"claude-home"}`))
	again, sender := e.last()
	require.Equal(t, first.ID, again.ID)
	require.JSONEq(t, `{"account":"claude-work"}`, sender)
}
