// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	dsn := os.Getenv("SHARKFIN_DB")
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		fmt.Println("skipping postgres tests: SHARKFIN_DB not set to postgres DSN")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("SHARKFIN_DB")
	s, err := Open(dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		// Clean up all tables in reverse dependency order for test isolation.
		for _, tbl := range []string{
			"policy_revisions", "push_registrations", "push_sender_key", "link_preview_cache",
			"channel_provisionings", "attachments", "identity_webhooks",
			"mention_group_members", "mention_groups",
			"sessions",
			"read_cursors", "message_checklist_items", "message_prompt_responses", "message_reactions", "message_mentions", "message_custom_emojis", "message_stickers", "messages",
			"channel_stars", "channel_members", "channel_aliases", "channels",
			"role_permissions", "permissions", "roles",
			"settings", "identity_notification_preferences", "custom_media", "identities", "object_deletions",
		} {
			s.db.Exec("DELETE FROM " + tbl)
		}
		// Re-seed roles and permissions that migrations create.
		s.db.Exec("INSERT INTO roles (name, built_in) VALUES ('super_admin', TRUE), ('admin', TRUE), ('user', TRUE), ('agent', TRUE) ON CONFLICT DO NOTHING")
		s.db.Exec(`INSERT INTO permissions (name) VALUES
			('send_message'), ('create_channel'), ('rename_channel'), ('join_channel'), ('invite_channel'),
			('history'), ('unread_messages'), ('unread_counts'), ('mark_read'),
			('user_list'), ('channel_list'), ('dm_open'), ('dm_list'), ('manage_roles')
			ON CONFLICT DO NOTHING`)
		s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'super_admin', name FROM permissions ON CONFLICT DO NOTHING")
		s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'admin', name FROM permissions ON CONFLICT DO NOTHING")
		s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'user', name FROM permissions WHERE name NOT IN ('create_channel', 'rename_channel', 'manage_roles') ON CONFLICT DO NOTHING")
		s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'agent', name FROM permissions WHERE name NOT IN ('create_channel', 'rename_channel', 'manage_roles') ON CONFLICT DO NOTHING")
		s.Close()
	})

	// Clean up before test too (in case previous test left data).
	for _, tbl := range []string{
		"policy_revisions", "push_registrations", "push_sender_key", "link_preview_cache",
		"channel_provisionings", "attachments", "identity_webhooks",
		"mention_group_members", "mention_groups",
		"sessions",
		"read_cursors", "message_checklist_items", "message_prompt_responses", "message_reactions", "message_mentions", "messages",
		"channel_stars", "channel_members", "channel_aliases", "channels",
		"role_permissions", "permissions", "roles",
		"settings", "identity_notification_preferences", "identities", "object_deletions",
	} {
		s.db.Exec("DELETE FROM " + tbl)
	}
	// Re-seed roles and permissions.
	s.db.Exec("INSERT INTO roles (name, built_in) VALUES ('super_admin', TRUE), ('admin', TRUE), ('user', TRUE), ('agent', TRUE) ON CONFLICT DO NOTHING")
	s.db.Exec(`INSERT INTO permissions (name) VALUES
		('send_message'), ('create_channel'), ('rename_channel'), ('join_channel'), ('invite_channel'),
		('history'), ('unread_messages'), ('unread_counts'), ('mark_read'),
		('user_list'), ('channel_list'), ('dm_open'), ('dm_list'), ('manage_roles')
		ON CONFLICT DO NOTHING`)
	s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'super_admin', name FROM permissions ON CONFLICT DO NOTHING")
	s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'admin', name FROM permissions ON CONFLICT DO NOTHING")
	s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'user', name FROM permissions WHERE name NOT IN ('create_channel', 'rename_channel', 'manage_roles') ON CONFLICT DO NOTHING")
	s.db.Exec("INSERT INTO role_permissions (role, permission) SELECT 'agent', name FROM permissions WHERE name NOT IN ('create_channel', 'rename_channel', 'manage_roles') ON CONFLICT DO NOTHING")

	return s
}

// upsertTestIdentity is a helper that upserts an identity and returns the internal ID.
func upsertTestIdentity(t *testing.T, s *Store, username string) string {
	t.Helper()
	authID := "auth-" + username // deterministic auth ID for tests
	ident, err := s.UpsertIdentity(authID, username, username, "user", "user")
	if err != nil {
		t.Fatalf("upsert identity %s: %v", username, err)
	}
	return ident.ID
}

// --- Identities ---

func TestUpsertIdentity(t *testing.T) {
	s := newTestStore(t)
	ident, err := s.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	require.Equal(t, "uuid-alice", ident.AuthID)
	require.Equal(t, "alice", ident.Username)
	require.NotEmpty(t, ident.ID)
	// Internal ID should differ from auth_id (it's a generated hex UUID)
	require.NotEqual(t, "uuid-alice", ident.ID)
}

func TestUpsertIdentityDuplicateUpdates(t *testing.T) {
	s := newTestStore(t)
	ident1, err := s.UpsertIdentity("auth-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	// Upsert again with different display name — should update, not fail.
	ident2, err := s.UpsertIdentity("auth-alice", "alice", "Alice Updated", "user", "user")
	require.NoError(t, err)
	require.Equal(t, ident1.ID, ident2.ID)
	require.Equal(t, "Alice Updated", ident2.DisplayName)
}

func TestUpsertIdentityAuthIDChange(t *testing.T) {
	s := newTestStore(t)

	// First provision with auth_id "old-passport-id"
	ident1, err := s.UpsertIdentity("old-passport-id", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	require.Equal(t, "alice", ident1.Username)
	require.Equal(t, "old-passport-id", ident1.AuthID)
	internalID := ident1.ID

	// A recreated user has a new subject. It is refused until an admin rebinds.
	_, err = s.UpsertIdentity("new-passport-id", "alice", "Alice Updated", "user", "user")
	require.ErrorIs(t, err, domain.ErrIdentityConflict)
	old, err := s.RebindIdentity("alice", "new-passport-id")
	require.NoError(t, err)
	require.Equal(t, "old-passport-id", old)
	ident2, err := s.UpsertIdentity("new-passport-id", "alice", "Alice Updated", "user", "user")
	require.NoError(t, err)
	require.Equal(t, internalID, ident2.ID, "internal ID must not change")
	require.Equal(t, "new-passport-id", ident2.AuthID)
	require.Equal(t, "Alice Updated", ident2.DisplayName)

	// FK references still work — lookup by internal ID
	ident3, err := s.GetIdentityByID(internalID)
	require.NoError(t, err)
	require.Equal(t, "new-passport-id", ident3.AuthID)
}

func TestGetIdentityByUsername(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "alice")
	i, err := s.GetIdentityByUsername("alice")
	if err != nil {
		t.Fatalf("get identity: %v", err)
	}
	if i.Username != "alice" {
		t.Errorf("username = %q, want alice", i.Username)
	}
}

func TestGetIdentityByUsernameNotFound(t *testing.T) {
	s := newTestStore(t)
	_, err := s.GetIdentityByUsername("nobody")
	if err == nil {
		t.Error("expected error for missing identity")
	}
}

func TestListIdentities(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "alice")
	upsertTestIdentity(t, s, "bob")
	identities, err := s.ListIdentities()
	if err != nil {
		t.Fatalf("list identities: %v", err)
	}
	if len(identities) != 2 {
		t.Errorf("len = %d, want 2", len(identities))
	}
}

// --- Channels ---

func TestCreateChannel(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	chID, err := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if chID <= 0 {
		t.Errorf("expected positive id, got %d", chID)
	}
}

func TestGetChannelByID(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	ch, err := s.GetChannelByID(chID)
	if err != nil {
		t.Fatalf("get channel: %v", err)
	}
	if ch.Name != "general" {
		t.Errorf("name = %q, want general", ch.Name)
	}
	if !ch.Public {
		t.Error("expected public=true")
	}
	if ch.Type != "channel" {
		t.Errorf("type = %q, want channel", ch.Type)
	}
}

