// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newUserListTool() mcp.Tool {
	return mcp.NewTool("user_list",
		mcp.WithDescription("List all registered users with their online/offline presence status"),
	)
}

func newChannelListTool() mcp.Tool {
	return mcp.NewTool("channel_list",
		mcp.WithDescription("List channels visible to you (public channels and channels you are a member of)"),
	)
}

func newChannelCreateTool() mcp.Tool {
	return mcp.NewTool("channel_create",
		mcp.WithDescription("Create a new channel or depth-2 sub-channel. May be disabled by server configuration."),
		mcp.WithString("name", mcp.Required(), mcp.Description("Channel name (or short sub-channel name when parent is set)")),
		mcp.WithBoolean("public", mcp.Description("Whether the channel is visible to all users (default true; a sub-channel inherits its parent's visibility)")),
		mcp.WithString("parent", mcp.Description("Optional parent top-level channel name or UUID to create a sub-channel under")),
		mcp.WithArray("members", mcp.Description("Usernames of initial members"), mcp.WithStringItems()),
		mcp.WithString("team", mcp.Description("Optional Hive team slug to group a top-level channel under. Grouping only: it gives nobody access. Needs the set_channel_team permission")),
		mcp.WithString("display_name", mcp.Description("Optional label people see for a top-level channel: any text of 1-64 characters. The name stays the channel's address")),
	)
}

