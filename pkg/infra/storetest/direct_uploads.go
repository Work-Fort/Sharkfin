// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// DirectUploads checks the life of a direct upload and what the end of a row
// queues for deletion, also by a cascade. db is the store's own database.
func DirectUploads(t *testing.T, s domain.Store, db *sql.DB) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	alice, err := s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	channel := func(name string) int64 {
		id, err := s.CreateChannel(name, true, []string{alice.ID}, "channel")
		require.NoError(t, err)
		return id
	}
	n := time.Now().UnixNano()
	start := func(ch int64) domain.DirectUpload {
		n++
		width := 7
		u := domain.DirectUpload{
			ID: fmt.Sprintf("upl_%d", n), AttachmentID: fmt.Sprintf("att_%032x", n), UploaderIdentityID: alice.ID, ChannelID: ch, Backend: "s3",
			Filename: "a.png", DeclaredType: "image/png", SizeBytes: 100, Width: &width, CreatedAt: now, ExpiresAt: now.Add(time.Hour), LateAt: now.Add(25 * time.Hour),
		}
		u.StagingKey, u.ObjectKey = "pending/"+u.ID, "blobs/"+u.AttachmentID
		require.NoError(t, s.CreateDirectUpload(ctx, u))
		return u
	}
	attachment := func(u domain.DirectUpload) *domain.Attachment {
		return &domain.Attachment{ID: u.AttachmentID, UploaderIdentityID: u.UploaderIdentityID, ChannelID: u.ChannelID, Backend: u.Backend,
			ObjectKey: u.ObjectKey, Filename: u.Filename, ContentType: "image/png", SizeBytes: u.SizeBytes, CreatedAt: now}
	}
	due := func(at time.Time) []string {
		list, err := s.DueObjectDeletions(ctx, "s3", at, 0, 100)
		require.NoError(t, err)
		out := []string{}
		for _, d := range list {
			out = append(out, d.ObjectKey)
		}
		return out
	}
	ch := channel("direct")

	u := start(ch)
	got, err := s.GetDirectUpload(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 7, *got.Width)
	require.True(t, got.ExpiresAt.Equal(u.ExpiresAt))
	require.Nil(t, got.CommittedAt)
	_, err = s.GetDirectUpload(ctx, "upl_none")
	require.ErrorIs(t, err, domain.ErrDirectUploadNotFound)

	// One commit wins. It stays repeatable until the row expires.
	require.ErrorIs(t, s.CommitDirectUpload(ctx, u.ID, attachment(u), u.ExpiresAt), domain.ErrDirectUploadNotFound, "expired")
	require.NoError(t, s.CommitDirectUpload(ctx, u.ID, attachment(u), now))
	require.ErrorIs(t, s.CommitDirectUpload(ctx, u.ID, attachment(u), now), domain.ErrDirectUploadCommitted)
	require.NoError(t, s.DeleteDirectUpload(ctx, u.ID), "only an open one is forgotten")
	unsettled, err := s.ListUnsettledDirectUploads(ctx, 10)
	require.NoError(t, err)
	require.Len(t, unsettled, 1)
	expire := func(at time.Time) int {
		n, err := s.ExpireDirectUploads(ctx, at, 10)
		require.NoError(t, err)
		return n
	}
	require.Zero(t, expire(u.ExpiresAt), "the quota doesn't know of it yet")
	require.NoError(t, s.SettleDirectUpload(ctx, u.ID))
	require.Zero(t, expire(u.ExpiresAt.Add(-time.Second)))
	require.Equal(t, 1, expire(u.ExpiresAt))
	// Only the staging key goes, now and once more for a late upload.
	require.Empty(t, due(now))
	require.Equal(t, []string{u.StagingKey}, due(u.ExpiresAt))
	require.NoError(t, s.ForgetObjectDeletions(ctx, "s3", u.StagingKey, u.ExpiresAt))
	require.Empty(t, due(u.ExpiresAt))
	require.Equal(t, []string{u.StagingKey}, due(u.LateAt))
	require.NoError(t, s.ForgetObjectDeletions(ctx, "s3", u.StagingKey, u.LateAt))

	// The row of an attachment queues its file, with its size.
	_, err = s.DeletePendingAttachment(u.AttachmentID, alice.ID, ch)
	require.NoError(t, err)
	size, err := s.UnusedFileBytes(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 100, size)
	require.Equal(t, []string{u.ObjectKey}, due(now))
	_, err = s.DueObjectDeletions(ctx, "other", now, 0, 10)
	require.NoError(t, err)
	require.NoError(t, s.ForgetObjectDeletions(ctx, "s3", u.ObjectKey, now))

	// An open upload may have left a copy, which goes unless something uses it.
	u = start(ch)
	require.Equal(t, 1, expire(u.ExpiresAt))
	require.ElementsMatch(t, []string{u.StagingKey, u.ObjectKey}, due(u.ExpiresAt))
	require.NoError(t, s.CreateAttachment(attachment(u)))
	require.Equal(t, []string{u.StagingKey}, due(u.ExpiresAt), "the attachment uses the file")
	require.NoError(t, s.ForgetObjectDeletions(ctx, "s3", u.StagingKey, u.LateAt))

	// A cascade takes the rows, and loses no object.
	gone := channel("gone")
	open, pending, sent := start(gone), start(gone), start(gone)
	for _, c := range []domain.DirectUpload{pending, sent} {
		require.NoError(t, s.CommitDirectUpload(ctx, c.ID, attachment(c), now))
	}
	_, _, err = s.SendMessageWithAttachments(gone, alice.ID, "hi", nil, nil, nil, []string{sent.AttachmentID})
	require.NoError(t, err)
	for _, from := range []string{"channel_members WHERE channel_id", "messages WHERE channel_id", "channels WHERE id"} {
		_, err = db.Exec(fmt.Sprintf("DELETE FROM %s = %d", from, gone))
		require.NoError(t, err)
	}
	_, err = s.GetDirectUpload(ctx, open.ID)
	require.ErrorIs(t, err, domain.ErrDirectUploadNotFound)
	require.ElementsMatch(t, []string{pending.ObjectKey, sent.ObjectKey}, due(now))
	all := map[string]bool{}
	for _, key := range due(now.Add(time.Hour)) {
		all[key] = true
	}
	require.Equal(t, map[string]bool{
		open.StagingKey: true, open.ObjectKey: true, pending.StagingKey: true, pending.ObjectKey: true, sent.StagingKey: true, sent.ObjectKey: true,
	}, all)
}

