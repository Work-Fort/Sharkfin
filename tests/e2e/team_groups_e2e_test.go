// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// teamGroupMembers returns the members of the mention group, and false while it
// does not exist.
func teamGroupMembers(t *testing.T, c *harness.Client, slug string) ([]string, string, bool) {
	t.Helper()
	r, err := c.ToolCall("mention_group_get", map[string]any{"slug": slug})
	if err != nil || r.Error != nil {
		return nil, "", false
	}
	var g struct {
		Slug    string   `json:"slug"`
		Mode    string   `json:"mode"`
		Members []string `json:"members"`
	}
	if json.Unmarshal([]byte(r.Text), &g) != nil || g.Slug != slug {
		return nil, "", false
	}
	slices.Sort(g.Members)
	return g.Members, g.Mode, true
}

// waitTeamGroup waits until the group has exactly want as members (nil: until
// the group is gone).
func waitTeamGroup(t *testing.T, c *harness.Client, slug string, want []string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		got, mode, ok := teamGroupMembers(t, c, slug)
		if want == nil && !ok {
			return
		}
		if want != nil && ok && slices.Equal(got, want) {
			if mode != "broadcast" {
				t.Fatalf("@%s mode = %q, want broadcast", slug, mode)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("@%s: members = %v (exists=%v), want %v", slug, got, ok, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestTeamGroupFromHive(t *testing.T) {
	maybeParallel(t)
	hive := harness.StartHiveStub(t)
	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d, err := harness.StartDaemon(sharkfinBin, addr, harness.WithHive(hive, 200*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer d.StopFatal(t)

	alice := newMCPClient(t, d, "uuid-alice", "alice", "Alice", "user")
	bobPC, _ := setupPresenceUser(t, d, "uuid-bob", "bob", "Bob")
	defer bobPC.Close()
	carolPC, _ := setupPresenceUser(t, d, "uuid-carol", "carol", "Carol")
	defer carolPC.Close()
	if err := d.GrantAdmin(sharkfinBin, "alice"); err != nil {
		t.Fatal(err)
	}

	member := func(sub string) harness.HiveMember { return harness.HiveMember{Kind: "user", Principal: sub} }
	hive.SetTeams(harness.HiveTeam{ID: "t1", Slug: "e2e", Members: []harness.HiveMember{member("uuid-bob"), member("uuid-carol")}})
	waitTeamGroup(t, alice, "e2e-team", []string{"bob", "carol"})

	r, err := alice.ToolCall("channel_create", map[string]any{
		"name": "team-group-e2e", "public": true, "members": []string{"bob", "carol"},
	})
	if err != nil || r.Error != nil {
		t.Fatalf("channel_create: err=%v rpc=%+v", err, r.Error)
	}
	r, err = alice.ToolCall("send_message", map[string]any{"channel": "team-group-e2e", "message": "ship it @e2e-team"})
	if err != nil || r.Error != nil {
		t.Fatalf("send_message: err=%v rpc=%+v", err, r.Error)
	}
	for name, pc := range map[string]*harness.PresenceClient{"bob": bobPC, "carol": carolPC} {
		n, err := pc.ReadNotification(5 * time.Second)
		if err != nil {
			t.Fatalf("%s was not notified of @e2e-team: %v", name, err)
		}
		if n.Type != "message.new" {
			t.Fatalf("%s notification type = %q", name, n.Type)
		}
	}

	// Membership follows Hive without anyone editing the group.
	hive.SetTeams(harness.HiveTeam{ID: "t1", Slug: "e2e", Members: []harness.HiveMember{member("uuid-carol")}})
	waitTeamGroup(t, alice, "e2e-team", []string{"carol"})

	// Nobody but the bot may edit it.
	r, err = alice.ToolCall("mention_group_add_member", map[string]any{"slug": "e2e-team", "username": "bob"})
	if err == nil && r.Error == nil {
		if got, _, _ := teamGroupMembers(t, alice, "e2e-team"); slices.Contains(got, "bob") {
			t.Fatal("a person could add a member to a team group")
		}
	}

	hive.SetTeams()
	waitTeamGroup(t, alice, "e2e-team", nil)
}

func TestTeamGroupExistingNameWins(t *testing.T) {
	maybeParallel(t)
	hive := harness.StartHiveStub(t)
	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d, err := harness.StartDaemon(sharkfinBin, addr, harness.WithHive(hive, 200*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer d.StopFatal(t)

	alice := newMCPClient(t, d, "uuid-alice", "alice", "Alice", "user")
	newMCPClient(t, d, "uuid-bob", "bob", "Bob", "user")
	r, err := alice.ToolCall("mention_group_create", map[string]any{"slug": "ops-team"})
	if err != nil || r.Error != nil {
		t.Fatalf("mention_group_create: err=%v rpc=%+v", err, r.Error)
	}
	member := harness.HiveMember{Kind: "user", Principal: "uuid-bob"}
	hive.SetTeams(
		harness.HiveTeam{ID: "t1", Slug: "ops", Members: []harness.HiveMember{member}},
		harness.HiveTeam{ID: "t2", Slug: "dev", Members: []harness.HiveMember{member}},
	)
	waitTeamGroup(t, alice, "dev-team", []string{"bob"})
	if got, _, _ := teamGroupMembers(t, alice, "ops-team"); len(got) != 0 {
		t.Fatalf("alice's @ops-team was taken over by Hive: members %v", got)
	}
}