func TestGetChannelByName(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	s.CreateChannel("general", true, []string{aliceID}, "channel")

	ch, err := s.GetChannelByName("general")
	if err != nil {
		t.Fatalf("get channel: %v", err)
	}
	if ch.Name != "general" {
		t.Errorf("name = %q, want general", ch.Name)
	}
}

func TestGetChannelByNameNotFound(t *testing.T) {
	s := newTestStore(t)
	_, err := s.GetChannelByName("nonexistent")
	if err == nil {
		t.Error("expected error for missing channel")
	}
}

func TestListChannelsPublicVisibility(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	charlieID := upsertTestIdentity(t, s, "charlie")

	s.CreateChannel("public-ch", true, []string{aliceID, bobID}, "channel")

	// Charlie is not a member but should see public channels
	channels, err := s.ListChannelsForUser(charlieID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	if len(channels) != 1 {
		t.Fatalf("len = %d, want 1", len(channels))
	}
	if channels[0].Name != "public-ch" {
		t.Errorf("name = %q, want public-ch", channels[0].Name)
	}
	if channels[0].Member {
		t.Error("charlie should not be a member")
	}
}

func TestListChannelsPrivateNotVisible(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	charlieID := upsertTestIdentity(t, s, "charlie")

	s.CreateChannel("secret", false, []string{aliceID, bobID}, "channel")

	// Charlie should not see private channel
	channels, err := s.ListChannelsForUser(charlieID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	if len(channels) != 0 {
		t.Errorf("len = %d, want 0 (private channel should be hidden)", len(channels))
	}

	// Alice should see it
	channels, err = s.ListChannelsForUser(aliceID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	if len(channels) != 1 {
		t.Errorf("len = %d, want 1", len(channels))
	}
	if !channels[0].Member {
		t.Error("alice should be a member")
	}
}

func TestListAllChannelsWithMembership(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	s.CreateChannel("public-ch", true, []string{aliceID}, "channel")
	s.CreateChannel("secret", false, []string{aliceID}, "channel")

	channels, err := s.ListAllChannelsWithMembership(bobID)
	if err != nil {
		t.Fatalf("list all channels: %v", err)
	}
	if len(channels) != 2 {
		t.Fatalf("len = %d, want 2", len(channels))
	}
}

func TestAddChannelMember(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	charlieID := upsertTestIdentity(t, s, "charlie")

	chID, _ := s.CreateChannel("private", false, []string{aliceID, bobID}, "channel")

	if err := s.AddChannelMember(chID, charlieID); err != nil {
		t.Fatalf("add member: %v", err)
	}

	ok, err := s.IsChannelMember(chID, charlieID)
	if err != nil {
		t.Fatalf("is member: %v", err)
	}
	if !ok {
		t.Error("charlie should be a member")
	}
}

func TestIsChannelMember(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	chID, _ := s.CreateChannel("ch", false, []string{aliceID}, "channel")

	ok, _ := s.IsChannelMember(chID, aliceID)
	if !ok {
		t.Error("alice should be a member")
	}

	ok, _ = s.IsChannelMember(chID, bobID)
	if ok {
		t.Error("bob should not be a member")
	}
}

func TestChannelMemberUsernames(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	chID, _ := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")

	names, err := s.ChannelMemberUsernames(chID)
	if err != nil {
		t.Fatalf("channel member usernames: %v", err)
	}
	if len(names) != 2 {
		t.Fatalf("len = %d, want 2", len(names))
	}
	if names[0] != "alice" || names[1] != "bob" {
		t.Errorf("names = %v, want [alice bob]", names)
	}
}

func TestChannelMemberIdentities(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	_ = upsertTestIdentity(t, s, "charlie")

	chID, _ := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")

	members, err := s.ChannelMemberIdentities(chID)
	if err != nil {
		t.Fatalf("channel member identities: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("len = %d, want 2", len(members))
	}
	if members[0].ID != aliceID || members[0].Username != "alice" {
		t.Errorf("members[0] = %+v, want alice (%s)", members[0], aliceID)
	}
	if members[1].ID != bobID || members[1].Username != "bob" {
		t.Errorf("members[1] = %+v, want bob (%s)", members[1], bobID)
	}
}

// --- Messages ---

func TestSendMessage(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	msgID, _, err := s.SendMessage(chID, aliceID, "hello world", nil, nil, nil)
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if msgID <= 0 {
		t.Errorf("expected positive id, got %d", msgID)
	}
}

func TestGetMessages(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	for i := 0; i < 5; i++ {
		s.SendMessage(chID, aliceID, fmt.Sprintf("msg%d", i), nil, nil, nil)
	}

	msgs, err := s.GetMessages(chID, nil, nil, 50, nil)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	if len(msgs) != 5 {
		t.Fatalf("len = %d, want 5", len(msgs))
	}
	// Should be oldest first
	if msgs[0].Body != "msg0" || msgs[4].Body != "msg4" {
		t.Errorf("order wrong: first=%q last=%q", msgs[0].Body, msgs[4].Body)
	}
	// Verify From field is populated
	if msgs[0].From != "alice" {
		t.Errorf("from = %q, want alice", msgs[0].From)
	}
}

func TestGetMessagesBefore(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	var ids []int64
	for i := 0; i < 5; i++ {
		id, _, _ := s.SendMessage(chID, aliceID, fmt.Sprintf("msg%d", i), nil, nil, nil)
		ids = append(ids, id)
	}

	msgs, err := s.GetMessages(chID, &ids[3], nil, 50, nil)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("len = %d, want 3", len(msgs))
	}
	if msgs[2].Body != "msg2" {
		t.Errorf("last = %q, want msg2", msgs[2].Body)
	}
}

func TestGetMessagesAfter(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	var ids []int64
	for i := 0; i < 5; i++ {
		id, _, _ := s.SendMessage(chID, aliceID, fmt.Sprintf("msg%d", i), nil, nil, nil)
		ids = append(ids, id)
	}

	msgs, err := s.GetMessages(chID, nil, &ids[1], 50, nil)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("len = %d, want 3", len(msgs))
	}
	if msgs[0].Body != "msg2" {
		t.Errorf("first = %q, want msg2", msgs[0].Body)
	}
}

func TestGetMessagesLimit(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	for i := 0; i < 10; i++ {
		s.SendMessage(chID, aliceID, fmt.Sprintf("msg%d", i), nil, nil, nil)
	}

	msgs, err := s.GetMessages(chID, nil, nil, 3, nil)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("len = %d, want 3", len(msgs))
	}
	// With no cursor, limit returns the most recent N messages (oldest first)
	if msgs[0].Body != "msg7" {
		t.Errorf("first = %q, want msg7", msgs[0].Body)
	}
}

func TestUnreadMessagesFirstRead(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("dm", false, []string{aliceID, bobID}, "channel")

	s.SendMessage(chID, aliceID, "msg1", nil, nil, nil)
	s.SendMessage(chID, aliceID, "msg2", nil, nil, nil)

	msgs, err := s.GetUnreadMessages(bobID, nil, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("len = %d, want 2", len(msgs))
	}
	if msgs[0].Body != "msg1" {
		t.Errorf("msgs[0] = %q, want msg1", msgs[0].Body)
	}
}

func TestUnreadMessagesAdvancesCursor(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("dm", false, []string{aliceID, bobID}, "channel")

	s.SendMessage(chID, aliceID, "msg1", nil, nil, nil)
	s.GetUnreadMessages(bobID, nil, false, nil)

	// Second call should return nothing
	msgs, err := s.GetUnreadMessages(bobID, nil, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("len = %d, want 0 (cursor should have advanced)", len(msgs))
	}

	// New message should appear
	s.SendMessage(chID, aliceID, "msg2", nil, nil, nil)
	msgs, err = s.GetUnreadMessages(bobID, nil, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len = %d, want 1", len(msgs))
	}
	if msgs[0].Body != "msg2" {
		t.Errorf("body = %q, want msg2", msgs[0].Body)
	}
}

func TestUnreadMessagesFilterByChannel(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	ch1, _ := s.CreateChannel("ch1", false, []string{aliceID, bobID}, "channel")
	ch2, _ := s.CreateChannel("ch2", false, []string{aliceID, bobID}, "channel")

	s.SendMessage(ch1, aliceID, "in ch1", nil, nil, nil)
	s.SendMessage(ch2, aliceID, "in ch2", nil, nil, nil)

	msgs, err := s.GetUnreadMessages(bobID, &ch1, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len = %d, want 1", len(msgs))
	}
	if msgs[0].Body != "in ch1" {
		t.Errorf("body = %q, want 'in ch1'", msgs[0].Body)
	}

	// ch2 should still have unread
	msgs, err = s.GetUnreadMessages(bobID, &ch2, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len = %d, want 1", len(msgs))
	}
}

func TestUnreadExcludesOwnMessages(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("dm", false, []string{aliceID, bobID}, "channel")

	s.SendMessage(chID, aliceID, "from alice", nil, nil, nil)
	s.SendMessage(chID, bobID, "from bob", nil, nil, nil)
	s.SendMessage(chID, aliceID, "from alice again", nil, nil, nil)

	msgs, err := s.GetUnreadMessages(bobID, nil, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("len = %d, want 2", len(msgs))
	}
	if msgs[0].Body != "from alice" || msgs[1].Body != "from alice again" {
		t.Errorf("got %q and %q, want alice's messages only", msgs[0].Body, msgs[1].Body)
	}

	// Cursor should have advanced past all 3 messages (including bob's own).
	s.SendMessage(chID, aliceID, "new from alice", nil, nil, nil)
	s.SendMessage(chID, bobID, "new from bob", nil, nil, nil)

	msgs, err = s.GetUnreadMessages(bobID, nil, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len = %d, want 1", len(msgs))
	}
	if msgs[0].Body != "new from alice" {
		t.Errorf("body = %q, want 'new from alice'", msgs[0].Body)
	}
}

// --- Threads ---

func TestSendMessageWithThread(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	parentID, _, _ := s.SendMessage(chID, aliceID, "parent message", nil, nil, nil)
	replyID, _, err := s.SendMessage(chID, aliceID, "reply message", &parentID, nil, nil)
	if err != nil {
		t.Fatalf("send reply: %v", err)
	}
	if replyID <= 0 {
		t.Errorf("expected positive reply id, got %d", replyID)
	}
}

func TestSendMessageRejectNestedReply(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	parentID, _, _ := s.SendMessage(chID, aliceID, "parent", nil, nil, nil)
	replyID, _, _ := s.SendMessage(chID, aliceID, "reply", &parentID, nil, nil)
	_, _, err := s.SendMessage(chID, aliceID, "nested reply", &replyID, nil, nil)
	if err == nil {
		t.Error("expected error for nested reply")
	}
}

func TestSendMessageRejectCrossChannelThread(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	ch1, _ := s.CreateChannel("ch1", true, []string{aliceID}, "channel")
	ch2, _ := s.CreateChannel("ch2", true, []string{aliceID}, "channel")

	parentID, _, _ := s.SendMessage(ch1, aliceID, "parent in ch1", nil, nil, nil)
	_, _, err := s.SendMessage(ch2, aliceID, "reply in ch2", &parentID, nil, nil)
	if err == nil {
		t.Error("expected error for cross-channel thread")
	}
}

func TestGetMessagesThreadFilter(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	chID, _ := s.CreateChannel("general", true, []string{aliceID}, "channel")

	parentID, _, _ := s.SendMessage(chID, aliceID, "parent", nil, nil, nil)
	s.SendMessage(chID, aliceID, "reply1", &parentID, nil, nil)
	s.SendMessage(chID, aliceID, "reply2", &parentID, nil, nil)
	s.SendMessage(chID, aliceID, "unrelated", nil, nil, nil)

	msgs, err := s.GetMessages(chID, nil, nil, 50, &parentID)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 thread replies, got %d", len(msgs))
	}
	if msgs[0].Body != "reply1" || msgs[1].Body != "reply2" {
		t.Errorf("got %q and %q, want reply1 and reply2", msgs[0].Body, msgs[1].Body)
	}
}

