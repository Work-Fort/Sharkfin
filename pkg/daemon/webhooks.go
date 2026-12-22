// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// WebhookPayload is the JSON body POSTed to the webhook URL.
type WebhookPayload struct {
	Event       string  `json:"event"`
	ChannelID   int64   `json:"channel_id"`
	ChannelName string  `json:"channel_name"`
	ChannelType string  `json:"channel_type"`
	From        string  `json:"from"`
	FromType    string  `json:"from_type"`
	MessageID   int64   `json:"message_id"`
	MessageSeq  int64   `json:"seq,omitempty"`
	Body        string  `json:"body"`
	Metadata    *string `json:"metadata"`
	SentAt      string  `json:"sent_at"`
	// Attachments are metadata only; fetch URLs via POST /api/v1/attachments/urls.
	Attachments []attachmentBrief `json:"attachments,omitempty"`

	// Legacy fields — kept for global webhook_url backwards compatibility.
	Recipient string `json:"recipient,omitempty"`
	Channel   string `json:"channel,omitempty"`
}

// WebhookEvent contains the data needed to fire webhooks for a message.
type WebhookEvent struct {
	ChannelID   int64
	ChannelName string
	ChannelType string
	From        string
	FromType    string // identity type of sender
	Body        string
	Metadata    *string
	MessageID   int64
	SentAt      time.Time
	Recipients  []string // for legacy global webhook
}

// fireWebhooks POSTs a notification to webhookURL for each recipient.
// Each POST runs in its own goroutine. Failures are logged and ignored.
func (hc *webhookHTTPClient) fireWebhooks(webhookURL string, evt WebhookEvent) {
	for _, recipient := range evt.Recipients {
		payload := WebhookPayload{
			Event:       "message.new",
			Recipient:   recipient,
			Channel:     evt.ChannelName,
			ChannelType: evt.ChannelType,
			From:        evt.From,
			MessageID:   evt.MessageID,
			SentAt:      evt.SentAt.UTC().Format(time.RFC3339),
		}
		go func() {
			status, err := hc.postJSON(webhookURL, payload)
			if err != nil {
				hc.metrics.RecordNotificationError(sinkGlobalWebhook)
				log.Warn("webhook: post failed", "recipient", payload.Recipient, "err", err)
				return
			}
			if status >= 400 {
				hc.metrics.RecordNotificationError(sinkGlobalWebhook)
				log.Warn("webhook: bad status", "recipient", payload.Recipient, "status", status)
			}
		}()
	}
}

// firePerIdentityWebhook POSTs payload to a per-identity webhook.
// Runs in its own goroutine. Failures are logged and ignored.
func (hc *webhookHTTPClient) firePerIdentityWebhook(hook domain.IdentityWebhook, payload any) {
	go func() {
		status, err := hc.postJSON(hook.URL, payload)
		if err != nil {
			hc.metrics.RecordNotificationError(sinkIdentityWebhook)
			log.Warn("webhook: per-identity post failed", "identity_id", hook.IdentityID, "url", hook.URL, "err", err)
			return
		}
		if status >= 400 {
			hc.metrics.RecordNotificationError(sinkIdentityWebhook)
			log.Warn("webhook: per-identity bad status", "identity_id", hook.IdentityID, "status", status)
		}
	}()
}

// computeRecipients returns the list of users who should be notified:
// mentioned users + DM members + service channel members, minus the sender.
// channelID must already be resolved by the caller to avoid a redundant lookup.
func computeRecipients(msg domain.MessageEvent, channelID int64, store domain.Store) []string {
	seen := make(map[string]bool)
	var recipients []string

	// Mentioned users. Mentions names groups (@<team>-team) by their slug,
	// so prefer the resolved identities, which include every group member.
	mentioned := msg.Mentions
	if len(msg.MentionIdentityIDs) > 0 {
		mentioned = make([]string, 0, len(msg.MentionIdentityIDs))
		for _, id := range msg.MentionIdentityIDs {
			if ident, err := store.GetIdentityByID(id); err == nil {
				mentioned = append(mentioned, ident.Username)
			}
		}
	}
	for _, m := range mentioned {
		if m != msg.From && !seen[m] {
			seen[m] = true
			recipients = append(recipients, m)
		}
	}

	// DM participants — fetch member list once and reuse for both DM and service scan.
	if msg.ChannelType == "dm" {
		if members, err := store.ChannelMemberUsernames(channelID); err == nil {
			for _, m := range members {
				if m != msg.From && !seen[m] {
					seen[m] = true
					recipients = append(recipients, m)
				}
			}
		}
	}

	// Service members of any channel type — single SQL JOIN, no N+1.
	if serviceMembers, err := store.GetServiceMemberUsernames(channelID); err == nil {
		for _, m := range serviceMembers {
			if m != msg.From && !seen[m] {
				seen[m] = true
				recipients = append(recipients, m)
			}
		}
	}

	return recipients
}

