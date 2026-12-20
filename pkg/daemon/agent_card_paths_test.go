// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func cardJSON(text string) string {
	b, _ := json.Marshal(text)
	return `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":` + string(b) + `}]}}]`
}

const buttonCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","components":[{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"formatString","args":{"value":"x"}}}},{"id":"t","component":"Text","text":"x"}]}}]`

// agentCardSenders sends body with a card over each of REST, WS and MCP and
// returns "" on success or the error text.
func (e *metadataEnv) cardSenders() map[string]func(body, card string) string {
	return map[string]func(body, card string) string{
		"REST": func(body, card string) string {
			b, _ := json.Marshal(map[string]any{"body": body, "a2ui": json.RawMessage(card)})
			rec := e.http(http.MethodPost, "/api/v1/channels/dev/messages", string(b))
			if rec.Code == http.StatusCreated {
				return ""
			}
			return rec.Body.String()
		},
		"WS": func(body, card string) string {
			resp := e.ws("send_message", map[string]any{"channel": "dev", "body": body, "a2ui": json.RawMessage(card)})
			if *resp.OK {
				return ""
			}
			b, _ := json.Marshal(resp.D)
			return string(b)
		},
		"MCP": func(body, card string) string {
			text, isErr := e.mcpCall(e.mcp.handleSendMessage, map[string]any{"channel": "dev", "message": body, "a2ui": card})
			if isErr {
				return text
			}
			return ""
		},
	}
}

func TestAgentCard_AllPathsAcceptAndRefuse(t *testing.T) {
	e := newMetadataEnv(t)
	for path, send := range e.cardSenders() {
		t.Run(path, func(t *testing.T) {
			require.Empty(t, send("ok "+path, cardJSON("hello")))
			md := e.stored()["ok "+path]
			require.NotNil(t, md)
			var m map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(*md), &m))
			require.Contains(t, m, domain.AgentCardKey)

			// refused with code and path
			msg := send("button "+path, buttonCard)
			require.Contains(t, msg, "code", msg)
			require.Contains(t, msg, "path", msg)
			require.Contains(t, msg, "action")
			require.NotContains(t, e.stored(), "button "+path)

			// no plain text
			require.NotEmpty(t, send("", cardJSON("x")))
		})
	}
}

func TestAgentCard_ReservedKeyRefusedOnAllPaths(t *testing.T) {
	e := newMetadataEnv(t)
	for path, send := range e.sendPaths() {
		t.Run(path, func(t *testing.T) {
			msg := send("forged "+path, `{"a2ui_card":{"surfaceId":"main"}}`)
			require.NotEmpty(t, msg)
			require.NotContains(t, e.stored(), "forged "+path)
		})
	}
}

// Go's strconv.Quote writes \x7f and \U000e0067, which are not JSON.
func TestAgentCard_MCPControlAndTagCharacters(t *testing.T) {
	e := newMetadataEnv(t)
	raw := `[{"version":"1.0","createSurface":{"surfaceId":"main","components":[{"id":"root","component":"Text","text":"` + "a\x7fb\U000e0067c" + `"}]}}]`
	out, isErr := e.mcpCall(e.mcp.handleSendMessage, map[string]any{"channel": "dev", "message": "m", "a2ui": raw})
	require.False(t, isErr, out)
	require.Contains(t, e.stored(), "m")
}

// Every key the server sets on a card is refused when a client sends it: REST, WebSocket and MCP.
func TestAgentCard_EveryServerKeyRefusedOnAllPaths(t *testing.T) {
	e := newMetadataEnv(t)
	for _, key := range []string{"a2ui_card_action", "a2ui_card_for", "a2ui_card_readers", "a2ui_card_updated_at", "a2ui_card_closed"} {
		for path, send := range e.sendPaths() {
			t.Run(key+"/"+path, func(t *testing.T) {
				body := "forged " + key + " " + path
				msg := send(body, `{"`+key+`":"x"}`)
				require.NotEmpty(t, msg)
				require.NotContains(t, e.stored(), body)
			})
		}
	}
}
