// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/charmbracelet/log"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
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
// mentioned users + DM members + service channel members, minus the sender and
// deactivated identities.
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

	return slices.DeleteFunc(recipients, func(name string) bool {
		ident, err := store.GetIdentityByUsername(name)
		return err == nil && ident.IsDeactivated()
	})
}

// WebhookSubscriber listens for message and answer events and fires webhooks.
type WebhookSubscriber struct {
	store    domain.Store
	policy   *policy.Reloader      // decides who may see whom; may be nil
	external auth.ExternalSubjects // owners whose webhooks are never sent
	sub      domain.Subscription
	hc       *webhookHTTPClient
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
	return newWebhookSubscriber(bus, store, tlsCfg, nil, nil, auth.ExternalSubjects{})
}

// newWebhookSubscriber also counts failed deliveries in metrics (may be nil)
// and skips webhooks owned by external subjects.
func newWebhookSubscriber(bus domain.EventBus, store domain.Store, tlsCfg *WebhookTLSConfig, polRel *policy.Reloader, metrics *Metrics, external auth.ExternalSubjects) (*WebhookSubscriber, error) {
	hc, err := newWebhookHTTPClient(tlsCfg)
	if err != nil {
		return nil, err
	}
	hc.metrics = metrics
	ws := &WebhookSubscriber{
		store:    store,
		policy:   polRel,
		external: external,
		sub:      bus.Subscribe(domain.EventMessageNew, domain.EventPromptResponded, domain.EventPromptWithdrawn, domain.EventHandleChanged),
		hc:       hc,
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
		case handleChangedInput:
			ws.handleHandleChanged(p)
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
	fromType, senderID := "user", ""
	if err == nil {
		fromType, senderID = senderIdent.Type, senderIdent.ID
	}

	bodiesFor := func(msg domain.MessageEvent) *webhookBodies {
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

		return &webhookBodies{flat: payload, proto: func() ([]byte, error) {
			msg.FromType = fromType
			return messagePostedBody(msg, senderID)
		}}
	}
	bodies := bodiesFor(msg)
	for _, hook := range hooks {
		if !msg.HasCustomMedia() {
			ws.fire(hook, bodies)
			continue
		}
		// Each owner gets the text with the emojis it may see.
		var viewer mediaViewer
		if owner, err := ws.store.GetIdentityByID(hook.IdentityID); err == nil {
			viewer = authorizer{ws.store, ws.policy}.viewer(owner.Username)
		}
		own := msg
		own.Body, own.CustomContent = msg.Redact(msg.Body, viewer.sees)
		ws.fire(hook, bodiesFor(own))
	}
}

// webhookBodies are one event's bodies in each webhook format. proto builds the
// Standard Webhooks body on first use; it is nil for events without a shared
// type, which stay flat for every webhook.
type webhookBodies struct {
	flat  any
	proto func() ([]byte, error)

	built    json.RawMessage
	buildErr error
}

func (b *webhookBodies) forFormat(format string) (any, error) {
	if format != domain.WebhookFormatProto || b.proto == nil {
		return b.flat, nil
	}
	if b.built == nil && b.buildErr == nil {
		b.built, b.buildErr = b.proto()
	}
	return b.built, b.buildErr
}

// fire POSTs the event to hook in the hook's format. External owners can't
// register webhooks; any stored from before that rule are skipped here.
func (ws *WebhookSubscriber) fire(hook domain.IdentityWebhook, bodies *webhookBodies) {
	owner, err := ws.store.GetIdentityByID(hook.IdentityID)
	if err != nil {
		ws.hc.metrics.RecordNotificationError(sinkIdentityWebhook)
		log.Warn("webhook: skipped, owner lookup failed", "webhook_id", hook.ID, "identity_id", hook.IdentityID, "err", err)
		return
	}
	if owner.External || ws.external.Has(owner.AuthID) {
		log.Warn("webhook: skipped, owner is external", "webhook_id", hook.ID, "identity_id", hook.IdentityID, "username", owner.Username)
		return
	}
	if owner.IsDeactivated() {
		return
	}
	body, err := bodies.forFormat(hook.Format)
	if err != nil {
		ws.hc.metrics.RecordNotificationError(sinkIdentityWebhook)
		log.Warn("webhook: build proto body", "identity_id", hook.IdentityID, "err", err)
		return
	}
	ws.hc.firePerIdentityWebhook(hook, body)
}

// messagePostedBody is the "message.posted" body of msg. Metadata is opaque to
// Sharkfin, so when it has no Struct form the message is sent without it.
func messagePostedBody(msg domain.MessageEvent, senderID string) ([]byte, error) {
	opts := messagePostedOptions{SenderID: senderID, MentionsExplicit: msg.MentionsExplicit}
	m, err := buildMessagePosted(msg, opts)
	if err != nil {
		log.Warn("webhook: leaving out message metadata", "message_id", msg.MessageID, "err", err)
		msg.Metadata = nil
		if m, err = buildMessagePosted(msg, opts); err != nil {
			return nil, err
		}
	}
	return marshalMessagePostedWebhook(m)
}

// protoActor refers to an identity in Proto events.
func protoActor(i *domain.Identity) *commonv1.ActorRef {
	return &commonv1.ActorRef{Id: i.ID, Username: i.Username, Kind: i.Type}
}

// a2uiRespondedBody is the "a2ui.responded" body of ev.
func (ws *WebhookSubscriber) a2uiRespondedBody(ev domain.PromptRespondedEvent) ([]byte, error) {
	in := a2uiRespondedInput{
		Responder: &commonv1.ActorRef{Username: ev.Response.Responder, Kind: ev.ResponderType},
	}
	if i, err := ws.store.GetIdentityByUsername(ev.Response.Responder); err == nil {
		in.Responder.Id = i.ID
	}
	if q, err := ws.store.GetMessageByID(ev.MessageID); err == nil {
		in.QuestionMetadata = q.Metadata
	} else {
		log.Warn("webhook: get question", "message_id", ev.MessageID, "err", err)
	}
	r, err := buildA2UIResponded(ev, in)
	if err != nil {
		return nil, err
	}
	return marshalA2UIRespondedWebhook(r)
}

// handleHandleChanged tells proto webhooks that a role handle changed hands.
// The event has no flat form, so legacy webhooks don't get it. Like the
// WebSocket event, it goes only to owners who may see everyone it names.
func (ws *WebhookSubscriber) handleHandleChanged(in handleChangedInput) {
	hooks, err := ws.store.GetActiveWebhooksByFormat(domain.WebhookFormatProto)
	if err != nil {
		log.Warn("webhook: get proto hooks", "handle", in.Change.Slug, "err", err)
		return
	}
	names := []string{in.Change.Holder, in.Change.PreviousHolder, in.Actor.GetUsername()}
	names = slices.DeleteFunc(names, func(n string) bool { return n == "" })
	bodies := webhookBodies{proto: func() ([]byte, error) {
		h, err := buildHandleChanged(in)
		if err != nil {
			return nil, err
		}
		return marshalHandleChangedWebhook(h)
	}}
	sees := map[string]bool{} // by owner
	for _, hook := range hooks {
		ok, known := sees[hook.IdentityID]
		if !known {
			ok = ws.ownerSees(hook.IdentityID, names)
			sees[hook.IdentityID] = ok
		}
		if ok {
			ws.fire(hook, &bodies)
		}
	}
}

// ownerSees reports whether a webhook's owner may see all of the names. The
// owner's login-token groups are not known here, so access that comes only
// from them does not count.
func (ws *WebhookSubscriber) ownerSees(identityID string, names []string) bool {
	owner, err := ws.store.GetIdentityByID(identityID)
	if err != nil || owner.IsDeactivated() {
		return false
	}
	caller := auth.Identity{ID: owner.AuthID, Username: owner.Username, Type: owner.Type}
	v, err := newDirectoryView(ws.store, ws.policy, caller, owner.ID)
	if err != nil {
		log.Warn("webhook: directory view", "identity_id", identityID, "err", err)
		return false
	}
	return !slices.ContainsFunc(names, func(n string) bool { return !v.seesName(n) })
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
	// Note came with the choice; it is never the free text answer.
	Note string `json:"note,omitempty"`
	// ResponseID is the stored answer, as a2ui-outcome takes it.
	ResponseID  int64  `json:"response_id,omitempty"`
	RespondedAt string `json:"responded_at"`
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
		ChannelType:       webhookChannelType(ev.ChannelType, ev.ChannelAccess.Public),
		QuestionMessageID: ev.MessageID,
		QuestionSeq:       ev.MessageSeq,
		Responder:         resp.Responder,
		ResponderType:     ev.ResponderType,
		SelectedIDs:       append(make([]string, 0, len(resp.Choices)), resp.Choices...),
		OtherText:         resp.OtherText,
		Note:              resp.Note,
		ResponseID:        resp.ID,
		RespondedAt:       resp.RespondedAt.UTC().Format(time.RFC3339),
		Source:            ev.Source,
	}
	if resp.ReplyMessageID != nil {
		payload.ReplyMessageID = *resp.ReplyMessageID
	}
	if resp.ReplySeq != nil {
		payload.ReplySeq = *resp.ReplySeq
	}
	ws.firePromptWebhooks(ev, &webhookBodies{flat: payload, proto: func() ([]byte, error) {
		return ws.a2uiRespondedBody(ev)
	}})
}