// WebhookSubscriber listens for message and answer events and fires webhooks.
type WebhookSubscriber struct {
	store domain.Store
	sub   domain.Subscription
	hc    *webhookHTTPClient
}

// NewWebhookSubscriber creates a subscriber that fires webhooks on new
// messages and answered questions, without a client certificate.
func NewWebhookSubscriber(bus domain.EventBus, store domain.Store) *WebhookSubscriber {
	ws, err := NewWebhookSubscriberWithTLS(bus, store, nil)
	if err != nil {
		// Unreachable: a nil TLS config has no files to load.
		panic(err)
	}
	return ws
}

// NewWebhookSubscriberWithTLS is NewWebhookSubscriber with outbound TLS
// settings (client certificate for mTLS and a CA bundle). The files are
// loaded up front, so bad settings fail here, and reloaded when they change.
func NewWebhookSubscriberWithTLS(bus domain.EventBus, store domain.Store, tlsCfg *WebhookTLSConfig) (*WebhookSubscriber, error) {
	return newWebhookSubscriber(bus, store, tlsCfg, nil)
}

// newWebhookSubscriber also counts failed deliveries in metrics (may be nil).
func newWebhookSubscriber(bus domain.EventBus, store domain.Store, tlsCfg *WebhookTLSConfig, metrics *Metrics) (*WebhookSubscriber, error) {
	hc, err := newWebhookHTTPClient(tlsCfg)
	if err != nil {
		return nil, err
	}
	hc.metrics = metrics
	ws := &WebhookSubscriber{
		store: store,
		sub:   bus.Subscribe(domain.EventMessageNew, domain.EventPromptResponded, domain.EventPromptWithdrawn),
		hc:    hc,
	}
	go ws.run()
	return ws, nil
}

func (ws *WebhookSubscriber) run() {
	for evt := range ws.sub.Events() {
		switch p := evt.Payload.(type) {
		case domain.MessageEvent:
			ws.handleMessage(p)
		case domain.PromptRespondedEvent:
			ws.handlePromptResponded(p)
		case domain.PromptWithdrawnEvent:
			ws.handlePromptWithdrawn(p)
		}
	}
}

func (ws *WebhookSubscriber) handleMessage(msg domain.MessageEvent) {
	// Resolve channel once; used by both the legacy and per-identity paths.
	ref := msg.ChannelUUID
	if ref == "" {
		ref = msg.ChannelName
	}
	ch, err := ws.store.GetChannelByRef(ref)
	if err != nil {
		return
	}

	// 1. Legacy global webhook
	webhookURL, err := ws.store.GetSetting("webhook_url")
	if err == nil && webhookURL != "" {
		recipients := computeRecipients(msg, ch.ID, ws.store)
		if len(recipients) > 0 {
			ws.hc.fireWebhooks(webhookURL, WebhookEvent{
				ChannelName: msg.ChannelName,
				ChannelType: msg.ChannelType,
				From:        msg.From,
				MessageID:   msg.MessageID,
				SentAt:      msg.SentAt,
				Recipients:  recipients,
			})
		}
	}

	// 2. Per-identity webhooks for all service members of the channel.
	hooks, err := ws.store.GetWebhooksForChannel(ch.ID)
	if err != nil {
		log.Warn("webhook: get channel hooks", "channel", msg.ChannelName, "err", err)
		return
	}

	// Lookup sender identity type.
	senderIdent, err := ws.store.GetIdentityByUsername(msg.From)
	fromType := "user"
	if err == nil {
		fromType = senderIdent.Type
	}

	payload := WebhookPayload{
		Event:       "message.new",
		ChannelID:   ch.ID,
		ChannelName: msg.ChannelName,
		ChannelType: msg.ChannelType,
		From:        msg.From,
		FromType:    fromType,
		MessageID:   msg.MessageID,
		MessageSeq:  msg.MessageSeq,
		Body:        msg.Body,
		Metadata:    msg.Metadata,
		SentAt:      msg.SentAt.UTC().Format(time.RFC3339),
		Attachments: attachmentBriefs(msg.Attachments),
	}

	for _, hook := range hooks {
		ws.hc.firePerIdentityWebhook(hook, payload)
	}
}

// PromptRespondedWebhookPayload is the JSON body POSTed for a2ui.responded.
type PromptRespondedWebhookPayload struct {
	Event             string `json:"event"`
	ChannelID         int64  `json:"channel_id"`
	ChannelUUID       string `json:"channel_uuid"`
	ChannelName       string `json:"channel_name"`
	ChannelType       string `json:"channel_type"` // public, private or dm
	QuestionMessageID int64  `json:"question_message_id"`
	QuestionSeq       int64  `json:"question_seq"`
	ReplyMessageID    int64  `json:"reply_message_id"`
	ReplySeq          int64  `json:"reply_seq"`
	Responder         string `json:"responder"`
	ResponderType     string `json:"responder_type"`
	// SelectedIDs is always an array: [] when only free text was given.
	SelectedIDs []string `json:"selected_ids"`
	OtherText   *string  `json:"other_text,omitempty"`
	RespondedAt string   `json:"responded_at"`
	// Source names the external system that resolved the question via
	// a2ui-resolve (e.g. "flow").
	Source string `json:"source,omitempty"`
}

