// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Checklist cards (sharkfin ask --checklist) are questions of kind
// "checklist": their items are ticked one by one, every tick posts a wake
// message that mentions the asker, and the card locks (a PromptResponse is
// stored) once every item is checked or the card is resolved.

var (
	// ErrNotAChecklist is returned when toggling an item of a message that
	// is not a checklist card.
	ErrNotAChecklist = errors.New("message is not a checklist")
	// ErrUnknownChecklistItem is returned for an item ID the card lacks.
	ErrUnknownChecklistItem = errors.New("unknown checklist item")
)

// ChecklistItemState is the stored state of one checklist item.
type ChecklistItemState struct {
	ItemID  string `json:"item_id"`
	Checked bool   `json:"checked"`
	// CheckedBy is who last ticked or unticked the item.
	CheckedBy string    `json:"checked_by"`
	CheckedAt time.Time `json:"checked_at"`
}

// ChecklistToggle is a tick or untick to store with ToggleChecklistItem.
type ChecklistToggle struct {
	MessageID           int64
	ItemID              string
	Checked             bool
	ResponderIdentityID string
	ResponderUsername   string
	// ItemIDs are every item of the card, in order.
	ItemIDs []string
	// Build returns the wake message for the new state and, when the
	// checklist is complete, the answer that locks it. It runs inside the
	// store's transaction, so done/total are consistent with the stored
	// state.
	Build func(state []ChecklistItemState, done, total int) (NewMessage, *NewPromptAnswer, error)
}

// ChecklistToggleResult is a stored toggle.
type ChecklistToggleResult struct {
	// Changed is false when the item already had the requested state; no
	// message is posted then.
	Changed bool
	State   []ChecklistItemState
	Done    int
	Total   int
	// Reply is the wake message (zero when Changed is false).
	Reply NewMessage
	Sent  SendResult
	// Response is set when the toggle completed (locked) the checklist.
	Response *PromptResponse
}

// ChecklistUpdatedEvent is the EventBus payload emitted on every tick.
type ChecklistUpdatedEvent struct {
	ChannelID     int64
	ChannelUUID   string
	ChannelName   string
	ChannelType   string
	ChannelAccess ChannelAccess
	MessageID     int64
	MessageSeq    int64
	ItemID        string
	Checked       bool
	By            string
	Done          int
	Total         int
	Completed     bool
	State         []ChecklistItemState
}

// EventChecklistUpdated is broadcast on every checklist tick or untick.
const EventChecklistUpdated = "a2ui.checklist_updated"

// IsChecklist reports whether p is a checklist card.
func (p Prompt) IsChecklist() bool { return p.Kind == PromptKindChecklist }

// ItemIDs returns the option IDs in order.
func (p Prompt) ItemIDs() []string {
	ids := make([]string, len(p.Options))
	for i, o := range p.Options {
		ids[i] = o.ID
	}
	return ids
}

// ChecklistDone counts the checked items of state that are items of p.
func ChecklistDone(p Prompt, state []ChecklistItemState) int {
	n := 0
	for _, s := range state {
		if _, ok := p.Option(s.ItemID); ok && s.Checked {
			n++
		}
	}
	return n
}

// ChecklistCheckedIDs returns the checked item IDs in card order.
func ChecklistCheckedIDs(p Prompt, state []ChecklistItemState) []string {
	checked := map[string]bool{}
	for _, s := range state {
		if s.Checked {
			checked[s.ItemID] = true
		}
	}
	out := []string{}
	for _, o := range p.Options {
		if checked[o.ID] {
			out = append(out, o.ID)
		}
	}
	return out
}

// ChecklistTickBody is the wake message of a tick or untick. mention is the
// FormatReplyMentionPrefix of the checklist message.
func ChecklistTickBody(mention, channel string, seq int64, o PromptOption, checked bool, done, total int) string {
	verb := "Checked off"
	if !checked {
		verb = "Unchecked"
	}
	return fmt.Sprintf("%s %s [%d/%d] on #%s#%d: %s - %s", mention, verb, done, total, channel, seq, o.ID, o.Label)
}

