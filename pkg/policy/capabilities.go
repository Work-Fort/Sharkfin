// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"path"
	"slices"
	"strings"
)

// Canonical capability names (workfort.policy.v1).
const (
	CapMessageSend       = "sharkfin:message:send"
	CapChannelCreate     = "sharkfin:channel:create"
	CapChannelJoin       = "sharkfin:channel:join"
	CapChannelInvite     = "sharkfin:channel:invite"
	CapChannelRead       = "sharkfin:channel:read"
	CapChannelWrite      = "sharkfin:channel:write"
	CapChannelList       = "sharkfin:channel:list"
	CapChannelManage     = "sharkfin:channel:manage"
	CapChannelShare      = "sharkfin:channel:share"
	CapChannelRename     = "sharkfin:channel:rename"
	CapChannelArchive    = "sharkfin:channel:archive"
	CapChannelMove       = "sharkfin:channel:move"
	CapChannelVisibility = "sharkfin:channel:visibility"
	CapChannelTeam       = "sharkfin:channel:team"
	CapChannelDefault    = "sharkfin:channel:default"
	CapDMOpen            = "sharkfin:dm:open"
	CapDMList            = "sharkfin:dm:list"
	CapDMSend            = "sharkfin:dm:send"
	CapDirectoryRead     = "sharkfin:directory:read"
	CapPresenceRead      = "sharkfin:presence:read"
	CapMediaUpload       = "sharkfin:media:upload"
	CapHandleClaim       = "sharkfin:handle:claim"
	CapPolicyDelegate    = "sharkfin:policy:delegate"
	CapPolicyAdmin       = "sharkfin:policy:admin"
	CapRoleManage        = "sharkfin:role:manage"
	CapKeyAdmin          = "sharkfin:key:admin"
	CapSettingsAdmin     = "sharkfin:settings:admin"
	CapSeqRewrite        = "sharkfin:seq:rewrite"
	CapPromptResolve     = "sharkfin:prompt:resolve"
	CapWakeSubscribe     = "sharkfin:wake:subscribe"
	CapWakeTrigger       = "sharkfin:wake:trigger"
	CapAgentHold         = "sharkfin:agent_control:hold"
	CapAgentRelease      = "sharkfin:agent_control:release"
	CapProvisionDelegate = "sharkfin:provisioning:delegate"
	// The three operations of CapProvisionDelegate one by one, each for one team
	// when it has a scope.
	CapProvisionChannelPreview = "sharkfin:provisioning:channel_preview"
	CapProvisionChannelCreate  = "sharkfin:provisioning:channel_create"
	CapProvisionChannelArchive = "sharkfin:provisioning:channel_archive"
	CapEmojiUse                = "sharkfin:emoji:use"
	CapEmojiUpload             = "sharkfin:emoji:upload"
	CapEmojiManage             = "sharkfin:emoji:manage"
	// Not "read": stored rules may give everyone "sharkfin:*:read", which
	// ruleIssues would refuse if a privileged capability had that action.
	CapUsageView    = "sharkfin:usage:view"
	CapStorageView  = "sharkfin:storage:view"
	CapStoragePrune = "sharkfin:storage:prune"

	CapAttachmentCheckAccess = "sharkfin:attachments:check_access"
	CapLiveDesignCheckAccess = "sharkfin:live_designs:check_access"
)

// Scope keys.
const (
	ScopeChannel = "channel"
	ScopeHandle  = "handle"
	ScopeTo      = "to"
	// ScopeTeam takes a literal Hive team ID.
	ScopeTeam = "team"
)

// Sections of the document other than "sharkfin" that grant a capability.
const (
	sectionChannels = "channels"
	sectionHandles  = "handles"
	sectionDMs      = "dms"
	sectionWake     = "wake"
	sectionPrompts  = "prompts"
)

