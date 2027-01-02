// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// --- Identity ---

// Register registers the calling identity as a service bot.
func (c *RESTClient) Register(ctx context.Context) error {
	_, err := c.transport.do(ctx, http.MethodPost, "/api/v1/auth/register", nil, nil)
	return err
}

// --- Channels ---

// Channels returns all channels visible to the current user.
// The REST endpoint shape matches the shared Channel type's JSON tags
// ({name, public, member}); the server also includes an {id} field
// which the client ignores.
func (c *RESTClient) Channels(ctx context.Context) ([]Channel, error) {
	var out []Channel
	if _, err := c.transport.do(ctx, http.MethodGet, "/api/v1/channels", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetChannel returns one channel's metadata (no message content), resolved by
// name, UUID or rename alias; the canonical name and UUID are returned. Errors
// wrap ErrNotFound for unknown channels and DMs.
func (c *RESTClient) GetChannel(ctx context.Context, channel string) (*Channel, error) {
	var out Channel
	path := "/api/v1/channels/" + url.PathEscape(channel)
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateChannel creates a new channel.
func (c *RESTClient) CreateChannel(ctx context.Context, name string, public bool) error {
	body := map[string]any{"name": name, "public": public}
	_, err := c.transport.do(ctx, http.MethodPost, "/api/v1/channels", body, nil)
	return err
}

// CreateChannelWithDisplayName creates a top-level channel that people see as
// displayName. The name stays its address.
func (c *RESTClient) CreateChannelWithDisplayName(ctx context.Context, name, displayName string, public bool) error {
	body := map[string]any{"name": name, "display_name": displayName, "public": public}
	_, err := c.transport.do(ctx, http.MethodPost, "/api/v1/channels", body, nil)
	return err
}

// JoinChannel joins a public channel by name or UUID.
func (c *RESTClient) JoinChannel(ctx context.Context, channel string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/join"
	_, err := c.transport.do(ctx, http.MethodPost, path, nil, nil)
	return err
}

// MoveChannel makes a channel a sub-channel of parent, or a top-level channel
// when parent is empty. Both are names or UUIDs. The channel keeps its name.
func (c *RESTClient) MoveChannel(ctx context.Context, channel, parent string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel)
	_, err := c.transport.do(ctx, http.MethodPatch, path, map[string]string{"parent": parent}, nil)
	return err
}

// ArchiveChannel archives a channel identified by name or UUID.
func (c *RESTClient) ArchiveChannel(ctx context.Context, channel string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/archive"
	_, err := c.transport.do(ctx, http.MethodPost, path, nil, nil)
	return err
}

// UnarchiveChannel brings an archived channel, identified by name or UUID, back.
func (c *RESTClient) UnarchiveChannel(ctx context.Context, channel string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/unarchive"
	_, err := c.transport.do(ctx, http.MethodPost, path, nil, nil)
	return err
}

// RenameChannel renames a non-DM channel identified by name or UUID, together
// with its sub-channels named "<old name>-...".
func (c *RESTClient) RenameChannel(ctx context.Context, channel, newName string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel)
	_, err := c.transport.do(ctx, http.MethodPatch, path, map[string]string{"name": newName}, nil)
	return err
}

// SetChannelDisplayName sets the display name of a top-level channel,
// identified by name or UUID, or clears it when empty. The name stays its
// address.
func (c *RESTClient) SetChannelDisplayName(ctx context.Context, channel, displayName string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel)
	_, err := c.transport.do(ctx, http.MethodPatch, path, map[string]string{"display_name": displayName}, nil)
	return err
}

// SetChannelPublic makes a channel, identified by name or UUID, public or private.
func (c *RESTClient) SetChannelPublic(ctx context.Context, channel string, public bool) error {
	path := "/api/v1/channels/" + url.PathEscape(channel)
	_, err := c.transport.do(ctx, http.MethodPatch, path, map[string]bool{"public": public}, nil)
	return err
}

