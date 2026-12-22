// SPDX-License-Identifier: Apache-2.0

// Package msgref parses the message references commands take.
package msgref

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Target is a message: a global id, or a per-channel seq (#channel#seq).
type Target struct {
	ID      int64
	Channel string
	Seq     int64
}

// Label is the reference as shown to people.
func (t Target) Label() string {
	if t.Channel != "" {
		return fmt.Sprintf("#%s#%d", t.Channel, t.Seq)
	}
	return fmt.Sprintf("id=%d", t.ID)
}

// APIPath is the message's REST path, to which an action is appended.
func (t Target) APIPath() string {
	if t.Channel != "" {
		return "/api/v1/channels/" + url.PathEscape(t.Channel) + "/messages/" + strconv.FormatInt(t.Seq, 10)
	}
	return "/api/v1/messages/" + strconv.FormatInt(t.ID, 10)
}

// Parse accepts sharkfin#42, #sharkfin#42, sharkfin/42 (channel + seq), a
// bare seq with channel set (--channel), or a bare global message id.
func Parse(arg, channel string) (Target, error) {
	arg = strings.TrimSpace(arg)
	positive := func(v string) (int64, bool) {
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil && n > 0
	}
	if channel = strings.TrimPrefix(strings.TrimSpace(channel), "#"); channel != "" {
		seq, ok := positive(arg)
		if !ok {
			return Target{}, fmt.Errorf("invalid message number %q (must be a positive integer with --channel)", arg)
		}
		return Target{Channel: channel, Seq: seq}, nil
	}
	ref := strings.TrimPrefix(arg, "#")
	if i := strings.LastIndexAny(ref, "#/"); i > 0 {
		ch, num := ref[:i], ref[i+1:]
		seq, ok := positive(num)
		if !ok || strings.ContainsAny(ch, "#/") {
			return Target{}, fmt.Errorf("invalid message reference %q (want channel#N)", arg)
		}
		return Target{Channel: ch, Seq: seq}, nil
	}
	id, ok := positive(arg)
	if !ok {
		return Target{}, fmt.Errorf("invalid message-id %q (must be a positive integer or channel#N)", arg)
	}
	return Target{ID: id}, nil
}
