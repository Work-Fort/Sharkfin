// SPDX-License-Identifier: Apache-2.0
package backup_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/backup"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// populateSource seeds a store with representative data for roundtrip testing.
// It accepts domain.Store because it only calls port methods — no adapter-specific
// behaviour is needed here.
func populateSource(t *testing.T, s domain.Store) {
	t.Helper()

	alice, _ := s.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	bob, _ := s.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	s.SetUserRole("alice", "admin")
	s.SetUserType("bob", "agent")

	devID, _ := s.CreateChannel("dev", true, []string{alice.ID, bob.ID}, "channel")
	secretID, _ := s.CreateChannel("old-secret", false, []string{alice.ID}, "channel")
	s.RenameChannel(secretID, "secret")
	s.AddChannelAlias(devID, "agent-dev")

	parentID, _, _ := s.SendMessage(devID, alice.ID, "hello @bob", nil, []string{bob.ID}, nil)
	s.SendMessage(devID, bob.ID, "reply to alice", &parentID, nil, nil)
	s.SendMessageOnce(domain.NewMessage{ChannelID: devID, IdentityID: alice.ID, Body: "literal @all", MentionsExplicit: true})

	s.OpenDM(alice.ID, bob.ID, "bob")
	dm, _ := s.GetChannelByName("dm-alice-bob")
	s.SendMessage(dm.ID, alice.ID, "dm message", nil, nil, nil)

	s.SetSetting("motd", "Welcome!")

	s.CreateRole("moderator")
	s.GrantPermission("moderator", "send_message")
}

