// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// MediaShares checks the public share links of attachments: one active link per
// attachment, and rows that outlive revocation and expiry.
func MediaShares(t *testing.T, open func(t *testing.T) domain.Store) {
	now := time.Now().UTC().Truncate(time.Second)
	type fixture struct {
		domain.Store
		alice, bob, att string
		channel         int64
	}
	setup := func(t *testing.T) fixture {
		s := open(t)
		alice, err := s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
		require.NoError(t, err)
		bob, err := s.UpsertIdentity("sub-bob", "bob", "Bob", "user", "user")
		require.NoError(t, err)
		ch, err := s.CreateChannel("share-test", true, []string{alice.ID, bob.ID}, "channel")
		require.NoError(t, err)
		att := fmt.Sprintf("att_%032x", time.Now().UnixNano())
		require.NoError(t, s.CreateAttachment(&domain.Attachment{
			ID: att, UploaderIdentityID: alice.ID, ChannelID: ch, Backend: "fs", ObjectKey: "media/" + att,
			Filename: "app.apk", ContentType: "application/zip", SizeBytes: 3, SHA256: "x",
		}))
		return fixture{s, alice.ID, bob.ID, att, ch}
	}
	send := func(t *testing.T, f fixture) {
		_, _, err := f.SendMessageWithAttachments(f.channel, f.alice, "file", nil, nil, nil, []string{f.att})
		require.NoError(t, err)
	}
	link := func(f fixture, token string, at time.Time, ttl time.Duration) domain.MediaShareLink {
		return domain.MediaShareLink{Token: token, AttachmentID: f.att, ChannelID: f.channel, CreatedBy: f.alice, CreatedAt: at, ExpiresAt: at.Add(ttl)}
	}

	t.Run("one active link", func(t *testing.T) {
		f := setup(t)
		_, err := f.CreateMediaShareLink(link(f, "t0", now, time.Hour), false)
		require.ErrorIs(t, err, domain.ErrAttachmentUnavailable, "not sent yet")
		send(t, f)
		_, err = f.ActiveMediaShareLink(f.att, now)
		require.ErrorIs(t, err, domain.ErrMediaShareNotFound)

		_, err = f.CreateMediaShareLink(link(f, "t1", now, time.Hour), false)
		require.NoError(t, err)
		existing, err := f.CreateMediaShareLink(link(f, "t2", now, 2*time.Hour), false)
		require.ErrorIs(t, err, domain.ErrMediaShareExists)
		require.Equal(t, "t1", existing.Token)
		_, err = f.GetMediaShareLink("t2")
		require.ErrorIs(t, err, domain.ErrMediaShareNotFound)

		second := link(f, "t2", now.Add(time.Minute), 2*time.Hour)
		second.CreatedBy = f.bob
		_, err = f.CreateMediaShareLink(second, true)
		require.NoError(t, err)
		active, err := f.ActiveMediaShareLink(f.att, now.Add(time.Minute))
		require.NoError(t, err)
		require.Equal(t, "t2", active.Token)
		require.Equal(t, f.bob, active.CreatedBy)
		require.True(t, active.ExpiresAt.Equal(second.ExpiresAt))

		old, err := f.GetMediaShareLink("t1")
		require.NoError(t, err)
		require.Equal(t, f.bob, old.RevokedBy)
		require.True(t, old.RevokedAt.Equal(second.CreatedAt))
	})

	t.Run("audit rows stay", func(t *testing.T) {
		f := setup(t)
		send(t, f)
		_, err := f.CreateMediaShareLink(link(f, "expired", now, time.Hour), false)
		require.NoError(t, err)
		later := now.Add(time.Hour)
		_, err = f.ActiveMediaShareLink(f.att, later)
		require.ErrorIs(t, err, domain.ErrMediaShareNotFound, "expired at exactly expires_at")
		require.ErrorIs(t, f.RevokeMediaShareLink(f.att, f.bob, later), domain.ErrMediaShareNotFound)

		_, err = f.CreateMediaShareLink(link(f, "revoked", later, time.Hour), false)
		require.NoError(t, err, "an expired link doesn't block a new one")
		require.NoError(t, f.RevokeMediaShareLink(f.att, f.bob, later.Add(time.Minute)))
		require.ErrorIs(t, f.RevokeMediaShareLink(f.att, f.bob, later.Add(time.Minute)), domain.ErrMediaShareNotFound)

		all, err := f.ListMediaShareLinks()
		require.NoError(t, err)
		require.Len(t, all, 2)
		require.Equal(t, "expired", all[0].Token)
		require.Nil(t, all[0].RevokedAt)
		require.Empty(t, all[0].RevokedBy)
		require.Equal(t, "revoked", all[1].Token)
		require.Equal(t, f.alice, all[1].CreatedBy)
		require.Equal(t, f.channel, all[1].ChannelID)
		require.True(t, all[1].CreatedAt.Equal(later))
		require.Equal(t, f.bob, all[1].RevokedBy)
		require.True(t, all[1].RevokedAt.Equal(later.Add(time.Minute)))
	})

	t.Run("concurrent creates", func(t *testing.T) {
		f := setup(t)
		send(t, f)
		errs := make([]error, 8)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = f.CreateMediaShareLink(link(f, fmt.Sprintf("c%d", i), now, time.Hour), false)
			}()
		}
		wg.Wait()
		created := 0
		for _, err := range errs {
			if err == nil {
				created++
			} else {
				require.True(t, errors.Is(err, domain.ErrMediaShareExists), "%v", err)
			}
		}
		require.Equal(t, 1, created)
	})
}
