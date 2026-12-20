// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ReplyToKey is the message metadata key naming who replies to the message
// (its Reply button and the answers to a question) should mention instead
// of the sender.
const ReplyToKey = "reply_to"

// MaxReplyTo is the most reply_to targets a message may carry.
const MaxReplyTo = 10

// ErrInvalidReplyTo is returned for a bad reply_to list.
var ErrInvalidReplyTo = errors.New("invalid reply_to")

// replyToTargetRe is the mention identifier charset (users, groups and
// project handles), as matched by @mentions in message bodies.
var replyToTargetRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func normalizeReplyToTarget(t string) (string, bool) {
	t = strings.TrimPrefix(strings.TrimSpace(t), "@")
	return t, replyToTargetRe.MatchString(t)
}

// NormalizeReplyTo trims each target, strips one leading '@', validates it
// as a mention identifier and drops case-insensitive duplicates, keeping
// order. It returns nil for an empty list.
func NormalizeReplyTo(targets []string) ([]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	if len(targets) > MaxReplyTo {
		return nil, fmt.Errorf("%w: at most %d targets", ErrInvalidReplyTo, MaxReplyTo)
	}
	out := make([]string, 0, len(targets))
	seen := map[string]bool{}
	for _, raw := range targets {
		t, ok := normalizeReplyToTarget(raw)
		if !ok {
			return nil, fmt.Errorf("%w: %q is not a user, group or handle name", ErrInvalidReplyTo, raw)
		}
		if k := strings.ToLower(t); !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out, nil
}

// MergeReplyToMetadata sets reply_to on the metadata JSON object (empty
// means {}), keeping its other keys. With no targets it returns metadata
// unchanged.
func MergeReplyToMetadata(metadata string, replyTo []string) (string, error) {
	if len(replyTo) == 0 {
		return metadata, nil
	}
	obj := map[string]json.RawMessage{}
	if strings.TrimSpace(metadata) != "" {
		if err := json.Unmarshal([]byte(metadata), &obj); err != nil || obj == nil {
			return "", fmt.Errorf("metadata: must be a JSON object")
		}
	}
	b, _ := json.Marshal(replyTo)
	obj[ReplyToKey] = b
	return encodeJSON(obj), nil
}

// ParseReplyTo reads the valid reply_to targets of message metadata; nil
// when there are none.
func ParseReplyTo(metadata string) []string {
	if metadata == "" {
		return nil
	}
	var obj struct {
		ReplyTo []json.RawMessage `json:"reply_to"`
	}
	if err := json.Unmarshal([]byte(metadata), &obj); err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, raw := range obj.ReplyTo {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		t, ok := normalizeReplyToTarget(s)
		if !ok || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
		if len(out) == MaxReplyTo {
			break
		}
	}
	return out
}

// ParseReplyToPtr is ParseReplyTo for optional metadata.
func ParseReplyToPtr(metadata *string) []string {
	if metadata == nil {
		return nil
	}
	return ParseReplyTo(*metadata)
}

// FormatReplyMentionPrefix is the mention that starts a reply to a message
// sent by asker: its reply_to targets, or else the asker.
func FormatReplyMentionPrefix(asker string, replyTo []string) string {
	if len(replyTo) == 0 {
		return "@" + asker
	}
	return "@" + strings.Join(replyTo, " @")
}

// ApplyReplyTo validates and stores reply_to on client-supplied metadata.
// An explicit replyTo list overrides metadata.reply_to; otherwise a
// metadata.reply_to the client set is validated and normalized. Metadata is
// returned unchanged when neither is set.
func ApplyReplyTo(metadata *string, replyTo []string) (*string, error) {
	if len(replyTo) == 0 && metadata != nil {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(*metadata), &obj) == nil {
			if raw, ok := obj[ReplyToKey]; ok {
				var list []string
				if err := json.Unmarshal(raw, &list); err != nil {
					return nil, fmt.Errorf("%w: metadata.reply_to must be an array of strings", ErrInvalidReplyTo)
				}
				if len(list) == 0 {
					return nil, fmt.Errorf("%w: metadata.reply_to is empty", ErrInvalidReplyTo)
				}
				replyTo = list
			}
		}
	}
	norm, err := NormalizeReplyTo(replyTo)
	if err != nil {
		return nil, err
	}
	if len(norm) == 0 {
		return metadata, nil
	}
	base := ""
	if metadata != nil {
		base = *metadata
	}
	out, err := MergeReplyToMetadata(base, norm)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// HeldHandleLister lists the exclusive handles an identity holds.
type HeldHandleLister interface {
	ListHeldHandles(identityID string) ([]string, error)
}

// PickHandle chooses the one handle to use as reply_to: the one named like
// the channel, else the first by name (case-insensitive).
func PickHandle(handles []string, channelName string) string {
	best := ""
	for _, h := range handles {
		if strings.EqualFold(h, channelName) {
			return h
		}
		if best == "" || strings.ToLower(h) < strings.ToLower(best) {
			best = h
		}
	}
	return best
}

// ApplyReplyToForSender is ApplyReplyTo plus a default: when no reply_to was
// given, an agent sender in a non-DM channel gets the exclusive handle it
// holds right now as reply_to. A failed lookup is reported through onErr and
// the message is sent without reply_to.
func ApplyReplyToForSender(store HeldHandleLister, metadata *string, replyTo []string, sender *Identity, ch *Channel, onErr func(error)) (*string, error) {
	out, err := ApplyReplyTo(metadata, replyTo)
	if err != nil || sender == nil || ch == nil || store == nil {
		return out, err
	}
	if sender.Type != "agent" || ch.Type == "dm" || len(ParseReplyToPtr(out)) > 0 {
		return out, nil
	}
	handles, lerr := store.ListHeldHandles(sender.ID)
	if lerr != nil {
		if onErr != nil {
			onErr(lerr)
		}
		return out, nil
	}
	h := PickHandle(handles, ch.Name)
	if h == "" {
		return out, nil
	}
	base := ""
	if out != nil {
		base = *out
	}
	merged, merr := MergeReplyToMetadata(base, []string{h})
	if merr != nil {
		if onErr != nil {
			onErr(merr)
		}
		return out, nil
	}
	return &merged, nil
}