// ChecklistCompleteSummary is the summary of a completed checklist.
func ChecklistCompleteSummary(p Prompt) string {
	parts := make([]string, len(p.Options))
	for i, o := range p.Options {
		parts[i] = o.ID + " - " + o.Label
	}
	return fmt.Sprintf("Completed checklist (%d/%d): %s", len(p.Options), len(p.Options), strings.Join(parts, ", "))
}

// ChecklistCompleteBody is the wake message posted when the last item is
// checked.
func ChecklistCompleteBody(mention, channel string, seq int64, p Prompt) string {
	parts := make([]string, len(p.Options))
	for i, o := range p.Options {
		parts[i] = o.ID + " - " + o.Label
	}
	return fmt.Sprintf("%s Completed checklist #%s#%d (%d/%d): %s", mention, channel, seq, len(p.Options), len(p.Options), strings.Join(parts, ", "))
}

// ChecklistNoteBody is the message of a note sent on an open checklist.
func ChecklistNoteBody(mention, channel string, seq int64, note string) string {
	return fmt.Sprintf("%s Note on #%s#%d: %s", mention, channel, seq, strings.ReplaceAll(note, "\n", " "))
}

// ValidateChecklistNote checks a note on a checklist card: no choices, and
// free text that the card allows.
func ValidateChecklistNote(p Prompt, choices []string, other *string) (string, error) {
	bad := func(format string, a ...any) (string, error) {
		return "", fmt.Errorf("%w: %s", ErrInvalidAnswer, fmt.Sprintf(format, a...))
	}
	if len(choices) > 0 {
		return bad("tick checklist items with a2ui_checklist_toggle")
	}
	if !p.Other {
		return bad("this checklist takes no notes")
	}
	if other == nil || strings.TrimSpace(*other) == "" {
		return bad("note text is required")
	}
	t := strings.TrimSpace(*other)
	if !utf8.ValidString(t) || len(t) > MaxPromptOtherLen {
		return bad("note must be valid UTF-8 of at most %d bytes", MaxPromptOtherLen)
	}
	return t, nil
}

// checklistA2UI builds the A2UI surface of a checklist card: one CheckBox
// per item bound to /items/<ID>, plus the optional notes field. Clients tick
// items with a2ui_checklist_toggle when a box changes.
func checklistA2UI(p Prompt) []map[string]any {
	surface := "prompt"
	components := []map[string]any{
		{"id": "root", "component": "Card", "child": "body"},
		{"id": "question", "component": "Text", "text": p.Question, "variant": "body"},
	}
	children := []string{"question"}
	for _, o := range p.Options {
		components = append(components, map[string]any{
			"id": "item-" + o.ID, "component": "CheckBox", "label": o.ID + ": " + o.Label,
			"value": map[string]any{"path": "/items/" + o.ID},
		})
		children = append(children, "item-"+o.ID)
	}
	if p.Other {
		components = append(components,
			map[string]any{"id": "other", "component": "TextField", "label": p.OtherName(), "value": map[string]any{"path": "/other"}},
			map[string]any{"id": "other-send-text", "component": "Text", "text": "Send"},
			map[string]any{
				"id": "other-send", "component": "Button", "child": "other-send-text",
				"action": map[string]any{"event": map[string]any{"name": "other", "context": map[string]any{"other_text": map[string]any{"path": "/other"}}}},
			})
		children = append(children, "other", "other-send")
	}
	components = append(components, map[string]any{"id": "body", "component": "Column", "children": children})
	return []map[string]any{
		{"version": "v0.9", "createSurface": map[string]any{"surfaceId": surface, "catalogId": "https://a2ui.org/specification/v0_9/basic_catalog.json"}},
		{"version": "v0.9", "updateComponents": map[string]any{"surfaceId": surface, "components": components}},
	}
}
