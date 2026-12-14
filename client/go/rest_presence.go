// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ListPresence returns live presence for active identities, sorted by username.
func (c *RESTClient) ListPresence(ctx context.Context, opts *PresenceListOptions) ([]PresenceEntry, error) {
	q := url.Values{}
	if opts != nil {
		if opts.Online != nil {
			q.Set("online", strconv.FormatBool(*opts.Online))
		}
		if opts.Type != "" {
			q.Set("type", opts.Type)
		}
	}
	path := "/api/v1/presence"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out struct {
		Users []PresenceEntry `json:"users"`
	}
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Users, nil
}

// GetPresence returns presence for a username or an exclusive handle slug
// (optional leading @), in which case ResolvedHandle is set and the entry is
// the current holder's. Returns an error wrapping ErrNotFound when unknown or
// unclaimed.
func (c *RESTClient) GetPresence(ctx context.Context, target string) (*PresenceEntry, error) {
	target = strings.TrimPrefix(strings.TrimSpace(target), "@")
	var out PresenceEntry
	if _, err := c.transport.do(ctx, http.MethodGet, "/api/v1/presence/"+url.PathEscape(target), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetMyState sets the caller's presence state ("active", "idle", "waking",
// "working") and optional work item, returning the caller's presence entry.
func (c *RESTClient) SetMyState(ctx context.Context, state, workItem string) (*PresenceEntry, error) {
	body := map[string]string{"state": state}
	if workItem != "" {
		body["work_item"] = workItem
	}
	var out PresenceEntry
	if _, err := c.transport.do(ctx, http.MethodPut, "/api/v1/me/state", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
