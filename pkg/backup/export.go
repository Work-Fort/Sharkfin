// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ExportData reads all data from the store and returns a Backup struct.
func ExportData(s domain.Store) (*Backup, error) {
	b := &Backup{
		Version:         1,
		ExportedAt:      time.Now().UTC(),
		ChannelMembers:  make(map[string][]string),
		CriticalMembers: make(map[string][]BackupCriticalMember),
		RolePermissions: make(map[string][]string),
		Settings:        make(map[string]string),
	}

	// --- Identities ---
	identities, err := s.ListIdentities()
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	recorded, err := s.ListExternalSignIns()
	if err != nil {
		return nil, err
	}
	signIns := make(map[string][]BackupSignIn)
	for _, in := range recorded {
		signIns[in.IdentityID] = append(signIns[in.IdentityID], BackupSignIn{AuthID: in.AuthID, Issuer: in.Issuer, Subject: in.Subject})
	}
	for _, ident := range identities {
		b.Users = append(b.Users, BackupUser{
			Username: ident.Username,
			Password: "", // Passport owns credentials now
			Role:     ident.Role,
			Type:     ident.Type,
			AuthID:   ident.AuthID,
			External: ident.External,
			SignIns:  signIns[ident.ID],
		})
	}

	// --- Channels ---
	channels, err := s.ListAllChannelsWithMembership("")
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	for _, ch := range channels {
		b.Channels = append(b.Channels, BackupChannel{
			UUID:           ch.UUID,
			Name:           ch.Name,
			Public:         ch.Public,
			Type:           ch.Type,
			Parent:         ch.ParentName,
			DisplayName:    ch.DisplayName,
			TeamID:         ch.TeamID,
			Aliases:        ch.Aliases,
			DefaultLevel:   ch.DefaultLevel,
			ArchivedAt:     ch.ArchivedAt,
			ArchivedBy:     ch.ArchivedBy,
			Audience:       ch.Audience,
			AudienceTeamID: ch.AudienceTeamID,
			ProjectID:      ch.ProjectID,
		})

		members, err := s.ChannelMemberUsernames(ch.ID)
		if err != nil {
			return nil, fmt.Errorf("channel members %q: %w", ch.Name, err)
		}
		if members == nil {
			members = []string{}
		}
		b.ChannelMembers[ch.Name] = members
	}

	// --- DMs ---
	dms, err := s.ListAllDMs()
	if err != nil {
		return nil, fmt.Errorf("list dms: %w", err)
	}
	for _, dm := range dms {
		b.DMs = append(b.DMs, BackupDM{
			UUID:        dm.ChannelUUID,
			User1:       dm.User1Username,
			User2:       dm.User2Username,
			ChannelName: dm.ChannelName,
		})
	}

	// --- Messages ---
	// Build a username map for looking up identity info by ID.
	usernameByID := make(map[string]string, len(identities))
	for _, ident := range identities {
		usernameByID[ident.ID] = ident.Username
	}

	// Build a channel name map for all channels (including DMs).
	channelNameByID := make(map[int64]string)
	for _, ch := range channels {
		channelNameByID[ch.ID] = ch.Name
	}
	for _, dm := range dms {
		channelNameByID[dm.ChannelID] = dm.ChannelName
	}

	for chID, name := range channelNameByID {
		members, err := s.ListCriticalMembers(chID)
		if err != nil {
			return nil, fmt.Errorf("critical members %q: %w", name, err)
		}
		for _, m := range members {
			b.CriticalMembers[name] = append(b.CriticalMembers[name], BackupCriticalMember{Username: m.Username, NotifyLevel: m.Level})
		}
	}

	// Collect all channel IDs to export messages from.
	var allChannelIDs []int64
	for _, ch := range channels {
		allChannelIDs = append(allChannelIDs, ch.ID)
	}
	for _, dm := range dms {
		allChannelIDs = append(allChannelIDs, dm.ChannelID)
	}

	var all []domain.Message
	for _, chID := range allChannelIDs {
		var afterID int64
		for {
			msgs, err := s.GetMessages(chID, nil, &afterID, 100, nil)
			if err != nil {
				return nil, fmt.Errorf("get messages ch=%d: %w", chID, err)
			}
			if len(msgs) == 0 {
				break
			}
			all = append(all, msgs...)
			afterID = msgs[len(msgs)-1].ID
		}
	}
	// In the order of all channels together, which a restore keeps: it decides
	// between messages of the same time.
	slices.SortFunc(all, func(a, b domain.Message) int { return cmp.Compare(a.ID, b.ID) })

	// Map from DB message ID to sequential export ID.
	dbIDToExportID := make(map[int64]int, len(all))
	for i, m := range all {
		exportID := i + 1
		dbIDToExportID[m.ID] = exportID

		var threadExportID *int
		if m.ThreadID != nil {
			if tid, ok := dbIDToExportID[*m.ThreadID]; ok {
				threadExportID = &tid
			}
		}

		mentions := m.Mentions
		if mentions == nil {
			mentions = []string{}
		}

		b.Messages = append(b.Messages, BackupMessage{
			ID:               exportID,
			Seq:              m.Seq,
			Channel:          channelNameByID[m.ChannelID],
			From:             m.From,
			Body:             m.Body,
			ThreadID:         threadExportID,
			Mentions:         mentions,
			MentionsExplicit: m.MentionsExplicit,
			CreatedAt:        m.CreatedAt,
		})
	}

	// --- Links to messages ---
	refs, err := s.ListStoredReferences()
	if err != nil {
		return nil, err
	}
	b.MessageReferences = make([]BackupMessageReference, 0, len(refs))
	for _, r := range refs {
		if id, ok := dbIDToExportID[r.SourceMessageID]; ok {
			b.MessageReferences = append(b.MessageReferences, BackupMessageReference{MessageID: id, ChannelUUID: r.TargetChannelUUID, Seq: r.TargetSeq})
		}
	}

	// --- Public share links ---
	links, err := s.ListMediaShareLinks()
	if err != nil {
		return nil, fmt.Errorf("list share links: %w", err)
	}
	for _, l := range links {
		a, err := s.GetAttachment(l.AttachmentID)
		if err != nil {
			return nil, fmt.Errorf("shared attachment %s: %w", l.AttachmentID, err)
		}
		ba := BackupAttachment{
			ID:          a.ID,
			Uploader:    usernameByID[a.UploaderIdentityID],
			Channel:     channelNameByID[a.ChannelID],
			Position:    a.Position,
			Backend:     a.Backend,
			ObjectKey:   a.ObjectKey,
			Filename:    a.Filename,
			ContentType: a.ContentType,
			SizeBytes:   a.SizeBytes,
			SHA256:      a.SHA256,
			Width:       a.Width,
			Height:      a.Height,
			DurationMS:  a.DurationMS,
			CreatedAt:   a.CreatedAt,
			AttachedAt:  a.AttachedAt,
		}
		if a.Removal != nil {
			ba.RemovedAt, ba.RemovalReason = &a.Removal.At, a.Removal.Reason
		}
		if a.MessageID != nil {
			ba.MessageID = dbIDToExportID[*a.MessageID]
		}
		b.MediaShareLinks = append(b.MediaShareLinks, BackupMediaShareLink{
			Token:      l.Token,
			Attachment: ba,
			CreatedBy:  usernameByID[l.CreatedBy],
			CreatedAt:  l.CreatedAt,
			ExpiresAt:  l.ExpiresAt,
			RevokedAt:  l.RevokedAt,
			RevokedBy:  usernameByID[l.RevokedBy],
		})
	}

	// --- Sidebar orders ---
	orders, err := s.ListSidebarOrders("")
	if err != nil {
		return nil, err
	}
	for _, o := range orders {
		children := make([]string, 0, len(o.ChildIDs))
		for _, id := range o.ChildIDs {
			children = append(children, channelNameByID[id])
		}
		b.SidebarOrders = append(b.SidebarOrders, BackupSidebarOrder{
			Username: usernameByID[o.IdentityID],
			Parent:   channelNameByID[o.ParentID],
			Children: children,
			Revision: o.Revision,
		})
	}

	if b.SetupGrants, err = exportSetupGrants(s); err != nil {
		return nil, err
	}

	// --- Roles ---
	roles, err := s.ListRoles()
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	for _, r := range roles {
		b.Roles = append(b.Roles, BackupRole{
			Name:    r.Name,
			BuiltIn: r.BuiltIn,
		})
		perms, err := s.GetRolePermissions(r.Name)
		if err != nil {
			return nil, fmt.Errorf("role permissions %q: %w", r.Name, err)
		}
		if perms == nil {
			perms = []string{}
		}
		b.RolePermissions[r.Name] = perms
	}

	// --- Settings ---
	settings, err := s.ListSettings()
	if err != nil {
		return nil, fmt.Errorf("list settings: %w", err)
	}
	for k := range settings {
		if domain.IsSecretSetting(k) {
			delete(settings, k)
		}
	}
	b.Settings = settings

	return b, nil
}
