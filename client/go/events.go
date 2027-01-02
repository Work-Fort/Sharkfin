// SPDX-License-Identifier: Apache-2.0
package client

import "encoding/json"

// Event is a server-pushed message delivered via the Events() channel.
type Event struct {
	// Type is the envelope type, e.g. "message.new", "presence".
	Type string

	// Data is the raw JSON payload from the "d" field.
	Data json.RawMessage
}

// AsMessage decodes the event data as a BroadcastMessage.
// Returns an error if the data does not match.
func (e Event) AsMessage() (*BroadcastMessage, error) {
	var m BroadcastMessage
	if err := json.Unmarshal(e.Data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// AsPresence decodes the event data as a PresenceUpdate.
func (e Event) AsPresence() (*PresenceUpdate, error) {
	var p PresenceUpdate
	if err := json.Unmarshal(e.Data, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// AsChecklistUpdate decodes an a2ui.checklist_updated event.
func (e Event) AsChecklistUpdate() (*ChecklistToggleResult, error) {
	var out ChecklistToggleResult
	if err := json.Unmarshal(e.Data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AsPromptResponse decodes an a2ui.responded, a2ui.withdrawn or
// a2ui.outcome_updated event.
func (e Event) AsPromptResponse() (*AnswerResult, error) {
	var r AnswerResult
	if err := json.Unmarshal(e.Data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// AsUserPreferences decodes a user_preferences.updated event: all the caller's
// preferences after a change, also one made on another device.
func (e Event) AsUserPreferences() (*UserPreferences, error) {
	var d struct {
		Preferences UserPreferences `json:"preferences"`
	}
	if err := json.Unmarshal(e.Data, &d); err != nil {
		return nil, err
	}
	return &d.Preferences, nil
}
