// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"maps"
	"slices"
	"time"
)

// StoredAttachment is what storage accounting and cleanup know of one attachment
// that isn't removed.
type StoredAttachment struct {
	ID          string
	ChannelID   int64
	ChannelUUID string
	// Backend and ObjectKey name the stored file. Attachments with the same ones
	// share it.
	Backend, ObjectKey    string
	Filename, ContentType string
	// SizeBytes is the size of the file, Bytes that of the file and its poster.
	SizeBytes, Bytes int64
	// Unmeasured: a poster of unknown size may come on top of Bytes.
	Unmeasured bool
	Pending    bool      // uploaded, not sent
	AttachedAt time.Time // when it was sent; zero while pending
	Shared     bool      // has an active public link
	Pinned     bool      // it or its message is pinned
	Held       bool      // a retention hold covers it
}

// Protected reports whether cleanup must leave the attachment alone.
func (a StoredAttachment) Protected() bool { return a.Shared || a.Pinned || a.Held }

// Kinds of UnmeasuredFile.
const (
	FilePoster = "poster"
	FileStill  = "still"
)

// UnmeasuredFile is an extra file of unknown size. ObjectKey is the key of the
// attachment for a poster, and the file's own for a still.
type UnmeasuredFile struct {
	Kind, ID, ObjectKey string
}

// MaxAttachmentsPerPrune is the most attachments that one removal takes.
const MaxAttachmentsPerPrune = 1000

// Errors of AttachmentCleanupStore.
var (
	// ErrPruneStale: the attachments or their policies aren't as they were when
	// the removal was planned.
	ErrPruneStale = errors.New("the attachments have changed since the preview")
	// ErrPruneRetry: the caller's access has changed, or their idempotency key was
	// used, since the caller of RemoveAttachments looked.
	ErrPruneRetry = errors.New("access changed while removing attachments")
	// ErrRetentionConflict: a policy isn't at the expected revision.
	ErrRetentionConflict = errors.New("the retention policy has changed")
)

// RemovalPlan is a set of attachments to remove, and the revisions of the
// retention policies when it was made. Channels are named by UUID.
type RemovalPlan struct {
	AttachmentIDs    []string         `json:"attachments"`
	FortRevision     int64            `json:"fort_revision"`
	ChannelRevisions map[string]int64 `json:"channel_revisions"` // every channel of the set
}

// PrunePreview is a stored preview. Its token isn't stored, only the hash.
type PrunePreview struct {
	TokenHash  string `json:"-"`
	IdentityID string `json:"-"`
	// ChannelUUID is the scope, "" for the Fort.
	ChannelUUID string      `json:"channel_uuid"`
	Filter      string      `json:"filter"` // normalized, ProtoJSON
	Plan        RemovalPlan `json:"plan"`
	ExpiresAt   time.Time   `json:"-"`
}

// Channels returns every channel that the preview's caller needs access to.
func (p *PrunePreview) Channels() []string {
	out := slices.Sorted(maps.Keys(p.Plan.ChannelRevisions))
	if p.ChannelUUID != "" && !slices.Contains(out, p.ChannelUUID) {
		out = append(out, p.ChannelUUID)
	}
	return out
}

// PruneRun is the recorded answer of a prune.
type PruneRun struct {
	TokenHash        string    `json:"-"`
	ChannelUUID      string    `json:"channel_uuid"` // the scope, "" for the Fort
	Channels         []string  `json:"channels"`     // of the removed attachments
	RemovedCount     int64     `json:"removed_count"`
	ReclaimableBytes int64     `json:"reclaimable_bytes"`
	RemovedAt        time.Time `json:"removed_at"`
}

// PruneKey makes a removal the one prune of an idempotency key.
type PruneKey struct {
	IdentityID, IdempotencyKey string
	// Access is what PruneAccess returned before the caller was authorized.
	Access  string
	Preview *PrunePreview
}

// Modes of a RetentionPolicy.
const (
	RetentionInherit  = "inherit"
	RetentionDisabled = "disabled"
	RetentionTTL      = "ttl"
)

// RetentionPolicy is the policy of the Fort or a channel.
type RetentionPolicy struct {
	ChannelUUID string // "" for the Fort
	Mode        string
	TTLSeconds  int64
	Revision    int64     // 0 while never set
	UpdatedAt   time.Time // zero while never set
}

// RetentionPolicies are the policies that were set, by channel UUID.
type RetentionPolicies map[string]RetentionPolicy

// Of returns the policy of a channel, or of the Fort for "", with its default.
func (p RetentionPolicies) Of(channelUUID string) RetentionPolicy {
	if r, ok := p[channelUUID]; ok {
		return r
	}
	if channelUUID == "" {
		return RetentionPolicy{Mode: RetentionDisabled}
	}
	return RetentionPolicy{ChannelUUID: channelUUID, Mode: RetentionInherit}
}

// Effective returns the policy that applies to a channel.
func (p RetentionPolicies) Effective(channelUUID string) RetentionPolicy {
	if r := p.Of(channelUUID); r.Mode != RetentionInherit {
		return r
	}
	return p.Of("")
}

// UnusedFile is a stored file that nothing referred to when it was queued.
type UnusedFile struct {
	Backend, ObjectKey string
	Bytes              int64
	Poster             bool // there may be a poster beside it
}
