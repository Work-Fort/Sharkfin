// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ImportData inserts backup data into the store in dependency order.
// If force is false, it refuses to import into a non-empty database.
// If force is true and the database is non-empty, it wipes all data first.
func ImportData(s BackupStore, b *Backup, force bool) error {
	if b.Version != 1 {
		return fmt.Errorf("unsupported backup version: %d", b.Version)
	}

	empty, err := s.IsEmpty()
	if err != nil {
		return fmt.Errorf("check empty: %w", err)
	}
	if !empty {
		if !force {
			return fmt.Errorf("database is not empty; use --force to overwrite")
		}
		if err := s.WipeAll(); err != nil {
			return fmt.Errorf("wipe existing data: %w", err)
		}
	}

	// 1. Identities (formerly Users)
	identityIDByName := make(map[string]string, len(b.Users))
	for _, u := range b.Users {
		identityType := u.Type
		if identityType == "" {
			identityType = "user"
		}
		role := u.Role
		if role == "" {
			role = "user"
		}
		upsert := s.UpsertIdentity
		if u.External {
			upsert = s.UpsertExternalIdentity
		}
		ident, err := upsert(importAuthID(u.AuthID, u.Username, identityType), u.Username, u.Username, identityType, role)
		if err != nil {
			return fmt.Errorf("import identity %s: %w", u.Username, err)
		}
		for _, in := range u.SignIns {
			if err := s.RecordExternalSignIn(domain.ExternalSignIn{IdentityID: ident.ID, AuthID: in.AuthID, Issuer: in.Issuer, Subject: in.Subject}); err != nil {
				return fmt.Errorf("import identity %s: %w", u.Username, err)
			}
		}
		identityIDByName[u.Username] = ident.ID
	}

	// 2. Custom roles (skip built-in, they are seeded by migrations)
	for _, r := range b.Roles {
		if r.BuiltIn {
			continue
		}
		if err := s.CreateRole(r.Name); err != nil {
			return fmt.Errorf("create role %q: %w", r.Name, err)
		}
	}

	// 3. Role permissions (grant non-default permissions)
	// First, collect the current default permissions for each role.
	defaultPerms := make(map[string]map[string]bool)
	for _, r := range b.Roles {
		existing, err := s.GetRolePermissions(r.Name)
		if err != nil {
			// Role might not exist yet if it failed; skip gracefully.
			continue
		}
		permSet := make(map[string]bool, len(existing))
		for _, p := range existing {
			permSet[p] = true
		}
		defaultPerms[r.Name] = permSet
	}

	for roleName, perms := range b.RolePermissions {
		defaults := defaultPerms[roleName]
		for _, perm := range perms {
			if defaults != nil && defaults[perm] {
				continue // already granted by migration seed
			}
			if err := s.GrantPermission(roleName, perm); err != nil {
				return fmt.Errorf("grant %q to %q: %w", perm, roleName, err)
			}
		}
	}

	// 4. Channels (non-DM)
	channelIDByName := make(map[string]int64)
	hasChannel := make(map[string]bool) // identity IDs with a membership
	for _, ch := range b.Channels {
		memberNames := b.ChannelMembers[ch.Name]
		memberIDs := make([]string, 0, len(memberNames))
		for _, name := range memberNames {
			if id, ok := identityIDByName[name]; ok {
				memberIDs = append(memberIDs, id)
				hasChannel[id] = true
			}
		}

		// Check if a channel with this name was pre-seeded (e.g. "general" is
		// seeded on first boot by both the SQLite and Postgres stores). If so,
		// reuse the existing channel rather than trying to create a duplicate.
		var chID int64
		if existing, err := s.GetChannelByName(ch.Name); err == nil {
			// Pre-seeded channel found — take the backup's visibility and add
			// any members that aren't already there.
			chID = existing.ID
			if err := s.SetChannelPublic(chID, ch.Public); err != nil {
				return fmt.Errorf("restore channel visibility %q: %w", ch.Name, err)
			}
			if ch.UUID != "" {
				if err := s.SetChannelUUID(chID, ch.UUID); err != nil {
					return fmt.Errorf("restore channel uuid %q: %w", ch.Name, err)
				}
			}
			for _, memberID := range memberIDs {
				// AddChannelMember is idempotent on most backends; ignore
				// duplicate-member errors to keep import resilient.
				_ = s.AddChannelMember(chID, memberID)
			}
		} else {
			// One with an audience is private until that is restored below.
			chID, err = s.CreateChannel(ch.Name, ch.Public && ch.Audience == "", memberIDs, ch.Type)
			if err != nil {
				return fmt.Errorf("create channel %q: %w", ch.Name, err)
			}
			if ch.UUID != "" {
				if err := s.SetChannelUUID(chID, ch.UUID); err != nil {
					return fmt.Errorf("restore channel uuid %q: %w", ch.Name, err)
				}
			}
		}
		channelIDByName[ch.Name] = chID
		if ch.Parent != "" {
			continue // 4a sets the label, and the team is the parent's
		}
		if ch.DisplayName != "" {
			if err := s.SetChannelDisplayName(chID, ch.DisplayName); err != nil {
				return fmt.Errorf("restore channel display name %q: %w", ch.Name, err)
			}
		}
		if ch.TeamID != "" {
			if err := s.SetChannelTeam(chID, ch.TeamID); err != nil {
				return fmt.Errorf("restore channel team %q: %w", ch.Name, err)
			}
		}
	}

	// 4a. Parents (after every channel exists: a sub-channel can come first).
	for _, ch := range b.Channels {
		if ch.Parent == "" {
			continue
		}
		parentID, ok := channelIDByName[ch.Parent]
		if !ok {
			return fmt.Errorf("channel %q: parent %q is not in the backup", ch.Name, ch.Parent)
		}
		if err := s.ImportChannelParent(channelIDByName[ch.Name], parentID, ch.DisplayName); err != nil {
			return fmt.Errorf("restore parent of channel %q: %w", ch.Name, err)
		}
	}

	// 4a'. Audiences and projects.
	for _, ch := range b.Channels {
		if ch.Audience == "" && ch.ProjectID == "" {
			continue
		}
		access := domain.ChannelAccess{Public: ch.Public, Audience: ch.Audience, TeamID: ch.AudienceTeamID}
		if err := s.SetChannelProvisioning(channelIDByName[ch.Name], access, ch.ProjectID); err != nil {
			return fmt.Errorf("restore audience of channel %q: %w", ch.Name, err)
		}
	}

	// 4b. Channel aliases (after every channel exists so collisions are real).
	for _, ch := range b.Channels {
		for _, alias := range ch.Aliases {
			if err := s.AddChannelAlias(channelIDByName[ch.Name], alias); err != nil {
				return fmt.Errorf("restore channel alias %q for %q: %w", alias, ch.Name, err)
			}
		}
	}

	// 4c. Archived channels.
	for _, ch := range b.Channels {
		if ch.ArchivedAt == nil {
			continue
		}
		if err := s.ImportChannelArchived(channelIDByName[ch.Name], *ch.ArchivedAt, ch.ArchivedBy); err != nil {
			return fmt.Errorf("restore archived channel %q: %w", ch.Name, err)
		}
	}

	// 5. DMs
	for _, dm := range b.DMs {
		identity1ID, ok1 := identityIDByName[dm.User1]
		identity2ID, ok2 := identityIDByName[dm.User2]
		if !ok1 || !ok2 {
			return fmt.Errorf("dm identities not found: %q, %q", dm.User1, dm.User2)
		}
		hasChannel[identity1ID], hasChannel[identity2ID] = true, true
		chName, _, err := s.OpenDM(identity1ID, identity2ID, dm.User2)
		if err != nil {
			return fmt.Errorf("open dm %q<->%q: %w", dm.User1, dm.User2, err)
		}
		// Look up the actual channel ID.
		ch, err := s.GetChannelByName(chName)
		if err != nil {
			return fmt.Errorf("get dm channel %q: %w", chName, err)
		}
		if err := s.SetChannelUUID(ch.ID, dm.UUID); err != nil {
			return fmt.Errorf("restore dm uuid %q: %w", chName, err)
		}
		channelIDByName[dm.ChannelName] = ch.ID
	}

	// 5a. Members who marked a channel or DM critical.
	for name, members := range b.CriticalMembers {
		chID, ok := channelIDByName[name]
		if !ok {
			return fmt.Errorf("critical members: channel %q is not in the backup", name)
		}
		for _, m := range members {
			identityID, ok := identityIDByName[m.Username]
			if !ok {
				return fmt.Errorf("critical members of %q: identity %q is not in the backup", name, m.Username)
			}
			if err := s.SetChannelNotifyLevel(chID, identityID, m.NotifyLevel); err != nil {
				return fmt.Errorf("restore notify level of %q in %q: %w", m.Username, name, err)
			}
			if err := s.SetChannelNotifyCritical(chID, identityID, true); err != nil {
				return fmt.Errorf("restore critical flag of %q in %q: %w", m.Username, name, err)
			}
		}
	}

	// 6. Messages (in order, mapping export ID -> real ID for threads)
	exportIDToRealID := make(map[int]int64, len(b.Messages))
	for _, msg := range b.Messages {
		chID, ok := channelIDByName[msg.Channel]
		if !ok {
			return fmt.Errorf("channel not found for message: %q", msg.Channel)
		}
		identityID, ok := identityIDByName[msg.From]
		if !ok {
			return fmt.Errorf("identity not found for message: %q", msg.From)
		}

		var threadID *int64
		if msg.ThreadID != nil {
			if realID, ok := exportIDToRealID[*msg.ThreadID]; ok {
				threadID = &realID
			}
		}

		// Resolve mention usernames to identity IDs.
		var mentionIDs []string
		for _, mention := range msg.Mentions {
			if id, ok := identityIDByName[mention]; ok {
				mentionIDs = append(mentionIDs, id)
			}
		}

		realID, err := s.ImportMessage(chID, identityID, msg.Body, threadID, mentionIDs, msg.CreatedAt, msg.Seq, msg.MentionsExplicit)
		if err != nil {
			return fmt.Errorf("import message %d: %w", msg.ID, err)
		}
		exportIDToRealID[msg.ID] = realID
	}

	// 6'. Links to messages, as they were resolved.
	if b.MessageReferences == nil {
		if err := s.BackfillMessageReferences(); err != nil {
			return fmt.Errorf("restore message references: %w", err)
		}
	} else {
		refs := make([]domain.StoredReference, 0, len(b.MessageReferences))
		for _, r := range b.MessageReferences {
			id, ok := exportIDToRealID[r.MessageID]
			if !ok {
				return fmt.Errorf("message reference: message %d is not in the backup", r.MessageID)
			}
			refs = append(refs, domain.StoredReference{SourceMessageID: id, TargetChannelUUID: r.ChannelUUID, TargetSeq: r.Seq})
		}
		if err := s.ImportMessageReferences(refs); err != nil {
			return fmt.Errorf("restore message references: %w", err)
		}
	}

	// 6a. Public share links, with the attachments they point to.
	if err := importMediaShares(s, b.MediaShareLinks, identityIDByName, channelIDByName, exportIDToRealID); err != nil {
		return err
	}

	// 6b. Sidebar orders.
	if err := importSidebarOrders(s, b.SidebarOrders, identityIDByName, channelIDByName); err != nil {
		return err
	}

	// 6c. Setup grants.
	if err := importSetupGrants(s, b.SetupGrants, identityIDByName); err != nil {
		return err
	}

	// 7. Settings
	for key, value := range b.Settings {
		if domain.IsSecretSetting(key) || key == domain.SettingAutoJoinChannels {
			continue
		}
		if err := s.SetSetting(key, value); err != nil {
			return fmt.Errorf("set setting %q: %w", key, err)
		}
	}

	// 8. Default channels. Backups from before the flags have the setting instead.
	levels := map[int64]string{}
	if b.Settings[domain.SettingDefaultChannelsMigrated] != "" {
		for _, ch := range b.Channels {
			if ch.DefaultLevel != "" {
				levels[channelIDByName[ch.Name]] = ch.DefaultLevel
			}
		}
	} else {
		var err error
		if levels, _, err = domain.DefaultLevelsFromAutoJoin(s, b.Settings); err != nil {
			return fmt.Errorf("restore default channels: %w", err)
		}
	}
	if err := s.ReplaceDefaultChannels(levels); err != nil {
		return fmt.Errorf("restore default channels: %w", err)
	}
	// Restored people who had channels are not new: they keep the ones they had.
	for id := range hasChannel {
		if err := s.MarkDefaultsJoined(id); err != nil {
			return err
		}
	}

	return nil
}

