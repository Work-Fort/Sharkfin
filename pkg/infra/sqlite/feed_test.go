// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestGetFeedMessages(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")

	joined, _ := s.CreateChannel("joined", true, []string{alice, bob}, "channel")
	joinedPriv, _ := s.CreateChannel("joined-priv", false, []string{alice, bob}, "channel")
	unjoinedPub, _ := s.CreateChannel("unjoined-pub", true, []string{bob}, "channel")
	unjoinedPriv, _ := s.CreateChannel("unjoined-priv", false, []string{bob}, "channel")
	archived, _ := s.CreateChannel("archived", true, []string{alice, bob}, "channel")
	dm, _ := s.CreateChannel("dm-alice-bob", false, []string{alice, bob}, "dm")

	send := func(ch int64, body string, mentions []string) int64 {
		t.Helper()
		id, _, err := s.SendMessage(ch, bob, body, nil, mentions, nil)
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		return id
	}
	m1 := send(joined, "j1", nil)
	send(unjoinedPub, "up", []string{alice})
	send(unjoinedPriv, "upr", nil)
	send(archived, "arch", nil)
	send(dm, "dm", []string{alice})
	m2 := send(joinedPriv, "jp1", []string{alice})
	m3 := send(joined, "j2", nil)
	m4 := send(joined, "j3", []string{alice})
	if _, err := s.SetChannelArchived(archived, true, alice); err != nil {
		t.Fatalf("archive: %v", err)
	}

	msgs, err := s.GetFeedMessages(alice, nil, 50, false)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	var ids []int64
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	want := []int64{m1, m2, m3, m4}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids = %v, want %v (chronological)", ids, want)
		}
	}
	if msgs[0].ChannelName != "joined" || msgs[1].ChannelName != "joined-priv" {
		t.Errorf("channel names = %q, %q", msgs[0].ChannelName, msgs[1].ChannelName)
	}
	if msgs[0].Seq != 1 || msgs[0].From != "bob" {
		t.Errorf("seq/from = %d/%q", msgs[0].Seq, msgs[0].From)
	}

	// Pagination: newest 2, then older before the oldest returned.
	page, err := s.GetFeedMessages(alice, nil, 2, false)
	if err != nil || len(page) != 2 || page[0].ID != m3 || page[1].ID != m4 {
		t.Fatalf("page1 = %+v err=%v", page, err)
	}
	before := page[0].ID
	page, err = s.GetFeedMessages(alice, &before, 2, false)
	if err != nil || len(page) != 2 || page[0].ID != m1 || page[1].ID != m2 {
		t.Fatalf("page2 = %+v err=%v", page, err)
	}

	// Mentions only.
	ment, err := s.GetFeedMessages(alice, nil, 50, true)
	if err != nil {
		t.Fatalf("feed mentions: %v", err)
	}
	if len(ment) != 2 || ment[0].ID != m2 || ment[1].ID != m4 {
		t.Fatalf("mentions = %+v", ment)
	}
	if len(ment[1].Mentions) != 1 || ment[1].Mentions[0] != "alice" {
		t.Errorf("mentions hydrated = %v", ment[1].Mentions)
	}

	// Read-only: no read cursor created.
	if rc, _ := s.GetReadCursor(alice, joined); rc != nil && rc.LastReadMessageID != 0 {
		t.Errorf("feed advanced read cursor: %+v", rc)
	}
}

func TestGetFeedMessages_ExplicitMentions(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	dev, err := s.CreateChannel("dev", true, []string{alice, bob}, "channel")
	require.NoError(t, err)

	send := func(m domain.NewMessage) {
		t.Helper()
		m.ChannelID, m.IdentityID = dev, bob
		_, err := s.SendMessageOnce(m)
		require.NoError(t, err)
	}
	send(domain.NewMessage{Body: "literal @alice", MentionsExplicit: true})
	send(domain.NewMessage{Body: "listed", MentionIdentityIDs: []string{alice}, MentionsExplicit: true})
	send(domain.NewMessage{Body: "parsed @alice", MentionIdentityIDs: []string{alice}})

	msgs, err := s.GetFeedMessages(alice, nil, 50, false)
	require.NoError(t, err)
	require.Len(t, msgs, 3)
	require.True(t, msgs[0].MentionsExplicit)
	require.Empty(t, msgs[0].Mentions)
	require.True(t, msgs[1].MentionsExplicit)
	require.Equal(t, []string{"alice"}, msgs[1].Mentions)
	require.False(t, msgs[2].MentionsExplicit)

	mentions, err := s.GetFeedMessages(alice, nil, 50, true)
	require.NoError(t, err)
	require.Len(t, mentions, 2)
	require.Equal(t, "listed", mentions[0].Body)
	require.Equal(t, "parsed @alice", mentions[1].Body)
}