func TestImportDataRoundtrip(t *testing.T) {
	// --- Export from source ---
	src := newTestStore(t)
	populateSource(t, src)

	exported, err := backup.ExportData(src)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	// --- Import to destination ---
	// Seed a throwaway identity so IsEmpty() returns false, then force=true
	// triggers WipeAll() which clears the auto-seeded "general" channel.
	dst := newTestStore(t)
	dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
	if err := backup.ImportData(dst, exported, true); err != nil {
		t.Fatalf("import: %v", err)
	}

	// --- Re-export from destination ---
	reimported, err := backup.ExportData(dst)
	if err != nil {
		t.Fatalf("re-export: %v", err)
	}

	// --- Compare ---

	// Users
	if len(reimported.Users) != len(exported.Users) {
		t.Fatalf("users: got %d, want %d", len(reimported.Users), len(exported.Users))
	}
	srcUserMap := make(map[string]backup.BackupUser)
	for _, u := range exported.Users {
		srcUserMap[u.Username] = u
	}
	for _, u := range reimported.Users {
		src := srcUserMap[u.Username]
		if u.Role != src.Role {
			t.Errorf("user %q role: got %q, want %q", u.Username, u.Role, src.Role)
		}
		if u.Type != src.Type {
			t.Errorf("user %q type: got %q, want %q", u.Username, u.Type, src.Type)
		}
	}

	// Channels
	if len(reimported.Channels) != len(exported.Channels) {
		t.Fatalf("channels: got %d, want %d", len(reimported.Channels), len(exported.Channels))
	}
	srcChMap := make(map[string]backup.BackupChannel)
	for _, ch := range exported.Channels {
		srcChMap[ch.Name] = ch
	}
	for _, ch := range reimported.Channels {
		src := srcChMap[ch.Name]
		if ch.UUID == "" || ch.UUID != src.UUID {
			t.Errorf("channel %q uuid: got %q, want %q", ch.Name, ch.UUID, src.UUID)
		}
		if ch.Public != src.Public {
			t.Errorf("channel %q public: got %v, want %v", ch.Name, ch.Public, src.Public)
		}
	}

	// Channel members
	for name, srcMembers := range exported.ChannelMembers {
		dstMembers, ok := reimported.ChannelMembers[name]
		if !ok {
			t.Errorf("channel %q members missing in reimport", name)
			continue
		}
		if len(dstMembers) != len(srcMembers) {
			t.Errorf("channel %q members: got %d, want %d", name, len(dstMembers), len(srcMembers))
		}
	}

	// DMs
	if len(reimported.DMs) != len(exported.DMs) {
		t.Fatalf("dms: got %d, want %d", len(reimported.DMs), len(exported.DMs))
	}

	// Messages
	if len(reimported.Messages) != len(exported.Messages) {
		t.Fatalf("messages: got %d, want %d", len(reimported.Messages), len(exported.Messages))
	}
	for i, srcMsg := range exported.Messages {
		dstMsg := reimported.Messages[i]
		if dstMsg.Channel != srcMsg.Channel {
			t.Errorf("msg[%d] channel: got %q, want %q", i, dstMsg.Channel, srcMsg.Channel)
		}
		if dstMsg.From != srcMsg.From {
			t.Errorf("msg[%d] from: got %q, want %q", i, dstMsg.From, srcMsg.From)
		}
		if dstMsg.Body != srcMsg.Body {
			t.Errorf("msg[%d] body: got %q, want %q", i, dstMsg.Body, srcMsg.Body)
		}
		if srcMsg.Seq == 0 || dstMsg.Seq != srcMsg.Seq {
			t.Errorf("msg[%d] seq: got %d, want %d (non-zero)", i, dstMsg.Seq, srcMsg.Seq)
		}
		if !dstMsg.CreatedAt.Equal(srcMsg.CreatedAt) {
			t.Errorf("msg[%d] created_at: got %v, want %v", i, dstMsg.CreatedAt, srcMsg.CreatedAt)
		}

		// Thread references
		if (srcMsg.ThreadID == nil) != (dstMsg.ThreadID == nil) {
			t.Errorf("msg[%d] thread_id nil mismatch: src=%v dst=%v", i, srcMsg.ThreadID, dstMsg.ThreadID)
		} else if srcMsg.ThreadID != nil && *srcMsg.ThreadID != *dstMsg.ThreadID {
			t.Errorf("msg[%d] thread_id: got %d, want %d", i, *dstMsg.ThreadID, *srcMsg.ThreadID)
		}

		// Mentions
		if dstMsg.MentionsExplicit != srcMsg.MentionsExplicit {
			t.Errorf("msg[%d] mentions_explicit = %v, want %v", i, dstMsg.MentionsExplicit, srcMsg.MentionsExplicit)
		}
		if len(dstMsg.Mentions) != len(srcMsg.Mentions) {
			t.Errorf("msg[%d] mentions: got %v, want %v", i, dstMsg.Mentions, srcMsg.Mentions)
		}
	}

	// Roles
	srcRoleMap := make(map[string]backup.BackupRole)
	for _, r := range exported.Roles {
		srcRoleMap[r.Name] = r
	}
	for _, r := range reimported.Roles {
		if src, ok := srcRoleMap[r.Name]; ok {
			if r.BuiltIn != src.BuiltIn {
				t.Errorf("role %q built_in: got %v, want %v", r.Name, r.BuiltIn, src.BuiltIn)
			}
		}
	}

	// Role permissions for moderator
	srcModPerms := exported.RolePermissions["moderator"]
	dstModPerms := reimported.RolePermissions["moderator"]
	if len(dstModPerms) != len(srcModPerms) {
		t.Errorf("moderator perms: got %v, want %v", dstModPerms, srcModPerms)
	}

	// Settings
	if reimported.Settings["motd"] != exported.Settings["motd"] {
		t.Errorf("motd: got %q, want %q", reimported.Settings["motd"], exported.Settings["motd"])
	}
}

func TestImportDataRoundtripChannelAliases(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	exported, err := backup.ExportData(src)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	got := map[string][]string{}
	for _, ch := range exported.Channels {
		got[ch.Name] = ch.Aliases
	}
	if strings.Join(got["secret"], ",") != "old-secret" || strings.Join(got["dev"], ",") != "agent-dev" {
		t.Fatalf("exported aliases = %v", got)
	}

	dst := newTestStore(t)
	dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
	if err := backup.ImportData(dst, exported, true); err != nil {
		t.Fatalf("import: %v", err)
	}
	ch, err := dst.GetChannelByRef("old-secret")
	if err != nil {
		t.Fatalf("resolve alias after import: %v", err)
	}
	if ch.Name != "secret" {
		t.Fatalf("alias resolved to %q, want secret", ch.Name)
	}
	ch, err = dst.GetChannelByRef("agent-dev")
	if err != nil || ch.Name != "dev" {
		t.Fatalf("resolve agent-dev: %v %v", ch, err)
	}
}

