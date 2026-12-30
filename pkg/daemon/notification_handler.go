// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Work-Fort/Proto/wire"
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
	notifReplayPage          = 200
)

// notificationPayload is the in-process notification shape. It is emitted on
// /notifications/subscribe as a workfort.common.v1.Notification (see
// notificationToProto); the JSON tags are kept for legacy decoding only.
type notificationPayload struct {
	ID int64 `json:"id"`
	// Seq is the per-channel message number (0 from pre-seq servers).
	Seq         int64  `json:"seq,omitempty"`
	Channel     string `json:"channel"`
	ChannelUUID string `json:"channel_uuid,omitempty"`
	ChannelType string `json:"channel_type"`
	From        string `json:"from"`
	FromType    string `json:"from_type"`
	Title       string `json:"title"`
	Body        string `json:"body,omitempty"`
	Urgency     string `json:"urgency"` // a domain.Urgency* value
	Route       string `json:"route,omitempty"`
	SentAt      string `json:"sent_at"`
	// Sound is a ServiceManifest.notification_sounds key (see
	// notificationSoundFor).
	Sound string `json:"sound,omitempty"`
	// Attachments are metadata only (no URLs) to keep watch output lean;
	// clients fetch URLs on demand.
	Attachments []attachmentBrief `json:"attachments,omitempty"`
	// CardAction is the message's a2ui_card_action object (set on the reply
	// a person's card action posts). Only this object is forwarded, never
	// the A2UI surface, to keep watch output lean.
	CardAction map[string]any `json:"a2ui_card_action,omitempty"`
}

// dismissPayload tells mobile/client subscribers to clear already-delivered
// notifications for a channel once the user reads them elsewhere.
type dismissPayload struct {
	Type        string `json:"type"`
	Channel     string `json:"channel"`
	ChannelUUID string `json:"channel_uuid,omitempty"`
	UpToID      int64  `json:"up_to_id"`
}

// dismissKey identifies a channel for dismiss de-duplication in a way that
// survives mid-connection renames.
func dismissKey(channelID int64, channelUUID, channelName string) string {
	if channelID > 0 {
		return "id:" + strconv.FormatInt(channelID, 10)
	}
	if channelUUID != "" {
		return "uuid:" + channelUUID
	}
	return "name:" + channelName
}

