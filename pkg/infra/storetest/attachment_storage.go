// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// AttachmentStorage checks what storage accounting reads of the stored files.
func AttachmentStorage(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	alice, err := s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	ch, err := s.CreateChannel("storage-test", true, []string{alice.ID}, "channel")
	require.NoError(t, err)

	n := time.Now().UnixNano()
	upload := func(contentType string) string {
		n++
		id := fmt.Sprintf("att_%032x", n)
		require.NoError(t, s.CreateAttachment(&domain.Attachment{
			ID: id, UploaderIdentityID: alice.ID, ChannelID: ch, Backend: "fs", ObjectKey: "media/" + id,
			Filename: "file.bin", ContentType: contentType, SizeBytes: 100, SHA256: "x",
		}))
		return id
	}
	send := func(id, body string, metadata *string) {
		_, _, err := s.SendMessageWithAttachments(ch, alice.ID, body, nil, nil, metadata, []string{id})
		require.NoError(t, err)
	}
	stored := func() map[string]domain.StoredAttachment {
		rows, err := s.AttachmentStorage(ctx, now)
		require.NoError(t, err)
		out := map[string]domain.StoredAttachment{}
		for _, a := range rows {
			out[a.ID] = a
		}
		return out
	}

	pending, plain, shared, inCard := upload("video/mp4"), upload("video/mp4"), upload("video/mp4"), upload("image/png")
	send(plain, "", nil)
	send(shared, "", nil)
	card := `{"a2ui_card":{"media":"attachment:` + inCard + `"}}`
	send(inCard, "card", &card)
	_, err = s.CreateMediaShareLink(domain.MediaShareLink{Token: "t", AttachmentID: shared, ChannelID: ch, CreatedBy: alice.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, false)
	require.NoError(t, err)

	got := stored()
	require.Len(t, got, 4)
	require.True(t, got[pending].Pending)
	require.True(t, got[shared].Shared)
	require.False(t, got[shared].InCard)
	require.True(t, got[inCard].InCard)
	p := got[plain]
	require.False(t, p.Pending || p.Shared || p.InCard || p.Unmeasured)
	require.Equal(t, int64(100), p.Bytes)

	rows, err := s.AttachmentStorage(ctx, now.Add(2*time.Hour))
	require.NoError(t, err)
	for _, a := range rows {
		require.False(t, a.Shared, "the link has expired")
	}

	// Posters count once their size is known; imported models start unmeasured.
	imported := fmt.Sprintf("att_%032x", n+1)
	require.NoError(t, s.(domain.BackupStore).ImportAttachment(domain.Attachment{
		ID: imported, UploaderIdentityID: alice.ID, ChannelID: ch, Backend: "fs", ObjectKey: "media/model",
		Filename: "part.stl", ContentType: "model/stl", SizeBytes: 100, SHA256: "x", CreatedAt: now, AttachedAt: &now,
	}))
	require.True(t, stored()[imported].Unmeasured)
	files, err := s.ListUnmeasuredFiles(ctx, "fs", 10)
	require.NoError(t, err)
	require.Equal(t, []domain.UnmeasuredFile{{Kind: domain.FilePoster, ID: imported, ObjectKey: "media/model"}}, files)
	require.NoError(t, s.SetFileBytes(ctx, domain.FilePoster, imported, 7))
	require.False(t, stored()[imported].Unmeasured)
	require.Equal(t, int64(107), stored()[imported].Bytes)

	bytes, unmeasured, err := s.CustomMediaStorage(ctx)
	require.NoError(t, err)
	require.Zero(t, bytes)
	require.Zero(t, unmeasured)
}