func TestImportDataRoundtripChannelTeam(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	secret, err := src.GetChannelByName("secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := src.SetChannelTeam(secret.ID, "tm_1"); err != nil {
		t.Fatal(err)
	}
	exported, err := backup.ExportData(src)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	dst := newTestStore(t)
	dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
	if err := backup.ImportData(dst, exported, true); err != nil {
		t.Fatalf("import: %v", err)
	}
	for name, want := range map[string]string{"secret": "tm_1", "dev": ""} {
		ch, err := dst.GetChannelByName(name)
		if err != nil || ch.TeamID != want {
			t.Fatalf("%s after import: %+v %v, want team %q", name, ch, err, want)
		}
	}
}

func TestImportDataRoundtripChannelDisplayName(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	dev, err := src.GetChannelByName("dev")
	if err != nil {
		t.Fatalf("get dev: %v", err)
	}
	if err := src.SetChannelDisplayName(dev.ID, "Dév³"); err != nil {
		t.Fatalf("set display name: %v", err)
	}
	if _, err := src.CreateSubChannel(dev.ID, "dev-ci", "ci", true, "", nil); err != nil {
		t.Fatalf("create sub-channel: %v", err)
	}
	exported, err := backup.ExportData(src)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	dst := newTestStore(t)
	dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
	if err := backup.ImportData(dst, exported, true); err != nil {
		t.Fatalf("import: %v", err)
	}
	for name, want := range map[string]string{"dev": "Dév³", "dev-ci": "ci"} {
		ch, err := dst.GetChannelByName(name)
		if err != nil || ch.DisplayName != want {
			t.Fatalf("%s after import: %+v %v, want display name %q", name, ch, err, want)
		}
	}
}

func TestImportDataRoundtripChannelParent(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	dev, err := src.GetChannelByName("dev")
	require.NoError(t, err)
	require.NoError(t, src.SetChannelTeam(dev.ID, "tm-dev"))
	general, err := src.GetChannelByName("general")
	require.NoError(t, err)
	// Every new database already has "general".
	require.NoError(t, src.MoveChannel(general.ID, &dev.ID, true))
	// Listed before its parent, with a label that does not follow from its name.
	_, err = src.CreateSubChannel(dev.ID, "a-ci", "ci", true, "", nil)
	require.NoError(t, err)
	// Making a parent private leaves its sub-channels public.
	require.NoError(t, src.SetChannelPublic(dev.ID, false))

	exported, err := backup.ExportData(src)
	require.NoError(t, err)
	raw, err := json.Marshal(exported)
	require.NoError(t, err)

	for _, force := range []bool{false, true} {
		var b backup.Backup
		require.NoError(t, json.Unmarshal(raw, &b))
		dst := newTestStore(t)
		if force {
			_, err := dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
			require.NoError(t, err)
		}
		require.NoError(t, backup.ImportData(dst, &b, force))

		parent, err := dst.GetChannelByName("dev")
		require.NoError(t, err)
		require.Nil(t, parent.ParentID)
		require.False(t, parent.Public)
		for name, label := range map[string]string{"a-ci": "ci", "general": "general"} {
			ch, err := dst.GetChannelByName(name)
			require.NoError(t, err)
			require.NotNil(t, ch.ParentID, "%s keeps its parent (force=%v)", name, force)
			require.Equal(t, parent.ID, *ch.ParentID, name)
			require.Equal(t, label, ch.DisplayName, name)
			require.True(t, ch.Public, name)
			require.Equal(t, "tm-dev", ch.TeamID, name)
		}
		secret, err := dst.GetChannelByName("secret")
		require.NoError(t, err)
		require.Nil(t, secret.ParentID)
	}
}

func TestImportDataUnknownParent(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	b, err := backup.ExportData(src)
	require.NoError(t, err)
	b.Channels[0].Parent = "missing"
	require.ErrorContains(t, backup.ImportData(newTestStore(t), b, false), `parent "missing"`)
}