// --- Mentions ---

func TestSendMessageWithMentions(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")

	_, _, err := s.SendMessage(chID, aliceID, "hey @bob", nil, []string{bobID}, nil)
	if err != nil {
		t.Fatalf("send message with mention: %v", err)
	}

	msgs, _ := s.GetMessages(chID, nil, nil, 50, nil)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if len(msgs[0].Mentions) != 1 || msgs[0].Mentions[0] != "bob" {
		t.Errorf("mentions = %v, want [bob]", msgs[0].Mentions)
	}
}

func TestUnreadMessagesMentionsOnly(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("dm", false, []string{aliceID, bobID}, "channel")

	s.SendMessage(chID, aliceID, "no mention", nil, nil, nil)
	s.SendMessage(chID, aliceID, "hey @bob", nil, []string{bobID}, nil)

	msgs, err := s.GetUnreadMessages(bobID, nil, true, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 mention, got %d", len(msgs))
	}
	if msgs[0].Body != "hey @bob" {
		t.Errorf("body = %q, want 'hey @bob'", msgs[0].Body)
	}
}

func TestUnreadMessagesThreadFilter(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("dm", false, []string{aliceID, bobID}, "channel")

	parentID, _, _ := s.SendMessage(chID, aliceID, "parent", nil, nil, nil)
	s.SendMessage(chID, aliceID, "reply", &parentID, nil, nil)
	s.SendMessage(chID, aliceID, "top-level", nil, nil, nil)

	// Read all first to advance cursor
	s.GetUnreadMessages(bobID, nil, false, nil)

	// Now send new messages
	s.SendMessage(chID, aliceID, "new reply", &parentID, nil, nil)
	s.SendMessage(chID, aliceID, "new top-level", nil, nil, nil)

	// Filter by thread -- should not advance cursor
	msgs, err := s.GetUnreadMessages(bobID, nil, false, &parentID)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 thread reply, got %d", len(msgs))
	}
	if msgs[0].Body != "new reply" {
		t.Errorf("body = %q, want 'new reply'", msgs[0].Body)
	}
}

// --- Unread Counts ---

func TestUnreadCountsIncludesType(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")
	s.OpenDM(aliceID, bobID, "bob")

	ch, _ := s.GetChannelByName("general")
	dm, _ := s.GetChannelByName("dm-alice-bob")

	s.SendMessage(ch.ID, aliceID, "hello channel", nil, nil, nil)
	s.SendMessage(dm.ID, aliceID, "hello dm", nil, nil, nil)

	counts, err := s.GetUnreadCounts(bobID)
	if err != nil {
		t.Fatalf("get unread counts: %v", err)
	}
	if len(counts) != 2 {
		t.Fatalf("expected 2 counts, got %d", len(counts))
	}

	typeMap := make(map[string]string)
	channelIDMap := make(map[string]int64)
	for _, c := range counts {
		typeMap[c.Channel] = c.Type
		channelIDMap[c.Channel] = c.ChannelID
	}
	if typeMap["general"] != "channel" {
		t.Errorf("general type = %q, want channel", typeMap["general"])
	}
	if typeMap["dm-alice-bob"] != "dm" {
		t.Errorf("dm type = %q, want dm", typeMap["dm-alice-bob"])
	}
	// Verify ChannelID is populated
	if channelIDMap["general"] != ch.ID {
		t.Errorf("general channel id = %d, want %d", channelIDMap["general"], ch.ID)
	}
	if channelIDMap["dm-alice-bob"] != dm.ID {
		t.Errorf("dm channel id = %d, want %d", channelIDMap["dm-alice-bob"], dm.ID)
	}
}

// --- Mark Read ---

func TestMarkRead(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")

	msg1, _, _ := s.SendMessage(chID, aliceID, "msg1", nil, nil, nil)
	s.SendMessage(chID, aliceID, "msg2", nil, nil, nil)

	// Mark read up to msg1
	if err := s.MarkRead(bobID, chID, &msg1); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	// Should only see msg2 as unread
	msgs, err := s.GetUnreadMessages(bobID, &chID, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len = %d, want 1", len(msgs))
	}
	if msgs[0].Body != "msg2" {
		t.Errorf("body = %q, want msg2", msgs[0].Body)
	}
}

