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

// Provisioning checks channels that a service creates for a person: replays,
// the revision, the lasting mark of the first use and the conditional archive.
// open returns an empty store.
func Provisioning(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	person, err := s.UpsertIdentity("sub-p", "person", "Person", "user", "user")
	require.NoError(t, err)
	other, err := s.UpsertIdentity("sub-o", "other", "Other", "user", "user")
	require.NoError(t, err)

	key := func(op, k string) domain.ProvisionKey {
		return domain.ProvisionKey{CallerID: "svc", ActorIssuer: "https://id", ActorSubject: "sub-p", TeamID: "t1", Operation: op, Key: k}
	}
	request := func(k, hash, name string) domain.NewProvisionedChannel {
		return domain.NewProvisionedChannel{
			Key: key(domain.OpChannelCreate, k), RequestHash: hash, Name: name, DisplayName: "Label",
			Access: domain.ChannelAccess{Audience: domain.AudienceMembers}, ProjectID: "prj-1", CreatorID: person.ID,
			Response: func(ch *domain.Channel) (int, string, error) {
				return 201, fmt.Sprintf("%s@%d", ch.UUID, ch.Revision), nil
			},
		}
	}
	create := func(t *testing.T, name string) *domain.Channel {
		t.Helper()
		_, ch, err := s.ProvisionChannel(request("k-"+name, "h", name))
		require.NoError(t, err)
		require.NotNil(t, ch)
		return ch
	}
	archive := func(ch *domain.Channel, k, createKey string, revision int64) (bool, error) {
		return s.ArchiveIfUnused(domain.ConditionalArchive{
			Key: key(domain.OpChannelArchive, k), RequestHash: "h", ChannelUUID: ch.UUID, CreateKey: key(domain.OpChannelCreate, createKey),
			Revision: revision, ArchivedBy: "person", Status: 200, Response: "{}",
		})
	}
	now := func(t *testing.T, id int64) *domain.Channel {
		t.Helper()
		ch, err := s.GetChannelByID(id)
		require.NoError(t, err)
		return ch
	}

	t.Run("create and replay", func(t *testing.T) {
		in := request("k1", "h1", "orbit")
		in.MemberIDs = []string{other.ID}
		in.Agents = []domain.NewAgentIdentity{{Username: "orbit-lead", DisplayName: "orbit-lead"}}
		rec, ch, err := s.ProvisionChannel(in)
		require.NoError(t, err)
		require.EqualValues(t, 1, ch.Revision)
		require.Equal(t, "prj-1", ch.ProjectID)
		require.Equal(t, domain.ChannelAccess{Audience: domain.AudienceMembers}, ch.Access())
		require.Equal(t, *ch, *now(t, ch.ID))
		lead, err := s.GetIdentityByUsername("orbit-lead")
		require.NoError(t, err)
		require.Equal(t, []string{"mtls:orbit-lead", "agent"}, []string{lead.AuthID, lead.Type})
		for _, id := range []string{person.ID, other.ID, lead.ID} {
			ok, err := s.IsChannelMember(ch.ID, id)
			require.NoError(t, err)
			require.True(t, ok)
		}

		// The answer stays the one of the creation, whatever happened since.
		require.NoError(t, s.RenameChannel(ch.ID, "orbit-2"))
		again, none, err := s.ProvisionChannel(in)
		require.NoError(t, err)
		require.Nil(t, none)
		require.Equal(t, rec, again)
		require.Equal(t, ch.UUID+"@1", again.ResponseJSON)

		in.RequestHash = "h2"
		_, _, err = s.ProvisionChannel(in)
		require.ErrorIs(t, err, domain.ErrProvisionConflict)

		// Every part of the key counts.
		for i, change := range []func(*domain.ProvisionKey){
			func(k *domain.ProvisionKey) { k.CallerID = "svc2" }, func(k *domain.ProvisionKey) { k.ActorIssuer = "https://id2" },
			func(k *domain.ProvisionKey) { k.ActorSubject = "x" }, func(k *domain.ProvisionKey) { k.TeamID = "t2" },
			func(k *domain.ProvisionKey) { k.Operation = domain.OpChannelArchive },
		} {
			k := in.Key
			change(&k)
			rec, err := s.GetProvisionRecord(k)
			require.NoError(t, err)
			require.Nil(t, rec, "%d", i)
		}
	})

	t.Run("a refused creation leaves nothing", func(t *testing.T) {
		create(t, "taken")
		in := request("k-new", "h", "taken")
		in.Agents = []domain.NewAgentIdentity{{Username: "ghost"}}
		_, _, err := s.ProvisionChannel(in)
		require.ErrorIs(t, err, domain.ErrChannelExists)

		in = request("k-new", "h", "never")
		in.Agents = []domain.NewAgentIdentity{{Username: "ghost"}}
		in.Response = func(*domain.Channel) (int, string, error) { return 0, "", errors.New("no") }
		_, _, err = s.ProvisionChannel(in)
		require.Error(t, err)
		_, err = s.GetChannelByName("never")
		require.ErrorIs(t, err, domain.ErrChannelNotFound)
		_, err = s.GetIdentityByUsername("ghost")
		require.Error(t, err)
		rec, err := s.GetProvisionRecord(in.Key)
		require.NoError(t, err)
		require.Nil(t, rec)
	})

	t.Run("revision", func(t *testing.T) {
		ch := create(t, "revised")
		parent := create(t, "revised-parent")
		want := ch.Revision
		step := func(name string, change func() error) {
			t.Helper()
			require.NoError(t, change(), name)
			got := now(t, ch.ID).Revision
			require.Greater(t, got, want, name)
			want = got
			_, err := archive(ch, "k-"+name, "k-revised", 1)
			require.ErrorIs(t, err, domain.ErrProvisionChanged, name)
		}
		step("rename", func() error { return s.RenameChannel(ch.ID, "revised-2") })
		step("display name", func() error { return s.SetChannelDisplayName(ch.ID, "New") })
		step("team", func() error { return s.SetChannelTeam(ch.ID, "t1") })
		step("public", func() error { return s.SetChannelPublic(ch.ID, true) })
		step("audience", func() error {
			return s.SetChannelProvisioning(ch.ID, domain.ChannelAccess{Audience: domain.AudienceTeam, TeamID: "t1"}, "prj-1")
		})
		step("alias", func() error { return s.AddChannelAlias(ch.ID, "revised-alias") })
		step("no alias", func() error { return s.RemoveChannelAlias("revised-alias") })
		step("archive", func() error { _, err := s.SetChannelArchived(ch.ID, true, "person"); return err })
		step("unarchive", func() error { _, err := s.SetChannelArchived(ch.ID, false, ""); return err })

		// Neither the same values again nor use change the revision.
		require.NoError(t, s.SetChannelDisplayName(ch.ID, "New"))
		_, _, err := s.SendMessage(ch.ID, person.ID, "hi", nil, nil, nil)
		require.NoError(t, err)
		require.NoError(t, s.AddChannelMember(ch.ID, other.ID))
		require.Equal(t, want, now(t, ch.ID).Revision)
		require.EqualValues(t, 1, now(t, parent.ID).Revision)
	})

	t.Run("any use lasts", func(t *testing.T) {
		for name, use := range map[string]func(ch *domain.Channel) error{
			"message": func(ch *domain.Channel) error {
				_, _, err := s.SendMessage(ch.ID, person.ID, "hi", nil, nil, nil)
				return err
			},
			"pending-attachment": func(ch *domain.Channel) error {
				id := "att-" + ch.Name
				if err := s.CreateAttachment(&domain.Attachment{
					ID: id, ChannelID: ch.ID, UploaderIdentityID: person.ID, Status: domain.AttachmentPending, Filename: "a", ContentType: "image/png", CreatedAt: time.Now(),
				}); err != nil {
					return err
				}
				_, err := s.DeletePendingAttachment(id, person.ID, ch.ID)
				return err
			},
			"join": func(ch *domain.Channel) error { return s.AddChannelMember(ch.ID, other.ID) },
			"sub-channel": func(ch *domain.Channel) error {
				_, err := s.CreateSubChannel(ch.ID, ch.Name+"-lab", "", false, person.ID, []string{person.ID})
				return err
			},
		} {
			ch := create(t, "use-"+name)
			require.NoError(t, use(ch), name)
			require.EqualValues(t, 1, now(t, ch.ID).Revision, name)
			_, err := archive(ch, "c-"+name, "k-use-"+name, 1)
			require.ErrorIs(t, err, domain.ErrProvisionInUse, name)
			require.False(t, now(t, ch.ID).IsArchived(), name)
		}
	})

	t.Run("archive", func(t *testing.T) {
		ch := create(t, "unused")
		for _, k := range []string{"k-taken", "k-none"} {
			_, err := archive(ch, "c1", k, 1)
			require.ErrorIs(t, err, domain.ErrProvisionChanged)
		}
		_, err := archive(ch, "c1", "k-unused", 2)
		require.ErrorIs(t, err, domain.ErrProvisionChanged)
		require.False(t, now(t, ch.ID).IsArchived())

		already, err := archive(ch, "c1", "k-unused", 1)
		require.NoError(t, err)
		require.False(t, already)
		got := now(t, ch.ID)
		require.True(t, got.IsArchived())
		require.Equal(t, "prj-1", got.ProjectID)
		for _, k := range []string{"c1", "c2"} { // a replay, and a second cleanup
			already, err = archive(ch, k, "k-unused", 1)
			require.NoError(t, err)
			require.True(t, already)
		}
		require.EqualValues(t, 2, now(t, ch.ID).Revision)

		// Nothing gets in any more, until somebody unarchives it.
		_, _, err = s.SendMessage(ch.ID, person.ID, "late", nil, nil, nil)
		require.ErrorIs(t, err, domain.ErrChannelArchived)
		require.ErrorIs(t, s.AddChannelMember(ch.ID, other.ID), domain.ErrChannelArchived)
		_, err = s.CreateSubChannel(ch.ID, "unused-late", "", false, person.ID, nil)
		require.ErrorIs(t, err, domain.ErrChannelArchived)
		_, err = s.SetChannelArchived(ch.ID, false, "")
		require.NoError(t, err)
		_, _, err = s.SendMessage(ch.ID, person.ID, "back", nil, nil, nil)
		require.NoError(t, err)
	})

	t.Run("at the same time", func(t *testing.T) {
		var wg sync.WaitGroup
		created := make([]*domain.Channel, 8)
		records := make([]*domain.ProvisionRecord, 8)
		errs := make([]error, 8)
		for i := range created {
			wg.Go(func() { records[i], created[i], errs[i] = s.ProvisionChannel(request("k-race", "h", "race")) })
		}
		wg.Wait()
		n := 0
		for i := range created {
			require.NoError(t, errs[i])
			require.Equal(t, records[0], records[i])
			if created[i] != nil {
				n++
			}
		}
		require.Equal(t, 1, n)

		// Either the message or the cleanup wins, never both.
		for i := range 10 {
			ch := create(t, fmt.Sprintf("fight-%d", i))
			var sent, cleaned error
			wg.Go(func() { _, _, sent = s.SendMessage(ch.ID, person.ID, "hi", nil, nil, nil) })
			wg.Go(func() { _, cleaned = archive(ch, "c-"+ch.Name, "k-"+ch.Name, 1) })
			wg.Wait()
			if sent == nil {
				require.ErrorIs(t, cleaned, domain.ErrProvisionInUse)
			} else {
				require.ErrorIs(t, sent, domain.ErrChannelArchived)
				require.NoError(t, cleaned)
			}
			require.Equal(t, cleaned == nil, now(t, ch.ID).IsArchived())
		}
	})
}