func TestImportDataDefaultChannels(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	// Carol and dan only have a direct message, eve has nothing.
	carol, _ := src.UpsertIdentity("uuid-carol", "carol", "Carol", "user", "user")
	dan, _ := src.UpsertIdentity("uuid-dan", "dan", "Dan", "user", "user")
	src.UpsertIdentity("uuid-eve", "eve", "Eve", "user", "user")
	if _, _, err := src.OpenDM(carol.ID, dan.ID, "dan"); err != nil {
		t.Fatal(err)
	}
	dev, err := src.GetChannelByName("dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := src.SetSetting(domain.SettingDefaultChannelsMigrated, "true"); err != nil {
		t.Fatal(err)
	}
	if err := src.ReplaceDefaultChannels(map[int64]string{dev.ID: domain.NotifyMentions}); err != nil {
		t.Fatal(err)
	}
	flags, err := backup.ExportData(src)
	if err != nil {
		t.Fatal(err)
	}
	old, err := backup.ExportData(src)
	if err != nil {
		t.Fatal(err)
	}
	// A backup from before the flags: only the setting.
	delete(old.Settings, domain.SettingDefaultChannelsMigrated)
	old.Settings[domain.SettingAutoJoinChannels] = "dev:none"
	for i := range old.Channels {
		old.Channels[i].DefaultLevel = ""
	}
	for want, b := range map[string]*backup.Backup{domain.NotifyMentions: flags, domain.NotifyNone: old} {
		dst := newTestStore(t)
		if err := backup.ImportData(dst, b, true); err != nil {
			t.Fatalf("import: %v", err)
		}
		ch, err := dst.GetChannelByName("dev")
		if err != nil || ch.DefaultLevel != want {
			t.Fatalf("dev after import: %+v %v, want level %q", ch, err, want)
		}
		for name, want := range map[string]bool{"alice": true, "carol": true, "dan": true, "eve": false} {
			ident, err := dst.GetIdentityByUsername(name)
			if err != nil {
				t.Fatal(err)
			}
			if joined, err := dst.HasJoinedDefaults(ident.ID); err != nil || joined != want {
				t.Fatalf("%s got the default channels = %v (%v), want %v", name, joined, err, want)
			}
		}
	}
}

func TestImportDataWithoutAliasesField(t *testing.T) {
	// Backups taken before channel aliases existed have no "aliases" key.
	raw := `{"version":1,"users":[{"username":"alice","role":"user","type":"user"}],"channels":[{"name":"dev","public":true,"type":"channel"}],"channel_members":{"dev":["alice"]}}`
	var b backup.Backup
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	s := newTestStore(t)
	if err := backup.ImportData(s, &b, true); err != nil {
		t.Fatalf("import: %v", err)
	}
	ch, err := s.GetChannelByName("dev")
	if err != nil {
		t.Fatalf("get dev: %v", err)
	}
	if len(ch.Aliases) != 0 {
		t.Fatalf("aliases = %v, want none", ch.Aliases)
	}
}

func TestImportDataNonEmptyStoreRefused(t *testing.T) {
	s := newTestStore(t)
	s.UpsertIdentity("uuid-existing", "existing", "Existing", "user", "user")

	b := &backup.Backup{
		Version: 1,
		Users: []backup.BackupUser{
			{Username: "new", Password: "", Role: "user", Type: "user"},
		},
	}

	err := backup.ImportData(s, b, false)
	if err == nil {
		t.Fatal("expected error for non-empty store")
	}
	if !strings.Contains(err.Error(), "not empty") {
		t.Errorf("error = %q, want to contain 'not empty'", err.Error())
	}
}

func TestImportDataForceOverride(t *testing.T) {
	s := newTestStore(t)
	// Pre-populate with a user that will CONFLICT with the backup data.
	s.UpsertIdentity("uuid-alice-old", "alice", "Alice Old", "user", "user")

	b := &backup.Backup{
		Version: 1,
		Users: []backup.BackupUser{
			{Username: "alice", Password: "", Role: "admin", Type: "user"},
			{Username: "bob", Password: "", Role: "user", Type: "user"},
		},
	}

	// With force=true, import should wipe existing data and succeed.
	err := backup.ImportData(s, b, true)
	if err != nil {
		t.Fatalf("import with force: %v", err)
	}

	// Verify alice was recreated with backup data (not old data).
	alice, err := s.GetIdentityByUsername("alice")
	if err != nil {
		t.Fatalf("get alice: %v", err)
	}
	if alice.Role != "admin" {
		t.Errorf("alice role = %q, want admin", alice.Role)
	}

	// Verify bob was also created.
	bob, err := s.GetIdentityByUsername("bob")
	if err != nil {
		t.Fatalf("get bob: %v", err)
	}
	if bob.Username != "bob" {
		t.Errorf("username = %q, want bob", bob.Username)
	}
}