func TestMarkReadLatest(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")

	s.SendMessage(chID, aliceID, "msg1", nil, nil, nil)
	s.SendMessage(chID, aliceID, "msg2", nil, nil, nil)

	// Mark read to latest (nil messageID)
	if err := s.MarkRead(bobID, chID, nil); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	// Should have no unreads
	msgs, err := s.GetUnreadMessages(bobID, &chID, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("len = %d, want 0", len(msgs))
	}
}

func TestMarkReadForwardOnly(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, _ := s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")

	msg1, _, _ := s.SendMessage(chID, aliceID, "msg1", nil, nil, nil)
	msg2, _, _ := s.SendMessage(chID, aliceID, "msg2", nil, nil, nil)
	s.SendMessage(chID, aliceID, "msg3", nil, nil, nil)

	// Mark read to msg2
	s.MarkRead(bobID, chID, &msg2)

	// Try to move cursor backwards to msg1 -- should be a no-op
	s.MarkRead(bobID, chID, &msg1)

	// Should still only see msg3 as unread (cursor at msg2, not msg1)
	msgs, err := s.GetUnreadMessages(bobID, &chID, false, nil)
	if err != nil {
		t.Fatalf("get unread: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("len = %d, want 1", len(msgs))
	}
	if msgs[0].Body != "msg3" {
		t.Errorf("body = %q, want msg3", msgs[0].Body)
	}
}

// --- Settings ---

func TestSetAndGetSetting(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetSetting("test_key", "true"); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	val, err := s.GetSetting("test_key")
	if err != nil {
		t.Fatalf("get setting: %v", err)
	}
	if val != "true" {
		t.Errorf("value = %q, want true", val)
	}
}

func TestSetSettingUpsert(t *testing.T) {
	s := newTestStore(t)
	s.SetSetting("key", "v1")
	s.SetSetting("key", "v2")
	val, _ := s.GetSetting("key")
	if val != "v2" {
		t.Errorf("value = %q, want v2", val)
	}
}

func TestGetSettingNotFound(t *testing.T) {
	s := newTestStore(t)
	_, err := s.GetSetting("nonexistent")
	require.ErrorIs(t, err, domain.ErrSettingNotFound)
}

func TestReplaceDefaultChannelsRecordsMigration(t *testing.T) {
	s := newTestStore(t)
	id, err := s.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	require.ErrorIs(t, s.ReplaceDefaultChannels(map[int64]string{id: domain.NotifyAll, id + 1000: domain.NotifyAll}), domain.ErrChannelNotFound)
	ch, err := s.GetChannelByID(id)
	require.NoError(t, err)
	require.Empty(t, ch.DefaultLevel)
	_, err = s.GetSetting(domain.SettingDefaultChannelsMigrated)
	require.ErrorIs(t, err, domain.ErrSettingNotFound)

	require.NoError(t, s.ReplaceDefaultChannels(map[int64]string{id: domain.NotifyAll}))
	done, err := s.GetSetting(domain.SettingDefaultChannelsMigrated)
	require.NoError(t, err)
	require.Equal(t, "true", done)
}

func TestListSettings(t *testing.T) {
	s := newTestStore(t)
	s.SetSetting("a", "1")
	s.SetSetting("b", "2")
	settings, err := s.ListSettings()
	if err != nil {
		t.Fatalf("list settings: %v", err)
	}
	if len(settings) != 2 {
		t.Fatalf("len = %d, want 2", len(settings))
	}
	if settings["a"] != "1" || settings["b"] != "2" {
		t.Errorf("settings = %v, want {a:1, b:2}", settings)
	}
}

// --- DMs ---

func TestOpenDMCreatesAndFinds(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	// First call creates
	name, created, err := s.OpenDM(aliceID, bobID, "bob")
	if err != nil {
		t.Fatalf("open dm: %v", err)
	}
	if !created {
		t.Error("expected created=true on first call")
	}
	if name != "dm-alice-bob" {
		t.Errorf("name = %q, want dm-alice-bob", name)
	}

	// Second call finds existing
	name2, created2, err := s.OpenDM(bobID, aliceID, "alice")
	if err != nil {
		t.Fatalf("open dm again: %v", err)
	}
	if created2 {
		t.Error("expected created=false on second call")
	}
	if name2 != name {
		t.Errorf("name = %q, want %q", name2, name)
	}
}

func TestListDMsForUser(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	charlieID := upsertTestIdentity(t, s, "charlie")

	s.OpenDM(aliceID, bobID, "bob")
	s.OpenDM(aliceID, charlieID, "charlie")

	dms, err := s.ListDMsForUser(aliceID)
	if err != nil {
		t.Fatalf("list dms: %v", err)
	}
	if len(dms) != 2 {
		t.Fatalf("expected 2 dms, got %d", len(dms))
	}
	// Ordered by participant username
	if dms[0].OtherUsername != "bob" || dms[1].OtherUsername != "charlie" {
		t.Errorf("participants = [%s, %s], want [bob, charlie]", dms[0].OtherUsername, dms[1].OtherUsername)
	}
	// Verify ChannelID is populated
	if dms[0].ChannelID <= 0 {
		t.Errorf("expected positive channel id, got %d", dms[0].ChannelID)
	}

	// Bob should only see one DM
	bobDMs, err := s.ListDMsForUser(bobID)
	if err != nil {
		t.Fatalf("list bob dms: %v", err)
	}
	if len(bobDMs) != 1 {
		t.Fatalf("expected 1 dm for bob, got %d", len(bobDMs))
	}
	if bobDMs[0].OtherUsername != "alice" {
		t.Errorf("participant = %q, want alice", bobDMs[0].OtherUsername)
	}
}

func TestListAllDMs(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	charlieID := upsertTestIdentity(t, s, "charlie")

	s.OpenDM(aliceID, bobID, "bob")
	s.OpenDM(aliceID, charlieID, "charlie")

	dms, err := s.ListAllDMs()
	if err != nil {
		t.Fatalf("list all dms: %v", err)
	}
	if len(dms) != 2 {
		t.Fatalf("expected 2 dms, got %d", len(dms))
	}

	// Verify User1/User2 fields
	for _, dm := range dms {
		if dm.User1Username == "" || dm.User2Username == "" {
			t.Errorf("expected both usernames filled, got %q and %q", dm.User1Username, dm.User2Username)
		}
		if dm.ChannelID <= 0 {
			t.Errorf("expected positive channel id, got %d", dm.ChannelID)
		}
	}
}

func TestChannelListExcludesDMs(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	s.CreateChannel("general", true, []string{aliceID, bobID}, "channel")
	s.OpenDM(aliceID, bobID, "bob")

	channels, err := s.ListChannelsForUser(aliceID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	for _, ch := range channels {
		if ch.Type == "dm" {
			t.Errorf("channel_list should not include DMs, got %q", ch.Name)
		}
	}
	if len(channels) != 1 {
		t.Errorf("expected 1 channel, got %d", len(channels))
	}
}

// --- Roles ---

func TestCreateAndListRoles(t *testing.T) {
	s := newTestStore(t)
	// Built-in roles are seeded by migrations
	roles, err := s.ListRoles()
	if err != nil {
		t.Fatalf("list roles: %v", err)
	}
	builtInCount := len(roles)

	if err := s.CreateRole("custom"); err != nil {
		t.Fatalf("create role: %v", err)
	}

	roles, err = s.ListRoles()
	if err != nil {
		t.Fatalf("list roles: %v", err)
	}
	if len(roles) != builtInCount+1 {
		t.Errorf("len = %d, want %d", len(roles), builtInCount+1)
	}
}

func TestDeleteRole(t *testing.T) {
	s := newTestStore(t)
	s.CreateRole("custom")

	if err := s.DeleteRole("custom"); err != nil {
		t.Fatalf("delete role: %v", err)
	}

	// Deleting built-in role should fail
	if err := s.DeleteRole("admin"); err == nil {
		t.Error("expected error for deleting built-in role")
	}
}

func TestGrantAndRevokePermission(t *testing.T) {
	s := newTestStore(t)
	s.CreateRole("custom")

	if err := s.GrantPermission("custom", "send_message"); err != nil {
		t.Fatalf("grant: %v", err)
	}

	perms, err := s.GetRolePermissions("custom")
	if err != nil {
		t.Fatalf("get perms: %v", err)
	}
	if len(perms) != 1 || perms[0] != "send_message" {
		t.Errorf("perms = %v, want [send_message]", perms)
	}

	if err := s.RevokePermission("custom", "send_message"); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	perms, err = s.GetRolePermissions("custom")
	if err != nil {
		t.Fatalf("get perms: %v", err)
	}
	if len(perms) != 0 {
		t.Errorf("perms = %v, want empty", perms)
	}
}

func TestGetUserPermissions(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "alice")

	perms, err := s.GetUserPermissions("alice")
	if err != nil {
		t.Fatalf("get user perms: %v", err)
	}
	// Default role is "user" which has seeded permissions
	if len(perms) == 0 {
		t.Error("expected user to have seeded permissions")
	}
}

func TestHasPermission(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "admin-seed") // first user auto-promoted to admin
	upsertTestIdentity(t, s, "alice")      // second user keeps "user" role

	has, err := s.HasPermission("alice", "send_message")
	if err != nil {
		t.Fatalf("has permission: %v", err)
	}
	if !has {
		t.Error("expected alice to have send_message")
	}

	has, err = s.HasPermission("alice", "manage_roles")
	if err != nil {
		t.Fatalf("has permission: %v", err)
	}
	if has {
		t.Error("expected alice (user role) not to have manage_roles")
	}
}

