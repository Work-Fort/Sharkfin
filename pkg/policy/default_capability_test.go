// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Rules that let everyone read, stored before there was a permission to see
// usage, still load and don't give it.
func TestReadWildcardIsNotUsage(t *testing.T) {
	p, err := Parse([]byte(`{"sharkfin": [{"id": "r", "principals": ["*", "type:user"], "capabilities": ["sharkfin:*:read"]}]}`))
	require.NoError(t, err)
	bob := Subject{Person: Person{Subject: "s-bob", Username: "bob"}, Kind: "user"}
	require.True(t, p.Holds(bob, CapChannelRead, nil))
	require.False(t, p.Holds(bob, CapUsageView, nil))
	_, err = Parse([]byte(`{"sharkfin": [{"id": "r", "principals": ["type:service"], "capabilities": ["sharkfin:usage:view"]}]}`))
	require.ErrorContains(t, err, "privileged")
}

// Everyone may use custom emojis until a rule names who may.
func TestDefaultCapability(t *testing.T) {
	bob := Subject{Person: Person{Subject: "s-bob", Username: "bob"}, Kind: "user"}
	eve := Subject{Person: Person{Subject: "s-eve", Username: "eve"}, Kind: "user"}
	rule := func(permission string) *Policy {
		return (&Policy{}).WithRules([]Rule{{ID: "r", Principals: []string{"bob"}, Capabilities: []Grant{{Permission: permission}}}})
	}
	for _, p := range []*Policy{{}, rule("send_message"), rule("sharkfin:*:use")} {
		require.True(t, p.Holds(eve, CapEmojiUse, nil))
	}
	for _, name := range []string{CapEmojiUse, "emoji:use"} {
		require.True(t, rule(name).Holds(bob, CapEmojiUse, nil))
		require.False(t, rule(name).Holds(eve, CapEmojiUse, nil))
	}
	require.False(t, DenyAll().Holds(eve, CapEmojiUse, nil))
	require.False(t, (&Policy{}).Holds(eve, CapEmojiManage, nil))
	require.True(t, rule(CapEmojiManage).Holds(bob, CapEmojiManage, nil))
	require.False(t, rule("sharkfin:*:manage").Holds(bob, CapEmojiManage, nil), "privileged: no resource wildcard")
}