// Legacy backups carry no seq; import allocates 1..N per channel in order.
func TestImportDataLegacyBackupAllocatesSeq(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	exported, err := backup.ExportData(src)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	for i := range exported.Messages {
		exported.Messages[i].Seq = 0
	}
	dst := newTestStore(t)
	dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
	if err := backup.ImportData(dst, exported, true); err != nil {
		t.Fatalf("import: %v", err)
	}
	re, err := backup.ExportData(dst)
	if err != nil {
		t.Fatalf("re-export: %v", err)
	}
	next := map[string]int64{}
	for i, m := range re.Messages {
		next[m.Channel]++
		if m.Seq != next[m.Channel] {
			t.Errorf("msg[%d] in %s: seq %d, want %d", i, m.Channel, m.Seq, next[m.Channel])
		}
	}
	dev, err := dst.GetChannelByName("dev")
	if err != nil {
		t.Fatalf("get dev: %v", err)
	}
	ident, _ := dst.GetIdentityByUsername("alice")
	if _, seq, err := dst.SendMessage(dev.ID, ident.ID, "after import", nil, nil, nil); err != nil || seq != next["dev"]+1 {
		t.Errorf("post-import send seq = %d (%v), want %d", seq, err, next["dev"]+1)
	}
}

func TestImportDataRoundtripArchivedChannel(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	dev, err := src.GetChannelByName("dev")
	require.NoError(t, err)
	_, err = src.CreateSubChannel(dev.ID, "dev-ci", "ci", true, "", nil)
	require.NoError(t, err)
	// An archived parent with an open sub-channel, messages and an alias, and
	// an archived private channel.
	_, err = src.SetChannelArchived(dev.ID, true, "alice")
	require.NoError(t, err)
	secret, err := src.GetChannelByName("secret")
	require.NoError(t, err)
	_, err = src.SetChannelArchived(secret.ID, true, "cli-admin")
	require.NoError(t, err)

	exported, err := backup.ExportData(src)
	require.NoError(t, err)
	raw, err := json.Marshal(exported)
	require.NoError(t, err)
	var b backup.Backup
	require.NoError(t, json.Unmarshal(raw, &b))
	dst := newTestStore(t)
	require.NoError(t, backup.ImportData(dst, &b, false))

	for name, by := range map[string]string{"dev": "alice", "secret": "cli-admin"} {
		want, err := src.GetChannelByName(name)
		require.NoError(t, err)
		got, err := dst.GetChannelByName(name)
		require.NoError(t, err)
		require.True(t, got.IsArchived(), "%s stays archived", name)
		require.True(t, want.ArchivedAt.Equal(*got.ArchivedAt), "%s archived at %v, want %v", name, got.ArchivedAt, want.ArchivedAt)
		require.Equal(t, by, got.ArchivedBy, name)
	}
	for _, name := range []string{"general", "dev-ci"} {
		got, err := dst.GetChannelByName(name)
		require.NoError(t, err)
		require.False(t, got.IsArchived(), "%s stays open", name)
	}
}

// The archive time is the backup's, not the time of the restore.
func TestImportDataKeepsArchiveTime(t *testing.T) {
	raw := `{"version":1,"channels":[{"name":"old","public":true,"type":"channel","archived_at":"2026-03-06T14:30:00.123456+02:00","archived_by":"alice"}]}`
	var b backup.Backup
	require.NoError(t, json.Unmarshal([]byte(raw), &b))
	s := newTestStore(t)
	require.NoError(t, backup.ImportData(s, &b, false))
	ch, err := s.GetChannelByName("old")
	require.NoError(t, err)
	require.True(t, ch.IsArchived())
	require.Equal(t, "2026-03-06T12:30:00.123456Z", ch.ArchivedAt.UTC().Format(time.RFC3339Nano))
	require.Equal(t, "alice", ch.ArchivedBy)
}

func TestImportDataWithoutArchiveFields(t *testing.T) {
	// Backups taken before archiving was exported have no "archived_at" key.
	raw := `{"version":1,"channels":[{"name":"dev","public":true,"type":"channel"},{"name":"general","public":true,"type":"channel"}]}`
	var b backup.Backup
	require.NoError(t, json.Unmarshal([]byte(raw), &b))
	s := newTestStore(t)
	require.NoError(t, backup.ImportData(s, &b, false))
	for _, name := range []string{"dev", "general"} {
		ch, err := s.GetChannelByName(name)
		require.NoError(t, err)
		require.False(t, ch.IsArchived(), name)
		require.Empty(t, ch.ArchivedBy, name)
		require.True(t, ch.Public, name)
	}
}

