// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"testing"
)

type feedResult struct {
	Messages []struct {
		ID      int64  `json:"id"`
		Seq     int64  `json:"seq"`
		Channel string `json:"channel"`
		Body    string `json:"body"`
		From    string `json:"from"`
	} `json:"messages"`
	HasMore bool `json:"has_more"`
}

func wsFeed(t *testing.T, env *wsTestEnv, user string, d map[string]interface{}, ref string) feedResult {
	t.Helper()
	conn := connectUser(t, env, user)
	resp := wsReq(t, conn, "feed", d, ref)
	if resp.OK == nil || !*resp.OK {
		t.Fatalf("feed failed: %+v", resp)
	}
	raw, _ := json.Marshal(resp.D)
	var out feedResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal feed: %v", err)
	}
	return out
}

func TestWSFeed(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	grantAdmin(t, env, "alice")
	connectUser(t, env, "bob")

	wsReq(t, aliceConn, "channel_create", map[string]interface{}{"name": "dev", "public": true}, "c1")
	wsReq(t, aliceConn, "channel_invite", map[string]interface{}{"channel": "dev", "username": "bob"}, "i1")
	wsReq(t, aliceConn, "channel_create", map[string]interface{}{"name": "solo", "public": true}, "c2")
	wsReq(t, aliceConn, "send_message", map[string]interface{}{"channel": "solo", "body": "not for bob"}, "s0")
	for i, body := range []string{"one", "two @bob", "three"} {
		wsReq(t, aliceConn, "send_message", map[string]interface{}{"channel": "dev", "body": body}, "s"+string(rune('1'+i)))
	}

	page := wsFeed(t, env, "bob", map[string]interface{}{"limit": 2}, "f1")
	if len(page.Messages) != 2 || !page.HasMore {
		t.Fatalf("page1 = %+v", page)
	}
	if page.Messages[0].Body != "two @bob" || page.Messages[1].Body != "three" {
		t.Fatalf("page1 order = %+v", page.Messages)
	}
	if page.Messages[1].Channel != "dev" || page.Messages[1].Seq != 3 {
		t.Errorf("channel/seq = %q/%d", page.Messages[1].Channel, page.Messages[1].Seq)
	}

	older := wsFeed(t, env, "bob", map[string]interface{}{"limit": 2, "before_id": page.Messages[0].ID}, "f2")
	if len(older.Messages) != 1 || older.Messages[0].Body != "one" || older.HasMore {
		t.Fatalf("page2 = %+v", older)
	}

	ment := wsFeed(t, env, "bob", map[string]interface{}{"mentions_only": true}, "f3")
	if len(ment.Messages) != 1 || ment.Messages[0].Body != "two @bob" || ment.HasMore {
		t.Fatalf("mentions = %+v", ment)
	}

	// Read-only: bob's unread count on #dev is untouched.
	bobConn := connectUser(t, env, "bob")
	resp := wsReq(t, bobConn, "unread_counts", map[string]interface{}{}, "u1")
	raw, _ := json.Marshal(resp.D)
	var counts struct {
		Counts []struct {
			Channel      string `json:"channel"`
			UnreadCount  int    `json:"unread_count"`
			MentionCount int    `json:"mention_count"`
		} `json:"counts"`
	}
	json.Unmarshal(raw, &counts)
	found := false
	for _, c := range counts.Counts {
		if c.Channel == "dev" {
			found = true
			if c.UnreadCount != 3 || c.MentionCount != 1 {
				t.Errorf("dev counts = %+v, want 3 unread / 1 mention", c)
			}
		}
	}
	if !found {
		t.Errorf("no unread count for dev: %+v", counts.Counts)
	}
}
