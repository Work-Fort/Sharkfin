// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// DefaultChannelWakeReplay is how long a post that woke an offline agent waits
// for it to connect, unless SettingChannelWakeReplay says otherwise.
const DefaultChannelWakeReplay = 30 * 24 * time.Hour

// ChannelWakeOptIn says that people's posts in a channel wake an agent while it
// is offline. It gives no access and is no watch.
type ChannelWakeOptIn struct {
	// Generation is never used twice: opting out and in again makes a new one.
	Generation int64
	ChannelID  int64
	IdentityID string
	CreatedAt  time.Time
}

// ChannelWake is an agent that a post wakes.
type ChannelWake struct {
	IdentityID string
	// Username is the name when the message was posted, for routing only.
	Username string
	// Generation is that of the opt-in.
	Generation int64
}

// ChannelWakeStore keeps the opt-ins, and for each post that woke an agent a
// record by which the agent gets the post when it connects.
type ChannelWakeStore interface {
	// SetChannelWake opts identityID in and reports whether that changed
	// anything. An existing opt-in stays as it is.
	SetChannelWake(channelID int64, identityID string, now time.Time) (ChannelWakeOptIn, bool, error)
	// RemoveChannelWake opts identityID out, removes the records of the opt-in,
	// and reports whether there was one.
	RemoveChannelWake(channelID int64, identityID string) (bool, error)
	ListChannelWakesOfIdentity(identityID string) ([]ChannelWakeOptIn, error)
	ListChannelWakesOfChannel(channelID int64) ([]ChannelWakeOptIn, error)
	// RecordChannelWakes records that a message woke these agents. It returns
	// those whose opt-in still exists; the others are left out.
	RecordChannelWakes(messageID int64, wakes []ChannelWake, now time.Time) ([]ChannelWake, error)
	// HasChannelWakeDelivery reports whether a message woke identityID through
	// an opt-in that still exists.
	HasChannelWakeDelivery(messageID int64, identityID string) (bool, error)
	// GetChannelWakeDelivery returns the opt-in through which a message woke
	// identityID, or nil when there is no record or that opt-in is gone.
	GetChannelWakeDelivery(messageID int64, identityID string) (*ChannelWakeOptIn, error)
	// PruneChannelWakeDeliveries removes up to limit records from before a time.
	// Opt-ins and messages stay.
	PruneChannelWakeDeliveries(before time.Time, limit int) (int64, error)
}

// IsInternalAgent reports whether i is an active agent of this server.
func (i *Identity) IsInternalAgent() bool {
	return i.Type == IdentityTypeAgent && !i.External && !i.IsDeactivated()
}

// IsEphemeralWorker reports whether i runs for one job, which nothing may start
// again: by its username, or by the hold_target it publishes.
func (i *Identity) IsEphemeralWorker() bool {
	if strings.HasPrefix(i.Username, "worker-wi-") || strings.HasPrefix(i.Username, "local-worker-") {
		return true
	}
	if i.Metadata == nil || *i.Metadata == "" {
		return false
	}
	var m map[string]any
	if json.Unmarshal([]byte(*i.Metadata), &m) != nil {
		return true // can't tell, so never start it
	}
	target, _ := m[holdTargetField].(string)
	return strings.HasPrefix(target, "worker:")
}
