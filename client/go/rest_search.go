// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// SearchMessagesOptions narrow a search and page through it.
type SearchMessagesOptions struct {
	// Channel is the current name or the UUID of the only channel or DM to search.
	Channel string
	// From is the username of the author.
	From string
	// After and Before are exclusive. Zero is no bound.
	After, Before time.Time
	// Limit is the page size: 25 when 0, at most 100. It may differ between pages.
	Limit int
	// Cursor is NextCursor of the page before, with the same query and filters.
	Cursor string
}

// SearchHit is one message that matches.
type SearchHit struct {
	Message Message
	// ChannelUUID stays the same when the channel is renamed.
	ChannelUUID string
	// ChannelDisplayName is the label people see; empty: show Message.Channel.
	ChannelDisplayName string
	// Snippet is a part of the body to show in a list. It is plain text, not HTML.
	Snippet string
}

// SearchPage is a page of results, newest first.
type SearchPage struct {
	Results []SearchHit
	// NextCursor is empty on the last page.
	NextCursor string
}

// searchInt reads an integer that protobuf's JSON has as a string.
type searchInt int64

func (n *searchInt) UnmarshalJSON(raw []byte) error {
	if len(raw) > 1 && raw[0] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	v, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return fmt.Errorf("client: %q is not an integer", raw)
	}
	*n = searchInt(v)
	return nil
}

// UnmarshalJSON reads the numbers of the message also as strings.
func (h *SearchHit) UnmarshalJSON(raw []byte) error {
	type attachment struct {
		Attachment
		SizeBytes searchInt `json:"size_bytes"`
	}
	type message struct {
		*Message
		ID          searchInt    `json:"id"`
		Seq         searchInt    `json:"seq"`
		ThreadID    *searchInt   `json:"thread_id"`
		Attachments []attachment `json:"attachments"`
	}
	in := struct {
		Message            message `json:"message"`
		ChannelUUID        string  `json:"channel_uuid"`
		ChannelDisplayName string  `json:"channel_display_name"`
		Snippet            string  `json:"snippet"`
	}{Message: message{Message: &h.Message}}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	h.ChannelUUID, h.ChannelDisplayName, h.Snippet = in.ChannelUUID, in.ChannelDisplayName, in.Snippet
	h.Message.ID, h.Message.Seq = int64(in.Message.ID), int64(in.Message.Seq)
	if in.Message.ThreadID != nil {
		id := int64(*in.Message.ThreadID)
		h.Message.ThreadID = &id
	}
	for _, a := range in.Message.Attachments {
		a.Attachment.SizeBytes = int64(a.SizeBytes)
		h.Message.Attachments = append(h.Message.Attachments, a.Attachment)
	}
	return nil
}

// SearchMessages finds messages that have all words of q, whole and in any order,
// in every channel and DM the caller can read. There are no operators. It marks
// nothing as read.
func (c *RESTClient) SearchMessages(ctx context.Context, q string, opts *SearchMessagesOptions) (*SearchPage, error) {
	if opts == nil {
		opts = &SearchMessagesOptions{}
	}
	v := url.Values{"q": {q}}
	set := func(name, value string) {
		if value != "" {
			v.Set(name, value)
		}
	}
	set("channel", opts.Channel)
	set("from", opts.From)
	set("cursor", opts.Cursor)
	if !opts.After.IsZero() {
		v.Set("after", opts.After.UTC().Format(time.RFC3339Nano))
	}
	if !opts.Before.IsZero() {
		v.Set("before", opts.Before.UTC().Format(time.RFC3339Nano))
	}
	if opts.Limit != 0 {
		v.Set("limit", strconv.Itoa(opts.Limit))
	}
	var out struct {
		Results    []SearchHit `json:"results"`
		NextCursor string      `json:"next_cursor"`
	}
	if _, err := c.transport.do(ctx, http.MethodGet, "/api/v1/messages/search?"+v.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &SearchPage{Results: out.Results, NextCursor: out.NextCursor}, nil
}