func TestSetUserRole(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "alice")

	if err := s.SetUserRole("alice", "admin"); err != nil {
		t.Fatalf("set role: %v", err)
	}

	has, _ := s.HasPermission("alice", "manage_roles")
	if !has {
		t.Error("expected alice (admin) to have manage_roles")
	}

	// Non-existent user
	if err := s.SetUserRole("nobody", "admin"); err == nil {
		t.Error("expected error for non-existent user")
	}
}

func TestSetUserType(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "bot1")

	if err := s.SetUserType("bot1", "agent"); err != nil {
		t.Fatalf("set type: %v", err)
	}

	i, _ := s.GetIdentityByUsername("bot1")
	if i.Type != "agent" {
		t.Errorf("type = %q, want agent", i.Type)
	}

	// Non-existent user
	if err := s.SetUserType("nobody", "agent"); err == nil {
		t.Error("expected error for non-existent user")
	}
}

func TestSuperAdminRoleProtection(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "owner")
	upsertTestIdentity(t, s, "infra")

	require.NoError(t, s.SetUserRole("owner", domain.RoleSuperAdmin))
	require.NoError(t, s.SetUserRole("infra", domain.RoleAdmin))

	count, err := s.CountIdentitiesByRole(domain.RoleSuperAdmin)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	require.Error(t, s.DeleteRole(domain.RoleSuperAdmin))
	require.Error(t, s.RevokePermission(domain.RoleSuperAdmin, "manage_roles"))

	has, err := s.HasPermission("owner", "manage_roles")
	require.NoError(t, err)
	require.True(t, has)

	perms, err := s.GetUserPermissions("owner")
	require.NoError(t, err)
	require.Contains(t, perms, "manage_roles")
	require.Contains(t, perms, "send_message")
}

// --- Mention Groups ---

func TestCreateMentionGroup(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")

	id, err := s.CreateMentionGroup("backend-team", aliceID)
	require.NoError(t, err)
	require.Greater(t, id, int64(0))

	// Duplicate slug should fail.
	_, err = s.CreateMentionGroup("backend-team", aliceID)
	require.Error(t, err)
}

func TestGetMentionGroup(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	id, _ := s.CreateMentionGroup("backend-team", aliceID)
	require.NoError(t, s.AddMentionGroupMember(id, aliceID))
	require.NoError(t, s.AddMentionGroupMember(id, bobID))

	g, err := s.GetMentionGroup("backend-team")
	require.NoError(t, err)
	require.Equal(t, "backend-team", g.Slug)
	require.Equal(t, "alice", g.CreatedBy)
	require.ElementsMatch(t, []string{"alice", "bob"}, g.Members)
}

func TestListMentionGroups(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")

	s.CreateMentionGroup("team-a", aliceID)
	s.CreateMentionGroup("team-b", aliceID)

	groups, err := s.ListMentionGroups()
	require.NoError(t, err)
	require.Len(t, groups, 2)
}

func TestDeleteMentionGroup(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")

	id, _ := s.CreateMentionGroup("temp-team", aliceID)
	require.NoError(t, s.DeleteMentionGroup(id))

	_, err := s.GetMentionGroup("temp-team")
	require.Error(t, err)
}

func TestMentionGroupMembers(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	id, _ := s.CreateMentionGroup("team", aliceID)
	require.NoError(t, s.AddMentionGroupMember(id, aliceID))
	require.NoError(t, s.AddMentionGroupMember(id, bobID))

	members, err := s.GetMentionGroupMembers(id)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"alice", "bob"}, members)

	// Remove bob.
	require.NoError(t, s.RemoveMentionGroupMember(id, bobID))
	members, err = s.GetMentionGroupMembers(id)
	require.NoError(t, err)
	require.Equal(t, []string{"alice"}, members)

	// Duplicate add is idempotent.
	require.NoError(t, s.AddMentionGroupMember(id, aliceID))
}

func TestExpandMentionGroups(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	id, _ := s.CreateMentionGroup("backend", aliceID)
	s.AddMentionGroupMember(id, aliceID)
	s.AddMentionGroupMember(id, bobID)

	result, err := s.ExpandMentionGroups([]string{"backend", "nonexistent"})
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.ElementsMatch(t, []string{aliceID, bobID}, result["backend"])
}

