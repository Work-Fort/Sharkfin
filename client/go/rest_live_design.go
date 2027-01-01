// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// Kinds of a live design.
const (
	LiveDesignArtifact   = "artifact"
	LiveDesignWebPreview = "web_preview"
	LiveDesignCAD        = "cad_live"
)

// Types of the events about live designs. LiveDesignErrorEvent reaches only the
// owner of the design.
const (
	LiveDesignChangedEvent = "live_design.changed"
	LiveDesignErrorEvent   = "live_design.error"
)

// LiveDesign is a design that its owner shows in a channel while working on it.
// Ignore one with a lower Revision than the one you have, and never go from
// "ended" back to "live".
type LiveDesign struct {
	ID string `json:"id"`
	// ChannelID is the channel's UUID, Channel its name.
	ChannelID string `json:"channel_id"`
	Channel   string `json:"channel"`
	// OwnerIdentityID alone says who the owner is; Owner and OwnerType are for
	// display.
	OwnerIdentityID string `json:"owner_identity_id"`
	Owner           string `json:"owner"`
	OwnerType       string `json:"owner_type"`
	Title           string `json:"title"`
	Kind            string `json:"kind"`
	// Status is "live" or "ended".
	Status   string `json:"status"`
	Revision int64  `json:"revision,string"`
	// MessageID is the message that announces it.
	MessageID int64  `json:"message_id,string"`
	StartedAt string `json:"started_at"`
	UpdatedAt string `json:"updated_at"`
	EndedAt   string `json:"ended_at,omitempty"`
	// AttachmentID is set for an artifact, PreviewRef for the other kinds.
	AttachmentID              string `json:"attachment_id,omitempty"`
	PreviewRef                string `json:"preview_ref,omitempty"`
	EndedSnapshotAttachmentID string `json:"ended_snapshot_attachment_id,omitempty"`
	// CanWrite says whether the caller may write to the channel of a live design.
	// Only GetLiveDesign sets it; elsewhere false says nothing.
	CanWrite bool `json:"can_write,omitempty"`
}

// LiveDesignError says that a viewer's client can't show a revision. The text
// comes from that client: don't trust it.
type LiveDesignError struct {
	SessionID string `json:"session_id"`
	Revision  int64  `json:"revision,string"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// Outcomes of CheckLiveDesignOwnerSession. Treat any other one, and an error, like
// LiveDesignOwnerIndeterminate.
const (
	// LiveDesignOwnerLive: the design is live and its owner may read its channel.
	LiveDesignOwnerLive = "live"
	// LiveDesignOwnerInactive: certainly not. Only this lets a service end what
	// depends on the design.
	LiveDesignOwnerInactive = "inactive"
	// LiveDesignOwnerIndeterminate: it can't be told now. Grant and end nothing.
	LiveDesignOwnerIndeterminate = "indeterminate"
)

// LiveDesignOwnerCheck names the live design to check.
type LiveDesignOwnerCheck struct {
	SessionID string `json:"session_id"`
	// ChannelID is the UUID of its channel.
	ChannelID string `json:"channel_id"`
	// PreviewRef must be the design's current one, unless it is empty.
	PreviewRef string `json:"preview_ref,omitempty"`
	// ExpectedOwnerAuthID must be the auth ID of the design's owner, such as
	// "mtls:cad-dev", unless it is empty. For another owner the outcome is
	// LiveDesignOwnerInactive.
	ExpectedOwnerAuthID string `json:"expected_owner_auth_id,omitempty"`
}

// LiveDesignOwnerSession is the answer. Status and SessionID are set only when
// Outcome is LiveDesignOwnerLive.
type LiveDesignOwnerSession struct {
	Outcome   string `json:"outcome"`
	Status    string `json:"status,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	// CanWrite says that the owner may write to the channel too. It is set only
	// when that is certain and Outcome is LiveDesignOwnerLive. False ends nothing.
	CanWrite bool `json:"can_write,omitempty"`
}

