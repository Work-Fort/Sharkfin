// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/charmbracelet/log"
	"github.com/gorilla/websocket"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	defaultNotifPingInterval = 60 * time.Second
	defaultNotifPongTimeout  = 150 * time.Second
	maxNotifDelay            = 300 * time.Second
	maxNotifBodyRunes        = 200
)

// notificationPayload is the JSON envelope sent to notification subscribers.
type notificationPayload struct {
	ID int64 `json:"id"`
	// Seq is the per-channel message number (0 from pre-seq servers).
	Seq         int64  `json:"seq,omitempty"`
	Channel     string `json:"channel"`
	ChannelType string `json:"channel_type"`
	From        string `json:"from"`
	FromType    string `json:"from_type"`
	Title       string `json:"title"`
	Body        string `json:"body,omitempty"`
	Urgency     string `json:"urgency"` // "passive" or "active"
	Route       string `json:"route,omitempty"`
	SentAt      string `json:"sent_at"`
	// Attachments are metadata only (no URLs) to keep watch output lean;
	// clients fetch URLs on demand.
	Attachments []attachmentBrief `json:"attachments,omitempty"`
}

// dismissPayload tells mobile/client subscribers to clear already-delivered
// notifications for a channel once the user reads them elsewhere.
type dismissPayload struct {
	Type    string `json:"type"`
	Channel string `json:"channel"`
	UpToID  int64  `json:"up_to_id"`
}

type pendingNotif struct {
	channelID int64
	payload   *notificationPayload
	timer     *time.Timer
}

