// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	// MaxIdentityMetadataBytes caps the encoded identity metadata object.
	MaxIdentityMetadataBytes = 1024
	// MaxIdentityMetadataValueBytes caps each identity metadata value except
	// hold_target, whose ID alone may be this long.
	MaxIdentityMetadataValueBytes = 128
	// SenderMetadataKey holds the sender's identity metadata, as it was at
	// send time, in a message's metadata object.
	SenderMetadataKey = "sender_metadata"
)

// IdentityMetadataFields are the only keys allowed in identity metadata.
// model is what the session reports (may be an alias); requested_model is the
// full model the agent was launched with; resolved_model is the versioned ID
// the provider reported, set only when that evidence exists. account is Hive's
// name for the provider account in use (e.g. claude-work), never an email
// address, key or token; profile_revision is the revision of the Hive profile
// the runner had applied, as a decimal string. hold_target is what Flow holds
// to pause the sender (see holdTargetPattern). Everyone who can read a message
// can see its sender_metadata.
var IdentityMetadataFields = []string{
	"model", "requested_model", "resolved_model",
	"provider", "account", "profile_revision",
	"harness", "harness_version", "runtime", "adjutant_version", "hold_target", "label",
}

// perSendMetadataFields are recorded only when the send itself carries them.
// Workers share one identity, so a copy from the identity could name another
// worker's account or hold target.
var perSendMetadataFields = []string{"account", "profile_revision", holdTargetField}

const holdTargetField = "hold_target"

// holdTargetPattern is the <kind>:<id> form of the target in Flow's holds API,
// without wildcards. Whether the target exists is for Flow to check.
var holdTargetPattern = regexp.MustCompile(`^(agent|worker):([A-Za-z0-9._-]{1,128})$`)

// ParseHoldTarget splits a hold_target into its kind and ID.
func ParseHoldTarget(target string) (kind, id string, ok bool) {
	m := holdTargetPattern.FindStringSubmatch(target)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// ErrInvalidIdentityMetadata is wrapped by every metadata validation error.
var ErrInvalidIdentityMetadata = errors.New("invalid metadata")

// IdentityMetadata is a validated set of self-published identity fields.
type IdentityMetadata map[string]string

// ParseIdentityMetadata validates raw as a complete metadata object.
func ParseIdentityMetadata(raw []byte) (IdentityMetadata, error) {
	return IdentityMetadata{}.merge(raw, false)
}

// Patch returns m with the keys of the JSON object raw set, or removed when
// their value is null. m is not modified.
func (m IdentityMetadata) Patch(raw []byte) (IdentityMetadata, error) {
	return m.merge(raw, true)
}

func (m IdentityMetadata) merge(raw []byte, nullDeletes bool) (IdentityMetadata, error) {
	var in map[string]json.RawMessage
	if err := json.Unmarshal(raw, &in); err != nil || in == nil {
		return nil, fmt.Errorf("%w: must be a JSON object", ErrInvalidIdentityMetadata)
	}
	out := make(IdentityMetadata, len(m)+len(in))
	for k, v := range m {
		out[k] = v
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !slices.Contains(IdentityMetadataFields, k) {
			name := k
			if len(name) > 64 {
				name = strings.ToValidUTF8(name[:64], "") + "..."
			}
			return nil, fmt.Errorf("%w: unknown field %q (allowed: %s)",
				ErrInvalidIdentityMetadata, name, strings.Join(IdentityMetadataFields, ", "))
		}
		var v *string
		if err := json.Unmarshal(in[k], &v); err != nil || (v == nil && !nullDeletes) {
			return nil, fmt.Errorf("%w: field %q must be a string", ErrInvalidIdentityMetadata, k)
		}
		if v == nil {
			delete(out, k)
			continue
		}
		if k == holdTargetField {
			if !holdTargetPattern.MatchString(*v) {
				return nil, fmt.Errorf("%w: field %q must be agent:<id> or worker:<id>, with an ID of 1 to 128 characters from A-Z, a-z, 0-9, '.', '_' and '-'",
					ErrInvalidIdentityMetadata, k)
			}
		} else if len(*v) > MaxIdentityMetadataValueBytes {
			return nil, fmt.Errorf("%w: field %q exceeds %d bytes", ErrInvalidIdentityMetadata, k, MaxIdentityMetadataValueBytes)
		}
		out[k] = *v
	}
	if n := len(out.JSON()); n > MaxIdentityMetadataBytes {
		return nil, fmt.Errorf("%w: object is %d bytes, more than the maximum of %d", ErrInvalidIdentityMetadata, n, MaxIdentityMetadataBytes)
	}
	return out, nil
}

// JSON returns the canonical encoding ("{}" when empty).
func (m IdentityMetadata) JSON() string {
	if len(m) == 0 {
		return "{}"
	}
	return encodeJSON(m)
}

// StampSenderMetadata returns message metadata with sender, the sender's
// current identity metadata (nil when unset), stored under SenderMetadataKey
// without perSendMetadataFields.
// All other keys keep their values. A SenderMetadataKey already in message
// takes precedence and is validated. Metadata that is not a JSON object cannot
// carry a snapshot and is returned unchanged.
func StampSenderMetadata(message, sender *string) (*string, error) {
	if err := RejectReservedMetadata(message); err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if message != nil {
		if err := json.Unmarshal([]byte(*message), &obj); err != nil {
			return message, nil
		}
	}
	if override, ok := obj[SenderMetadataKey]; ok {
		m, err := ParseIdentityMetadata(override)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", SenderMetadataKey, err)
		}
		// Store the validated form: the raw text may hold duplicate keys that
		// validation never saw.
		obj[SenderMetadataKey] = json.RawMessage(m.JSON())
	} else {
		snapshot, ok := identitySnapshot(sender)
		if !ok {
			return message, nil
		}
		if obj == nil {
			obj = make(map[string]json.RawMessage, 1)
		}
		obj[SenderMetadataKey] = snapshot
	}
	s := encodeJSON(obj)
	return &s, nil
}

// identitySnapshot returns the identity metadata to copy onto a message, false
// when there is none.
func identitySnapshot(sender *string) (json.RawMessage, bool) {
	if sender == nil {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*sender), &fields); err != nil {
		return nil, false
	}
	n := len(fields)
	for _, k := range perSendMetadataFields {
		delete(fields, k)
	}
	if len(fields) == n {
		return json.RawMessage(*sender), true
	}
	if len(fields) == 0 {
		return nil, false
	}
	return json.RawMessage(encodeJSON(fields)), true
}

// encodeJSON marshals a map of valid JSON values without HTML escaping.
func encodeJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}

// MessageHoldTarget returns the valid hold_target in a message's sender
// metadata, "" when there is none.
func MessageHoldTarget(message *string) string {
	if message == nil {
		return ""
	}
	var metadata struct {
		Sender struct {
			HoldTarget string `json:"hold_target"`
		} `json:"sender_metadata"`
	}
	if err := json.Unmarshal([]byte(*message), &metadata); err != nil || !holdTargetPattern.MatchString(metadata.Sender.HoldTarget) {
		return ""
	}
	return metadata.Sender.HoldTarget
}