func importMediaShares(s BackupStore, links []BackupMediaShareLink, identityIDs map[string]string, channelIDs map[string]int64, messageIDs map[int]int64) error {
	restored := map[string]bool{}
	for _, l := range links {
		a := l.Attachment
		chID, ok := channelIDs[a.Channel]
		if !ok {
			return fmt.Errorf("share link of %s: channel %q is not in the backup", a.ID, a.Channel)
		}
		for _, name := range []string{a.Uploader, l.CreatedBy, l.RevokedBy} {
			if _, ok := identityIDs[name]; !ok && name != "" {
				return fmt.Errorf("share link of %s: identity %q is not in the backup", a.ID, name)
			}
		}
		if !restored[a.ID] {
			restored[a.ID] = true
			att := domain.Attachment{
				ID:                 a.ID,
				UploaderIdentityID: identityIDs[a.Uploader],
				ChannelID:          chID,
				Position:           a.Position,
				Backend:            a.Backend,
				ObjectKey:          a.ObjectKey,
				Filename:           a.Filename,
				ContentType:        a.ContentType,
				SizeBytes:          a.SizeBytes,
				SHA256:             a.SHA256,
				Width:              a.Width,
				Height:             a.Height,
				DurationMS:         a.DurationMS,
				CreatedAt:          a.CreatedAt,
				AttachedAt:         a.AttachedAt,
			}
			if a.RemovedAt != nil {
				att.Removal = &domain.AttachmentRemoval{At: *a.RemovedAt, Reason: a.RemovalReason}
			}
			if id, ok := messageIDs[a.MessageID]; ok {
				att.MessageID = &id
			}
			if err := s.ImportAttachment(att); err != nil {
				return fmt.Errorf("restore shared attachment %s: %w", a.ID, err)
			}
		}
		if err := s.ImportMediaShareLink(domain.MediaShareLink{
			Token:        l.Token,
			AttachmentID: a.ID,
			ChannelID:    chID,
			CreatedBy:    identityIDs[l.CreatedBy],
			CreatedAt:    l.CreatedAt,
			ExpiresAt:    l.ExpiresAt,
			RevokedAt:    l.RevokedAt,
			RevokedBy:    identityIDs[l.RevokedBy],
		}); err != nil {
			return fmt.Errorf("restore share link of %s: %w", a.ID, err)
		}
	}
	return nil
}

