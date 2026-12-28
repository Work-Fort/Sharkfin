// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	defaultNotificationsPage = 50
	maxNotificationsPage     = 200
	maxNotificationDismissed = 200
	// One request looks at up to this many messages, so that a device with
	// strict filters needn't ask for one empty page after another.
	notificationsScanBatch   = 200
	notificationsScanBatches = 5
	// resyncMessages is how far before the latest message a device starts whose
	// cursor this server can't continue.
	resyncMessages = 200
)

// --- GET /api/v1/me/notifications ---

// handleGetMyNotifications answers one page of what /notifications/subscribe
// would replay on the mobile surface, for a device that was just woken. Both
// have the same cursor. Without ?since= it only says where to start, like the
// WebSocket, which then replays nothing.
func (h *RESTHandler) handleGetMyNotifications(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	q := r.URL.Query()
	if s := q.Get("surface"); s != "" && s != domain.NotifySurfaceMobile {
		http.Error(w, "surface must be mobile", http.StatusBadRequest)
		return
	}
	since := int64(-1)
	// An empty one is an error: a client that reads an omitted next_cursor (0) as
	// "" would otherwise skip to the latest message.
	if q.Has("since") {
		id, err := strconv.ParseInt(q.Get("since"), 10, 64)
		if err != nil || id < 0 {
			http.Error(w, "since must be a message ID", http.StatusBadRequest)
			return
		}
		since = id
	}
	limit := defaultNotificationsPage
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			http.Error(w, "limit must be a positive number", http.StatusBadRequest)
			return
		}
		limit = min(n, maxNotificationsPage)
	}
	fail := func(what string, err error) {
		log.Error("rest: notifications: "+what, "username", identity.Username, "err", err)
		http.Error(w, "get notifications failed", http.StatusInternalServerError)
	}

	settled, latest, err := h.store.NotificationHead()
	if err != nil {
		fail("head", err)
		return
	}
	prefs, err := h.store.GetNotificationPreferences(identity.ID)
	if err != nil {
		fail("preferences", err)
		return
	}
	mode := prefs.ModeFor(domain.NotifySurfaceMobile)
	sees := authorizer{h.store, h.policy}.viewer(identity.Username).sees

	out := &sharkfinv1.GetNotificationsResponse{}
	cursor := since
	switch {
	case since < 0:
		cursor = settled
	case since > latest:
		// Only another database had that message, such as this one before a restore.
		out.ResyncRequired = true
		cursor = max(settled-resyncMessages, 0)
	}

scan:
	for range notificationsScanBatches {
		if cursor >= settled {
			break
		}
		missed, err := h.store.GetMessagesBetween(identity.ID, cursor, settled, notificationsScanBatch)
		if err != nil {
			fail("messages", err)
			return
		}
		for _, nm := range missed {
			if len(out.Notifications) == limit {
				break scan
			}
			if checkPolicyChannelAccess(h.policy, caller, nm.ChannelUUID, nm.ChannelName, nm.ChannelAccess, "read") {
				evt := missedMessageEvent(nm, identity.ID)
				evt.Body, evt.CustomContent = evt.Redact(evt.Body, sees)
				n, chID, err := classifyMessage(h.store, evt, identity.Username, identity.ID, mode, isTrueParam(r, "full_body"))
				if err != nil {
					// Going on would move the cursor past it.
					fail("classify", err)
					return
				}
				if n != nil && !alreadyRead(h.store, identity.ID, chID, nm.ID) {
					pn, err := notificationToProto(*n)
					if err != nil {
						log.Warn("notifications: convert notification failed", "user", identity.Username, "id", n.ID, "err", err)
					} else {
						out.Notifications = append(out.Notifications, pn)
					}
				}
			}
			cursor = nm.ID
		}
		if len(missed) < notificationsScanBatch {
			cursor = settled // the store had nothing else for this user up to here
		}
	}
	out.NextCursor = cursor
	out.HasMore = cursor < latest

	cursors, err := h.store.ListReadCursorsByIdentity(identity.ID)
	if err != nil {
		fail("read cursors", err)
		return
	}
	// The latest first: those are the ones that a cut-off list must have.
	slices.SortStableFunc(cursors, func(a, b domain.IdentityReadCursor) int {
		return cmp.Compare(b.LastReadMessageID, a.LastReadMessageID)
	})
	for _, rc := range cursors {
		if !checkPolicyChannelAccess(h.policy, caller, rc.ChannelUUID, rc.ChannelName, rc.ChannelAccess, "read") {
			continue
		}
		if len(out.Dismissals) == maxNotificationDismissed {
			out.DismissalsTruncated = true
			break
		}
		out.Dismissals = append(out.Dismissals, dismissToProto(dismissPayload{
			Type: "dismiss", Channel: rc.ChannelName, ChannelUUID: rc.ChannelUUID, UpToID: rc.LastReadMessageID,
		}))
	}
	writeWire(w, http.StatusOK, out)
}

// missedMessageEvent is the event that a stored message had when it was sent,
// as far as identityID's notifications need it.
func missedMessageEvent(nm domain.NotificationMessage, identityID string) domain.MessageEvent {
	fromType := nm.FromType
	if fromType == "" {
		fromType = "user"
	}
	var mentionIDs []string
	if nm.Mentioned {
		mentionIDs = []string{identityID}
	}
	return domain.MessageEvent{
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
		CustomContent:      nm.CustomContent,
	}
}

// alreadyRead reports whether identityID's read cursor covers a message.
func alreadyRead(store domain.Store, identityID string, channelID, messageID int64) bool {
	if messageID <= 0 || channelID <= 0 {
		return false
	}
	rc, err := store.GetReadCursor(identityID, channelID)
	return err == nil && rc != nil && rc.LastReadMessageID >= messageID
}
