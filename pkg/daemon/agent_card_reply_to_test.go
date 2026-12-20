// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// An agent that holds a handle sends a card: the stored message has both the
// card and the handle as reply_to, on REST, WebSocket and MCP. Each path must
// call applyAgentCard and domain.ApplyReplyToForSender; leaving out either
// call makes the matching assertion fail.
func TestAgentCard_ReplyToHandleOnAllPaths(t *testing.T) {
	e := newMetadataEnv(t)
	require.NoError(t, e.store.SetUserType("alice", "agent"))
	alice, err := e.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	_, _, err = e.store.ClaimHandle("lead", alice.ID)
	require.NoError(t, err)

	send := func(path, body string, replyTo []string) {
		card := json.RawMessage(cardJSON("hello"))
		switch path {
		case "REST":
			m := map[string]any{"body": body, "a2ui": card}
			if replyTo != nil {
				m["reply_to"] = replyTo
			}
			b, _ := json.Marshal(m)
			rec := e.http(http.MethodPost, "/api/v1/channels/dev/messages", string(b))
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		case "WS":
			d := map[string]any{"channel": "dev", "body": body, "a2ui": card}
			if replyTo != nil {
				d["reply_to"] = replyTo
			}
			require.True(t, *e.ws("send_message", d).OK)
		case "MCP":
			d := map[string]any{"channel": "dev", "message": body, "a2ui": string(card)}
			if replyTo != nil {
				d["reply_to"] = []any{replyTo[0]}
			}
			text, isErr := e.mcpCall(e.mcp.handleSendMessage, d)
			require.False(t, isErr, text)
		}
	}

	for _, path := range []string{"REST", "WS", "MCP"} {
		t.Run(path, func(t *testing.T) {
			send(path, "default "+path, nil)
			send(path, "explicit "+path, []string{"bob"})
			ch, err := e.store.GetChannelByName("dev")
			require.NoError(t, err)
			msgs, err := e.store.GetMessages(ch.ID, nil, nil, 100, nil)
			require.NoError(t, err)
			found := 0
			for _, m := range msgs {
				want := map[string][]string{"default " + path: {"lead"}, "explicit " + path: {"bob"}}[m.Body]
				if want == nil {
					continue
				}
				found++
				require.NotNil(t, m.Metadata)
				var md map[string]json.RawMessage
				require.NoError(t, json.Unmarshal([]byte(*m.Metadata), &md))
				require.Contains(t, md, domain.AgentCardKey, m.Body)
				require.Equal(t, want, domain.ParseReplyToPtr(m.Metadata), m.Body)
			}
			require.Equal(t, 2, found)
		})
	}
}