func TestGetMessagesSince(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobIdent, err := s.UpsertIdentity("auth-bob", "bob", "Bob", "agent", "agent")
	require.NoError(t, err)
	bobID := bobIdent.ID

	ch1, err := s.CreateChannel("ch-one", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)
	ch2, err := s.CreateChannel("ch-two", false, []string{bobID}, "channel") // alice is NOT a member
	require.NoError(t, err)

	m1, _, err := s.SendMessage(ch1, bobID, "msg 1", nil, nil, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(ch1, aliceID, "from alice self", nil, nil, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(ch2, bobID, "secret ch2", nil, nil, nil)
	require.NoError(t, err)
	m4, _, err := s.SendMessage(ch1, bobID, "hey @alice", nil, []string{aliceID}, nil)
	require.NoError(t, err)

	got, err := s.GetMessagesSince(aliceID, m1, 50)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, m4, got[0].ID)
	require.Equal(t, "ch-one", got[0].ChannelName)
	require.Equal(t, "channel", got[0].ChannelType)
	require.Equal(t, "bob", got[0].From)
	require.Equal(t, "agent", got[0].FromType)
	require.Equal(t, []string{"alice"}, got[0].Mentions)
}

func TestSessionLifecycle(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	expires := time.Now().UTC().Add(24 * time.Hour)

	require.NoError(t, s.CreateSession(domain.Session{TokenHash: "hash-1", IdentityID: aliceID, AuthMethod: "oidc", Issuer: "https://id.example", OIDCIssuer: "https://id.example/", OIDCSubject: "raw-sub", Person: true, Groups: []string{"admin", "human"}, ExpiresAt: expires}))
	sess, err := s.GetSession("hash-1")
	require.NoError(t, err)
	require.Equal(t, aliceID, sess.IdentityID)
	require.Equal(t, "oidc", sess.AuthMethod)
	require.True(t, sess.Person)
	require.Equal(t, "https://id.example", sess.Issuer)
	require.Equal(t, "https://id.example/", sess.OIDCIssuer)
	require.Equal(t, "raw-sub", sess.OIDCSubject)
	require.Equal(t, []string{"admin", "human"}, sess.Groups)
	require.Nil(t, sess.RevokedAt)

	_, err = s.GetSession("missing")
	require.ErrorIs(t, err, domain.ErrSessionNotFound)

	require.NoError(t, s.RevokeSession("hash-1"))
	sess, err = s.GetSession("hash-1")
	require.NoError(t, err)
	require.NotNil(t, sess.RevokedAt)

	// Revoke all for identity
	require.NoError(t, s.CreateSession(domain.Session{TokenHash: "hash-2", IdentityID: aliceID, AuthMethod: "oidc", ExpiresAt: expires}))
	require.NoError(t, s.RevokeSessionsForIdentity(aliceID))
	sess2, err := s.GetSession("hash-2")
	require.NoError(t, err)
	require.NotNil(t, sess2.RevokedAt)
	require.False(t, sess2.Person)

	// Prune expired sessions
	require.NoError(t, s.CreateSession(domain.Session{TokenHash: "hash-expired", IdentityID: aliceID, AuthMethod: "oidc", ExpiresAt: time.Now().UTC().Add(-1 * time.Hour)}))
	require.NoError(t, s.PruneExpiredSessions(time.Now().UTC()))
	_, err = s.GetSession("hash-expired")
	require.ErrorIs(t, err, domain.ErrSessionNotFound)
}

func TestChannelNotifyLevelsAndWatches(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	chAll, err := s.CreateChannel("chan-all", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)
	chMentions, err := s.CreateChannel("chan-mentions", true, []string{bobID}, "channel")
	require.NoError(t, err)
	chNone, err := s.CreateChannel("chan-none", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)
	dmName, _, err := s.OpenDM(aliceID, bobID, "bob")
	require.NoError(t, err)
	dmCh, err := s.GetChannelByName(dmName)
	require.NoError(t, err)

	require.Error(t, s.SetChannelNotifyLevel(chAll, aliceID, "loud"))

	isMem, lvl, err := s.GetChannelNotifyLevel(chAll, aliceID)
	require.NoError(t, err)
	require.True(t, isMem)
	require.Equal(t, domain.NotifyMentions, lvl)
	require.NoError(t, s.SetChannelNotifyLevel(chAll, aliceID, domain.NotifyAll))

	isMem, lvl, err = s.GetChannelNotifyLevel(chMentions, aliceID)
	require.NoError(t, err)
	require.False(t, isMem)
	require.Equal(t, "", lvl)

	require.NoError(t, s.SetChannelNotifyLevel(chMentions, aliceID, domain.NotifyMentions))
	isMem, lvl, err = s.GetChannelNotifyLevel(chMentions, aliceID)
	require.NoError(t, err)
	require.True(t, isMem)
	require.Equal(t, domain.NotifyMentions, lvl)

	require.NoError(t, s.SetChannelNotifyLevel(chNone, aliceID, domain.NotifyNone))

	watches, err := s.ListChannelWatches(aliceID)
	require.NoError(t, err)
	require.Len(t, watches, 3)
	require.Equal(t, "chan-all", watches[0].Channel)
	require.Equal(t, domain.NotifyAll, watches[0].NotifyLevel)
	require.Equal(t, "chan-mentions", watches[1].Channel)
	require.Equal(t, domain.NotifyMentions, watches[1].NotifyLevel)
	require.Equal(t, "chan-none", watches[2].Channel)
	require.Equal(t, domain.NotifyNone, watches[2].NotifyLevel)

	allChs, err := s.ListAllChannelsWithMembership(aliceID)
	require.NoError(t, err)
	levelByCh := map[string]string{}
	for _, c := range allChs {
		levelByCh[c.Name] = c.NotifyLevel
	}
	require.Equal(t, domain.NotifyAll, levelByCh["chan-all"])
	require.Equal(t, domain.NotifyMentions, levelByCh["chan-mentions"])
	require.Equal(t, domain.NotifyNone, levelByCh["chan-none"])

	_, _, err = s.SendMessage(chAll, bobID, "msg all", nil, nil, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(chMentions, bobID, "noise", nil, nil, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(chMentions, bobID, "ping @alice", nil, []string{aliceID}, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(chNone, bobID, "muted @alice", nil, []string{aliceID}, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(dmCh.ID, bobID, "hi alice", nil, nil, nil)
	require.NoError(t, err)

	got, err := s.GetMessagesSince(aliceID, 0, 50)
	require.NoError(t, err)
	var bodies []string
	for _, m := range got {
		bodies = append(bodies, m.ChannelName+":"+m.Body)
	}
	require.Equal(t, []string{
		"chan-all:msg all",
		"chan-mentions:ping @alice",
		dmName + ":hi alice",
	}, bodies)
}

func TestChannelUUIDsAndRename(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	require.NoError(t, s.SetUserRole("alice", "admin"))
	bobID := upsertTestIdentity(t, s, "bob")

	chID, err := s.CreateChannel("agent-sharkfin", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)
	ch, err := s.GetChannelByID(chID)
	require.NoError(t, err)
	_, err = uuid.Parse(ch.UUID)
	require.NoError(t, err)

	otherID, err := s.CreateChannel("other-chan", true, nil, "channel")
	require.NoError(t, err)
	otherCh, err := s.GetChannelByID(otherID)
	require.NoError(t, err)
	require.NotEqual(t, ch.UUID, otherCh.UUID)

	byRef, err := s.GetChannelByRef(ch.UUID)
	require.NoError(t, err)
	require.Equal(t, ch.ID, byRef.ID)

	_, _, err = s.SendMessage(ch.ID, bobID, "history survives", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, s.SetChannelNotifyLevel(ch.ID, bobID, domain.NotifyMentions))
	require.NoError(t, s.SetSetting(domain.SettingAutoJoinChannels, "agent-sharkfin:all,other-chan:mentions"))

	require.NoError(t, s.RenameChannel(ch.ID, "sharkfin"))

	_, err = s.GetChannelByName("agent-sharkfin")
	require.ErrorIs(t, err, domain.ErrChannelNotFound)

	renamed, err := s.GetChannelByUUID(ch.UUID)
	require.NoError(t, err)
	require.Equal(t, ch.ID, renamed.ID)
	require.Equal(t, "sharkfin", renamed.Name)

	msgs, err := s.GetMessages(ch.ID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, "history survives", msgs[0].Body)

	isMem, lvl, err := s.GetChannelNotifyLevel(ch.ID, bobID)
	require.NoError(t, err)
	require.True(t, isMem)
	require.Equal(t, domain.NotifyMentions, lvl)

	autoJoin, err := s.GetSetting(domain.SettingAutoJoinChannels)
	require.NoError(t, err)
	require.Equal(t, "sharkfin:all,other-chan:mentions", autoJoin)

	require.ErrorIs(t, s.RenameChannel(ch.ID, "other-chan"), domain.ErrChannelExists)

	dmName, _, err := s.OpenDM(aliceID, bobID, "bob")
	require.NoError(t, err)
	dmCh, err := s.GetChannelByName(dmName)
	require.NoError(t, err)
	_, err = uuid.Parse(dmCh.UUID)
	require.NoError(t, err)
	require.ErrorIs(t, s.RenameChannel(dmCh.ID, "not-dm"), domain.ErrCannotRenameDM)

	hasAdmin, err := s.HasPermission("alice", "rename_channel")
	require.NoError(t, err)
	require.True(t, hasAdmin)
	hasBob, err := s.HasPermission("bob", "rename_channel")
	require.NoError(t, err)
	require.False(t, hasBob)
}

func TestReadCursorsUpdatedAtAndLatestMessage(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	chID, err := s.CreateChannel("read-test", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)

	latest, err := s.GetLatestMessageID(chID)
	require.NoError(t, err)
	require.Equal(t, int64(0), latest)

	rc, err := s.GetReadCursor(bobID, chID)
	require.NoError(t, err)
	require.Nil(t, rc)

	m1, _, err := s.SendMessage(chID, aliceID, "one", nil, nil, nil)
	require.NoError(t, err)
	m2, _, err := s.SendMessage(chID, aliceID, "two", nil, nil, nil)
	require.NoError(t, err)

	latest, err = s.GetLatestMessageID(chID)
	require.NoError(t, err)
	require.Equal(t, m2, latest)

	require.NoError(t, s.MarkRead(bobID, chID, &m1))
	rc1, err := s.GetReadCursor(bobID, chID)
	require.NoError(t, err)
	require.NotNil(t, rc1)
	require.Equal(t, m1, rc1.LastReadMessageID)
	require.Equal(t, "bob", rc1.Username)
	require.False(t, rc1.UpdatedAt.IsZero())

	require.NoError(t, s.MarkRead(bobID, chID, &m1))
	rcSame, err := s.GetReadCursor(bobID, chID)
	require.NoError(t, err)
	require.Equal(t, rc1.LastReadMessageID, rcSame.LastReadMessageID)
	require.True(t, rc1.UpdatedAt.Equal(rcSame.UpdatedAt))

	require.NoError(t, s.MarkRead(bobID, chID, &m2))
	all, err := s.GetChannelReadCursors(chID)
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, m2, all[0].LastReadMessageID)
}

func TestPublicNonMemberMentionUnreadAndSince(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	require.NoError(t, s.SetUserRole("alice", "user")) // the first one becomes an admin
	bobID := upsertTestIdentity(t, s, "bob")

	pubID, err := s.CreateChannel("unjoined-pub", true, []string{bobID}, "channel")
	require.NoError(t, err)
	privID, err := s.CreateChannel("unjoined-priv", false, []string{bobID}, "channel")
	require.NoError(t, err)

	_, _, err = s.SendMessage(pubID, bobID, "chatter", nil, nil, nil)
	require.NoError(t, err)
	mentionID, _, err := s.SendMessage(pubID, bobID, "hey @alice", nil, []string{aliceID}, nil)
	require.NoError(t, err)
	_, _, err = s.SendMessage(privID, bobID, "secret @alice", nil, []string{aliceID}, nil)
	require.NoError(t, err)

	counts, err := s.GetUnreadCounts(aliceID)
	require.NoError(t, err)
	require.Len(t, counts, 1)
	require.Equal(t, "unjoined-pub", counts[0].Channel)
	require.Equal(t, 1, counts[0].UnreadCount)
	require.Equal(t, 1, counts[0].MentionCount)

	since, err := s.GetMessagesSince(aliceID, 0, 50)
	require.NoError(t, err)
	require.Len(t, since, 1)
	require.Equal(t, mentionID, since[0].ID)
	require.True(t, since[0].Mentioned)

	require.NoError(t, s.MarkRead(aliceID, pubID, &mentionID))
	counts, err = s.GetUnreadCounts(aliceID)
	require.NoError(t, err)
	require.Empty(t, counts)
}

func TestPolicyRevisions(t *testing.T) {
	s := newTestStore(t)

	latest, err := s.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.Nil(t, latest)

	r1, err := s.SavePolicyRevision(`{"channels":[]}`, "owner", "initial")
	require.NoError(t, err)
	require.Greater(t, r1.Version, int64(0))
	require.Equal(t, "owner", r1.UpdatedBy)

	r2, err := s.SavePolicyRevision(`{"groups":{"human":["alice"]}}`, "infra", "add human")
	require.NoError(t, err)
	require.Greater(t, r2.Version, r1.Version)

	latest, err = s.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.NotNil(t, latest)
	require.Equal(t, r2.Version, latest.Version)

	revs, err := s.ListPolicyRevisions(10)
	require.NoError(t, err)
	require.Len(t, revs, 2)
	require.Equal(t, r2.Version, revs[0].Version)
	require.Equal(t, r1.Version, revs[1].Version)
}

func TestMessageReactions(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")

	chID, err := s.CreateChannel("react-test", true, []string{aliceID, bobID}, "channel")
	require.NoError(t, err)

	msgID, _, err := s.SendMessage(chID, aliceID, "hello reactions", nil, nil, nil)
	require.NoError(t, err)

	_, err = s.GetMessageByID(999999)
	require.ErrorIs(t, err, domain.ErrMessageNotFound)

	added, err := s.AddReaction(msgID, aliceID, "👍")
	require.NoError(t, err)
	require.True(t, added)
	added, err = s.AddReaction(msgID, aliceID, "👍")
	require.NoError(t, err)
	require.False(t, added)

	added, err = s.AddReaction(msgID, bobID, "👍")
	require.NoError(t, err)
	require.True(t, added)
	time.Sleep(2 * time.Millisecond)
	added, err = s.AddReaction(msgID, bobID, "🎉")
	require.NoError(t, err)
	require.True(t, added)

	groups, err := s.ListReactions(msgID)
	require.NoError(t, err)
	require.Len(t, groups, 2)
	byEmoji := make(map[string]domain.ReactionGroup, len(groups))
	for _, g := range groups {
		byEmoji[g.Emoji] = g
	}
	require.Equal(t, 2, byEmoji["👍"].Count)
	require.Equal(t, []string{"alice", "bob"}, byEmoji["👍"].Users)
	require.Equal(t, 1, byEmoji["🎉"].Count)
	require.Equal(t, []string{"bob"}, byEmoji["🎉"].Users)

	gotMsg, err := s.GetMessageByID(msgID)
	require.NoError(t, err)
	require.Len(t, gotMsg.Reactions, 2)

	msgs, err := s.GetMessages(chID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, groups, msgs[0].Reactions)

	removed, err := s.RemoveReaction(msgID, aliceID, "👍")
	require.NoError(t, err)
	require.True(t, removed)
	removed, err = s.RemoveReaction(msgID, aliceID, "👍")
	require.NoError(t, err)
	require.False(t, removed)

	groups, err = s.ListReactions(msgID)
	require.NoError(t, err)
	require.Len(t, groups, 2)
	byEmoji = make(map[string]domain.ReactionGroup, len(groups))
	for _, g := range groups {
		byEmoji[g.Emoji] = g
	}
	require.Equal(t, 1, byEmoji["👍"].Count)
	require.Equal(t, []string{"bob"}, byEmoji["👍"].Users)

	require.NoError(t, s.WipeAll())
	groups, err = s.ListReactions(msgID)
	require.NoError(t, err)
	require.Empty(t, groups)
}

// --- Compile-time check ---

func TestStoreImplementsDomainStore(t *testing.T) {
	// This test validates the compile-time check at the top of store.go.
	var _ domain.Store = (*Store)(nil)
}

func TestClaimAndReleaseHandle(t *testing.T) {
	s := newTestStore(t)
	claudeID := upsertTestIdentity(t, s, "agent-x-claude")
	agyID := upsertTestIdentity(t, s, "agent-x-antigravity")

	// First claim creates an exclusive handle.
	prev, changed, err := s.ClaimHandle("x", claudeID)
	require.NoError(t, err)
	require.True(t, changed)
	require.Empty(t, prev)
	g, err := s.GetMentionGroup("x")
	require.NoError(t, err)
	require.Equal(t, domain.MentionGroupModeExclusive, g.Mode)
	require.Equal(t, []string{"agent-x-claude"}, g.Members)

	// Re-claim is a no-op.
	prev, changed, err = s.ClaimHandle("x", claudeID)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, "agent-x-claude", prev)

	// Handoff replaces the single holder.
	prev, changed, err = s.ClaimHandle("x", agyID)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "agent-x-claude", prev)
	expanded, err := s.ExpandMentionGroups([]string{"x"})
	require.NoError(t, err)
	require.Equal(t, []string{agyID}, expanded["x"])

	// Release clears it; releasing again reports no previous holder.
	prev, err = s.ReleaseHandle("x")
	require.NoError(t, err)
	require.Equal(t, "agent-x-antigravity", prev)
	prev, err = s.ReleaseHandle("x")
	require.NoError(t, err)
	require.Empty(t, prev)
	g, err = s.GetMentionGroup("x")
	require.NoError(t, err)
	require.Empty(t, g.Members)

	// Re-claim after release reports the last holder as previous.
	prev, changed, err = s.ClaimHandle("x", agyID)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "agent-x-antigravity", prev)
	_, err = s.ReleaseHandle("x")
	require.NoError(t, err)

	// Broadcast groups are not claimable; unknown handles cannot be released.
	_, err = s.CreateMentionGroup("team", claudeID)
	require.NoError(t, err)
	g, err = s.GetMentionGroup("team")
	require.NoError(t, err)
	require.Equal(t, domain.MentionGroupModeBroadcast, g.Mode)
	_, _, err = s.ClaimHandle("team", claudeID)
	require.ErrorIs(t, err, domain.ErrMentionGroupNotExclusive)
	_, err = s.ReleaseHandle("team")
	require.ErrorIs(t, err, domain.ErrMentionGroupNotExclusive)
	_, err = s.ReleaseHandle("missing")
	require.Error(t, err)
}

// Racing first claims of a brand-new slug must serialize, not fail on the
// unique constraint.
func TestClaimHandleConcurrentFirstClaim(t *testing.T) {
	s := newTestStore(t)
	const n = 8
	ids := make([]string, n)
	for i := range ids {
		ids[i] = upsertTestIdentity(t, s, fmt.Sprintf("racer-%d", i))
	}

	for round := range 5 {
		slug := fmt.Sprintf("race-%d", round)
		start := make(chan struct{})
		errs := make(chan error, n)
		for _, id := range ids {
			go func() {
				<-start
				_, _, err := s.ClaimHandle(slug, id)
				errs <- err
			}()
		}
		close(start)
		for range ids {
			require.NoError(t, <-errs)
		}
		g, err := s.GetMentionGroup(slug)
		require.NoError(t, err)
		require.Len(t, g.Members, 1)
	}
}

func TestTemporaryChannelWatches(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	bobID := upsertTestIdentity(t, s, "bob")
	chID, err := s.CreateChannel("temp", true, []string{bobID}, "channel")
	require.NoError(t, err)

	level := func() string {
		t.Helper()
		member, lvl, err := s.GetChannelNotifyLevel(chID, aliceID)
		require.NoError(t, err)
		require.True(t, member)
		return lvl
	}
	watch := func() domain.ChannelWatch {
		t.Helper()
		watches, err := s.ListChannelWatches(aliceID)
		require.NoError(t, err)
		require.Len(t, watches, 1)
		return watches[0]
	}
	future := time.Now().Add(time.Hour).Truncate(time.Second)
	past := time.Now().Add(-time.Second)
	_, _, err = s.SendMessage(chID, bobID, "noise", nil, nil, nil)
	require.NoError(t, err)
	replayed := func() int {
		t.Helper()
		msgs, err := s.GetMessagesSince(aliceID, 0, 10)
		require.NoError(t, err)
		return len(msgs)
	}

	require.Error(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyNone, future))

	// A temporary watch joins a non-member and falls back to mentions.
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyAll, future))
	require.Equal(t, domain.NotifyAll, level())
	require.NotNil(t, watch().ExpiresAt)
	require.True(t, future.Equal(*watch().ExpiresAt))
	require.Equal(t, 1, replayed())

	// Expiry applies to every read before any sweep has run.
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyAll, past))
	require.Equal(t, domain.NotifyMentions, level())
	require.Equal(t, domain.NotifyMentions, watch().NotifyLevel)
	require.Nil(t, watch().ExpiresAt)
	require.Zero(t, replayed())
	chs, err := s.ListAllChannelsWithMembership(aliceID)
	require.NoError(t, err)
	for _, c := range chs {
		if c.ID == chID {
			require.Equal(t, domain.NotifyMentions, c.NotifyLevel)
		}
	}

	n, err := s.ExpireChannelWatches(time.Now())
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Equal(t, domain.NotifyMentions, level())

	// A standing "all" watch survives a temporary one, including refreshes.
	require.NoError(t, s.SetChannelNotifyLevel(chID, aliceID, domain.NotifyAll))
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyMentions, future))
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyMentions, past))
	require.Equal(t, domain.NotifyAll, level())

	// Refreshing an expired but unswept watch keeps its revert level.
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyMentions, past))
	require.Equal(t, domain.NotifyAll, level())

	// A muted channel reverts to mentions so later @mentions still arrive.
	require.NoError(t, s.SetChannelNotifyLevel(chID, aliceID, domain.NotifyNone))
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyAll, past))
	require.Equal(t, domain.NotifyMentions, level())

	// A permanent set clears the expiry, so the sweep leaves it alone.
	require.NoError(t, s.SetTemporaryChannelNotifyLevel(chID, aliceID, domain.NotifyAll, past))
	require.NoError(t, s.SetChannelNotifyLevel(chID, aliceID, domain.NotifyAll))
	n, err = s.ExpireChannelWatches(time.Now().Add(24 * time.Hour))
	require.NoError(t, err)
	require.Zero(t, n)
	require.Equal(t, domain.NotifyAll, level())
}

