// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type noRowsStore struct{ domain.Store }

func (noRowsStore) ListIdentities() ([]domain.Identity, error) { return nil, nil }

func (noRowsStore) ListAllChannelsWithMembership(string) ([]domain.ChannelWithMembership, error) {
	return nil, nil
}

// Empty lists must reach clients as [], never null: the TS client and web UI
// iterate them directly (#sharkfin#4072).
func TestWSEmptyListsMarshalAsArrays(t *testing.T) {
	env := newWSTestEnv(t)
	// A new database always has #general and the caller, so stub those queries
	// to reach the zero-row case.
	env.wh.store = noRowsStore{env.wh.store}
	conn := connectUser(t, env, "alice")

	check := func(ref, typ, field string, d interface{}) {
		t.Helper()
		resp := wsReq(t, conn, typ, d, ref)
		if resp.OK == nil || !*resp.OK {
			t.Fatalf("%s: request failed: %s", typ, resp.D)
		}
		var body map[string]json.RawMessage
		raw, err := json.Marshal(resp.D)
		if err != nil {
			t.Fatalf("%s: marshal: %v", typ, err)
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("%s: unmarshal: %v", typ, err)
		}
		if got := string(body[field]); got != "[]" {
			t.Errorf("%s: %s = %s, want []", typ, field, got)
		}
	}

	check("r1", "channel_list", "channels", nil)
	check("r0", "user_list", "users", nil)
	check("r2", "dm_list", "dms", nil)
	check("r3", "unread_messages", "messages", nil)
	check("r4", "unread_counts", "counts", nil)
	check("r5", "mention_group_list", "groups", nil)

	channelID, err := env.store.CreateChannel("empty", true, nil, "channel")
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	check("r6", "history", "messages", map[string]interface{}{"channel": "empty"})

	sender, err := env.store.GetIdentityByUsername("alice")
	if err != nil {
		t.Fatalf("get identity: %v", err)
	}
	msgID, _, err := env.store.SendMessage(channelID, sender.ID, "only", nil, nil, nil)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	check("r7", "history", "messages", map[string]interface{}{"channel": "empty", "after": msgID})
}
