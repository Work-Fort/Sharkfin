// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// askPaths asks question with an optional sender_metadata (a JSON object, or
// "" for none) on each path, returning an error text or "".
func (e *metadataEnv) askPaths() map[string]func(question, senderMetadata string) string {
	return map[string]func(question, senderMetadata string) string{
		"REST": func(question, senderMetadata string) string {
			payload := `{"question":"` + question + `","options":[{"id":"A","label":"x"},{"id":"B","label":"y"}]`
			if senderMetadata != "" {
				payload += `,"sender_metadata":` + senderMetadata
			}
			payload += `}`
			rec := e.http(http.MethodPost, "/api/v1/channels/dev/ask", payload)
			if rec.Code == http.StatusCreated {
				return ""
			}
			require.Equal(e.t, http.StatusBadRequest, rec.Code, rec.Body.String())
			return rec.Body.String()
		},
		"MCP": func(question, senderMetadata string) string {
			args := map[string]any{"channel": "dev", "question": question, "options": []any{"A:x", "B:y"}}
			if senderMetadata != "" {
				args["sender_metadata"] = senderMetadata
			}
			text, isErr := e.mcpCall(e.mcp.handleAsk, args)
			if isErr {
				return text
			}
			return ""
		},
	}
}

// storedSender maps each stored question in #dev to its sender_metadata.
func (e *metadataEnv) storedSender() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for body, meta := range e.stored() {
		q, _, _ := strings.Cut(body, "\n")
		if meta == nil {
			out[q] = ""
			continue
		}
		var obj map[string]json.RawMessage
		require.NoError(e.t, json.Unmarshal([]byte(*meta), &obj))
		out[q] = string(obj["sender_metadata"])
	}
	return out
}

func TestAskSenderMetadataOverride(t *testing.T) {
	e := newMetadataEnv(t)
	e.publish(`{"model":"identity-model"}`)
	for name, ask := range e.askPaths() {
		t.Run(name, func(t *testing.T) {
			q := func(s string) string { return name + "-" + s }
			require.Empty(t, ask(q("identity"), ""))
			require.Empty(t, ask(q("null"), "null"))
			require.Empty(t, ask(q("override"), `{"model":"worker-model","harness":"claude-code"}`))
			for _, bad := range []string{`"x"`, `[]`, `{"foo":"x"}`, `{"model":1}`, `{"model":null}`} {
				require.Contains(t, ask(q("bad"), bad), "sender_metadata", bad)
			}
			got := e.storedSender()
			require.JSONEq(t, `{"model":"identity-model"}`, got[q("identity")])
			require.JSONEq(t, `{"model":"identity-model"}`, got[q("null")])
			require.JSONEq(t, `{"model":"worker-model","harness":"claude-code"}`, got[q("override")])
			require.NotContains(t, got, q("bad"))
		})
	}
}
