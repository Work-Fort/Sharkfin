// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// --- Users ---

// Users returns all registered users.
func (c *Client) Users(ctx context.Context) ([]User, error) {
	raw, err := c.request(ctx, "user_list", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Users []User `json:"users"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Users, nil
}

// --- Channels ---

// Channels returns all channels visible to the current user.
func (c *Client) Channels(ctx context.Context) ([]Channel, error) {
	raw, err := c.request(ctx, "channel_list", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Channels []Channel `json:"channels"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Channels, nil
}

// CreateChannel creates a new channel.
func (c *Client) CreateChannel(ctx context.Context, name string, public bool) error {
	_, err := c.request(ctx, "channel_create", map[string]any{
		"name":   name,
		"public": public,
	})
	return err
}

// CreateChannelWithDisplayName creates a top-level channel that people see as
// displayName. The name stays its address.
func (c *Client) CreateChannelWithDisplayName(ctx context.Context, name, displayName string, public bool) error {
	_, err := c.request(ctx, "channel_create", map[string]any{
		"name":         name,
		"display_name": displayName,
		"public":       public,
	})
	return err
}

// InviteToChannel invites a user to a channel.
func (c *Client) InviteToChannel(ctx context.Context, channel, username string) error {
	_, err := c.request(ctx, "channel_invite", map[string]any{
		"channel":  channel,
		"username": username,
	})
	return err
}

// JoinChannel joins a public channel.
func (c *Client) JoinChannel(ctx context.Context, channel string) error {
	_, err := c.request(ctx, "channel_join", map[string]any{
		"channel": channel,
	})
	return err
}

// MoveChannel makes a channel a sub-channel of parent, or a top-level channel
// when parent is empty. Both are names or UUIDs. The channel keeps its name.
func (c *Client) MoveChannel(ctx context.Context, channel, parent string) error {
	_, err := c.request(ctx, "channel_move", map[string]any{
		"channel": channel,
		"parent":  parent,
	})
	return err
}

// ArchiveChannel archives a channel identified by name or UUID.
func (c *Client) ArchiveChannel(ctx context.Context, channel string) error {
	_, err := c.request(ctx, "channel_archive", map[string]any{"channel": channel})
	return err
}

// UnarchiveChannel brings an archived channel, identified by name or UUID, back.
func (c *Client) UnarchiveChannel(ctx context.Context, channel string) error {
	_, err := c.request(ctx, "channel_unarchive", map[string]any{"channel": channel})
	return err
}

// RenameChannel renames a non-DM channel identified by name or UUID, together
// with its sub-channels named "<old name>-...".
func (c *Client) RenameChannel(ctx context.Context, channel, newName string) error {
	_, err := c.request(ctx, "channel_rename", map[string]any{
		"channel": channel,
		"name":    newName,
	})
	return err
}

// SetChannelDisplayName sets the display name of a top-level channel,
// identified by name or UUID, or clears it when empty. The name stays its
// address.
func (c *Client) SetChannelDisplayName(ctx context.Context, channel, displayName string) error {
	_, err := c.request(ctx, "channel_rename", map[string]any{
		"channel":      channel,
		"display_name": displayName,
	})
	return err
}

// SetChannelPublic makes a channel, identified by name or UUID, public or private.
func (c *Client) SetChannelPublic(ctx context.Context, channel string, public bool) error {
	_, err := c.request(ctx, "channel_set_visibility", map[string]any{
		"channel": channel,
		"public":  public,
	})
	return err
}

// SetChannelDefault sets whether new users join a public channel, identified by
// name or UUID. Existing users stay as they are.
func (c *Client) SetChannelDefault(ctx context.Context, channel string, isDefault bool) error {
	_, err := c.request(ctx, "channel_set_default", map[string]any{
		"channel": channel,
		"default": isDefault,
	})
	return err
}

// SetChannelTeam groups a channel, identified by name or UUID, under the team
// with the given slug, or under none when it is empty. It changes no access.
func (c *Client) SetChannelTeam(ctx context.Context, channel, teamSlug string) error {
	_, err := c.request(ctx, "channel_set_team", map[string]any{
		"channel": channel,
		"team":    teamSlug,
	})
	return err
}

// --- Messages ---

// SendMessage sends a message to a channel. Returns the message ID.
func (c *Client) SendMessage(ctx context.Context, channel, body string, opts *SendOpts) (int64, error) {
	sent, err := c.SendMessageResult(ctx, channel, body, opts)
	if err != nil {
		return 0, err
	}
	return sent.ID, nil
}

// SendMessageResult sends a message and returns its global id and
// per-channel seq.
func (c *Client) SendMessageResult(ctx context.Context, channel, body string, opts *SendOpts) (*SentMessage, error) {
	if opts != nil && (opts.IdempotencyKey != "" || opts.Mentions != nil) {
		return nil, fmt.Errorf("%w: SendOpts.IdempotencyKey and Mentions require RESTClient", ErrUnsupported)
	}
	d := map[string]any{
		"channel": channel,
		"body":    body,
	}
	if opts != nil && opts.ThreadID != nil {
		d["thread_id"] = *opts.ThreadID
	}
	if opts != nil && opts.Metadata != nil {
		d["metadata"] = *opts.Metadata
	}
	if opts != nil && len(opts.AttachmentIDs) > 0 {
		d["attachment_ids"] = opts.AttachmentIDs
	}
	if opts != nil && len(opts.ReplyTo) > 0 {
		d["reply_to"] = opts.ReplyTo
	}
	if opts != nil && opts.ServiceCard != nil {
		d["service_card"] = opts.ServiceCard
	}
	raw, err := c.request(ctx, "send_message", d)
	if err != nil {
		return nil, err
	}
	var resp SentMessage
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.Channel == "" {
		resp.Channel = channel
	}
	return &resp, nil
}

// History retrieves message history for a channel.
func (c *Client) History(ctx context.Context, channel string, opts *HistoryOpts) ([]Message, error) {
	d := map[string]any{"channel": channel}
	if opts != nil {
		if opts.Before != nil {
			d["before"] = *opts.Before
		}
		if opts.After != nil {
			d["after"] = *opts.After
		}
		if opts.BeforeSeq != nil {
			d["before_seq"] = *opts.BeforeSeq
		}
		if opts.AfterSeq != nil {
			d["after_seq"] = *opts.AfterSeq
		}
		if opts.Limit != nil {
			d["limit"] = *opts.Limit
		}
		if opts.ThreadID != nil {
			d["thread_id"] = *opts.ThreadID
		}
	}
	raw, err := c.request(ctx, "history", d)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Messages []Message `json:"messages"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	resolveMessages(c.baseURL, resp.Messages)
	return resp.Messages, nil
}

// UnreadMessages retrieves unread messages, optionally filtered.
func (c *Client) UnreadMessages(ctx context.Context, channel string, opts *UnreadOpts) ([]Message, error) {
	d := map[string]any{}
	if channel != "" {
		d["channel"] = channel
	}
	if opts != nil {
		if opts.MentionsOnly {
			d["mentions_only"] = true
		}
		if opts.ThreadID != nil {
			d["thread_id"] = *opts.ThreadID
		}
	}
	raw, err := c.request(ctx, "unread_messages", d)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Messages []Message `json:"messages"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	resolveMessages(c.baseURL, resp.Messages)
	return resp.Messages, nil
}

// UnreadCounts returns unread and mention counts per channel.
func (c *Client) UnreadCounts(ctx context.Context) ([]UnreadCount, error) {
	raw, err := c.request(ctx, "unread_counts", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Counts []UnreadCount `json:"counts"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Counts, nil
}

// MarkRead marks messages as read in a channel. If messageID is 0,
// all messages in the channel are marked read.
func (c *Client) MarkRead(ctx context.Context, channel string, messageID int64) error {
	d := map[string]any{"channel": channel}
	if messageID > 0 {
		d["message_id"] = messageID
	}
	_, err := c.request(ctx, "mark_read", d)
	return err
}

// ReadCursors returns member read cursors for a channel or DM.
func (c *Client) ReadCursors(ctx context.Context, channel string) (*ChannelReadCursors, error) {
	raw, err := c.request(ctx, "read_cursors", map[string]any{
		"channel": channel,
	})
	if err != nil {
		return nil, err
	}
	var resp ChannelReadCursors
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// --- DMs ---

// DMOpen opens or retrieves a DM channel with the given user.
func (c *Client) DMOpen(ctx context.Context, username string) (*DMOpenResult, error) {
	raw, err := c.request(ctx, "dm_open", map[string]any{
		"username": username,
	})
	if err != nil {
		return nil, err
	}
	var result DMOpenResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DMList returns all DM channels for the current user.
func (c *Client) DMList(ctx context.Context) ([]DM, error) {
	raw, err := c.request(ctx, "dm_list", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		DMs []DM `json:"dms"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.DMs, nil
}

// --- Presence ---

// SetState sets the user's presence state ("active", "idle", "waking", or
// "working").
func (c *Client) SetState(ctx context.Context, state string) error {
	_, err := c.request(ctx, "set_state", map[string]any{"state": state})
	return err
}

// SetStateWithWorkItem sets the user's presence state and the work item they
// are on (empty clears it).
func (c *Client) SetStateWithWorkItem(ctx context.Context, state, workItem string) error {
	d := map[string]any{"state": state}
	if workItem != "" {
		d["work_item"] = workItem
	}
	_, err := c.request(ctx, "set_state", d)
	return err
}

// --- Info ---

// Ping sends an application-level ping and waits for pong.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.request(ctx, "ping", nil)
	return err
}

// Version returns the server version string.
func (c *Client) Version(ctx context.Context) (string, error) {
	raw, err := c.request(ctx, "version", nil)
	if err != nil {
		return "", err
	}
	var resp struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	return resp.Version, nil
}

// Capabilities returns the current user's permissions.
func (c *Client) Capabilities(ctx context.Context) ([]string, error) {
	raw, err := c.request(ctx, "capabilities", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Permissions, nil
}

// --- Settings ---

// SetSetting sets a server setting key-value pair.
func (c *Client) SetSetting(ctx context.Context, key, value string) error {
	_, err := c.request(ctx, "set_setting", map[string]any{
		"key":   key,
		"value": value,
	})
	return err
}

// GetSettings returns all server settings.
func (c *Client) GetSettings(ctx context.Context) (map[string]string, error) {
	raw, err := c.request(ctx, "get_settings", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Settings map[string]string `json:"settings"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Settings, nil
}

// --- Mention Groups ---

// CreateMentionGroup creates a new mention group. Returns the group ID.
func (c *Client) CreateMentionGroup(ctx context.Context, slug string) (int64, error) {
	raw, err := c.request(ctx, "mention_group_create", map[string]any{
		"slug": slug,
	})
	if err != nil {
		return 0, err
	}
	var resp struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return 0, err
	}
	return resp.ID, nil
}

// DeleteMentionGroup deletes a mention group by slug.
func (c *Client) DeleteMentionGroup(ctx context.Context, slug string) error {
	_, err := c.request(ctx, "mention_group_delete", map[string]any{"slug": slug})
	return err
}

// GetMentionGroup returns a mention group by slug.
func (c *Client) GetMentionGroup(ctx context.Context, slug string) (*MentionGroup, error) {
	raw, err := c.request(ctx, "mention_group_get", map[string]any{"slug": slug})
	if err != nil {
		return nil, err
	}
	var group MentionGroup
	if err := json.Unmarshal(raw, &group); err != nil {
		return nil, err
	}
	return &group, nil
}

// ListMentionGroups returns all mention groups.
func (c *Client) ListMentionGroups(ctx context.Context) ([]MentionGroup, error) {
	raw, err := c.request(ctx, "mention_group_list", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Groups []MentionGroup `json:"groups"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Groups, nil
}

// AddMentionGroupMember adds a user to a mention group.
func (c *Client) AddMentionGroupMember(ctx context.Context, slug, username string) error {
	_, err := c.request(ctx, "mention_group_add_member", map[string]any{
		"slug":     slug,
		"username": username,
	})
	return err
}

// RemoveMentionGroupMember removes a user from a mention group.
func (c *Client) RemoveMentionGroupMember(ctx context.Context, slug, username string) error {
	_, err := c.request(ctx, "mention_group_remove_member", map[string]any{
		"slug":     slug,
		"username": username,
	})
	return err
}

// --- REST: Webhooks ---

// RegisterWebhook registers a webhook URL for the calling identity.
// Returns the webhook ID.
func (c *Client) RegisterWebhook(ctx context.Context, url string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if _, err := c.httpDo(ctx, http.MethodPost, "/api/v1/webhooks", map[string]string{"url": url}, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// UnregisterWebhook removes a registered webhook by ID.
func (c *Client) UnregisterWebhook(ctx context.Context, id string) error {
	_, err := c.httpDo(ctx, http.MethodDelete, "/api/v1/webhooks/"+id, nil, nil)
	return err
}

// ListWebhooks returns all active webhooks for the calling identity.
func (c *Client) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	var out []Webhook
	if _, err := c.httpDo(ctx, http.MethodGet, "/api/v1/webhooks", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- REST: Identity ---

// Register registers the calling identity as a service bot.
func (c *Client) Register(ctx context.Context) error {
	_, err := c.httpDo(ctx, http.MethodPost, "/api/v1/auth/register", nil, nil)
	return err
}

// Ask posts a question with 2 to 10 options. It does not wait: the answer
// arrives as a message that mentions the caller.
func (c *Client) Ask(ctx context.Context, channel, question string, opts AskOpts) (*AskResult, error) {
	d := map[string]any{
		"channel": channel, "question": question, "options": opts.Options,
		"multi": opts.Multi, "other": opts.Other, "for": opts.For, "attachment_ids": opts.AttachmentIDs,
	}
	if opts.Checklist {
		d["checklist"] = true
	}
	if len(opts.ReplyTo) > 0 {
		d["reply_to"] = opts.ReplyTo
	}
	raw, err := c.request(ctx, "ask", d)
	if err != nil {
		return nil, err
	}
	var out AskResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Answer answers the question #channel#seq. otherText is nil without a
// free text answer.
func (c *Client) Answer(ctx context.Context, channel string, seq int64, choices []string, otherText *string) (*AnswerResult, error) {
	return c.SendAnswer(ctx, channel, seq, AnswerRequest{Choices: choices, OtherText: otherText})
}

// SendAnswer answers the question #channel#seq like Answer, with the
// responder's own sender metadata when req has it.
func (c *Client) SendAnswer(ctx context.Context, channel string, seq int64, req AnswerRequest) (*AnswerResult, error) {
	d := req.body()
	d["channel"], d["seq"] = channel, seq
	raw, err := c.request(ctx, "a2ui_respond", d)
	if err != nil {
		return nil, err
	}
	var out AnswerResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ToggleChecklist ticks (checked true) or unticks item itemID of the
// checklist #channel#seq.
func (c *Client) ToggleChecklist(ctx context.Context, channel string, seq int64, itemID string, checked bool) (*ChecklistToggleResult, error) {
	return c.SendChecklistToggle(ctx, channel, seq, ChecklistToggleRequest{ItemID: itemID, Checked: checked})
}

// SendChecklistToggle ticks or unticks an item like ToggleChecklist, with the
// responder's own sender metadata when req has it.
func (c *Client) SendChecklistToggle(ctx context.Context, channel string, seq int64, req ChecklistToggleRequest) (*ChecklistToggleResult, error) {
	d := req.body()
	d["channel"], d["seq"] = channel, seq
	raw, err := c.request(ctx, "a2ui_checklist_toggle", d)
	if err != nil {
		return nil, err
	}
	var out ChecklistToggleResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
