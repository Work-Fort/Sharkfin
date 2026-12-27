// SPDX-License-Identifier: Apache-2.0
package domain

import "errors"

// Audiences of a channel. Each is enforced from the moment the channel exists.
const (
	// AudienceMembers: only its members.
	AudienceMembers = "members"
	// AudienceTeam: whoever is in the Hive team now, without joining. Members of
	// the channel who left the team are out.
	AudienceTeam = "team"
	// AudienceFort: everyone the policy lets into public channels, except the
	// callers of additional OIDC issuers. The channel is stored as public.
	AudienceFort = "fort"
)

// ChannelAccess is what decides who may use a channel, apart from the policy.
type ChannelAccess struct {
	Public   bool
	Audience string
	// TeamID is the Hive team ID of AudienceTeam.
	TeamID string
}

// Open reports whether those who may read the channel needn't be members of it.
// Who may read a team's channel is decided by the audience itself, so callers
// must check that as well.
func (a ChannelAccess) Open() bool { return a.Public || a.Audience == AudienceTeam }

// Access returns what decides who may use the channel. It is the zero value,
// members only, for a direct message.
func (c *Channel) Access() ChannelAccess {
	if c.Type == "dm" {
		return ChannelAccess{}
	}
	return ChannelAccess{Public: c.Public, Audience: c.Audience, TeamID: c.AudienceTeamID}
}

// SetAccess is the reverse of Access. It changes only c, not the store.
func (c *Channel) SetAccess(a ChannelAccess) {
	c.Public, c.Audience, c.AudienceTeamID = a.Public, a.Audience, a.TeamID
}

// Access is Channel.Access of the watched channel.
func (w *ChannelWatch) Access() ChannelAccess {
	return ChannelAccess{Public: w.Public, Audience: w.Audience, TeamID: w.AudienceTeamID}
}

// Provisioning operations, a part of ProvisionKey.
const (
	OpChannelCreate  = "channel.create"
	OpChannelArchive = "channel.conditional_archive"
)

// ProvisionKey identifies one request to provision or clean up. Sharkfin fills in
// everything but Key from what it checked itself.
type ProvisionKey struct {
	CallerID     string // identity ID of the authenticated caller
	ActorIssuer  string
	ActorSubject string
	TeamID       string
	Operation    string
	Key          string
}

// ProvisionRecord is the stored outcome of a request.
type ProvisionRecord struct {
	RequestHash    string
	Status         int // HTTP status
	ResourceUUID   string
	CreateRevision int64
	ResponseJSON   string
}

// NewAgentIdentity is an agent that Hive has but that never connected.
type NewAgentIdentity struct {
	Username    string
	DisplayName string
}

// NewProvisionedChannel is what ProvisionChannel creates.
type NewProvisionedChannel struct {
	Key         ProvisionKey
	RequestHash string
	Name        string
	DisplayName string
	Access      ChannelAccess
	ProjectID   string
	// GroupTeamID groups the channel, like Channel.TeamID.
	GroupTeamID string
	// CreatorID is the identity ID of the person it is for, always a member.
	CreatorID string
	// MemberIDs are the identity IDs of the other members.
	MemberIDs []string
	// Agents are members too. Those without an identity get one.
	Agents []NewAgentIdentity
	// Response encodes the answer to store, with its HTTP status. It must not
	// use the store.
	Response func(ch *Channel) (status int, body string, err error)
}

// ConditionalArchive asks to archive a channel that CreateKey created if
// nobody changed or used it since.
type ConditionalArchive struct {
	Key         ProvisionKey
	RequestHash string
	ChannelUUID string
	CreateKey   ProvisionKey
	Revision    int64
	ArchivedBy  string
	Status      int
	Response    string
}

// Reasons why a channel is not provisioned or cleaned up.
var (
	// ErrProvisionConflict: the key was used for a different request.
	ErrProvisionConflict = errors.New("the idempotency key was used for a different request")
	// ErrProvisionChanged: another key created the channel, or it changed since.
	ErrProvisionChanged = errors.New("the channel changed since it was created, or another request created it")
	// ErrProvisionInUse: the channel is or was used.
	ErrProvisionInUse = errors.New("the channel is or was in use")
)

// ProvisioningStore keeps what services provisioned for people.
type ProvisioningStore interface {
	// GetProvisionRecord returns the outcome stored under key, or nil.
	GetProvisionRecord(key ProvisionKey) (*ProvisionRecord, error)
	// ProvisionChannel creates a channel and stores its answer in one
	// transaction. When the key was used already it creates nothing: it returns
	// the stored record and no channel, or ErrProvisionConflict for a different
	// request. A taken name is ErrChannelExists.
	ProvisionChannel(in NewProvisionedChannel) (*ProvisionRecord, *Channel, error)
	// ArchiveIfUnused archives a channel in one transaction, which also keeps
	// anything new out of it. already means it was archived by an earlier
	// cleanup. It returns ErrProvisionChanged or ErrProvisionInUse, changing
	// nothing, or ErrProvisionConflict when the key was used for a different
	// request.
	ArchiveIfUnused(in ConditionalArchive) (already bool, err error)
	// SetChannelProvisioning sets the audience and the project of a channel,
	// for a sub-channel that takes its parent's and for backups.
	SetChannelProvisioning(id int64, access ChannelAccess, projectID string) error
}
