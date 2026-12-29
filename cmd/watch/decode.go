// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/Work-Fort/sharkfin/pkg/media"
)

// flexInt64 decodes an int64 sent either as a JSON number (legacy frames) or
// as a decimal JSON string (ProtoJSON int64 / string ids).
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid integer %q: %w", s, err)
		}
		*f = flexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		// Struct metadata numbers can come back as floats (e.g. 7.0).
		var fl float64
		if ferr := json.Unmarshal(b, &fl); ferr != nil || fl != float64(int64(fl)) {
			return err
		}
		v = int64(fl)
	}
	*f = flexInt64(v)
	return nil
}

type wireAttachment struct {
	ID          string            `json:"id"`
	Filename    string            `json:"filename"`
	ContentType string            `json:"content_type"`
	SizeBytes   flexInt64         `json:"size_bytes"`
	Removal     *media.TagRemoval `json:"removal"`
}

type wireNotification struct {
	ID          flexInt64        `json:"id"`
	Seq         *flexInt64       `json:"seq"`
	Channel     string           `json:"channel"`
	ChannelType string           `json:"channel_type"`
	From        string           `json:"from"`
	FromType    string           `json:"from_type"`
	Title       string           `json:"title"`
	Body        string           `json:"body"`
	Urgency     string           `json:"urgency"`
	Route       string           `json:"route"`
	SentAt      string           `json:"sent_at"`
	Type        string           `json:"type"`
	UpToID      flexInt64        `json:"up_to_id"`
	Attachments []wireAttachment `json:"attachments"`
	Metadata    *struct {
		Seq            *flexInt64       `json:"seq"`
		Attachments    []wireAttachment `json:"attachments"`
		A2UICardAction map[string]any   `json:"a2ui_card_action"`
	} `json:"metadata"`
}

// DecodeNotification decodes a /notifications/subscribe frame. It accepts
// numeric or string id / up_to_id, and reads seq and attachments from the
// top level first, falling back to metadata.seq / metadata.attachments
// (the workfort.common.v1.Notification shape).
func DecodeNotification(data []byte) (Notification, error) {
	var w wireNotification
	if err := json.Unmarshal(data, &w); err != nil {
		return Notification{}, err
	}
	n := Notification{
		ID:          int64(w.ID),
		Channel:     w.Channel,
		ChannelType: w.ChannelType,
		From:        w.From,
		FromType:    w.FromType,
		Title:       w.Title,
		Body:        w.Body,
		Urgency:     w.Urgency,
		Route:       w.Route,
		SentAt:      w.SentAt,
		Type:        w.Type,
		UpToID:      int64(w.UpToID),
	}
	seq, atts := w.Seq, w.Attachments
	if w.Metadata != nil {
		if seq == nil {
			seq = w.Metadata.Seq
		}
		if atts == nil {
			atts = w.Metadata.Attachments
		}
		n.A2UICardAction = w.Metadata.A2UICardAction
	}
	if seq != nil {
		n.Seq = int64(*seq)
	}
	for _, a := range atts {
		n.Attachments = append(n.Attachments, media.TagInfo{
			ID: a.ID, Filename: a.Filename, ContentType: a.ContentType, SizeBytes: int64(a.SizeBytes), Removal: a.Removal,
		})
	}
	return n, nil
}