// handleNotificationSubscribe upgrades to WebSocket and streams pre-classified
// notifications for the authenticated user, with optional ?since=<id> (or
// Last-Event-ID) replay and Doze-friendly keepalive settings.
func (h *WSHandler) handleNotificationSubscribe(w http.ResponseWriter, r *http.Request) {
	caller, localIdentity, err := provisionCaller(r.Context(), h.store, h.policy, h.bootstrap)
	if err != nil {
		if errors.Is(err, errForbidden) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if errors.Is(err, errUnauthorized) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "identity provisioning failed", http.StatusInternalServerError)
		return
	}

	sinceID, hasSince := parseSinceID(r)
	pingInterval, pongTimeout := parseNotifKeepalive(r)
	delay := parseNotifDelay(r)
	wantDismiss := delay > 0 || r.URL.Query().Get("dismiss") == "true" || r.URL.Query().Get("dismiss") == "1"
	fullBody := r.URL.Query().Get("full_body") == "true" || r.URL.Query().Get("full_body") == "1"

	// Subscribe BEFORE upgrading to WebSocket so events published immediately
	// after the client receives HTTP 101 cannot race ahead of subscription.
	sub := h.hub.bus.Subscribe(domain.EventMessageNew)
	defer sub.Close()

	var readSub domain.Subscription
	if delay > 0 || wantDismiss {
		readSub = h.hub.bus.Subscribe(domain.EventReadCursorUpdated)
		defer readSub.Close()
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	username := localIdentity.Username
	identityID := localIdentity.ID
	untrackWatcher := h.hub.TrackWatcher(username)
	defer untrackWatcher()

	log.Info("notifications: connect", "user", username, "since", sinceID, "ping_interval", pingInterval, "pong_timeout", pongTimeout)
	defer func() {
		log.Info("notifications: disconnect", "user", username)
	}()

	conn.SetReadDeadline(time.Now().Add(pongTimeout))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(pongTimeout))
		return nil
	})

	jsonPongCh := make(chan struct{}, 4)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			msgType, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if msgType == websocket.TextMessage {
				var ctrl struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(raw, &ctrl) == nil && ctrl.Type == "ping" {
					conn.SetReadDeadline(time.Now().Add(pongTimeout))
					select {
					case jsonPongCh <- struct{}{}:
					default:
					}
				}
			}
		}
	}()

	pending := make(map[int64]*pendingNotif)
	dueCh := make(chan int64, 64)
	connDone := make(chan struct{})
	lastDismissed := make(map[string]int64)
	lastSentID := sinceID
	defer func() {
		close(connDone)
		for _, p := range pending {
			p.timer.Stop()
		}
	}()

	isAlreadyRead := func(channelID, msgID int64) bool {
		if msgID <= 0 || channelID <= 0 {
			return false
		}
		rc, err := h.store.GetReadCursor(identityID, channelID)
		return err == nil && rc != nil && rc.LastReadMessageID >= msgID
	}

	writeNotif := func(n *notificationPayload) bool {
		data, err := json.Marshal(n)
		if err != nil {
			return true
		}
		conn.SetWriteDeadline(time.Now().Add(pingInterval))
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			return false
		}
		if n.ID > lastSentID {
			lastSentID = n.ID
		}
		return true
	}

	schedulePending := func(chID int64, n *notificationPayload, wait time.Duration) {
		if existing, ok := pending[n.ID]; ok {
			existing.timer.Stop()
			delete(pending, n.ID)
		}
		msgID := n.ID
		t := time.AfterFunc(wait, func() {
			select {
			case dueCh <- msgID:
			case <-connDone:
			}
		})
		pending[msgID] = &pendingNotif{channelID: chID, payload: n, timer: t}
	}

	// Replay missed notifications if ?since= or Last-Event-ID was supplied.
	if hasSince {
		missed, err := h.store.GetMessagesSince(identityID, sinceID, 200)
		if err != nil {
			log.Warn("notifications: replay failed", "user", username, "since", sinceID, "err", err)
		} else {
			for _, nm := range missed {
				if !checkPolicyChannelAccess(h.policy, caller, nm.ChannelUUID, nm.ChannelName, nm.ChannelPublic, "read") {
					continue
				}
				fromType := nm.FromType
				if fromType == "" {
					fromType = "user"
				}
				var mentionIDs []string
				if nm.Mentioned {
					mentionIDs = []string{identityID}
				}
				evt := domain.MessageEvent{
					ChannelUUID:        nm.ChannelUUID,
					ChannelName:        nm.ChannelName,
					ChannelType:        nm.ChannelType,
					From:               nm.From,
					FromType:           fromType,
					Body:               nm.Body,
					MessageID:          nm.ID,
					MessageSeq:         nm.Seq,
					SentAt:             nm.CreatedAt,
					Mentions:           nm.Mentions,
					MentionIdentityIDs: mentionIDs,
					ThreadID:           nm.ThreadID,
					Metadata:           nm.Metadata,
					Attachments:        nm.Attachments,
				}
				n, chID := h.classifyNotificationWithChannel(evt, username, identityID, fullBody)
				if n == nil {
					continue
				}
				if delay > 0 {
					if isAlreadyRead(chID, nm.ID) {
						if nm.ID > lastSentID {
							lastSentID = nm.ID
						}
						continue
					}
					if !nm.CreatedAt.IsZero() {
						created := nm.CreatedAt
						if created.Nanosecond() == 0 {
							// SQLite CURRENT_TIMESTAMP truncates sub-second precision; round up by 1s
							// so freshly created messages never skip their unread-grace delay on replay.
							created = created.Add(time.Second)
						}
						age := time.Since(created)
						if age < 0 {
							age = 0
						}
						if remaining := delay - age; remaining > 0 {
							schedulePending(chID, n, remaining)
							continue
						}
					}
				}
				if !writeNotif(n) {
					return
				}
			}
		}
	}

	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	eventCh := sub.Events()
	var readCh <-chan domain.Event
	if readSub != nil {
		readCh = readSub.Events()
	}

	for {
		select {
		case evt, ok := <-eventCh:
			if !ok {
				return
			}
			msg, _ := evt.Payload.(domain.MessageEvent)
			if msg.From == username {
				continue // don't notify sender
			}
			if hasSince && msg.MessageID > 0 && msg.MessageID <= lastSentID {
				continue // already delivered in replay
			}
			if !checkPolicyChannelAccess(h.policy, caller, msg.ChannelUUID, msg.ChannelName, msg.ChannelPublic, "read") {
				continue
			}

			notification, chID := h.classifyNotificationWithChannel(msg, username, identityID, fullBody)
			if notification == nil {
				continue
			}

			if delay > 0 && msg.MessageID > 0 {
				if isAlreadyRead(chID, msg.MessageID) {
					continue
				}
				schedulePending(chID, notification, delay)
				continue
			}

			if !writeNotif(notification) {
				return
			}

		case msgID := <-dueCh:
			p, ok := pending[msgID]
			if !ok {
				continue
			}
			delete(pending, msgID)
			if isAlreadyRead(p.channelID, msgID) {
				continue
			}
			if !writeNotif(p.payload) {
				return
			}

		case evt, ok := <-readCh:
			if !ok {
				readCh = nil
				continue
			}
			rcEvt, ok := evt.Payload.(domain.ReadCursorEvent)
			if !ok || rcEvt.IdentityID != identityID {
				continue
			}
			for id, p := range pending {
				if p.channelID == rcEvt.ChannelID && p.payload.ID <= rcEvt.LastReadMessageID {
					p.timer.Stop()
					delete(pending, id)
				}
			}
			if wantDismiss && rcEvt.ChannelName != "" && rcEvt.LastReadMessageID > lastDismissed[rcEvt.ChannelName] {
				dFrame, err := json.Marshal(dismissPayload{
					Type:    "dismiss",
					Channel: rcEvt.ChannelName,
					UpToID:  rcEvt.LastReadMessageID,
				})
				if err == nil {
					conn.SetWriteDeadline(time.Now().Add(pingInterval))
					if err := conn.WriteMessage(websocket.TextMessage, dFrame); err != nil {
						return
					}
					lastDismissed[rcEvt.ChannelName] = rcEvt.LastReadMessageID
				}
			}

		case <-jsonPongCh:
			conn.SetWriteDeadline(time.Now().Add(pingInterval))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"pong"}`)); err != nil {
				return
			}

		case <-ticker.C:
			conn.SetWriteDeadline(time.Now().Add(pingInterval))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}

		case <-readDone:
			return
		}
	}
}

func parseSinceID(r *http.Request) (int64, bool) {
	raw := r.URL.Query().Get("since")
	if raw == "" {
		raw = r.Header.Get("Last-Event-ID")
	}
	if raw == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		return 0, false
	}
	return id, true
}

func parseNotifKeepalive(r *http.Request) (pingInterval, pongTimeout time.Duration) {
	pingInterval = defaultNotifPingInterval
	pongTimeout = defaultNotifPongTimeout

	if raw := r.URL.Query().Get("ping_interval"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil {
			if d < 5*time.Second {
				d = 5 * time.Second
			} else if d > 300*time.Second {
				d = 300 * time.Second
			}
			pingInterval = d
		}
	}
	if raw := r.URL.Query().Get("pong_timeout"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil {
			if d > 600*time.Second {
				d = 600 * time.Second
			}
			pongTimeout = d
		}
	}
	if pongTimeout < pingInterval+10*time.Second {
		pongTimeout = pingInterval + 10*time.Second
	}
	return pingInterval, pongTimeout
}

func parseNotifDelay(r *http.Request) time.Duration {
	raw := r.URL.Query().Get("delay")
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0
	}
	if d > maxNotifDelay {
		return maxNotifDelay
	}
	return d
}

// classifyNotification determines the notification type for a message event
// relative to the subscribing user. Returns nil if the user should not be
// notified (e.g. not a member of the channel).
func (h *WSHandler) classifyNotification(msg domain.MessageEvent, username, identityID string, fullBody ...bool) *notificationPayload {
	n, _ := h.classifyNotificationWithChannel(msg, username, identityID, fullBody...)
	return n
}

func (h *WSHandler) classifyNotificationWithChannel(msg domain.MessageEvent, username, identityID string, fullBody ...bool) (*notificationPayload, int64) {
	wantFull := len(fullBody) > 0 && fullBody[0]
	body := msg.Body
	if body == "" {
		// Attachment-only messages still need a readable notification preview.
		body = attachmentPreview(msg.Attachments)
	}
	if !wantFull {
		body = truncate(body, maxNotifBodyRunes)
	}
	fromType := msg.FromType
	if fromType == "" {
		fromType = auth.TypeUser
	}
	sentAt := msg.SentAt
	if sentAt.IsZero() {
		sentAt = time.Now().UTC()
	}

	mentioned := isTargetMentioned(username, identityID, msg.Mentions, msg.MentionIdentityIDs)

	ch, err := h.store.GetChannelByName(msg.ChannelName)
	if err != nil {
		return nil, 0
	}
	isMember, level, err := h.store.GetChannelNotifyLevel(ch.ID, identityID)
	if err != nil {
		return nil, 0
	}
	if !isMember {
		if ch.Public && ch.Type != "dm" && mentioned {
			return &notificationPayload{
				ID:          msg.MessageID,
				Seq:         msg.MessageSeq,
				Channel:     msg.ChannelName,
				ChannelType: msg.ChannelType,
				From:        msg.From,
				FromType:    fromType,
				Title:       fmt.Sprintf("Mention in #%s", msg.ChannelName),
				Body:        body,
				Urgency:     "active",
				Route:       "/chat",
				SentAt:      sentAt.UTC().Format(time.RFC3339),
				Attachments: attachmentBriefs(msg.Attachments),
			}, ch.ID
		}
		return nil, 0
	}

	// DM — always active urgency for the other participant unless explicitly muted.
	if msg.ChannelType == "dm" {
		if level == domain.NotifyNone {
			return nil, 0
		}
		return &notificationPayload{
			ID:          msg.MessageID,
			Seq:         msg.MessageSeq,
			Channel:     msg.ChannelName,
			ChannelType: msg.ChannelType,
			From:        msg.From,
			FromType:    fromType,
			Title:       fmt.Sprintf("DM from %s", msg.From),
			Body:        body,
			Urgency:     "active",
			Route:       "/chat",
			SentAt:      sentAt.UTC().Format(time.RFC3339),
			Attachments: attachmentBriefs(msg.Attachments),
		}, ch.ID
	}

	switch level {
	case domain.NotifyNone:
		return nil, 0
	case domain.NotifyMentions:
		if !mentioned {
			return nil, 0
		}
		return &notificationPayload{
			ID:          msg.MessageID,
			Seq:         msg.MessageSeq,
			Channel:     msg.ChannelName,
			ChannelType: msg.ChannelType,
			From:        msg.From,
			FromType:    fromType,
			Title:       fmt.Sprintf("Mention in #%s", msg.ChannelName),
			Body:        body,
			Urgency:     "active",
			Route:       "/chat",
			SentAt:      sentAt.UTC().Format(time.RFC3339),
			Attachments: attachmentBriefs(msg.Attachments),
		}, ch.ID
	default: // domain.NotifyAll
		if mentioned {
			return &notificationPayload{
				ID:          msg.MessageID,
				Seq:         msg.MessageSeq,
				Channel:     msg.ChannelName,
				ChannelType: msg.ChannelType,
				From:        msg.From,
				FromType:    fromType,
				Title:       fmt.Sprintf("Mention in #%s", msg.ChannelName),
				Body:        body,
				Urgency:     "active",
				Route:       "/chat",
				SentAt:      sentAt.UTC().Format(time.RFC3339),
				Attachments: attachmentBriefs(msg.Attachments),
			}, ch.ID
		}
		if isAlertmanagerMessage(msg.Metadata) {
			return &notificationPayload{
				ID:          msg.MessageID,
				Seq:         msg.MessageSeq,
				Channel:     msg.ChannelName,
				ChannelType: msg.ChannelType,
				From:        msg.From,
				FromType:    fromType,
				Title:       fmt.Sprintf("Alert in #%s", msg.ChannelName),
				Body:        body,
				Urgency:     "active",
				Route:       "/chat",
				SentAt:      sentAt.UTC().Format(time.RFC3339),
				Attachments: attachmentBriefs(msg.Attachments),
			}, ch.ID
		}
		return &notificationPayload{
			ID:          msg.MessageID,
			Seq:         msg.MessageSeq,
			Channel:     msg.ChannelName,
			ChannelType: msg.ChannelType,
			From:        msg.From,
			FromType:    fromType,
			Title:       fmt.Sprintf("New message in #%s", msg.ChannelName),
			Body:        body,
			Urgency:     "passive",
			Route:       "/chat",
			SentAt:      sentAt.UTC().Format(time.RFC3339),
			Attachments: attachmentBriefs(msg.Attachments),
		}, ch.ID
	}
}

func isAlertmanagerMessage(metadata *string) bool {
	if metadata == nil || *metadata == "" {
		return false
	}
	var meta struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal([]byte(*metadata), &meta); err != nil {
		return false
	}
	return meta.Source == "alertmanager"
}

// truncate returns s truncated to at most maxLen runes.
func truncate(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}