func TestListHeldHandles(t *testing.T) {
	s := newTestStore(t)
	aID := upsertIdentity(t, s, "uuid-held-a", "held-a")
	bID := upsertIdentity(t, s, "uuid-held-b", "held-b")

	got, err := s.ListHeldHandles(aID)
	require.NoError(t, err)
	require.Empty(t, got)

	for _, slug := range []string{"zeta", "alpha"} {
		_, _, err = s.ClaimHandle(slug, aID)
		require.NoError(t, err)
	}
	_, err = s.CreateMentionGroup("team", aID)
	require.NoError(t, err)
	g, err := s.GetMentionGroup("team")
	require.NoError(t, err)
	require.NoError(t, s.AddMentionGroupMember(g.ID, aID))

	got, err = s.ListHeldHandles(aID)
	require.NoError(t, err)
	require.Equal(t, []string{"alpha", "zeta"}, got, "broadcast groups are not handles")

	_, _, err = s.ClaimHandle("alpha", bID)
	require.NoError(t, err)
	got, _ = s.ListHeldHandles(aID)
	require.Equal(t, []string{"zeta"}, got)
	got, _ = s.ListHeldHandles(bID)
	require.Equal(t, []string{"alpha"}, got)

	_, err = s.ReleaseHandle("zeta")
	require.NoError(t, err)
	got, _ = s.ListHeldHandles(aID)
	require.Empty(t, got)
}