// importAuthID returns the auth ID to restore. Backups made before auth IDs
// were exported need one derived: agents get their key's, which their
// certificate may also use. A person's subject is unknown, so they get a
// placeholder and need "sharkfin admin identity rebind" before signing in.
func importAuthID(authID, username, identityType string) string {
	if authID != "" {
		return authID
	}
	if system := domain.SystemAuthID(username); system != "" {
		return system
	}
	if identityType != domain.IdentityTypeUser {
		return domain.AuthIDPrefixKey + username
	}
	return uuid.New().String()
}

// importSidebarOrders restores the users' orders of sub-channels.
func importSidebarOrders(s BackupStore, orders []BackupSidebarOrder, identityIDs map[string]string, channelIDs map[string]int64) error {
	for _, o := range orders {
		identityID, ok := identityIDs[o.Username]
		if !ok {
			return fmt.Errorf("sidebar order: identity %q is not in the backup", o.Username)
		}
		order := domain.SidebarOrder{IdentityID: identityID, Revision: o.Revision}
		if order.ParentID, ok = channelIDs[o.Parent]; !ok {
			return fmt.Errorf("sidebar order of %q: channel %q is not in the backup", o.Username, o.Parent)
		}
		for _, name := range o.Children {
			childID, ok := channelIDs[name]
			if !ok {
				return fmt.Errorf("sidebar order of %q: channel %q is not in the backup", o.Username, name)
			}
			order.ChildIDs = append(order.ChildIDs, childID)
		}
		if err := s.ImportSidebarOrder(order); err != nil {
			return fmt.Errorf("restore sidebar order of %q in %q: %w", o.Username, o.Parent, err)
		}
	}
	return nil
}