// SetChannelDefault sets whether new users join a public channel, identified by
// name or UUID. Existing users stay as they are.
func (c *RESTClient) SetChannelDefault(ctx context.Context, channel string, isDefault bool) error {
	path := "/api/v1/channels/" + url.PathEscape(channel)
	_, err := c.transport.do(ctx, http.MethodPatch, path, map[string]bool{"default": isDefault}, nil)
	return err
}

// SetChannelTeam groups a channel, identified by name or UUID, under the team
// with the given slug, or under none when it is empty. It changes no access.
func (c *RESTClient) SetChannelTeam(ctx context.Context, channel, teamSlug string) error {
	path := "/api/v1/channels/" + url.PathEscape(channel)
	_, err := c.transport.do(ctx, http.MethodPatch, path, map[string]string{"team": teamSlug}, nil)
	return err
}

// ListChannelAliases lists channel aliases (admin). A non-empty channel
// (name, alias or UUID) limits the list to that channel.
func (c *RESTClient) ListChannelAliases(ctx context.Context, channel string) ([]ChannelAlias, error) {
	path := "/api/v1/channel-aliases"
	if channel != "" {
		path += "?channel=" + url.QueryEscape(channel)
	}
	var out []ChannelAlias
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AddChannelAlias records alias as a name that resolves to channel (admin).
func (c *RESTClient) AddChannelAlias(ctx context.Context, channel, alias string) (*ChannelAlias, error) {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/aliases"
	var out ChannelAlias
	if _, err := c.transport.do(ctx, http.MethodPost, path, map[string]string{"alias": alias}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveChannelAlias deletes an alias, freeing the name for reuse (admin).
func (c *RESTClient) RemoveChannelAlias(ctx context.Context, alias string) error {
	path := "/api/v1/channel-aliases/" + url.PathEscape(alias)
	_, err := c.transport.do(ctx, http.MethodDelete, path, nil, nil)
	return err
}

// ReadCursors retrieves member read cursors for a channel or DM.
func (c *RESTClient) ReadCursors(ctx context.Context, channel string) (*ChannelReadCursors, error) {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/read-cursors"
	var out ChannelReadCursors
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MarkRead advances the caller's read cursor in a channel or DM.
// If messageID is nil, advances to the latest message.
func (c *RESTClient) MarkRead(ctx context.Context, channel string, messageID *int64) error {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/read"
	var body any
	if messageID != nil {
		body = map[string]any{"message_id": *messageID}
	}
	_, err := c.transport.do(ctx, http.MethodPost, path, body, nil)
	return err
}

// --- Messages ---

// SendMessage sends a message to a channel. Returns the message ID
// assigned by the server.
//
// SendOpts.Metadata is a JSON-encoded string matching the WS path's
// type. The REST endpoint expects a JSON object, not a string, so the
// metadata is parsed into a map before sending. Invalid JSON returns
// an error without contacting the server.
func (c *RESTClient) SendMessage(ctx context.Context, channel, body string, opts *SendOpts) (int64, error) {
	sent, err := c.SendMessageResult(ctx, channel, body, opts)
	if err != nil {
		return 0, err
	}
	return sent.ID, nil
}

// SendMessageResult is SendMessage returning the global id and the
// per-channel seq.
func (c *RESTClient) SendMessageResult(ctx context.Context, channel, body string, opts *SendOpts) (*SentMessage, error) {
	reqBody := map[string]any{"body": body}
	if opts != nil {
		if opts.ThreadID != nil {
			reqBody["thread_id"] = *opts.ThreadID
		}
		if opts.Metadata != nil {
			var m map[string]any
			if err := json.Unmarshal([]byte(*opts.Metadata), &m); err != nil {
				return nil, fmt.Errorf("client: metadata is not valid JSON: %w", err)
			}
			reqBody["metadata"] = m
		}
		if len(opts.AttachmentIDs) > 0 {
			reqBody["attachment_ids"] = opts.AttachmentIDs
		}
		if opts.IdempotencyKey != "" {
			reqBody["idempotency_key"] = opts.IdempotencyKey
		}
		if opts.Mentions != nil {
			reqBody["mentions"] = opts.Mentions
		}
		if len(opts.ReplyTo) > 0 {
			reqBody["reply_to"] = opts.ReplyTo
		}
		if opts.ServiceCard != nil {
			reqBody["service_card"] = opts.ServiceCard
		}
	}
	var out SentMessage
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages"
	if _, err := c.transport.do(ctx, http.MethodPost, path, reqBody, &out); err != nil {
		return nil, err
	}
	if out.Channel == "" {
		out.Channel = channel
	}
	return &out, nil
}

// ListMessages retrieves messages from a channel, subject to
// optional before/after/limit pagination.
func (c *RESTClient) ListMessages(ctx context.Context, channel string, opts *HistoryOpts) ([]Message, error) {
	q := url.Values{}
	if opts != nil {
		if opts.Before != nil {
			q.Set("before", strconv.FormatInt(*opts.Before, 10))
		}
		if opts.After != nil {
			q.Set("after", strconv.FormatInt(*opts.After, 10))
		}
		if opts.BeforeSeq != nil {
			q.Set("before_seq", strconv.FormatInt(*opts.BeforeSeq, 10))
		}
		if opts.AfterSeq != nil {
			q.Set("after_seq", strconv.FormatInt(*opts.AfterSeq, 10))
		}
		if opts.Limit != nil {
			q.Set("limit", strconv.Itoa(*opts.Limit))
		}
	}
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out []Message
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	resolveMessages(c.transport.baseURL, out)
	return out, nil
}

// GetMessageBySeq fetches one message by its per-channel seq.
func (c *RESTClient) GetMessageBySeq(ctx context.Context, channel string, seq int64) (*Message, error) {
	var out Message
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages/" + strconv.FormatInt(seq, 10)
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	msgs := []Message{out}
	resolveMessages(c.transport.baseURL, msgs)
	return &msgs[0], nil
}

// ListMessageReferences lists the later messages that link to #channel#seq, in every
// channel and DM that the caller can read. It moves no read cursor. A target that is
// missing or can't be read is a 404 ServerError.
func (c *RESTClient) ListMessageReferences(ctx context.Context, channel string, seq int64, opts *ReferencesOpts) (*MessageReferences, error) {
	q := url.Values{}
	if opts != nil {
		if opts.Limit != 0 {
			q.Set("limit", strconv.Itoa(opts.Limit))
		}
		if opts.Order != "" {
			q.Set("order", opts.Order)
		}
		if opts.Cursor != "" {
			q.Set("cursor", opts.Cursor)
		}
	}
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages/" + strconv.FormatInt(seq, 10) + "/references"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out MessageReferences
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	for i := range out.References {
		msgs := []Message{out.References[i].Message}
		resolveMessages(c.transport.baseURL, msgs)
		out.References[i].Message = msgs[0]
	}
	return &out, nil
}

func seqReactionsPath(channel string, seq int64) string {
	return "/api/v1/channels/" + url.PathEscape(channel) + "/messages/" + strconv.FormatInt(seq, 10) + "/reactions"
}

// ListReactionsBySeq lists reactions on the message #channel#seq.
func (c *RESTClient) ListReactionsBySeq(ctx context.Context, channel string, seq int64) (*ReactionResult, error) {
	var out ReactionResult
	if _, err := c.transport.do(ctx, http.MethodGet, seqReactionsPath(channel, seq), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// BatchListReactions lists the reactions on up to 100 messages by their global
// IDs, duplicates included. Each message is in the answer once, in no promised
// order: match them by MessageID. Messages that are missing or that the caller
// can't read are left out.
func (c *RESTClient) BatchListReactions(ctx context.Context, messageIDs []int64) ([]ReactionResult, error) {
	var out struct {
		Messages []ReactionResult `json:"messages"`
	}
	if messageIDs == nil {
		messageIDs = []int64{}
	}
	body := map[string]any{"message_ids": messageIDs}
	if _, err := c.transport.do(ctx, http.MethodPost, "/api/v1/messages/reactions/batch", body, &out); err != nil {
		return nil, err
	}
	return out.Messages, nil
}

// AddReactionBySeq adds (or, with toggle, toggles) an emoji reaction on
// the message #channel#seq.
func (c *RESTClient) AddReactionBySeq(ctx context.Context, channel string, seq int64, emoji string, toggle bool) (*ReactionResult, error) {
	var out ReactionResult
	body := map[string]any{"emoji": emoji, "toggle": toggle}
	if _, err := c.transport.do(ctx, http.MethodPost, seqReactionsPath(channel, seq), body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveReactionBySeq removes the caller's emoji reaction from the
// message #channel#seq.
func (c *RESTClient) RemoveReactionBySeq(ctx context.Context, channel string, seq int64, emoji string) (*ReactionResult, error) {
	var out ReactionResult
	path := seqReactionsPath(channel, seq) + "/" + url.PathEscape(emoji)
	if _, err := c.transport.do(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- Webhooks ---

// RegisterWebhook registers a webhook URL for the calling identity.
// Returns the webhook ID.
func (c *RESTClient) RegisterWebhook(ctx context.Context, hookURL string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if _, err := c.transport.do(ctx, http.MethodPost, "/api/v1/webhooks", map[string]string{"url": hookURL}, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// ListWebhooks returns all active webhooks for the calling identity.
func (c *RESTClient) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	var out []Webhook
	if _, err := c.transport.do(ctx, http.MethodGet, "/api/v1/webhooks", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateWebhook registers a webhook URL like RegisterWebhook, with a payload
// format, and returns the webhook. With an empty format, a URL that is
// registered already keeps the one it has, and a new one is legacy.
func (c *RESTClient) CreateWebhook(ctx context.Context, hookURL, format string) (*Webhook, error) {
	body := map[string]string{"url": hookURL}
	if format != "" {
		body["format"] = format
	}
	var out Webhook
	if _, err := c.transport.do(ctx, http.MethodPost, "/api/v1/webhooks", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetWebhookFormat changes the payload format of one of the caller's webhooks.
// Returns an error wrapping ErrNotFound when the caller has no such webhook.
func (c *RESTClient) SetWebhookFormat(ctx context.Context, id, format string) (*Webhook, error) {
	var out Webhook
	path := "/api/v1/webhooks/" + url.PathEscape(id)
	if _, err := c.transport.do(ctx, http.MethodPatch, path, map[string]string{"format": format}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UnregisterWebhook removes a registered webhook by ID.
func (c *RESTClient) UnregisterWebhook(ctx context.Context, id string) error {
	path := "/api/v1/webhooks/" + url.PathEscape(id)
	_, err := c.transport.do(ctx, http.MethodDelete, path, nil, nil)
	return err
}

// Ask posts a question with 2 to 10 options. It does not wait: the answer
// arrives as a message that mentions the caller.
func (c *RESTClient) Ask(ctx context.Context, channel, question string, opts AskOpts) (*AskResult, error) {
	body := map[string]any{
		"question": question, "options": opts.Options, "multi": opts.Multi, "other": opts.Other,
	}
	if opts.Checklist {
		body["checklist"] = true
	}
	if len(opts.For) > 0 {
		body["for"] = opts.For
	}
	if len(opts.AttachmentIDs) > 0 {
		body["attachment_ids"] = opts.AttachmentIDs
	}
	if len(opts.ReplyTo) > 0 {
		body["reply_to"] = opts.ReplyTo
	}
	if opts.Header != nil {
		body["header"] = opts.Header
	}
	if len(opts.Steps) > 0 {
		body["steps"] = opts.Steps
	}
	var out AskResult
	if _, err := c.transport.do(ctx, http.MethodPost, "/api/v1/channels/"+url.PathEscape(channel)+"/ask", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResolveBySeq resolves (locks) the question #channel#seq on behalf of
// req.ResolvedBy. Only the asker or a policy prompt resolver may. Returns
// an error wrapping ErrConflict when the question is already answered.
func (c *RESTClient) ResolveBySeq(ctx context.Context, channel string, seq int64, req ResolvePromptRequest) (*ResolveResult, error) {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages/" + strconv.FormatInt(seq, 10) + "/a2ui-resolve"
	return c.resolve(ctx, path, req)
}

// ResolveByID resolves (locks) the question with global message ID
// messageID. See ResolveBySeq.
func (c *RESTClient) ResolveByID(ctx context.Context, messageID int64, req ResolvePromptRequest) (*ResolveResult, error) {
	return c.resolve(ctx, "/api/v1/messages/"+strconv.FormatInt(messageID, 10)+"/a2ui-resolve", req)
}

func (c *RESTClient) resolve(ctx context.Context, path string, req ResolvePromptRequest) (*ResolveResult, error) {
	var out ResolveResult
	if _, err := c.transport.do(ctx, http.MethodPost, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdatePromptOutcome sets what the answer to the question with global message
// ID messageID led to. Only the asker may, once the question is answered (an
// error wrapping ErrConflict before that). The answer itself stays as it is,
// and the same request again changes nothing.
func (c *RESTClient) UpdatePromptOutcome(ctx context.Context, messageID int64, req UpdatePromptOutcomeRequest) (*AnswerResult, error) {
	var out AnswerResult
	path := "/api/v1/messages/" + strconv.FormatInt(messageID, 10) + "/a2ui-outcome"
	if _, err := c.transport.do(ctx, http.MethodPost, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AnswerBySeq answers the question #channel#seq. otherText is nil without
// a free text answer.
func (c *RESTClient) AnswerBySeq(ctx context.Context, channel string, seq int64, choices []string, otherText *string) (*AnswerResult, error) {
	return c.SendAnswerBySeq(ctx, channel, seq, AnswerRequest{Choices: choices, OtherText: otherText})
}

// SendAnswerBySeq answers the question #channel#seq like AnswerBySeq, with
// the responder's own sender metadata when req has it.
func (c *RESTClient) SendAnswerBySeq(ctx context.Context, channel string, seq int64, req AnswerRequest) (*AnswerResult, error) {
	var out AnswerResult
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages/" + strconv.FormatInt(seq, 10) + "/a2ui-respond"
	if _, err := c.transport.do(ctx, http.MethodPost, path, req.body(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ToggleChecklistBySeq ticks (checked true) or unticks item itemID of the
// checklist #channel#seq. Returns an error wrapping ErrConflict when the
// checklist is already completed or resolved.
func (c *RESTClient) ToggleChecklistBySeq(ctx context.Context, channel string, seq int64, itemID string, checked bool) (*ChecklistToggleResult, error) {
	return c.SendChecklistToggleBySeq(ctx, channel, seq, ChecklistToggleRequest{ItemID: itemID, Checked: checked})
}

// SendChecklistToggleBySeq ticks or unticks an item like
// ToggleChecklistBySeq, with the responder's own sender metadata when req has
// it.
func (c *RESTClient) SendChecklistToggleBySeq(ctx context.Context, channel string, seq int64, req ChecklistToggleRequest) (*ChecklistToggleResult, error) {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/messages/" + strconv.FormatInt(seq, 10) + "/a2ui-checklist"
	return c.toggleChecklist(ctx, path, req)
}

// ToggleChecklistByID ticks or unticks an item of the checklist with global
// message ID messageID. See ToggleChecklistBySeq.
func (c *RESTClient) ToggleChecklistByID(ctx context.Context, messageID int64, itemID string, checked bool) (*ChecklistToggleResult, error) {
	return c.SendChecklistToggleByID(ctx, messageID, ChecklistToggleRequest{ItemID: itemID, Checked: checked})
}

// SendChecklistToggleByID is SendChecklistToggleBySeq for a global message ID.
func (c *RESTClient) SendChecklistToggleByID(ctx context.Context, messageID int64, req ChecklistToggleRequest) (*ChecklistToggleResult, error) {
	return c.toggleChecklist(ctx, "/api/v1/messages/"+strconv.FormatInt(messageID, 10)+"/a2ui-checklist", req)
}

func (c *RESTClient) toggleChecklist(ctx context.Context, path string, req ChecklistToggleRequest) (*ChecklistToggleResult, error) {
	var out ChecklistToggleResult
	if _, err := c.transport.do(ctx, http.MethodPost, path, req.body(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}