// handlePromptWithdrawn tells the same webhooks that a question was
// withdrawn.
func (ws *WebhookSubscriber) handlePromptWithdrawn(ev domain.PromptWithdrawnEvent) {
	ws.firePromptWebhooks(domain.PromptRespondedEvent(ev), &webhookBodies{flat: PromptWithdrawnWebhookPayload{
		Event:             domain.EventPromptWithdrawn,
		ChannelID:         ev.ChannelID,
		ChannelUUID:       ev.ChannelUUID,
		ChannelName:       ev.ChannelName,
		ChannelType:       webhookChannelType(ev.ChannelType, ev.ChannelAccess.Public),
		QuestionMessageID: ev.MessageID,
		QuestionSeq:       ev.MessageSeq,
		WithdrawnBy:       ev.Response.Responder,
		WithdrawnByType:   ev.ResponderType,
		Reason:            ev.Response.Reason,
		WithdrawnAt:       ev.Response.RespondedAt.UTC().Format(time.RFC3339),
		Source:            ev.Source,
	}})
}

// firePromptWebhooks POSTs the event once to each webhook of the question's
// author and of the channel's service members, except the resolver's own.
func (ws *WebhookSubscriber) firePromptWebhooks(ev domain.PromptRespondedEvent, bodies *webhookBodies) {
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
		ws.fire(hook, bodies)
	}
}

// Close stops the webhook subscriber.
func (ws *WebhookSubscriber) Close() {
	ws.sub.Close()
}