func TestPostgresPolicyRevisionsSaveAt(t *testing.T) {
	s := newTestStore(t)
	r1, err := s.SavePolicyRevisionAt(domain.NewPolicyRevision{PolicyJSON: "{}", UpdatedBy: "owner", Note: "first"})
	require.NoError(t, err)
	_, err = s.SavePolicyRevisionAt(domain.NewPolicyRevision{PolicyJSON: "{}", UpdatedBy: "late"})
	require.ErrorIs(t, err, domain.ErrPolicyRevisionStale)
	r2, err := s.SavePolicyRevisionAt(domain.NewPolicyRevision{PolicyJSON: "{ }", UpdatedBy: "owner", Latest: r1.Version, RolledBackFrom: &r1.Version})
	require.NoError(t, err)
	require.Greater(t, r2.Version, r1.Version)
	latest, err := s.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.Equal(t, r1.Version, *latest.RolledBackFrom)
	require.Equal(t, "{ }", latest.PolicyJSON)

	revs, err := s.ListPolicyRevisionsBefore(r2.Version, 10)
	require.NoError(t, err)
	require.Len(t, revs, 1)
	require.Nil(t, revs[0].RolledBackFrom)
	revs, err = s.ListPolicyRevisionsBefore(0, 1)
	require.NoError(t, err)
	require.Equal(t, r2.Version, revs[0].Version)
	one, err := s.GetPolicyRevision(r1.Version)
	require.NoError(t, err)
	require.Equal(t, "first", one.Note)
	one, err = s.GetPolicyRevision(r2.Version + 9)
	require.NoError(t, err)
	require.Nil(t, one)
}