// MediaBlobs checks the storage backend in the database.
func MediaBlobs(t *testing.T, s media.Store) {
	ctx := t.Context()
	files := s.(media.RangeGetter)
	get := func(key, ranges, match string) (int, string, string) {
		o, err := files.Get(ctx, key, ranges, match)
		require.NoError(t, err)
		if o.Body == nil {
			return o.Status, "", o.ContentRange
		}
		data, err := io.ReadAll(o.Body)
		require.NoError(t, err)
		require.EqualValues(t, len(data), o.ContentLength)
		return o.Status, string(data), o.ContentRange
	}
	const chunk = 1 << 20
	data := strings.Repeat("0123456789abcde\n", (2*chunk+chunk/2)/16) // over three rows
	require.NoError(t, s.Put(ctx, "media/a", strings.NewReader(data), int64(len(data)), "text/plain"))
	size := len(data)
	for _, c := range []struct {
		header     string
		status     int
		start, end int
	}{
		{"", 200, 0, size},
		{"bytes=0-4", 206, 0, 5},
		{fmt.Sprintf("bytes=%d-%d", chunk-3, chunk+2), 206, chunk - 3, chunk + 3}, // over a row's end
		{fmt.Sprintf("bytes=%d-%d", chunk, 2*chunk-1), 206, chunk, 2 * chunk},
		{fmt.Sprintf("bytes=%d-", size-9), 206, size - 9, size},
		{"bytes=-7", 206, size - 7, size},
		{"bytes=5-999999999", 206, 5, size},
		{"bytes=0-1,4-5", 200, 0, size},
		{"bytes=4-2", 200, 0, size},
		{"lines=1-2", 200, 0, size},
		{"bytes=x-", 200, 0, size},
	} {
		status, body, contentRange := get("media/a", c.header, "")
		require.Equal(t, c.status, status, c.header)
		require.True(t, body == data[c.start:c.end], c.header)
		if status == 206 {
			require.Equal(t, fmt.Sprintf("bytes %d-%d/%d", c.start, c.end-1, size), contentRange)
		}
	}
	status, _, contentRange := get("media/a", fmt.Sprintf("bytes=%d-", size), "")
	require.Equal(t, 416, status)
	require.Equal(t, fmt.Sprintf("bytes */%d", size), contentRange)
	o, err := files.Get(ctx, "media/a", "", "")
	require.NoError(t, err)
	status, _, _ = get("media/a", "", o.ETag)
	require.Equal(t, 304, status)

	// A failed write leaves the old file, a finished one replaces it.
	require.Error(t, s.Put(ctx, "media/a", strings.NewReader("short"), 9, ""))
	require.Error(t, s.Put(ctx, "media/a", io.MultiReader(strings.NewReader("x"), failing{}), -1, ""))
	_, body, _ := get("media/a", "bytes=0-3", "")
	require.Equal(t, "0123", body)
	require.NoError(t, s.Put(ctx, "media/a", bytes.NewReader([]byte("new")), 3, ""))
	_, body, _ = get("media/a", "", "")
	require.Equal(t, "new", body)

	require.NoError(t, s.Delete(ctx, "media/a"))
	require.NoError(t, s.Delete(ctx, "media/a"), "a missing file is no error")
	_, err = files.Get(ctx, "media/a", "", "")
	require.ErrorIs(t, err, media.ErrNotFound)
	for _, key := range []string{"", "/a", "../a", `a\b`} {
		require.ErrorIs(t, s.Put(ctx, key, strings.NewReader(""), 0, ""), media.ErrInvalidKey, key)
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, context.Canceled }