// Capability describes one permission.
type Capability struct {
	Name, Label, Description, Category string
	// Aliases are the names of the database role permissions it replaces.
	Aliases []string
	// Sensitive: a rule must name who gets it. Wildcard resources, "*", types,
	// prefixes and login-token groups never give it. That is about how it is
	// granted, not about who may grant it: see SuperAdminOnly.
	Sensitive bool
	// ExplicitOnly: no wildcard gives it, and neither do the admin and
	// super_admin groups.
	ExplicitOnly bool
	// Default: everyone has it until a rule grants it by name.
	Default bool
	// Internal: accounts of additional OIDC issuers never have it, whatever the
	// rules and roles say.
	Internal bool
	ScopeKey string
	// section is the document section that grants it; "" is "sharkfin".
	section string
}

// SuperAdminOnly reports whether only a super admin may change who holds the
// capability. That is so for the one that makes super admins, and nothing else.
func (c *Capability) SuperAdminOnly() bool { return c.Name == CapPolicyAdmin }

// Capabilities lists every permission of Sharkfin.
var Capabilities = []Capability{
	{Name: CapMessageSend, Label: "Send messages", Description: "Send messages and reactions, ask and answer questions. The channel must also be writable.", Category: "Chat", Aliases: []string{"send_message"}},
	{Name: CapChannelRead, Label: "Read channels", Description: "Read messages. The channel must allow it too, and private channels are always for members only.", Category: "Chat", Aliases: []string{"history", "unread_messages", "unread_counts", "mark_read"}, ScopeKey: ScopeChannel},
	{Name: CapChannelWrite, Label: "Write in channels", Description: "Post in the channel. Private channels are always for members only.", Category: "Chat", ScopeKey: ScopeChannel, section: sectionChannels},
	{Name: CapChannelList, Label: "List channels", Description: "See the channels one may read. Private channels are shown to members only.", Category: "Chat", Aliases: []string{"channel_list"}},
	{Name: CapChannelCreate, Label: "Create channels", Description: "Create channels and sub-channels whose names one may manage.", Category: "Chat", Aliases: []string{"create_channel"}},
	{Name: CapChannelJoin, Label: "Join channels", Description: "Join public channels.", Category: "Chat", Aliases: []string{"join_channel"}},
	{Name: CapChannelInvite, Label: "Invite to channels", Description: "Add others to a channel.", Category: "Chat", Aliases: []string{"invite_channel"}},
	{Name: CapDMOpen, Label: "Open direct messages", Description: "Open direct messages. The direct message rules decide with whom.", Category: "Chat", Aliases: []string{"dm_open"}},
	{Name: CapDMList, Label: "List direct messages", Description: "List one's own direct messages.", Category: "Chat", Aliases: []string{"dm_list"}},
	{Name: CapDMSend, Label: "Message a person", Description: "Send direct messages to the named people. Teammates always may, except strict senders.", Category: "Chat", ScopeKey: ScopeTo, section: sectionDMs},
	{Name: CapDirectoryRead, Label: "See people", Description: "List users and agents. The directory setting decides who sees everyone.", Category: "Chat", Aliases: []string{"user_list"}},
	{Name: CapPresenceRead, Label: "See presence", Description: "See who is online.", Category: "Chat"},
	{Name: CapMediaUpload, Label: "Upload files", Description: "Attach files to messages.", Category: "Chat", Aliases: []string{"upload_media"}},
	{Name: CapEmojiUse, Label: "Use custom emojis", Description: "See and send custom emojis and stickers. Everyone may until a rule names who, except outside accounts.", Category: "Chat", Aliases: []string{"emoji:use"}, Default: true, Internal: true},
	{Name: CapEmojiUpload, Label: "Upload team emojis", Description: "Upload custom emojis and stickers for one's own teams, and rename and retire those. Everyone may until a rule names who, except outside accounts.", Category: "Chat", Aliases: []string{"emoji:upload"}, Default: true, Internal: true},
	{Name: CapHandleClaim, Label: "Claim a handle", Description: "Become the holder of a role handle such as @support.", Category: "Chat", ScopeKey: ScopeHandle, section: sectionHandles},

	{Name: CapChannelManage, Label: "Manage a channel", Description: "Needed on the channel for every channel management permission. Also allows public links to its files.", Category: "Channels", ScopeKey: ScopeChannel, section: sectionChannels},
	{Name: CapChannelRename, Label: "Rename channels", Description: "Rename a channel one manages, and change its aliases and display name.", Category: "Channels", Aliases: []string{"rename_channel"}, ScopeKey: ScopeChannel},
	{Name: CapChannelArchive, Label: "Archive channels", Description: "Archive and unarchive a channel one manages.", Category: "Channels", Aliases: []string{"archive_channel"}, ScopeKey: ScopeChannel},
	{Name: CapChannelMove, Label: "Move channels", Description: "Put a channel one manages under another, or at the top level.", Category: "Channels", Aliases: []string{"move_channel"}, ScopeKey: ScopeChannel},
	{Name: CapChannelVisibility, Label: "Change channel visibility", Description: "Make a public channel private. Making a private channel public needs an admin.", Category: "Channels", Aliases: []string{"change_channel_visibility"}, ScopeKey: ScopeChannel},
	{Name: CapChannelTeam, Label: "Set a channel's team", Description: "Group a public channel under a team. A private channel needs an admin.", Category: "Channels", Aliases: []string{"set_channel_team"}, ScopeKey: ScopeChannel},
	{Name: CapChannelDefault, Label: "Set default channels", Description: "Choose the public channels new users join. A private channel needs an admin.", Category: "Channels", Aliases: []string{"set_default_channel"}, ScopeKey: ScopeChannel},
	{Name: CapChannelShare, Label: "Share files publicly", Description: "Make links to a channel's files that work without signing in.", Category: "Channels", Aliases: []string{"share_media"}, Sensitive: true, ScopeKey: ScopeChannel, section: sectionChannels},

	{Name: CapPolicyDelegate, Label: "Manage policy", Description: "Change, roll back and activate the policy, and administer accounts, except for who is a super admin.", Category: "Administration", Aliases: []string{"manage_roles"}, Sensitive: true},
	{Name: CapPolicyAdmin, Label: "Administer the policy", Description: "Grant and revoke super admin rights, and make any other policy change.", Category: "Administration", Sensitive: true},
	{Name: CapRoleManage, Label: "Manage roles", Description: "Create, change and delete database roles, while those still decide.", Category: "Administration", Sensitive: true},
	{Name: CapKeyAdmin, Label: "Administer API keys", Description: "Issue and revoke API keys, except those of super admins or with their rights.", Category: "Administration", Sensitive: true},
	{Name: CapSettingsAdmin, Label: "Change server settings", Description: "Change the server's settings.", Category: "Administration", Sensitive: true},
	{Name: CapEmojiManage, Label: "Manage custom emojis", Description: "Upload, rename and retire custom emojis and stickers, and see who did. Changing their limits needs the server settings too.", Category: "Administration", Aliases: []string{"emoji:manage"}, Sensitive: true, Internal: true},
	{Name: CapStorageView, Label: "See storage totals", Description: "Read how much the whole server stores, including files in channels and direct messages one can't read, without their names. For billing and storage dashboards.", Category: "Administration", Sensitive: true},
	{Name: CapStoragePrune, Label: "Clean up stored files", Description: "Remove attachments from messages in channels one may read. The messages stay. Limited to some channels it doesn't allow a cleanup of the whole Fort.", Category: "Administration", Sensitive: true, ScopeKey: ScopeChannel},
	{Name: CapSeqRewrite, Label: "Rewrite message references", Description: "Rewrite message references in stored messages.", Category: "Administration", Sensitive: true},
	{Name: CapUsageView, Label: "See how much chat is used", Description: "Read how many people and agents send messages, as ranges only. For services such as Gateway. It doesn't include reading messages or listing accounts.", Category: "Automation", Sensitive: true},
	{Name: CapPromptResolve, Label: "Resolve questions of others", Description: "Close questions that someone else asked.", Category: "Automation", Sensitive: true, section: sectionPrompts},
	{Name: CapWakeSubscribe, Label: "Read the wake stream", Description: "Receive the events that wake offline agents.", Category: "Automation", Sensitive: true, section: sectionWake},
	{Name: CapWakeTrigger, Label: "Wake agents", Description: "Wake offline agents by mentioning or messaging them. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true, section: sectionWake},
	{Name: CapAgentHold, Label: "Hold agents", Description: "Pause agents through Workflows.", Category: "Automation", Aliases: []string{"agent_control:hold"}, Sensitive: true},
	{Name: CapAgentRelease, Label: "Release agents", Description: "Release held agents through Workflows.", Category: "Automation", Aliases: []string{"agent_control:release"}, Sensitive: true},
	{Name: CapProvisionDelegate, Label: "Provision channels for people", Description: "Preview, create and clean up channels for a person, within that person's own rights. For services such as Workflows. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true},
	{Name: CapProvisionChannelPreview, Label: "Preview channels for people", Description: "Preview a channel for a person, within that person's own rights. Can be limited to one team. For services such as Workflows. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true, ScopeKey: ScopeTeam},
	{Name: CapProvisionChannelCreate, Label: "Create channels for people", Description: "Create a channel for a person, within that person's own rights. Can be limited to one team. For services such as Workflows. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true, ScopeKey: ScopeTeam},
	{Name: CapProvisionChannelArchive, Label: "Clean up channels for people", Description: "Archive an unused channel created for a person, within that person's own rights. Can be limited to one team. For services such as Workflows. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true, ScopeKey: ScopeTeam},
	{Name: CapAttachmentCheckAccess, Label: "Check who may read a file", Description: "Ask whether a person may read an attachment. Only for services such as Workflows. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true},
	{Name: CapLiveDesignCheckAccess, Label: "Check who may see a live preview", Description: "Ask whether a person may see the preview of a live design. Only for services such as Gateway. Admins and super admins need it by name too.", Category: "Automation", Sensitive: true, ExplicitOnly: true},
}

var capabilityByName = func() map[string]*Capability {
	m := map[string]*Capability{}
	for i := range Capabilities {
		c := &Capabilities[i]
		m[c.Name] = c
		for _, a := range c.Aliases {
			m[a] = c
		}
	}
	return m
}()

// FindCapability looks a capability up by its canonical name or an alias.
func FindCapability(name string) *Capability { return capabilityByName[name] }

func splitPermission(p string) (service, resource, action string, ok bool) {
	parts := strings.Split(p, ":")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// grantMatches reports whether a granted permission, which may be an alias or
// a wildcard, gives the capability.
func grantMatches(granted string, c *Capability) bool {
	if g := FindCapability(granted); g != nil {
		return g == c
	}
	if c.ExplicitOnly {
		return false
	}
	if granted == "*" {
		return true
	}
	gs, gr, ga, ok := splitPermission(granted)
	s, r, a, _ := splitPermission(c.Name)
	if !ok || ga != a || (gs != "*" && gs != s) {
		return false
	}
	if gr == "*" {
		return !c.Sensitive
	}
	return gr == r
}

// mayGrantSensitive reports whether a granted permission is or could be read as
// a sensitive one. It is wider than grantMatches: it also holds for wildcards
// that the contract refuses, such as "sharkfin:*", and for unknown names.
func mayGrantSensitive(granted string) bool {
	if FindCapability(granted) == nil && !strings.Contains(granted, "*") {
		return true
	}
	return slices.ContainsFunc(Capabilities, func(c Capability) bool { return c.Sensitive && covers(granted, &c) })
}

// covers reports whether a granted permission is the capability, an alias of
// it, or any wildcard that could be read as including it, also one that the
// contract refuses.
func covers(granted string, c *Capability) bool {
	if g := FindCapability(granted); g != nil {
		return g.Name == c.Name
	}
	if !strings.Contains(granted, "*") {
		return false
	}
	parts, want := strings.Split(granted, ":"), strings.Split(c.Name, ":")
	if len(parts) > len(want) || (len(parts) < len(want) && parts[len(parts)-1] != "*") {
		return false
	}
	for i, part := range parts {
		if ok, err := path.Match(part, want[i]); err == nil && !ok {
			return false
		}
	}
	return true
}