// PromptWithdrawnWebhookPayload is the JSON body POSTed for a2ui.withdrawn.
// It has none of the answer fields of a2ui.responded.
type PromptWithdrawnWebhookPayload struct {
	Event             string  `json:"event"`
	ChannelID         int64   `json:"channel_id"`
	ChannelUUID       string  `json:"channel_uuid"`
	ChannelName       string  `json:"channel_name"`
	ChannelType       string  `json:"channel_type"` // public, private or dm
	QuestionMessageID int64   `json:"question_message_id"`
	QuestionSeq       int64   `json:"question_seq"`
	WithdrawnBy       string  `json:"withdrawn_by"`
	WithdrawnByType   string  `json:"withdrawn_by_type"`
	Reason            *string `json:"reason,omitempty"`
	WithdrawnAt       string  `json:"withdrawn_at"`
	Source            string  `json:"source,omitempty"`
}

// webhookChannelType names a channel's visibility for webhook payloads.
func webhookChannelType(chType string, public bool) string {
	switch {
	case chType == "dm":
		return "dm"
	case public:
		return "public"
	default:
		return "private"
	}
}

// handlePromptResponded tells the question's author and the channel's
// service members that a question was answered. Each webhook gets one POST.
func (ws *WebhookSubscriber) handlePromptResponded(ev domain.PromptRespondedEvent) {
	resp := ev.Response
	payload := PromptRespondedWebhookPayload{
		Event:             domain.EventPromptResponded,
		ChannelID:         ev.ChannelID,
		ChannelUUID:       ev.ChannelUUID,
		ChannelName:       ev.ChannelName,
		ChannelType:       webhookChannelType(ev.ChannelType, ev.ChannelPublic),
		QuestionMessageID: ev.MessageID,
		QuestionSeq:       ev.MessageSeq,
		Responder:         resp.Responder,
		ResponderType:     ev.ResponderType,
		SelectedIDs:       append(make([]string, 0, len(resp.Choices)), resp.Choices...),
		OtherText:         resp.OtherText,
		RespondedAt:       resp.RespondedAt.UTC().Format(time.RFC3339),
		Source:            ev.Source,
	}
	if resp.ReplyMessageID != nil {
		payload.ReplyMessageID = *resp.ReplyMessageID
	}
	if resp.ReplySeq != nil {
		payload.ReplySeq = *resp.ReplySeq
	}
	ws.firePromptWebhooks(ev, payload)
}

// handlePromptWithdrawn tells the same webhooks that a question was
// withdrawn.
func (ws *WebhookSubscriber) handlePromptWithdrawn(ev domain.PromptWithdrawnEvent) {
	ws.firePromptWebhooks(domain.PromptRespondedEvent(ev), PromptWithdrawnWebhookPayload{
		Event:             domain.EventPromptWithdrawn,
		ChannelID:         ev.ChannelID,
		ChannelUUID:       ev.ChannelUUID,
		ChannelName:       ev.ChannelName,
		ChannelType:       webhookChannelType(ev.ChannelType, ev.ChannelPublic),
		QuestionMessageID: ev.MessageID,
		QuestionSeq:       ev.MessageSeq,
		WithdrawnBy:       ev.Response.Responder,
		WithdrawnByType:   ev.ResponderType,
		Reason:            ev.Response.Reason,
		WithdrawnAt:       ev.Response.RespondedAt.UTC().Format(time.RFC3339),
		Source:            ev.Source,
	})
}

// firePromptWebhooks POSTs payload once to each webhook of the question's
// author and of the channel's service members, except the resolver's own.
func (ws *WebhookSubscriber) firePromptWebhooks(ev domain.PromptRespondedEvent, payload any) {
	var hooks []domain.IdentityWebhook
	if ev.QuestionIdentityID != "" {
		h, err := ws.store.GetActiveWebhooksForIdentity(ev.QuestionIdentityID)
		if err != nil {
			log.Warn("webhook: get asker hooks", "identity_id", ev.QuestionIdentityID, "err", err)
		}
		hooks = append(hooks, h...)
	}
	h, err := ws.store.GetWebhooksForChannel(ev.ChannelID)
	if err != nil {
		log.Warn("webhook: get channel hooks", "channel", ev.ChannelName, "err", err)
	}
	hooks = append(hooks, h...)

	seen := make(map[string]bool, len(hooks))
	for _, hook := range hooks {
		if seen[hook.ID] {
			continue
		}
		seen[hook.ID] = true
		// The resolver acted itself; echoing it back could loop.
		if ev.ResolverIdentityID != "" && hook.IdentityID == ev.ResolverIdentityID {
			continue
		}
		ws.hc.firePerIdentityWebhook(hook, payload)
	}
}

// Close stops the webhook subscriber.
func (ws *WebhookSubscriber) Close() {
	ws.sub.Close()
}
