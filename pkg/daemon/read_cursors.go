// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type readCursorResp struct {
	Username          string `json:"username"`
	DisplayName       string `json:"display_name,omitempty"`
	Type              string `json:"type"`
	LastReadMessageID int64  `json:"last_read_message_id"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

type channelReadCursorsResp struct {
	Channel         string           `json:"channel"`
	ChannelUUID     string           `json:"channel_uuid,omitempty"`
	LatestMessageID int64            `json:"latest_message_id"`
	Cursors         []readCursorResp `json:"cursors"`
}

func markReadAndBroadcast(
	store domain.Store,
	hub *Hub,
	ch *domain.Channel,
	identityID string,
	username string,
	userType string,
	messageID *int64,
) error {
	prev, err := store.GetReadCursor(identityID, ch.ID)
	if err != nil {
		return err
	}
	if err := store.MarkRead(identityID, ch.ID, messageID); err != nil {
		return err
	}
	if hub == nil {
		return nil
	}
	after, err := store.GetReadCursor(identityID, ch.ID)
	if err != nil || after == nil {
		return nil
	}
	if prev == nil || after.LastReadMessageID > prev.LastReadMessageID {
		u := after.Username
		if u == "" {
			u = username
		}
		t := after.Type
		if t == "" {
			t = userType
		}
		hub.BroadcastReadCursor(ch.ID, ch.UUID, ch.Name, u, t, after.LastReadMessageID, after.UpdatedAt, store)
		if hub.bus != nil {
			hub.bus.Publish(domain.Event{
				Type: domain.EventReadCursorUpdated,
				Payload: domain.ReadCursorEvent{
					ChannelID:         ch.ID,
					ChannelUUID:       ch.UUID,
					ChannelName:       ch.Name,
					IdentityID:        identityID,
					Username:          u,
					LastReadMessageID: after.LastReadMessageID,
					UpdatedAt:         after.UpdatedAt,
				},
			})
		}
	}
	return nil
}

func buildChannelReadCursors(store domain.Store, ch *domain.Channel) (*channelReadCursorsResp, error) {
	latestID, err := store.GetLatestMessageID(ch.ID)
	if err != nil {
		return nil, fmt.Errorf("get latest message id: %w", err)
	}
	cursors, err := store.GetChannelReadCursors(ch.ID)
	if err != nil {
		return nil, fmt.Errorf("get channel read cursors: %w", err)
	}
	out := make([]readCursorResp, 0, len(cursors))
	for _, rc := range cursors {
		var updatedAt string
		if !rc.UpdatedAt.IsZero() {
			updatedAt = rc.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, readCursorResp{
			Username:          rc.Username,
			DisplayName:       rc.DisplayName,
			Type:              rc.Type,
			LastReadMessageID: rc.LastReadMessageID,
			UpdatedAt:         updatedAt,
		})
	}
	return &channelReadCursorsResp{
		Channel:         ch.Name,
		ChannelUUID:     ch.UUID,
		LatestMessageID: latestID,
		Cursors:         out,
	}, nil
}