// notifRoute builds the deep-link route for a notification. Normal channels
// are addressed by UUID (survives renames); DMs, or channels without a UUID,
// fall back to the channel name. The message is addressed by its
// per-channel seq when known, falling back to the global message_id
// (matching web/src/lib/deeplink.ts).
func notifRoute(ch *domain.Channel, msg domain.MessageEvent) string {
	target := ch.Name
	if ch.Type != "dm" && ch.UUID != "" {
		target = ch.UUID
	}
	if target == "" {
		target = msg.ChannelName
	}
	v := url.Values{}
	v.Set("channel", target)
	if msg.MessageSeq > 0 {
		v.Set("seq", strconv.FormatInt(msg.MessageSeq, 10))
	} else if msg.MessageID > 0 {
		v.Set("message_id", strconv.FormatInt(msg.MessageID, 10))
	}
	return "/chat?" + v.Encode()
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
		auth.WriteSignInError(w, err)
		return
	}

	live := h.hub.trackLive(r, h.store, "notifications", localIdentity.Username, localIdentity.ID)
	defer live.release()
	if !live.admit(w) {
		return
	}

	sinceID, hasSince := parseSinceID(r)
	pingInterval, pongTimeout := parseNotifKeepalive(r)
	delay := parseNotifDelay(r)
	wantDismiss := delay > 0 || r.URL.Query().Get("dismiss") == "true" || r.URL.Query().Get("dismiss") == "1"
	fullBody := r.URL.Query().Get("full_body") == "true" || r.URL.Query().Get("full_body") == "1"
	surface, levelOverride := parseNotifSurface(r)

	// Subscribe BEFORE upgrading to WebSocket so events published immediately
	// after the client receives HTTP 101 cannot race ahead of subscription.
	sub := h.hub.bus.Subscribe(domain.EventMessageNew)
	defer sub.Close()

	var readSub domain.Subscription
	if delay > 0 || wantDismiss {
		readSub = h.hub.bus.Subscribe(domain.EventReadCursorUpdated)
		defer readSub.Close()
	}

	wantReactions := isTrueParam(r, "include_reactions")
	var reactionCh <-chan domain.Event
	if wantReactions {
		reactionSub := h.hub.bus.Subscribe(domain.EventReactionAdded)
		defer reactionSub.Close()
		reactionCh = reactionSub.Events()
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
	live.onCut(func() {
		_ = conn.Close()
		untrackWatcher()
	})
	write := func(msgType int, data []byte) error {
		return live.send(func() error {
			conn.SetWriteDeadline(time.Now().Add(pingInterval))
			return conn.WriteMessage(msgType, data)
		})
	}

	log.Info("notifications: connect", "user", username, "surface", surface, "level", levelOverride, "since", sinceID, "ping_interval", pingInterval, "pong_timeout", pongTimeout)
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
	replaying, replayedIDs := true, map[int64]bool{}
	defer func() {
		close(connDone)
		for _, p := range pending {
			p.timer.Stop()
		}
	}()

	// effectiveMode resolves the notification mode per message so Settings
	// changes apply to open streams without reconnecting.
	effectiveMode := func() string {
		if levelOverride != "" {
			return levelOverride
		}
		return storedNotifyMode(h.store, username, identityID, surface)
	}

	isAlreadyRead := func(channelID, msgID int64) bool {
		return alreadyRead(h.store, identityID, channelID, msgID)
	}

	writeNotif := func(n *notificationPayload) bool {
		pn, err := notificationToProto(*n)
		if err != nil {
			log.Warn("notifications: convert notification failed", "user", username, "id", n.ID, "err", err)
			return true
		}
		data, err := wire.Marshal(pn)
		if err != nil {
			log.Warn("notifications: marshal notification failed", "user", username, "id", n.ID, "err", err)
			return true
		}
		if err := write(websocket.TextMessage, data); err != nil {
			return false
		}
		if n.ID > lastSentID {
			lastSentID = n.ID
		}
		if replaying {
			replayedIDs[n.ID] = true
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

	writeDismiss := func(channelID int64, channelUUID, channelName string, upTo int64) bool {
		key := dismissKey(channelID, channelUUID, channelName)
		if channelName == "" || upTo <= lastDismissed[key] {
			return true
		}
		dFrame, err := wire.Marshal(dismissToProto(dismissPayload{
			Type:        "dismiss",
			Channel:     channelName,
			ChannelUUID: channelUUID,
			UpToID:      upTo,
		}))
		if err != nil {
			log.Warn("notifications: marshal dismiss failed", "user", username, "channel", channelName, "err", err)
			return true
		}
		if err := write(websocket.TextMessage, dFrame); err != nil {
			return false
		}
		lastDismissed[key] = upTo
		return true
	}

	var reactions *reactionStream
	if wantReactions {
		reactions = &reactionStream{
			h: h, caller: caller, identityID: identityID,
			paused: func() bool { return effectiveMode() == domain.NotifyModeNone },
			write: func(data []byte) error {
				return write(websocket.TextMessage, data)
			},
		}
		if err := reactions.start(r); err != nil {
			return
		}
	}

	// Replay missed notifications if ?since= or Last-Event-ID was supplied.
	// Without one, an agent still gets the posts that woke it, and no other
	// history. All pages up to the latest message now come before live events,
	// which move the subscriber's cursor past them.
	replayWakes := localIdentity.Type == domain.IdentityTypeAgent
	replayed := hasSince
	if hasSince || replayWakes {
		_, head, err := h.store.NotificationHead()
		if err != nil {
			log.Warn("notifications: replay failed", "user", username, "since", sinceID, "err", err)
		}
		for cursor := sinceID; err == nil && cursor < head; {
			var missed []domain.NotificationMessage
			if replayWakes {
				missed, err = h.store.GetWatchMessages(identityID, cursor, head, !hasSince, notifReplayPage)
			} else {
				missed, err = h.store.GetMessagesBetween(identityID, cursor, head, notifReplayPage)
			}
			if err != nil {
				log.Warn("notifications: replay failed", "user", username, "since", cursor, "err", err)
				if replayWakes {
					return // a later message would move the cursor past the ones not read
				}
				break
			}
			for _, nm := range missed {
				cursor = nm.ID
				if !checkPolicyChannelAccess(h.policy, caller, nm.ChannelUUID, nm.ChannelName, nm.ChannelAccess, "read") {
					continue
				}
				evt := missedMessageEvent(nm, identityID)
				if nm.ChannelWake {
					if n := h.channelWakeNotification(evt, caller, identityID, fullBody); n != nil {
						// Not held back by a read cursor or a delay: neither says
						// that this session has the post.
						if !writeNotif(n) {
							return
						}
						replayed = true
						continue
					}
				}
				if !hasSince {
					continue
				}
				n, chID := h.classifyNotificationForMode(evt, username, identityID, effectiveMode(), fullBody)
				if n == nil {
					continue
				}
				if wantDismiss && isAlreadyRead(chID, nm.ID) {
					if nm.ID > lastSentID {
						lastSentID = nm.ID
					}
					continue
				}
				if delay > 0 && n.Urgency != domain.UrgencyCritical {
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
			if len(missed) < notifReplayPage {
				break
			}
		}
	}

	replaying = false

	if reactions != nil {
		if err := reactions.replay(); err != nil {
			return
		}
	}

	// Catch-up dismiss frames: notifications a client already holds (including
	// ones older than ?since=) may have been read while it was disconnected.
	if wantDismiss {
		cursors, err := h.store.ListReadCursorsByIdentity(identityID)
		if err != nil {
			log.Warn("notifications: catch-up dismiss failed", "user", username, "err", err)
		}
		for _, rc := range cursors {
			if !checkPolicyChannelAccess(h.policy, caller, rc.ChannelUUID, rc.ChannelName, rc.ChannelAccess, "read") {
				continue
			}
			if !writeDismiss(rc.ChannelID, rc.ChannelUUID, rc.ChannelName, rc.LastReadMessageID) {
				return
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
			if !checkPolicyChannelAccess(h.policy, caller, msg.ChannelUUID, msg.ChannelName, msg.ChannelAccess, "read") {
				continue
			}

			if slices.ContainsFunc(msg.ChannelWakes, func(c domain.ChannelWake) bool { return c.IdentityID == identityID }) {
				// Posted while this agent was starting. The replay may have sent a
				// later message without seeing this one yet, so the ID decides.
				if replayedIDs[msg.MessageID] {
					continue
				}
				if n := h.channelWakeNotification(msg, caller, identityID, fullBody); n != nil {
					if !writeNotif(n) {
						return
					}
					continue
				}
			}
			if replayed && msg.MessageID > 0 && msg.MessageID <= lastSentID {
				continue // already delivered in replay
			}
			notification, chID := h.classifyNotificationForMode(msg, username, identityID, effectiveMode(), fullBody)
			if notification == nil {
				continue
			}

			if delay > 0 && msg.MessageID > 0 && notification.Urgency != domain.UrgencyCritical {
				if isAlreadyRead(chID, msg.MessageID) {
					continue
				}
				schedulePending(chID, notification, delay)
				continue
			}

			if !writeNotif(notification) {
				return
			}

		case _, ok := <-reactionCh:
			if !ok {
				reactionCh = nil
				continue
			}
			if err := reactions.drain(); err != nil {
				return
			}

		case <-reactions.retryCh():
			if err := reactions.run(); err != nil {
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
			if wantDismiss && !writeDismiss(rcEvt.ChannelID, rcEvt.ChannelUUID, rcEvt.ChannelName, rcEvt.LastReadMessageID) {
				return
			}

		case <-jsonPongCh:
			if err := write(websocket.TextMessage, []byte(`{"type":"pong"}`)); err != nil {
				return
			}

		case <-ticker.C:
			if err := write(websocket.PingMessage, nil); err != nil {
				return
			}

		case <-readDone:
			return
		}
	}
}

func isTrueParam(r *http.Request, name string) bool {
	v := r.URL.Query().Get(name)
	return v == "true" || v == "1"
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

// parseNotifSurface returns the ?surface= (mobile or desktop, the default)
// and a valid ?level= override ("" when absent or invalid).
func parseNotifSurface(r *http.Request) (surface, level string) {
	q := r.URL.Query()
	surface = domain.NotifySurfaceDesktop
	if strings.EqualFold(strings.TrimSpace(q.Get("surface")), domain.NotifySurfaceMobile) {
		surface = domain.NotifySurfaceMobile
	}
	if l := q.Get("level"); domain.ValidNotificationMode(l) {
		level = l
	}
	return surface, level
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
	return h.classifyNotificationForMode(msg, username, identityID, domain.NotifyModeAll, len(fullBody) > 0 && fullBody[0])
}

// classifyNotificationForMode classifies msg under the subscriber's
// notification mode (see domain.NotifyMode*). Mode "all" keeps the
// per-channel-level behavior; "starred_mentions" drops regular messages in
// unstarred channels; "mentions" drops all regular messages; "none" drops
// everything. DMs, @mentions and alerts stay active unless the mode is none
// or the channel is muted. Whatever a channel or DM the subscriber marked
// critical lets through at its level is critical in every mode but none.
func (h *WSHandler) classifyNotificationForMode(msg domain.MessageEvent, username, identityID, mode string, wantFull bool) (*notificationPayload, int64) {
	msg.Body, msg.CustomContent = msg.Redact(msg.Body, authorizer{h.store, h.policy}.viewer(username).sees)
	return classifyNotificationForMode(h.store, msg, username, identityID, mode, wantFull)
}

// classifyNotificationForMode holds the notification rules shared by
// /notifications/subscribe and the notify field of message.new.
func classifyNotificationForMode(store domain.Store, msg domain.MessageEvent, username, identityID, mode string, wantFull bool) (*notificationPayload, int64) {
	n, chID, err := classifyMessage(store, msg, username, identityID, mode, wantFull)
	if err != nil {
		return nil, 0
	}
	return n, chID
}

// classifyMessage is classifyNotificationForMode for callers that must not take
// a failed lookup for a message that doesn't notify.
func classifyMessage(store domain.Store, msg domain.MessageEvent, username, identityID, mode string, wantFull bool) (*notificationPayload, int64, error) {
	n, chID, err := classifyNotificationUrgency(store, msg, username, identityID, mode, wantFull)
	if n != nil {
		n.Sound = notificationSoundFor(n.Urgency)
		n.CardAction = cardActionFromMetadata(msg.Metadata)
	}
	return n, chID, err
}

// cardActionFromMetadata returns the a2ui_card_action object of a message's
// metadata JSON, or nil when absent or not an object.
func cardActionFromMetadata(metadata *string) map[string]any {
	if metadata == nil || *metadata == "" {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*metadata), &obj); err != nil {
		return nil
	}
	raw, ok := obj[domain.CardActionKey]
	if !ok {
		return nil
	}
	var action map[string]any
	if err := json.Unmarshal(raw, &action); err != nil || len(action) == 0 {
		return nil
	}
	return action
}

// storedNotifyMode returns the identity's stored notification mode for
// surface, or the default when it cannot be loaded.
func storedNotifyMode(store domain.Store, username, identityID, surface string) string {
	prefs, err := store.GetNotificationPreferences(identityID)
	if err != nil {
		log.Warn("notifications: load preferences failed", "user", username, "err", err)
		prefs = domain.DefaultNotificationPreferences()
	}
	return prefs.ModeFor(surface)
}

// notifyNone is the message.new notify value for a message that
// /notifications/subscribe would not deliver. Otherwise notify is the
// notification's urgency.
const notifyNone = "none"

// desktopNotify classifies msg for one message.new recipient exactly as the
// desktop surface of /notifications/subscribe does.
func desktopNotify(store domain.Store, msg domain.MessageEvent, username, identityID string) string {
	if msg.From == username {
		return notifyNone
	}
	mode := storedNotifyMode(store, username, identityID, domain.NotifySurfaceDesktop)
	n, _ := classifyNotificationForMode(store, msg, username, identityID, mode, false)
	if n == nil {
		return notifyNone
	}
	return n.Urgency
}

// notificationSoundFor maps a notification urgency to the
// ServiceManifest.notification_sounds key Scope plays for it.
func notificationSoundFor(urgency string) string {
	switch urgency {
	case domain.UrgencyCritical:
		return domain.SoundCritical
	case domain.UrgencyActive:
		return domain.SoundUrgent
	default:
		return domain.SoundDefault
	}
}

// newNotification is the notification for msg in ch, without its sound and card
// action. critical is the subscriber's setting for the channel.
func newNotification(ch *domain.Channel, msg domain.MessageEvent, title, urgency string, critical, wantFull bool) *notificationPayload {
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
	if critical {
		urgency = domain.UrgencyCritical
	}
	return &notificationPayload{
		ID:          msg.MessageID,
		Seq:         msg.MessageSeq,
		Channel:     msg.ChannelName,
		ChannelUUID: ch.UUID,
		ChannelType: msg.ChannelType,
		From:        msg.From,
		FromType:    fromType,
		Title:       title,
		Body:        body,
		Urgency:     urgency,
		Route:       notifRoute(ch, msg),
		SentAt:      sentAt.UTC().Format(time.RFC3339),
		Attachments: attachmentBriefs(msg.Attachments),
	}
}

func classifyNotificationUrgency(store domain.Store, msg domain.MessageEvent, username, identityID, mode string, wantFull bool) (*notificationPayload, int64, error) {
	if mode == domain.NotifyModeNone {
		return nil, 0, nil
	}
	mentioned := isTargetMentioned(username, identityID, msg.Mentions, msg.MentionIdentityIDs)

	ch, err := store.GetChannelByName(msg.ChannelName)
	if err != nil {
		return nil, 0, err
	}
	settings, err := store.GetChannelNotify(ch.ID, identityID)
	if err != nil {
		return nil, 0, err
	}
	notify := func(title, urgency string) (*notificationPayload, int64, error) {
		return newNotification(ch, msg, title, urgency, settings.Critical, wantFull), ch.ID, nil
	}
	mention := fmt.Sprintf("Mention in #%s", ch.Label())

	if !settings.Member {
		if mentioned && ch.Type != "dm" && (ch.Access().Open() || storedSuperAdmin(store, identityID)) {
			return notify(mention, domain.UrgencyActive)
		}
		return nil, 0, nil
	}
	if settings.Level == domain.NotifyNone {
		return nil, 0, nil
	}
	switch {
	case msg.ChannelType == "dm":
		return notify(fmt.Sprintf("DM from %s", msg.From), domain.UrgencyActive)
	case mentioned:
		return notify(mention, domain.UrgencyActive)
	case settings.Level == domain.NotifyMentions:
		return nil, 0, nil
	case isAlertmanagerMessage(msg.Metadata):
		return notify(fmt.Sprintf("Alert in #%s", ch.Label()), domain.UrgencyActive)
	}
	// Like alerts, a channel marked critical gets through every mode but none.
	if !settings.Critical {
		switch mode {
		case domain.NotifyModeMentions:
			return nil, 0, nil
		case domain.NotifyModeStarredMentions:
			starred, err := store.IsChannelStarred(ch.ID, identityID)
			if err != nil || !starred {
				return nil, 0, err
			}
		}
	}
	return notify(fmt.Sprintf("New message in #%s", msg.ChannelName), domain.UrgencyPassive)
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