// Every new database already has a public "general".
func TestImportDataRoundtripPrivateGeneral(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	general, err := src.GetChannelByName("general")
	require.NoError(t, err)
	require.NoError(t, src.SetChannelPublic(general.ID, false))
	exported, err := backup.ExportData(src)
	require.NoError(t, err)

	for _, force := range []bool{false, true} {
		dst := newTestStore(t)
		if force {
			_, err := dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
			require.NoError(t, err)
		}
		require.NoError(t, backup.ImportData(dst, exported, force))
		got, err := dst.GetChannelByName("general")
		require.NoError(t, err)
		require.False(t, got.Public, "general stays private (force=%v)", force)
		require.Equal(t, general.UUID, got.UUID)
	}
}

func TestImportDataRoundtripCritical(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	alice, err := src.GetIdentityByUsername("alice")
	require.NoError(t, err)
	names := []string{"dev", "secret", "dm-alice-bob"}
	for _, name := range names {
		ch, err := src.GetChannelByName(name)
		require.NoError(t, err)
		require.NoError(t, src.SetChannelNotifyCritical(ch.ID, alice.ID, true))
	}
	dev, err := src.GetChannelByName("dev")
	require.NoError(t, err)
	require.NoError(t, src.SetChannelNotifyLevel(dev.ID, alice.ID, domain.NotifyAll))
	// A muted channel must not come back as one with critical alerts.
	secret, err := src.GetChannelByName("secret")
	require.NoError(t, err)
	require.NoError(t, src.SetChannelNotifyLevel(secret.ID, alice.ID, domain.NotifyNone))

	exported, err := backup.ExportData(src)
	require.NoError(t, err)
	raw, err := json.Marshal(exported)
	require.NoError(t, err)
	restore := func(raw []byte) map[string]domain.ChannelNotify {
		var b backup.Backup
		require.NoError(t, json.Unmarshal(raw, &b))
		dst := newTestStore(t)
		require.NoError(t, backup.ImportData(dst, &b, false))
		out := map[string]domain.ChannelNotify{}
		for _, who := range []string{"alice", "bob"} {
			i, err := dst.GetIdentityByUsername(who)
			require.NoError(t, err)
			for _, name := range names {
				ch, err := dst.GetChannelByName(name)
				require.NoError(t, err)
				out[who+" "+name], err = dst.GetChannelNotify(ch.ID, i.ID)
				require.NoError(t, err)
			}
		}
		return out
	}
	require.Equal(t, map[string]domain.ChannelNotify{
		"alice dev":          {Member: true, Level: domain.NotifyAll, Critical: true},
		"alice secret":       {Member: true, Level: domain.NotifyNone, Critical: true},
		"alice dm-alice-bob": {Member: true, Level: domain.NotifyAll, Critical: true},
		"bob dev":            {Member: true, Level: domain.NotifyMentions},
		"bob secret":         {},
		"bob dm-alice-bob":   {Member: true, Level: domain.NotifyAll},
	}, restore(raw))

	// Backups from before the flag have no "critical_members" key.
	var old map[string]any
	require.NoError(t, json.Unmarshal(raw, &old))
	delete(old, "critical_members")
	raw, err = json.Marshal(old)
	require.NoError(t, err)
	for who, n := range restore(raw) {
		require.False(t, n.Critical, who)
	}
}

