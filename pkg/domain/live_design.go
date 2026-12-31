// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"errors"
	"time"
)

// Kinds of a live design. The kind says which source it has: an attachment for
// an artifact, a preview reference for the others.
const (
	LiveDesignArtifact   = "artifact"
	LiveDesignWebPreview = "web_preview"
	LiveDesignCAD        = "cad_live"
)

// Statuses of a live design. An ended one never becomes live again.
const (
	LiveDesignLive  = "live"
	LiveDesignEnded = "ended"
)

// LiveDesignKey is the metadata key of the message that announces a live
// design: {"session_id": "ld_..."}. Only the server sets it.
const LiveDesignKey = "live_design"

// Socket events about live designs.
const (
	EventLiveDesignChanged = "live_design.changed"
	EventLiveDesignError   = "live_design.error"
)

var (
	ErrLiveDesignNotFound = errors.New("live design not found")
	// ErrLiveDesignEnded refuses a change to a live design that has ended.
	ErrLiveDesignEnded = errors.New("the live design has ended")
	// ErrLiveDesignStale refuses a revision that isn't higher than the current one.
	ErrLiveDesignStale = errors.New("the revision must be higher than the current one")
	// ErrLiveDesignPreviewTaken refuses a preview reference of another live design.
	ErrLiveDesignPreviewTaken = errors.New("preview_ref already belongs to a live design")
)

// LiveDesign is a design that its owner shows in a channel while working on it.
type LiveDesign struct {
	ID          string
	ChannelID   int64
	ChannelUUID string
	Channel     string
	// OwnerIdentityID alone says who the owner is; Owner and OwnerType are for
	// display.
	OwnerIdentityID string
	Owner           string
	OwnerType       string
	Title           string
	Kind            string
	Status          string
	Revision        int64
	// MessageID is the message that announces it.
	MessageID int64
	// AttachmentID or PreviewRef is set, as the kind says.
	AttachmentID              string
	PreviewRef                string
	EndedSnapshotAttachmentID string
	StartedAt                 time.Time
	UpdatedAt                 time.Time
	EndedAt                   *time.Time
}

// LiveDesignRevision is a new revision of a live design. Nil fields stay as they
// are; a nil Revision takes the next number.
type LiveDesignRevision struct {
	ID           string
	Revision     *int64
	Title        *string
	AttachmentID *string
	PreviewRef   *string
	// ByIdentityID publishes it, and must have uploaded an attachment that isn't
	// sent yet.
	ByIdentityID string
	At           time.Time
}

// LiveDesignEnd ends a live design.
type LiveDesignEnd struct {
	ID string
	// SnapshotAttachmentID is a last still image, or "".
	SnapshotAttachmentID string
	ByIdentityID         string
	At                   time.Time
}

// LiveDesignMetadata adds the reference to a live design to the metadata of the
// message that announces it.
func LiveDesignMetadata(metadata *string, id string) (*string, error) {
	obj := map[string]json.RawMessage{}
	if metadata != nil {
		if err := json.Unmarshal([]byte(*metadata), &obj); err != nil {
			return nil, err
		}
	}
	ref, err := json.Marshal(map[string]string{"session_id": id})
	if err != nil {
		return nil, err
	}
	obj[LiveDesignKey] = ref
	s := encodeJSON(obj)
	return &s, nil
}

// LiveDesignStore keeps live designs.
type LiveDesignStore interface {
	// StartLiveDesign stores a live design together with the message that announces
	// it, and binds its attachment to that message. It returns
	// ErrLiveDesignPreviewTaken or ErrAttachmentUnavailable and stores nothing when
	// it can't.
	StartLiveDesign(d LiveDesign, announcement NewMessage) (*LiveDesign, SendResult, error)
	// GetLiveDesign returns ErrLiveDesignNotFound when there is none.
	GetLiveDesign(id string) (*LiveDesign, error)
	// GetLiveDesignByPreviewRef is GetLiveDesign by the current preview reference.
	GetLiveDesignByPreviewRef(ref string) (*LiveDesign, error)
	// ListLiveDesigns returns a channel's live designs, the live ones first, and
	// each group with the last updated first.
	ListLiveDesigns(channelID int64, limit int) ([]LiveDesign, error)
	// PublishLiveDesignRevision checks the revision and stores the new one in one
	// step. It returns ErrLiveDesignEnded, ErrLiveDesignStale,
	// ErrLiveDesignPreviewTaken or ErrAttachmentUnavailable and changes nothing when
	// it can't.
	PublishLiveDesignRevision(r LiveDesignRevision) (*LiveDesign, error)
	// EndLiveDesign returns ErrLiveDesignEnded when it had ended before.
	EndLiveDesign(e LiveDesignEnd) (*LiveDesign, error)
}
