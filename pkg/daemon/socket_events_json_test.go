// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// testdata/socket_events.json holds the events as Sharkfin sent them before the
// generated types: clients must keep getting the same JSON.
func TestSocketEventJSON(t *testing.T) {
	f := newPromptFixture(t)
	bob := &WSClient{username: "bob", identityID: f.bob.ID, identityType: f.bob.Type, authIdentity: f.authOf(f.bob), send: make(chan []byte, 16), hub: f.hub}
	f.hub.Register(bob)
	t.Cleanup(func() { f.hub.Unregister(bob) })
	for len(bob.send) > 0 {
		<-bob.send
	}
	at := time.Date(2026, 12, 24, 1, 2, 3, 456000000, time.UTC)
	ch, err := f.store.GetChannelByID(f.chID)
	require.NoError(t, err)
	watchAll(t, f.store, ch.ID, f.bob.ID)
	reply, two, other := int64(12), int64(2), "because <b>"
	answer := domain.PromptRespondedEvent{
		ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true}, MessageID: 9, MessageSeq: 4,
		Response: domain.PromptResponse{MessageID: 9, Responder: "kazw", Choices: []string{"A"}, OtherText: &other, ReplyMessageID: &reply, ReplySeq: &two, RespondedAt: at},
		Source:   "flow",
	}
	withdrawn := answer
	withdrawn.Source, withdrawn.Response = "", domain.PromptResponse{MessageID: 9, Responder: "kazw", Choices: []string{}, RespondedAt: at, Withdrawn: true}
	list := domain.ChecklistUpdatedEvent{
		ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true}, MessageID: 9, MessageSeq: 4,
		ItemID: "A", By: "kazw", Total: 2, State: []domain.ChecklistItemState{},
	}
	ticked := list
	ticked.Checked, ticked.Done, ticked.Completed = true, 2, true
	ticked.State = []domain.ChecklistItemState{{ItemID: "A", Checked: true, CheckedBy: "kazw", CheckedAt: at}}
	reaction := domain.ReactionEvent{
		ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: "channel", MessageID: 9, MessageSeq: 4,
		Emoji: "👍", Username: "kazw", Added: true, Reactions: []domain.ReactionGroup{{Emoji: "👍", Count: 1, Users: []string{"kazw"}}},
	}
	unreacted := reaction
	unreacted.Added, unreacted.Reactions = false, []domain.ReactionGroup{}
	meta, width := `{"k":12345678901234567890}`, 4

	got := map[string]json.RawMessage{}
	f.hub.decisions.delay = time.Hour
	for _, tc := range []struct {
		name string
		send func()
	}{
		{"message.new", func() {
			f.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, "channel", domain.Message{ID: 9, Seq: 4, From: "kazw", FromType: "user", Body: "a <b> & c", CreatedAt: at}, nil, nil, f.store)
		}},
		{"message.new full", func() {
			f.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, "channel", domain.Message{
				ID: 9, Seq: 4, From: "kazw", CreatedAt: at, Metadata: &meta, MentionsExplicit: true,
				Attachments: []domain.Attachment{{ID: "att_1", Filename: "a.bin", ContentType: "application/x-thing", Width: &width}},
			}, []string{"bob"}, &two, f.store, []string{f.bob.ID})
		}},
		{"channel.archived", func() {
			f.hub.BroadcastChannelArchived(ch.ID, ch.UUID, domain.ChannelAccess{Public: true}, ch.Name, true, &at, "kazw", f.store)
		}},
		{"channel.archived off", func() {
			f.hub.BroadcastChannelArchived(ch.ID, ch.UUID, domain.ChannelAccess{Public: true}, ch.Name, false, nil, "", f.store)
		}},
		{"channel.renamed", func() {
			f.hub.BroadcastChannelRenamed(ch.ID, ch.UUID, domain.ChannelAccess{Public: true}, "old", ch.Name, f.store)
		}},
		{"channel.updated", func() { f.hub.BroadcastChannelUpdated(ch, domain.ChannelAccess{Public: true}, f.store) }},
		{"channel.updated full", func() {
			c := *ch
			c.DisplayName, c.ParentID, c.ParentUUID, c.ParentName, c.DefaultLevel, c.Public = "Design", &two, "u-2", "ops", "all", false
			f.hub.BroadcastChannelUpdated(&c, domain.ChannelAccess{Public: true}, f.store)
		}},
		{"channel.aliases", func() { f.hub.BroadcastChannelAliases(ch, f.store) }},
		{"channel.starred", func() {
			_, err := executeChannelStar(f.store, f.hub, nil, f.authOf(f.bob), f.bob.ID, ch, true)
			require.NoError(t, err)
		}},
		{"channel.starred off", func() {
			_, err := executeChannelStar(f.store, f.hub, nil, f.authOf(f.bob), f.bob.ID, ch, false)
			require.NoError(t, err)
		}},
		{"user_preferences.updated", func() {
			on := true
			_, err := f.hub.StoreUserPreferences(f.store, f.bob.ID, domain.UserPreferencesPatch{DecisionsNewestFirst: &on})
			require.NoError(t, err)
		}},
		{"user_preferences.updated off", func() {
			off := false
			_, err := f.hub.StoreUserPreferences(f.store, f.bob.ID, domain.UserPreferencesPatch{DecisionsNewestFirst: &off})
			require.NoError(t, err)
		}},
		{"presence", func() { f.hub.BroadcastPresence("kazw", true, "working", "wi_1") }},
		{"presence no state", func() { f.hub.BroadcastPresence("kazw", true, "") }},
		{"presence offline", func() { f.hub.BroadcastPresence("kazw", false, "active") }},
		{"presence waking", func() { f.hub.BroadcastPresence("kazw", false, "waking") }},
		{"presence type", func() { f.hub.BroadcastIdentityType(&sharkfinv1.UserPresence{Username: "kazw", Type: "agent"}) }},
		{"handle.changed", func() {
			f.hub.BroadcastHandleChanged(handleChangedInput{Change: HandleChange{Slug: "lead", Holder: "kazw", PreviousHolder: "bob", Changed: true}})
		}},
		{"handle.changed free", func() { f.hub.BroadcastHandleChanged(handleChangedInput{Change: HandleChange{Slug: "lead"}}) }},
		{"user.updated", func() { f.hub.BroadcastUserUpdated("kazw", &meta) }},
		{"user.updated none", func() { f.hub.BroadcastUserUpdated("kazw", nil) }},
		{"read_cursor.updated", func() { f.hub.BroadcastReadCursor(ch.ID, ch.UUID, ch.Name, "kazw", "user", 9, at, f.store) }},
		{"read_cursor.updated bare", func() { f.hub.BroadcastReadCursor(ch.ID, ch.UUID, ch.Name, "kazw", "", 0, time.Time{}, f.store) }},
		{"reaction.added", func() { f.hub.BroadcastReaction(reaction, f.store) }},
		{"reaction.removed", func() { f.hub.BroadcastReaction(unreacted, f.store) }},
		{"a2ui.responded", func() { f.hub.BroadcastPromptResponse(answer, f.store) }},
		{"a2ui.withdrawn", func() { f.hub.BroadcastPromptWithdrawn(domain.PromptWithdrawnEvent(withdrawn), f.store) }},
		{"a2ui.checklist_updated", func() { f.hub.BroadcastChecklistUpdate(ticked, f.store) }},
		{"a2ui.checklist_updated off", func() { f.hub.BroadcastChecklistUpdate(list, f.store) }},
		{"card.updated", func() {
			f.hub.BroadcastCardUpdated(CardUpdatedEvent{
				ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true},
				MessageID: 9, Seq: 4, Revision: 2, Closed: true, UpdatedAt: at, Card: json.RawMessage(`{"messages":[{"n":1.0}]}`),
			}, f.store)
		}},
		{"capabilities", func() { broadcastRoleCapabilities(f.store, f.hub, "user") }},
	} {
		tc.send()
		// The end of a card also changes the list of open ones.
		ended := tc.name == "a2ui.responded" || tc.name == "a2ui.withdrawn"
		want := 1
		if ended {
			want = 2
		}
		require.Len(t, bob.send, want, tc.name)
		frame := strings.ReplaceAll(string(<-bob.send), ch.UUID, "UUID")
		if ended {
			require.JSONEq(t, `{"type":"decisions.changed","d":{}}`, string(<-bob.send), tc.name)
		}
		got[tc.name] = json.RawMessage(frame)
	}

	raw, err := os.ReadFile("testdata/socket_events.json")
	require.NoError(t, err)
	var want map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &want))
	require.Len(t, got, len(want))
	for name, frame := range want {
		require.JSONEq(t, string(frame), string(got[name]), name)
	}
}
