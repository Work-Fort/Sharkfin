// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newPendingAttachment(t *testing.T, s *Store, id, uploader string, chID int64, created time.Time) {
	t.Helper()
	w, h := 640, 480
	require.NoError(t, s.CreateAttachment(&domain.Attachment{
		ID: id, UploaderIdentityID: uploader, ChannelID: chID, Backend: "fs",
		ObjectKey: "media/2026/12/" + id, Filename: id + ".png", ContentType: "image/png",
		SizeBytes: 123, SHA256: "abc", Width: &w, Height: &h, CreatedAt: created,
	}))
}

func TestAttachmentsBindAndHydrate(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	chID, err := s.CreateChannel("media", true, []string{alice, bob}, "channel")
	require.NoError(t, err)
	require.NoError(t, s.SetChannelNotifyLevel(chID, bob, domain.NotifyAll))
	otherID, err := s.CreateChannel("other", true, []string{alice, bob}, "channel")
	require.NoError(t, err)

	now := time.Now()
	newPendingAttachment(t, s, "att_a1", alice, chID, now)
	newPendingAttachment(t, s, "att_a2", alice, chID, now)
	newPendingAttachment(t, s, "att_b1", bob, chID, now)
	newPendingAttachment(t, s, "att_o1", alice, otherID, now)

	// Someone else's upload, another channel's upload, unknown ids and
	// duplicates all fail the whole send without inserting the message.
	for _, ids := range [][]string{{"att_b1"}, {"att_o1"}, {"att_nope"}, {"att_a1", "att_a1"}} {
		_, _, err := s.SendMessageWithAttachments(chID, alice, "", nil, nil, nil, ids)
		require.ErrorIs(t, err, domain.ErrAttachmentUnavailable, ids)
	}
	msgs, err := s.GetMessages(chID, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Empty(t, msgs)

	msgID, _, err := s.SendMessageWithAttachments(chID, alice, "", nil, nil, nil, []string{"att_a2", "att_a1"})
	require.NoError(t, err)

	// Already attached: cannot be claimed again.
	_, _, err = s.SendMessageWithAttachments(chID, alice, "again", nil, nil, nil, []string{"att_a1"})
	require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)

	m, err := s.GetMessageByID(msgID)
	require.NoError(t, err)
	require.Len(t, m.Attachments, 2)
	require.Equal(t, "att_a2", m.Attachments[0].ID)
	require.Equal(t, "att_a1", m.Attachments[1].ID)
	require.Equal(t, domain.AttachmentAttached, m.Attachments[0].Status)
	require.Equal(t, 640, *m.Attachments[0].Width)
	require.NotNil(t, m.Attachments[0].AttachedAt)

	msgs, err = s.GetMessages(chID, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].Attachments, 2)

	since, err := s.GetMessagesSince(bob, 0, 50)
	require.NoError(t, err)
	var found bool
	for _, nm := range since {
		if nm.ID == msgID {
			found = true
			require.Len(t, nm.Attachments, 2)
		}
	}
	require.True(t, found)

	unread, err := s.GetUnreadMessages(bob, &chID, false, nil)
	require.NoError(t, err)
	require.Len(t, unread, 1)
	require.Len(t, unread[0].Attachments, 2)

	got, err := s.GetAttachments([]string{"att_a1", "att_b1", "att_missing"})
	require.NoError(t, err)
	require.Len(t, got, 2)

	// Pending delete: only the uploader, only in its channel, only while pending.
	_, err = s.DeletePendingAttachment("att_b1", alice, chID)
	require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)
	_, err = s.DeletePendingAttachment("att_a1", alice, chID)
	require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)
	del, err := s.DeletePendingAttachment("att_b1", bob, chID)
	require.NoError(t, err)
	require.Equal(t, "media/2026/12/att_b1", del.ObjectKey)
	_, err = s.GetAttachment("att_b1")
	require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)

	_, _, err = s.SendMessageWithAttachments(chID, alice, "x", nil, nil, nil, make([]string, domain.MaxAttachmentsPerMessage+1))
	require.Error(t, err)
}

func TestAttachmentsConcurrentBind(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	chID, err := s.CreateChannel("race", true, []string{alice}, "channel")
	require.NoError(t, err)
	newPendingAttachment(t, s, "att_r1", alice, chID, time.Now())

	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := s.SendMessageWithAttachments(chID, alice, "go", nil, nil, nil, []string{"att_r1"}); err == nil {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	require.Equal(t, 1, okCount)
	msgs, err := s.GetMessages(chID, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
}

func TestAttachmentsStaleSweep(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")
	chID, err := s.CreateChannel("sweep", true, []string{alice}, "channel")
	require.NoError(t, err)
	old := time.Now().Add(-48 * time.Hour)
	newPendingAttachment(t, s, "att_old", alice, chID, old)
	newPendingAttachment(t, s, "att_old_sent", alice, chID, old)
	newPendingAttachment(t, s, "att_new", alice, chID, time.Now())
	_, _, err = s.SendMessageWithAttachments(chID, alice, "", nil, nil, nil, []string{"att_old_sent"})
	require.NoError(t, err)

	stale, err := s.ListStalePendingAttachments(time.Now().Add(-24*time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	require.Equal(t, "att_old", stale[0].ID)

	require.NoError(t, s.DeleteAttachmentRow("att_old"))
	// Attached rows are kept, and a second delete reports nothing removed.
	require.ErrorIs(t, s.DeleteAttachmentRow("att_old_sent"), domain.ErrAttachmentUnavailable)
	require.ErrorIs(t, s.DeleteAttachmentRow("att_old"), domain.ErrAttachmentUnavailable)
	_, err = s.GetAttachment("att_old")
	require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)
	_, err = s.GetAttachment("att_old_sent")
	require.NoError(t, err)
}
