// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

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

func buildChannelReadCursors(store domain.Store, ch *domain.Channel) (*sharkfinv1.ListReadCursorsResponse, error) {
	latestID, err := store.GetLatestMessageID(ch.ID)
	if err != nil {
		return nil, fmt.Errorf("get latest message id: %w", err)
	}
	cursors, err := store.GetChannelReadCursors(ch.ID)
	if err != nil {
		return nil, fmt.Errorf("get channel read cursors: %w", err)
	}
	out := make([]*sharkfinv1.ReadCursor, 0, len(cursors))
	for _, rc := range cursors {
		var updatedAt string
		if !rc.UpdatedAt.IsZero() {
			updatedAt = rc.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, &sharkfinv1.ReadCursor{
			Username:          rc.Username,
			DisplayName:       rc.DisplayName,
			Type:              rc.Type,
			LastReadMessageId: rc.LastReadMessageID,
			UpdatedAt:         updatedAt,
		})
	}
	return &sharkfinv1.ListReadCursorsResponse{
		Channel:         ch.Name,
		ChannelUuid:     ch.UUID,
		LatestMessageId: latestID,
		Cursors:         out,
	}, nil
}