func TestImportDataRoundtripMediaShares(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	alice, err := src.GetIdentityByUsername("alice")
	require.NoError(t, err)
	bob, err := src.GetIdentityByUsername("bob")
	require.NoError(t, err)
	dev, err := src.GetChannelByName("dev")
	require.NoError(t, err)
	const att = "att_0123456789abcdef0123456789abcdef"
	width := 7
	require.NoError(t, src.CreateAttachment(&domain.Attachment{
		ID: att, UploaderIdentityID: alice.ID, ChannelID: dev.ID, Backend: "s3", ObjectKey: "media/k",
		Filename: "app.apk", ContentType: "application/zip", SizeBytes: 3, SHA256: "abc", Width: &width,
	}))
	_, _, err = src.SendMessageWithAttachments(dev.ID, alice.ID, "the build", nil, nil, nil, []string{att})
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	link := domain.MediaShareLink{Token: "old", AttachmentID: att, ChannelID: dev.ID, CreatedBy: alice.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	_, err = src.CreateMediaShareLink(link, false)
	require.NoError(t, err)
	link.Token, link.CreatedBy, link.CreatedAt = "new", bob.ID, now.Add(time.Minute)
	_, err = src.CreateMediaShareLink(link, true)
	require.NoError(t, err)

	exported, err := backup.ExportData(src)
	require.NoError(t, err)
	raw, err := json.Marshal(exported)
	require.NoError(t, err)
	dst := newTestStore(t)
	for _, force := range []bool{false, true} {
		var b backup.Backup
		require.NoError(t, json.Unmarshal(raw, &b))
		require.NoError(t, backup.ImportData(dst, &b, force))

		bob, err := dst.GetIdentityByUsername("bob")
		require.NoError(t, err)
		links, err := dst.ListMediaShareLinks()
		require.NoError(t, err)
		require.Len(t, links, 2)
		require.Equal(t, "old", links[0].Token)
		require.Equal(t, bob.ID, links[0].RevokedBy)
		require.True(t, links[0].RevokedAt.Equal(now.Add(time.Minute)))
		active, err := dst.ActiveMediaShareLink(att, now.Add(2*time.Minute))
		require.NoError(t, err)
		require.Equal(t, "new", active.Token)
		require.Equal(t, bob.ID, active.CreatedBy)

		// The shared file is back on its message.
		a, err := dst.GetAttachment(att)
		require.NoError(t, err)
		require.Equal(t, domain.AttachmentAttached, a.Status)
		require.Equal(t, "media/k", a.ObjectKey)
		require.Equal(t, 7, *a.Width)
		require.NotNil(t, a.MessageID)
		m, err := dst.GetMessageByID(*a.MessageID)
		require.NoError(t, err)
		require.Equal(t, "the build", m.Body)
	}

	// Backups from before share links have no "media_share_links" key.
	var old map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &old))
	require.Contains(t, old, "media_share_links")
	delete(old, "media_share_links")
	raw, err = json.Marshal(old)
	require.NoError(t, err)
	var b backup.Backup
	require.NoError(t, json.Unmarshal(raw, &b))
	require.NoError(t, backup.ImportData(dst, &b, true))
	links, err := dst.ListMediaShareLinks()
	require.NoError(t, err)
	require.Empty(t, links)
}

func TestImportDataRoundtripChannelAudience(t *testing.T) {
	src := newTestStore(t)
	populateSource(t, src)
	secret, err := src.GetChannelByName("secret")
	if err != nil {
		t.Fatal(err)
	}
	want := domain.ChannelAccess{Audience: domain.AudienceTeam, TeamID: "tm_1"}
	if err := src.SetChannelProvisioning(secret.ID, want, "prj-1"); err != nil {
		t.Fatal(err)
	}
	exported, err := backup.ExportData(src)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	dst := newTestStore(t)
	dst.UpsertIdentity("throwaway", "throwaway", "Throwaway", "user", "user")
	if err := backup.ImportData(dst, exported, true); err != nil {
		t.Fatalf("import: %v", err)
	}
	ch, err := dst.GetChannelByName("secret")
	if err != nil || ch.Access() != want || ch.ProjectID != "prj-1" {
		t.Fatalf("secret after import: %+v %v", ch, err)
	}
	if ch, err = dst.GetChannelByName("dev"); err != nil || ch.Audience != "" || ch.ProjectID != "" {
		t.Fatalf("dev after import: %+v %v", ch, err)
	}
}

// Keys that prove something about one server never leave it, and a backup can't
// bring in one that someone else knows.
func TestBackupLeavesOutSecretSettings(t *testing.T) {
	s := newTestStore(t)
	secrets := []string{domain.SettingWakeProofKey, domain.WakeProofKeySettingPrefix + "_previous", domain.SettingMediaSigningKey}
	for _, key := range secrets {
		require.NoError(t, s.SetSetting(key, "synthetic-secret"))
	}
	b, err := backup.ExportData(s)
	require.NoError(t, err)
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "synthetic-secret")

	target := newTestStore(t)
	for _, key := range secrets {
		require.NotContains(t, b.Settings, key)
		b.Settings[key] = "planted"
	}
	require.NoError(t, backup.ImportData(target, b, false))
	for _, key := range secrets {
		_, err := target.GetSetting(key)
		require.ErrorIs(t, err, domain.ErrSettingNotFound, key)
	}
}