func newChannelRenameTool() mcp.Tool {
	return mcp.NewTool("channel_rename",
		mcp.WithDescription("Rename a non-DM channel while preserving its immutable ID and UUID. Its sub-channels named \"<old name>-...\" are renamed with it. Old names keep working as aliases. Or, with display_name instead of name, change the label people see for a top-level channel; its name and links stay."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Existing channel name or UUID")),
		mcp.WithString("name", mcp.Description("New channel name. Required unless display_name is given; change one per call")),
		mcp.WithString("display_name", mcp.Description("New display name of a top-level channel: any text of 1-64 characters, or an empty string for none")),
	)
}

func newChannelSetVisibilityTool() mcp.Tool {
	return mcp.NewTool("channel_set_visibility",
		mcp.WithDescription("Make a channel public or private. Making it public shows its whole history to everyone who can read public channels. Sub-channels keep their own visibility, and a sub-channel of a private channel cannot be made public. Explicit channel rules in the server's policy file still win over this setting. Needs the change_channel_visibility permission."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithBoolean("public", mcp.Required(), mcp.Description("true for public, false for private (members, admins and super admins only)")),
	)
}

func newChannelSetTeamTool() mcp.Tool {
	return mcp.NewTool("channel_set_team",
		mcp.WithDescription("Group a channel under a Hive team, or under none. For grouping only: it never gives or removes access, which stays with the policy, roles and membership. Sub-channels follow their parent and cannot be set. Needs the set_channel_team permission."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithString("team", mcp.Required(), mcp.Description("Team slug, or an empty string for no team")),
	)
}

func newChannelSetDefaultTool() mcp.Tool {
	return mcp.NewTool("channel_set_default",
		mcp.WithDescription("Set whether new users and agents join a public channel when they first connect. Nobody who already connected joins or leaves. The setting follows the channel when it is renamed. Needs the set_default_channel permission."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithBoolean("default", mcp.Required(), mcp.Description("true to have new users join, false to stop that")),
	)
}

func newChannelMoveTool() mcp.Tool {
	return mcp.NewTool("channel_move",
		mcp.WithDescription("Make a channel a sub-channel of a parent, or move a sub-channel back to the top level. The channel keeps its name, UUID, history, members and watches. The parent must be an active top-level channel; a public channel cannot go under a private one, and a channel that has sub-channels cannot become one. Needs the move_channel permission, and set_channel_team when the parent has another team."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithString("parent", mcp.Required(), mcp.Description("Parent channel name or UUID, or an empty string for the top level")),
	)
}

func newChannelArchiveTool() mcp.Tool {
	return mcp.NewTool("channel_archive",
		mcp.WithDescription("Archive a channel: it leaves the channel list and nobody can post in it, but its history stays readable. Undo with channel_unarchive. Needs the archive_channel permission."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
	)
}

func newChannelUnarchiveTool() mcp.Tool {
	return mcp.NewTool("channel_unarchive",
		mcp.WithDescription("Bring an archived channel back. Needs the archive_channel permission."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
	)
}

func newSettingsGetTool() mcp.Tool {
	return mcp.NewTool("settings_get",
		mcp.WithDescription("List the server settings stored in the database. Needs the manage_roles permission."),
	)
}

func newSettingsSetTool() mcp.Tool {
	return mcp.NewTool("settings_set",
		mcp.WithDescription("Change one server setting, without a restart. An empty value returns to the server's startup value. Only an admin or super_admin may."),
		mcp.WithString("key", mcp.Required(), mcp.Description("Setting name, such as media_max_upload (for example 100MiB), session_ttl, presence_timeout, alertmanager_channel or public_share_url")),
		mcp.WithString("value", mcp.Required(), mcp.Description("New value, or an empty string for the startup value")),
	)
}

func newChannelInviteTool() mcp.Tool {
	return mcp.NewTool("channel_invite",
		mcp.WithDescription("Add a user to a channel. You must be a participant of the channel."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name")),
		mcp.WithString("username", mcp.Required(), mcp.Description("Username to invite")),
	)
}

func newChannelJoinTool() mcp.Tool {
	return mcp.NewTool("channel_join",
		mcp.WithDescription("Join a public channel. Private channels require an invite from an existing member."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name")),
	)
}

func newWatchSetTool() mcp.Tool {
	return mcp.NewTool("watch_set",
		mcp.WithDescription("Set your notification level for a channel, joining it if needed. Prefer a temporary watch (duration, such as 30m) so forgotten watches do not keep filling your context; @mentions still reach you after it expires. Without duration or expires_at the watch is permanent."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithString("level", mcp.Required(), mcp.Description("all, mentions, or none")),
		mcp.WithString("duration", mcp.Description("Optional lifetime such as 30m or 2h")),
		mcp.WithString("expires_at", mcp.Description("Optional RFC 3339 expiry time, instead of duration")),
		mcp.WithBoolean("permanent", mcp.Description("Explicitly set a standing watch")),
		mcp.WithBoolean("notify_critical", mcp.Description("Deliver what the level lets through as critical alerts, without delay. Unchanged when left out")),
	)
}

func newWatchListTool() mcp.Tool {
	return mcp.NewTool("watch_list",
		mcp.WithDescription("List the channels you watch, their levels, and when temporary watches expire."),
		mcp.WithBoolean("all", mcp.Description("Include muted channels")),
	)
}

func newSendMessageTool() mcp.Tool {
	return mcp.NewTool("send_message",
		mcp.WithDescription("Send a text message to a channel or DM. Public channels and those of your team need no joining; to post to any other private channel or a DM you must be a participant. Channels and DMs are flat in the UI — reply/reference messages inline as @author #<channel>#<seq> in plain prose (do not wrap #channel, #<channel>#<seq>, @mention, or URLs in backticks)."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name")),
		mcp.WithString("message", mcp.Description("Message text (UTF-8). Required unless attachment_ids is given.")),
		mcp.WithNumber("thread_id", mcp.Description("Legacy optional parent message ID metadata (not rendered as nested threads in the web UI; prefer inline #<channel>#<seq>)")),
		mcp.WithString("metadata", mcp.Description("Optional JSON metadata string (e.g. {\"event_type\":\"task_transitioned\",...}). Your published identity metadata is added as sender_metadata unless you set that key, but without account (Hive's provider account name, never an email address, key or token), profile_revision (decimal string) and hold_target (what Flow holds to pause the sender, agent:<id> or worker:<id>): those are stored only when your own sender_metadata has them. Everyone who can read the message can see it")),
		mcp.WithArray("reply_to", mcp.Description("Who replies should mention instead of you: users, mention groups or project handles (at most 10; stored as metadata.reply_to)"), mcp.WithStringItems()),
		mcp.WithArray("attachment_ids", mcp.WithStringItems(), mcp.Description("Optional ids (att_...) of your pending uploads in this channel to attach (max 10). Upload with POST /api/v1/channels/{channel}/attachments or `sharkfin send --attach`.")),
		mcp.WithString("a2ui", mcp.Description(a2uiFieldDescription)),
		mcp.WithArray("for", mcp.Description("With a2ui: usernames that may act on the card (others see it but cannot act); empty means anyone who can post"), mcp.WithStringItems()),
		mcp.WithBoolean("watch_reactions", mcp.Description("Wake your `sharkfin watch` when a person reacts to this message with an emoji (stored as metadata.watch_reactions). Reactions from agents never wake you")),
	)
}

func newUnreadMessagesTool() mcp.Tool {
	return mcp.NewTool("unread_messages",
		mcp.WithDescription("Get unread messages across all your channels, or filtered by a specific channel"),
		mcp.WithString("channel", mcp.Description("Optional channel name to filter by")),
		mcp.WithBoolean("mentions_only", mcp.Description("If true, return only messages that @mention you")),
		mcp.WithNumber("thread_id", mcp.Description("Legacy filter: return only messages matching this optional thread_id metadata")),
	)
}

func newUnreadCountsTool() mcp.Tool {
	return mcp.NewTool("unread_counts",
		mcp.WithDescription("Get unread message and mention counts per channel. Returns only channels with unreads."),
	)
}

func newMarkReadTool() mcp.Tool {
	return mcp.NewTool("mark_read",
		mcp.WithDescription("Mark a channel as read up to a specific message, or the latest message if not specified. Forward-only: cannot move cursor backwards."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name")),
		mcp.WithNumber("message_id", mcp.Description("Message ID to mark as read up to (default: latest)")),
	)
}

func newReadCursorsTool() mcp.Tool {
	return mcp.NewTool("read_cursors",
		mcp.WithDescription("List per-member read cursors (highest read message ID and timestamp) for a channel or DM."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
	)
}

func newHistoryTool() mcp.Tool {
	return mcp.NewTool("history",
		mcp.WithDescription("Get message history for a channel. Returns the most recent messages in chronological order."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name")),
		mcp.WithNumber("before", mcp.Description("Return messages before this message ID (for pagination)")),
		mcp.WithNumber("after", mcp.Description("Return messages after this message ID")),
		mcp.WithNumber("before_seq", mcp.Description("Return messages before this per-channel seq (the N in #channel#N); not combinable with before/after")),
		mcp.WithNumber("after_seq", mcp.Description("Return messages after this per-channel seq; not combinable with before/after")),
		mcp.WithNumber("limit", mcp.Description("Maximum number of messages to return (default 50, max 100)")),
		mcp.WithNumber("thread_id", mcp.Description("Legacy filter: return only messages matching this optional thread_id metadata")),
	)
}

func newSearchMessagesTool() mcp.Tool {
	return mcp.NewTool("search_messages",
		mcp.WithDescription("Find messages by their words in every channel and direct message you can read, newest first. A message matches when it has all words of q, whole and in any order; there are no operators. Marks nothing as read."),
		mcp.WithString("q", mcp.Required(), mcp.Description("Words to find, at most 256 characters")),
		mcp.WithString("channel", mcp.Description("Only this channel or DM: its current name or UUID")),
		mcp.WithString("from", mcp.Description("Only messages of this username")),
		mcp.WithString("after", mcp.Description("Only messages later than this time, in UTC, such as 2026-12-01T09:00:00Z")),
		mcp.WithString("before", mcp.Description("Only messages earlier than this time, in UTC, such as 2026-12-01T09:00:00Z")),
		mcp.WithNumber("limit", mcp.Description("Maximum number of results (default 25, max 100)")),
		mcp.WithString("cursor", mcp.Description("next_cursor of the page before, with the same q, channel, from, after and before")),
	)
}

func newDMListTool() mcp.Tool {
	return mcp.NewTool("dm_list",
		mcp.WithDescription("List your direct message conversations with other users"),
	)
}

func newDMOpenTool() mcp.Tool {
	return mcp.NewTool("dm_open",
		mcp.WithDescription("Open or create a direct message conversation with another user. Returns the DM channel name."),
		mcp.WithString("username", mcp.Required(), mcp.Description("Username of the person to DM")),
	)
}

func newCapabilitiesTool() mcp.Tool {
	return mcp.NewTool("capabilities",
		mcp.WithDescription("Get your current permissions."),
	)
}

func newSetRoleTool() mcp.Tool {
	return mcp.NewTool("set_role",
		mcp.WithDescription("Set a user's role. Only a super_admin may change a super_admin or assign that role."),
		mcp.WithString("username", mcp.Required(), mcp.Description("Username to update")),
		mcp.WithString("role", mcp.Required(), mcp.Description("Role to assign")),
	)
}

func newCreateRoleTool() mcp.Tool {
	return mcp.NewTool("create_role",
		mcp.WithDescription("Create a new custom role. Only an admin or super_admin may."),
		mcp.WithString("name", mcp.Required(), mcp.Description("Role name")),
	)
}

func newDeleteRoleTool() mcp.Tool {
	return mcp.NewTool("delete_role",
		mcp.WithDescription("Delete a custom role. Built-in roles cannot be deleted. Only an admin or super_admin may."),
		mcp.WithString("name", mcp.Required(), mcp.Description("Role name")),
	)
}

func newGrantPermissionTool() mcp.Tool {
	return mcp.NewTool("grant_permission",
		mcp.WithDescription("Grant a permission to a role. Only an admin or super_admin may."),
		mcp.WithString("role", mcp.Required(), mcp.Description("Role name")),
		mcp.WithString("permission", mcp.Required(), mcp.Description("Permission to grant")),
	)
}

func newRevokePermissionTool() mcp.Tool {
	return mcp.NewTool("revoke_permission",
		mcp.WithDescription("Revoke a permission from a role other than admin and super_admin. Only an admin or super_admin may."),
		mcp.WithString("role", mcp.Required(), mcp.Description("Role name")),
		mcp.WithString("permission", mcp.Required(), mcp.Description("Permission to revoke")),
	)
}

func newListRolesTool() mcp.Tool {
	return mcp.NewTool("list_roles",
		mcp.WithDescription("List all roles and their permissions."),
	)
}

func newSetStateTool() mcp.Tool {
	return mcp.NewTool("set_state",
		mcp.WithDescription("Set your presence state (active, idle, waking, working) and optionally the work item you are on."),
		mcp.WithString("state", mcp.Required(), mcp.Description("State: active, idle, waking, or working")),
		mcp.WithString("work_item", mcp.Description("Optional work item reference (max 128 bytes, no control characters)")),
	)
}

func newWaitForMessagesTool() mcp.Tool {
	return mcp.NewTool("wait_for_messages",
		mcp.WithDescription("Block until unread messages arrive or timeout. Returns unread messages."),
		mcp.WithNumber("timeout",
			mcp.Description("Max seconds to wait (default 30)"),
		),
	)
}

func newMentionGroupCreateTool() mcp.Tool {
	return mcp.NewTool("mention_group_create",
		mcp.WithDescription("Create a new mention group."),
		mcp.WithString("slug", mcp.Required(), mcp.Description("The @-mentionable name for the group")),
	)
}

func newMentionGroupDeleteTool() mcp.Tool {
	return mcp.NewTool("mention_group_delete",
		mcp.WithDescription("Delete a mention group. Only the creator can delete."),
		mcp.WithString("slug", mcp.Required(), mcp.Description("Group slug")),
	)
}

func newMentionGroupGetTool() mcp.Tool {
	return mcp.NewTool("mention_group_get",
		mcp.WithDescription("Get a mention group with its members."),
		mcp.WithString("slug", mcp.Required(), mcp.Description("Group slug")),
	)
}

func newMentionGroupListTool() mcp.Tool {
	return mcp.NewTool("mention_group_list",
		mcp.WithDescription("List all mention groups with their members."),
	)
}

func newMentionGroupAddMemberTool() mcp.Tool {
	return mcp.NewTool("mention_group_add_member",
		mcp.WithDescription("Add a user to a mention group. Only the creator can manage members."),
		mcp.WithString("slug", mcp.Required(), mcp.Description("Group slug")),
		mcp.WithString("username", mcp.Required(), mcp.Description("Username to add")),
	)
}

func newMentionGroupRemoveMemberTool() mcp.Tool {
	return mcp.NewTool("mention_group_remove_member",
		mcp.WithDescription("Remove a user from a mention group. Only the creator can manage members."),
		mcp.WithString("slug", mcp.Required(), mcp.Description("Group slug")),
		mcp.WithString("username", mcp.Required(), mcp.Description("Username to remove")),
	)
}

func newHandleClaimTool() mcp.Tool {
	return mcp.NewTool("handle_claim",
		mcp.WithDescription("Claim an exclusive role handle (e.g. @sharkfin) so mentions of it notify you. Creates the handle on first claim; re-claiming a handle you hold is a silent no-op."),
		mcp.WithString("handle", mcp.Required(), mcp.Description("Handle name without @")),
	)
}

func newHandleReleaseTool() mcp.Tool {
	return mcp.NewTool("handle_release",
		mcp.WithDescription("Release an exclusive role handle you hold (admins may release any)."),
		mcp.WithString("handle", mcp.Required(), mcp.Description("Handle name without @")),
	)
}

func newHandleListTool() mcp.Tool {
	return mcp.NewTool("handle_list",
		mcp.WithDescription("List role handles with their current holder and whether the holder is listening."),
		mcp.WithBoolean("all", mcp.Description("Include broadcast mention groups too")),
	)
}

func newRegisterWebhookTool() mcp.Tool {
	return mcp.NewTool("register_webhook",
		mcp.WithDescription("Register a webhook callback URL for this identity"),
		mcp.WithString("url", mcp.Required(), mcp.Description("Callback URL to POST events to")),
		mcp.WithString("format", mcp.Enum(domain.WebhookFormatLegacy, domain.WebhookFormatProto),
			mcp.Description("Body format: legacy (flat JSON, the default) or proto (Standard Webhooks). Left out, a URL that is already registered keeps its format")),
	)
}

func newUpdateWebhookTool() mcp.Tool {
	return mcp.NewTool("update_webhook",
		mcp.WithDescription("Change the body format of one of your webhooks; its ID stays the same"),
		mcp.WithString("webhook_id", mcp.Required(), mcp.Description("ID of the webhook to change")),
		mcp.WithString("format", mcp.Required(), mcp.Enum(domain.WebhookFormatLegacy, domain.WebhookFormatProto),
			mcp.Description("Body format: legacy (flat JSON) or proto (Standard Webhooks)")),
	)
}

func newUnregisterWebhookTool() mcp.Tool {
	return mcp.NewTool("unregister_webhook",
		mcp.WithDescription("Remove a webhook registration"),
		mcp.WithString("webhook_id", mcp.Required(), mcp.Description("ID of the webhook to remove")),
	)
}

func newListWebhooksTool() mcp.Tool {
	return mcp.NewTool("list_webhooks",
		mcp.WithDescription("List your registered webhooks"),
	)
}

func newReactionAddTool() mcp.Tool {
	return mcp.NewTool("reaction_add",
		mcp.WithDescription("Add an emoji reaction to a message"),
		mcp.WithNumber("message_id", mcp.Description("Global message ID (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel message seq, the N in #channel#N (with channel)")),
		mcp.WithString("emoji", mcp.Required(), mcp.Description("Emoji or shortcode (e.g. 👍, +1, :rocket:)")),
	)
}

func newReactionRemoveTool() mcp.Tool {
	return mcp.NewTool("reaction_remove",
		mcp.WithDescription("Remove your emoji reaction from a message"),
		mcp.WithNumber("message_id", mcp.Description("Global message ID (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel message seq, the N in #channel#N (with channel)")),
		mcp.WithString("emoji", mcp.Required(), mcp.Description("Emoji or shortcode to remove")),
	)
}

func newReactionListTool() mcp.Tool {
	return mcp.NewTool("reaction_list",
		mcp.WithDescription("List reactions grouped by emoji for a message"),
		mcp.WithNumber("message_id", mcp.Description("Global message ID (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel message seq, the N in #channel#N (with channel)")),
	)
}

func newAskTool() mcp.Tool {
	return mcp.NewTool("ask",
		mcp.WithDescription("Ask a question with 2 to 10 options (1 is enough with other, e.g. Approve plus free text notes). Kaz (or the people in for) answers by clicking; the answer arrives later as a message mentioning you. Does not wait."),
		mcp.WithString("channel", mcp.Required(), mcp.Description("Channel name or UUID")),
		mcp.WithString("question", mcp.Required(), mcp.Description("The question")),
		mcp.WithArray("options", mcp.Required(), mcp.Description(`Options as "ID:Label" or "Label" (IDs A, B, C... are assigned)`), mcp.WithStringItems()),
		mcp.WithBoolean("multi", mcp.Description("Allow several choices")),
		mcp.WithBoolean("checklist", mcp.Description("Post a stateful checklist (1 to 10 items, ticked one by one; every tick mentions you and the card locks when all are done). Excludes multi")),
		mcp.WithBoolean("other", mcp.Description("Allow a free text answer (notes on a checklist)")),
		mcp.WithArray("for", mcp.Description("Usernames who may answer (default: any person in the channel)"), mcp.WithStringItems()),
		mcp.WithArray("reply_to", mcp.Description("Who the answers should mention instead of you: users, mention groups or project handles (at most 10; stored as metadata.reply_to)"), mcp.WithStringItems()),
		mcp.WithArray("attachment_ids", mcp.Description("Uploaded attachments to send with the question"), mcp.WithStringItems()),
		mcp.WithArray("images", mcp.Description(`Option pictures as "ID=attachment_id" (the attachment must be in attachment_ids)`), mcp.WithStringItems()),
		mcp.WithArray("option_media", mcp.Description(`Option videos or pictures as "ID=attachment_id" (the attachment must be in attachment_ids; an option has an image or media, not both)`), mcp.WithStringItems()),
		mcp.WithString("media", mcp.Description("Attachment ID (in attachment_ids) of a video or picture shown above the options, e.g. a cut to review")),
		mcp.WithString("other_label", mcp.Description(`Label of the free text answer when other is set (default "Other"), e.g. "Notes"`)),
		mcp.WithString("sender_metadata", mcp.Description(`JSON object string of the sender's model/harness/runtime/account/hold_target for this question, replacing the identity's metadata (e.g. {"model":"...","harness":"...","account":"claude-work","profile_revision":"13","hold_target":"worker:<id>"}). account is Hive's provider account name, never an email address, key or token. hold_target is what Flow holds to pause the sender, agent:<id> or worker:<id>. Everyone who can read the question can see it`)),
	)
}

func newAnswerTool() mcp.Tool {
	return mcp.NewTool("a2ui_respond",
		mcp.WithDescription("Answer a question asked with ask (only if you are listed in its for)"),
		mcp.WithNumber("message_id", mcp.Description("Global message ID of the question (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel seq of the question (with channel)")),
		mcp.WithArray("choices", mcp.Description("Chosen option IDs"), mcp.WithStringItems()),
		mcp.WithString("other_text", mcp.Description("Free text answer, if the question allows it")),
		mcp.WithString("note", mcp.Description("Note that goes with the chosen option, where that option takes one (some need it). Not the free text answer")),
		mcp.WithString("sender_metadata", mcp.Description(`JSON object string of the sender's model/harness/runtime/account/hold_target for the message this posts, replacing the identity's metadata, as for ask. Everyone who can read the message can see it`)),
	)
}

func newChecklistToggleTool() mcp.Tool {
	return mcp.NewTool("a2ui_checklist_toggle",
		mcp.WithDescription("Tick or untick an item of a checklist asked with ask checklist (only if you are listed in its for)"),
		mcp.WithNumber("message_id", mcp.Description("Global message ID of the checklist (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel seq of the checklist (with channel)")),
		mcp.WithString("item_id", mcp.Required(), mcp.Description("Item ID (e.g. A)")),
		mcp.WithBoolean("checked", mcp.Description("true to tick (default), false to untick")),
		mcp.WithString("sender_metadata", mcp.Description(`JSON object string of the sender's model/harness/runtime/account/hold_target for the message this posts, replacing the identity's metadata, as for ask. Everyone who can read the message can see it`)),
	)
}

// a2uiFieldDescription documents the a2ui field on send.
const a2uiFieldDescription = "Optional card: a JSON array holding one A2UI v1.0 createSurface message (version \"1.0\"), optionally followed by updateComponents and updateDataModel messages for the same surface; the finished card must be complete (a component with the id root, no missing children). The message text is still required: it is what command line and MCP readers, search and notifications show. Basic catalog only; a Button may send an event to you (action.event: people press it and you are woken by a reply that mentions your reply handle; read the input with the card_action id in the reply, `sharkfin card action <id>`) or open an https or http address with openUrl; a component may also call a function of yours, an object with @call, a catalogId of your own and args (you get it as a card.function_call event on a registered WebSocket connection and answer with respond_card_function; the web app does not send these calls yet); no other function calls; pass for (usernames of existing users) to limit who may act; media only as \"attachment:<filename>\" naming a file in attachment_ids. Change or close the card later with update_card; read what people's apps could not draw with card_errors. A2UI 1.0 with the basic catalog and agent functions; custom catalogs are not supported. Refusals come back as JSON errors with code, surfaceId, path and message."

func newUpdateCardTool() mcp.Tool {
	return mcp.NewTool("update_card",
		mcp.WithDescription("Update an A2UI card you sent (only the sender may). Send updateComponents, updateDataModel or deleteSurface messages for the card's surface; the result is checked like a new card (every rule, including openUrl only as a button's action and media only from the message's own attachments) and stored as a new revision (at most 200; deleteSurface always works). To remove a component, send its parent without it (what root no longer reaches is dropped). deleteSurface closes the card: it shows its plain text and refuses actions. People who pressed a button on an older revision are told the card changed. An update posts no message, notifies and wakes nobody, and leaves the message text alone. A callRendererFunction message, alone, is answered by the server (result field renderer_function_response, error INVALID_FUNCTION_CALL: no function of the basic catalog may be called by an agent); it stores no revision and asks no viewer. A refusal is a JSON error with code, surfaceId, path and message, or a 409 with the latest card."),
		mcp.WithNumber("message_id", mcp.Description("Global message ID of the card (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel seq of the card message, the N in #channel#N (with channel)")),
		mcp.WithString("a2ui", mcp.Required(), mcp.Description("JSON array of v1.0 updateComponents, updateDataModel messages for the card's surface, or one deleteSurface message by itself (version \"1.0\")")),
		mcp.WithNumber("expected_revision", mcp.Description("Refuse with a conflict unless this is the card's latest revision (guards against a lost update)")),
	)
}
