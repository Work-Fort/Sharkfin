// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestRESTWebhookFormat(t *testing.T) {
	env := startTestServer(t)
	owner := env.initUser("owner-uuid", "owner", "Owner")
	other := env.initUser("other-uuid", "other", "Other")

	do := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		resp, raw := env.restRequest(method, path, token, body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s %v: got %d, want %d: %s", method, path, body, resp.StatusCode, want, raw)
		}
		if want == http.StatusBadRequest && !strings.Contains(string(raw), "format") {
			t.Fatalf("error does not name the field: %s", raw)
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return m
	}
	const hooksPath = "/api/v1/webhooks"
	formats := func() map[string]any {
		t.Helper()
		_, raw := env.restRequest("GET", hooksPath, owner.token, nil)
		var hooks []map[string]any
		if err := json.Unmarshal(raw, &hooks); err != nil {
			t.Fatalf("list: %v: %s", err, raw)
		}
		out := map[string]any{}
		for _, h := range hooks {
			out[h["id"].(string)] = h["format"]
		}
		return out
	}

	plain := do("POST", hooksPath, owner.token, map[string]any{"url": "http://a.invalid/1"}, http.StatusCreated)
	if plain["format"] != "legacy" {
		t.Fatalf("default format: %v", plain)
	}
	p := do("POST", hooksPath, owner.token, map[string]any{"url": "http://a.invalid/2", "format": "proto"}, http.StatusCreated)
	if p["format"] != "proto" {
		t.Fatalf("proto format: %v", p)
	}
	for _, bad := range []any{"xml", "", "Proto", 1} {
		do("POST", hooksPath, owner.token, map[string]any{"url": "http://a.invalid/3", "format": bad}, http.StatusBadRequest)
	}
	plainID, protoID := plain["id"].(string), p["id"].(string)
	if got := formats(); len(got) != 2 || got[plainID] != "legacy" || got[protoID] != "proto" {
		t.Fatalf("list: %v", got)
	}

	// Registering the same URL again without a format keeps the stored one.
	again := do("POST", hooksPath, owner.token, map[string]any{"url": "http://a.invalid/2"}, http.StatusCreated)
	if again["id"] != protoID || again["format"] != "proto" {
		t.Fatalf("re-register: %v", again)
	}

	// Only the owner may change it; the id stays.
	path := hooksPath + "/" + plainID
	do("PATCH", path, other.token, map[string]any{"format": "proto"}, http.StatusNotFound)
	if got := formats(); got[plainID] != "legacy" {
		t.Fatalf("someone else changed the format: %v", got)
	}
	up := do("PATCH", path, owner.token, map[string]any{"format": "proto"}, http.StatusOK)
	if up["id"] != plainID || up["url"] != "http://a.invalid/1" || up["format"] != "proto" {
		t.Fatalf("patch: %v", up)
	}
	if got := formats(); got[plainID] != "proto" {
		t.Fatalf("list after patch: %v", got)
	}
	do("PATCH", path, owner.token, map[string]any{"format": "legacy"}, http.StatusOK)
	do("PATCH", path, owner.token, map[string]any{"format": "xml"}, http.StatusBadRequest)
	do("PATCH", path, owner.token, map[string]any{}, http.StatusBadRequest)
	if got := formats(); got[plainID] != "legacy" {
		t.Fatalf("list after patch back: %v", got)
	}

	// MCP: the same through the tools.
	tool := func(name string, args map[string]any) string {
		t.Helper()
		_, resp := env.toolCall(owner.sessionID, owner.token, 9, name, args)
		b, _ := json.Marshal(resp)
		return string(b)
	}
	if got := tool("register_webhook", map[string]any{"url": "http://a.invalid/4", "format": "xml"}); !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "format") {
		t.Fatalf("register_webhook bad format: %s", got)
	}
	if got := tool("update_webhook", map[string]any{"webhook_id": plainID, "format": "proto"}); strings.Contains(got, `"isError":true`) {
		t.Fatalf("update_webhook: %s", got)
	}
	if got := tool("update_webhook", map[string]any{"webhook_id": "nope", "format": "proto"}); !strings.Contains(got, `"isError":true`) {
		t.Fatalf("update_webhook unknown id: %s", got)
	}
	if got := formats(); got[plainID] != "proto" {
		t.Fatalf("list after update_webhook: %v", got)
	}
	if got := tool("list_webhooks", map[string]any{}); !strings.Contains(got, `\"format\":\"proto\"`) {
		t.Fatalf("list_webhooks: %s", got)
	}
}