// StartLiveDesign says what to show, and where.
type StartLiveDesign struct {
	Channel string `json:"channel"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	// AttachmentID is for an artifact: an upload to the channel, or a file already
	// sent in it.
	AttachmentID string `json:"attachment_id,omitempty"`
	// PreviewRef is for the other kinds. It is opaque: never a URL or a credential.
	PreviewRef string `json:"preview_ref,omitempty"`
	// MessageBody is the text of the announcement; empty: the title.
	MessageBody string `json:"message_body,omitempty"`
}

// LiveDesignRevision is a new revision. Nil fields stay as they are.
type LiveDesignRevision struct {
	// Revision must be higher than the current one; nil takes the next number.
	Revision     *int64  `json:"revision,omitempty"`
	Title        *string `json:"title,omitempty"`
	AttachmentID *string `json:"attachment_id,omitempty"`
	PreviewRef   *string `json:"preview_ref,omitempty"`
}

// AsLiveDesignChanged decodes a live_design.changed event.
func (e Event) AsLiveDesignChanged() (*LiveDesign, error) {
	var out struct {
		Session LiveDesign `json:"session"`
	}
	if err := json.Unmarshal(e.Data, &out); err != nil {
		return nil, err
	}
	return &out.Session, nil
}

// AsLiveDesignError decodes a live_design.error event.
func (e Event) AsLiveDesignError() (*LiveDesignError, error) {
	var out LiveDesignError
	if err := json.Unmarshal(e.Data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

const liveDesignsPath = "/api/v1/live-designs"

func (c *RESTClient) liveDesign(ctx context.Context, method, path string, body any) (*LiveDesign, error) {
	var out LiveDesign
	if _, err := c.transport.do(ctx, method, liveDesignsPath+path, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StartLiveDesign shows a design in a channel and announces it with a message.
func (c *RESTClient) StartLiveDesign(ctx context.Context, d StartLiveDesign) (*LiveDesign, error) {
	return c.liveDesign(ctx, http.MethodPost, "", d)
}

// GetLiveDesign returns a live design of a channel the caller can read.
func (c *RESTClient) GetLiveDesign(ctx context.Context, id string) (*LiveDesign, error) {
	return c.liveDesign(ctx, http.MethodGet, "/"+url.PathEscape(id), nil)
}

// ListLiveDesigns returns the live designs of a channel, live ones first, then
// ended ones, the last updated first (at most 100).
func (c *RESTClient) ListLiveDesigns(ctx context.Context, channel string) ([]LiveDesign, error) {
	var out struct {
		Sessions []LiveDesign `json:"sessions"`
	}
	if _, err := c.transport.do(ctx, http.MethodGet, "/api/v1/channels/"+url.PathEscape(channel)+"/live-designs", nil, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

// PublishLiveDesign publishes a new revision of the caller's own live design. It
// fails with a conflict when the design ended or the revision isn't higher.
func (c *RESTClient) PublishLiveDesign(ctx context.Context, id string, r LiveDesignRevision) (*LiveDesign, error) {
	return c.liveDesign(ctx, http.MethodPatch, "/"+url.PathEscape(id), r)
}

// EndLiveDesign ends a live design for good. snapshotAttachmentID is a last still
// picture of a web_preview or cad_live, or "".
func (c *RESTClient) EndLiveDesign(ctx context.Context, id, snapshotAttachmentID string) (*LiveDesign, error) {
	body := map[string]string{}
	if snapshotAttachmentID != "" {
		body["ended_snapshot_attachment_id"] = snapshotAttachmentID
	}
	return c.liveDesign(ctx, http.MethodPost, "/"+url.PathEscape(id)+"/end", body)
}

// ReportLiveDesignError tells the owner of a live design, and nobody else, that
// the caller can't show a revision. It reports whether one of the owner's
// connections got it.
func (c *RESTClient) ReportLiveDesignError(ctx context.Context, id string, revision int64, code, message string) (bool, error) {
	var out struct {
		Recorded bool `json:"recorded"`
	}
	body := map[string]string{"revision": strconv.FormatInt(revision, 10), "code": code, "message": message}
	_, err := c.transport.do(ctx, http.MethodPost, liveDesignsPath+"/"+url.PathEscape(id)+"/errors", body, &out)
	return out.Recorded, err
}

// CheckLiveDesignOwnerSession asks whether a live design still stands: it is live
// and its owner may still read its channel. Only for services with the capability
// sharkfin:live_designs:check_access.
func (c *RESTClient) CheckLiveDesignOwnerSession(ctx context.Context, check LiveDesignOwnerCheck) (*LiveDesignOwnerSession, error) {
	var out LiveDesignOwnerSession
	if _, err := c.transport.do(ctx, http.MethodPost, liveDesignsPath+"/owner-check", check, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
