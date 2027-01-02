// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Message metadata keys owned by the server. Clients cannot set them through
// a normal send: questions are built by Ask, answers by AnswerPrompt.
const (
	PromptA2UIKey   = "a2ui"
	PromptKey       = "a2ui_prompt"
	PromptAnswerKey = "a2ui_answer"
	// ChecklistEventKey marks the wake messages of a checklist card (ticks,
	// unticks, notes and completion).
	ChecklistEventKey = "a2ui_checklist_event"
)

// Question limits.
const (
	PromptKindQuestion = "question"
	PromptModeSingle   = "single"
	PromptModeMulti    = "multi"
	// PromptKindChecklist is a stateful checklist card: items are ticked one
	// by one and the card locks when every item is checked.
	PromptKindChecklist  = "checklist"
	PromptModeChecklist  = "checklist"
	MinChecklistItems    = 1
	MinPromptOptions     = 2
	MaxPromptOptions     = 10
	MaxPromptQuestionLen = 2000
	MaxPromptLabelLen    = 200
	MaxPromptOtherLen    = 65536
	MaxPromptOptionIDLen = 16
	MaxPromptFor         = 20
)

var (
	// ErrInvalidPrompt is wrapped by every question validation error.
	ErrInvalidPrompt = errors.New("invalid question")
	// ErrInvalidAnswer is wrapped by every answer validation error.
	ErrInvalidAnswer = errors.New("invalid answer")
	// ErrNotAPrompt is returned when answering a message that is no question.
	ErrNotAPrompt = errors.New("message is not a question")
	// ErrPromptAnswered is returned when a question already has its answer.
	ErrPromptAnswered = errors.New("question already answered")
	// ErrPromptNotForYou is returned when the responder is not allowed to answer.
	ErrPromptNotForYou = errors.New("you may not answer this question")
	// ErrReservedMetadataKey is returned when a send sets a server-owned key.
	ErrReservedMetadataKey = errors.New("reserved metadata key")
)

var promptOptionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// PromptOption is one choice of a question.
type PromptOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Image is the ID of an attachment of the question message.
	Image string `json:"image,omitempty"`
	// Media is the ID of an attachment (picture or video) of the question
	// message. An option has an Image or Media, not both.
	Media string `json:"media,omitempty"`
	// AllowNote lets the choice come with a note; RequiresNote refuses it
	// without one, and implies AllowNote.
	AllowNote    bool `json:"allow_note,omitempty"`
	RequiresNote bool `json:"requires_note,omitempty"`
}

// MediaID returns the option's attachment: Media, else Image.
func (o PromptOption) MediaID() string {
	if o.Media != "" {
		return o.Media
	}
	return o.Image
}

// Prompt is the stored a2ui_prompt of a question message.
type Prompt struct {
	Kind     string         `json:"kind"`
	Mode     string         `json:"mode"`
	Question string         `json:"question"`
	Options  []PromptOption `json:"options"`
	For      []string       `json:"for,omitempty"`
	Other    bool           `json:"other,omitempty"`
	// Media is the ID of an attachment shown above the options.
	Media string `json:"media,omitempty"`
	// OtherLabel names the free text answer (default "Other").
	OtherLabel string `json:"other_label,omitempty"`
	// Header and Steps make a question a decision card.
	Header *PromptHeader `json:"header,omitempty"`
	Steps  []PromptStep  `json:"steps,omitempty"`
}

// DefaultOtherLabel names the free text answer when OtherLabel is empty.
const DefaultOtherLabel = "Other"

// OtherName is the label of the free text answer.
func (p Prompt) OtherName() string {
	if p.OtherLabel != "" {
		return p.OtherLabel
	}
	return DefaultOtherLabel
}

// IsDecisionCard reports whether the question has a header or steps.
func (p Prompt) IsDecisionCard() bool { return p.Header != nil || len(p.Steps) > 0 }

// PromptResponse is a stored answer to a question, or its withdrawal.
type PromptResponse struct {
	ID             int64     `json:"id"`
	MessageID      int64     `json:"message_id"`
	Responder      string    `json:"responder"`
	Choices        []string  `json:"choices"`
	OtherText      *string   `json:"other_text,omitempty"`
	ReplyMessageID *int64    `json:"reply_message_id,omitempty"`
	ReplySeq       *int64    `json:"reply_seq,omitempty"`
	RespondedAt    time.Time `json:"responded_at"`
	// Withdrawn marks a question closed without an answer: Responder is who
	// withdrew it, Choices is empty and Reason says why (optional).
	Withdrawn bool    `json:"withdrawn,omitempty"`
	Reason    *string `json:"reason,omitempty"`
	// Note came with the choice; it is never the free text answer.
	Note string `json:"note,omitempty"`
	// Outcome says what the answer led to. Display only; no part of the answer.
	Outcome *PromptOutcome `json:"outcome,omitempty"`
}

// NewPromptAnswer is an answer to store with AnswerPrompt.
type NewPromptAnswer struct {
	MessageID           int64
	Kind                string
	ResponderIdentityID string
	Choices             []string
	OtherText           *string
	// Withdrawn and Reason store a withdrawal instead of an answer.
	Withdrawn bool
	Reason    *string
	Note      string
	Outcome   *PromptOutcome
}

// NormalizePrompt validates p and fills in defaults (kind, mode, option IDs
// A, B, C... for options without one). attachmentIDs are the attachments of
// the question message; option images must be among them.
func NormalizePrompt(p Prompt, attachmentIDs []string) (Prompt, error) {
	bad := func(format string, a ...any) (Prompt, error) {
		return Prompt{}, fmt.Errorf("%w: %s", ErrInvalidPrompt, fmt.Sprintf(format, a...))
	}
	if p.Kind == "" {
		p.Kind = PromptKindQuestion
	}
	switch p.Kind {
	case PromptKindQuestion:
		if p.Mode == "" {
			p.Mode = PromptModeSingle
		}
		if p.Mode != PromptModeSingle && p.Mode != PromptModeMulti {
			return bad("mode must be %q or %q", PromptModeSingle, PromptModeMulti)
		}
	case PromptKindChecklist:
		if p.Mode == "" {
			p.Mode = PromptModeChecklist
		}
		if p.Mode != PromptModeChecklist {
			return bad("a checklist's mode must be %q", PromptModeChecklist)
		}
	default:
		return bad("kind must be %q or %q", PromptKindQuestion, PromptKindChecklist)
	}
	p.Question = strings.TrimSpace(p.Question)
	if p.Question == "" {
		return bad("question is required")
	}
	if !utf8.ValidString(p.Question) || len(p.Question) > MaxPromptQuestionLen {
		return bad("question must be valid UTF-8 of at most %d bytes", MaxPromptQuestionLen)
	}
	minOptions := MinPromptOptions
	if p.Other {
		// A single option plus the free text answer, e.g. Approve or Notes.
		minOptions = 1
	}
	if p.Kind == PromptKindChecklist {
		minOptions = MinChecklistItems
	}
	if len(p.Options) < minOptions || len(p.Options) > MaxPromptOptions {
		if p.Kind == PromptKindChecklist {
			return bad("%d to %d checklist items are required", minOptions, MaxPromptOptions)
		}
		return bad("%d to %d options are required", minOptions, MaxPromptOptions)
	}
	p.Media = strings.TrimSpace(p.Media)
	if p.Media != "" && !slices.Contains(attachmentIDs, p.Media) {
		return bad("media %q is not an attachment of the question", p.Media)
	}
	p.OtherLabel = strings.TrimSpace(p.OtherLabel)
	if p.OtherLabel != "" {
		if !p.Other {
			return bad("other_label needs other")
		}
		if !utf8.ValidString(p.OtherLabel) || len(p.OtherLabel) > MaxPromptLabelLen || strings.ContainsAny(p.OtherLabel, "\r\n") {
			return bad("other_label must be one line of at most %d bytes", MaxPromptLabelLen)
		}
	}
	opts := make([]PromptOption, len(p.Options))
	seen := map[string]bool{}
	for i, o := range p.Options {
		o.ID = strings.TrimSpace(o.ID)
		if o.ID == "" {
			o.ID = string(rune('A' + i))
		}
		o.Label = strings.TrimSpace(o.Label)
		if len(o.ID) > MaxPromptOptionIDLen || !promptOptionIDRe.MatchString(o.ID) {
			return bad("option ID %q must be 1 to %d letters, digits, '-' or '_'", o.ID, MaxPromptOptionIDLen)
		}
		key := strings.ToUpper(o.ID)
		if seen[key] {
			return bad("duplicate option ID %q", o.ID)
		}
		seen[key] = true
		if o.Label == "" || !utf8.ValidString(o.Label) || len(o.Label) > MaxPromptLabelLen || strings.ContainsAny(o.Label, "\r\n") {
			return bad("option %s needs a one-line label of at most %d bytes", o.ID, MaxPromptLabelLen)
		}
		o.Image, o.Media = strings.TrimSpace(o.Image), strings.TrimSpace(o.Media)
		if o.Image != "" && o.Media != "" {
			return bad("option %s has both image and media", o.ID)
		}
		if o.Image != "" && !slices.Contains(attachmentIDs, o.Image) {
			return bad("option %s image %q is not an attachment of the question", o.ID, o.Image)
		}
		if o.Media != "" && !slices.Contains(attachmentIDs, o.Media) {
			return bad("option %s media %q is not an attachment of the question", o.ID, o.Media)
		}
		if o.RequiresNote {
			o.AllowNote = true
		}
		if o.AllowNote && p.Kind == PromptKindChecklist {
			return bad("checklist items take no note")
		}
		opts[i] = o
	}
	p.Options = opts
	if p.Kind == PromptKindChecklist && p.IsDecisionCard() {
		return bad("a checklist has no header or steps")
	}
	var err error
	if p.Header, err = normalizePromptHeader(p.Header); err != nil {
		return bad("%s", err)
	}
	if p.Steps, err = normalizePromptSteps(p.Steps); err != nil {
		return bad("%s", err)
	}
	if len(p.For) > MaxPromptFor {
		return bad("at most %d people in for", MaxPromptFor)
	}
	var who []string
	for _, u := range p.For {
		u = strings.TrimPrefix(strings.TrimSpace(u), "@")
		if u == "" {
			return bad("empty name in for")
		}
		if !slices.Contains(who, u) {
			who = append(who, u)
		}
	}
	p.For = who
	return p, nil
}

// Option returns the option with the given ID (case-insensitive).
func (p Prompt) Option(id string) (PromptOption, bool) {
	for _, o := range p.Options {
		if strings.EqualFold(o.ID, strings.TrimSpace(id)) {
			return o, true
		}
	}
	return PromptOption{}, false
}

// PromptBody is the readable text of a question: what watch, history and
// clients without the card show.
func PromptBody(p Prompt) string {
	var b strings.Builder
	for _, u := range p.For {
		b.WriteString("@" + u + " ")
	}
	b.WriteString(p.Question)
	if p.Media != "" {
		b.WriteString(" (media)")
	}
	item := "\n- %s: %s"
	if p.IsChecklist() {
		// A GFM task list, so CLI and MCP readers see a checklist.
		item = "\n- [ ] %s: %s"
	}
	for _, o := range p.Options {
		fmt.Fprintf(&b, item, o.ID, o.Label)
		switch {
		case o.Media != "":
			b.WriteString(" (media)")
		case o.Image != "":
			b.WriteString(" (picture)")
		}
		if o.RequiresNote {
			b.WriteString(" (needs a note)")
		}
	}
	if p.Other {
		if p.IsChecklist() {
			b.WriteString("\n(" + p.OtherName() + ": free text notes allowed)")
		} else {
			b.WriteString("\n- " + p.OtherName() + ": free text answer")
		}
	}
	if p.Mode == PromptModeMulti {
		b.WriteString("\n(several choices allowed)")
	}
	return b.String()
}

// PromptA2UI builds the A2UI surface messages for the question card.
func PromptA2UI(p Prompt) []map[string]any {
	if p.IsChecklist() {
		return checklistA2UI(p)
	}
	surface := "prompt"
	components := []map[string]any{
		{"id": "root", "component": "Card", "child": "body"},
		{"id": "question", "component": "Text", "text": p.Question, "variant": "body"},
	}
	children := []string{"question"}
	for _, o := range p.Options {
		textID := "opt-" + o.ID + "-text"
		components = append(components,
			map[string]any{"id": textID, "component": "Text", "text": o.ID + ": " + o.Label},
			map[string]any{
				"id": "opt-" + o.ID, "component": "Button", "child": textID,
				"action": map[string]any{"event": map[string]any{"name": "choose", "context": map[string]any{"choice": o.ID}}},
			})
		children = append(children, "opt-"+o.ID)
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

// PromptMetadata returns base (a JSON object or nil) with the question's
// a2ui and a2ui_prompt keys set.
func PromptMetadata(base *string, p Prompt) (string, error) {
	obj := map[string]json.RawMessage{}
	if base != nil {
		if err := json.Unmarshal([]byte(*base), &obj); err != nil {
			return "", fmt.Errorf("metadata: %w", err)
		}
	}
	a2ui, _ := json.Marshal(PromptA2UI(p))
	prompt, _ := json.Marshal(p)
	obj[PromptA2UIKey] = a2ui
	obj[PromptKey] = prompt
	return encodeJSON(obj), nil
}

// ParsePrompt reads the a2ui_prompt of a message's metadata.
func ParsePrompt(metadata *string) (Prompt, bool) {
	if metadata == nil {
		return Prompt{}, false
	}
	var obj struct {
		Prompt *Prompt `json:"a2ui_prompt"`
	}
	if err := json.Unmarshal([]byte(*metadata), &obj); err != nil || obj.Prompt == nil {
		return Prompt{}, false
	}
	if (obj.Prompt.Kind != PromptKindQuestion && obj.Prompt.Kind != PromptKindChecklist) || len(obj.Prompt.Options) == 0 {
		return Prompt{}, false
	}
	return *obj.Prompt, true
}

// ValidateAnswer checks choices and other text against the stored question
// and returns the choices as stored option IDs.
func ValidateAnswer(p Prompt, choices []string, other *string) ([]string, *string, error) {
	bad := func(format string, a ...any) ([]string, *string, error) {
		return nil, nil, fmt.Errorf("%w: %s", ErrInvalidAnswer, fmt.Sprintf(format, a...))
	}
	var out []string
	for _, c := range choices {
		o, ok := p.Option(c)
		if !ok {
			return bad("unknown option %q", c)
		}
		if slices.Contains(out, o.ID) {
			return bad("option %q chosen twice", o.ID)
		}
		out = append(out, o.ID)
	}
	if other != nil {
		t := strings.TrimSpace(*other)
		if t == "" {
			other = nil
		} else {
			if !p.Other {
				return bad("this question takes no free text answer")
			}
			if !utf8.ValidString(t) || len(t) > MaxPromptOtherLen {
				return bad("free text must be valid UTF-8 of at most %d bytes", MaxPromptOtherLen)
			}
			other = &t
		}
	}
	if len(out) == 0 && other == nil {
		return bad("choose an option")
	}
	if p.Mode != PromptModeMulti && len(out)+boolInt(other != nil) > 1 {
		return bad("this question takes one choice")
	}
	if out == nil {
		out = []string{}
	}
	return out, other, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AnswerSummary is the readable answer on one line, e.g. "B - Beside Send", or
// only "Approve" on a decision card.
func AnswerSummary(p Prompt, choices []string, other *string) string {
	if other != nil {
		line := strings.ReplaceAll(*other, "\n", " ")
		other = &line
	}
	return AnswerText(p, choices, other)
}

// AnswerText is AnswerSummary with the free text's line breaks kept.
func AnswerText(p Prompt, choices []string, other *string) string {
	var parts []string
	for _, c := range choices {
		o, ok := p.Option(c)
		switch {
		case !ok:
		case p.IsDecisionCard():
			parts = append(parts, o.Label)
		default:
			parts = append(parts, o.ID+" - "+o.Label)
		}
	}
	if other != nil {
		parts = append(parts, p.OtherName()+" - "+*other)
	}
	return strings.Join(parts, ", ")
}

// AnswerBody is the text of the answer message. answer is its AnswerText, mention the
// FormatReplyMentionPrefix of the question message.
func AnswerBody(mention, channel string, seq int64, answer string) string {
	return fmt.Sprintf("%s Answer to #%s#%d: %s", mention, channel, seq, answer)
}

// RejectReservedMetadata fails when a client-supplied metadata object sets a
// server-owned key.
func RejectReservedMetadata(metadata *string) error {
	if metadata == nil {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*metadata), &obj); err != nil {
		return nil
	}
	for _, k := range []string{PromptA2UIKey, PromptKey, PromptAnswerKey, ChecklistEventKey, AgentCardKey, CardActionKey, CardForKey, CardReadersKey, CardUpdatedAtKey, CardClosedKey, LiveDesignKey, ServiceCardKey} {
		if _, ok := obj[k]; ok {
			return fmt.Errorf("%w: %q is set by the server (use ask)", ErrReservedMetadataKey, k)
		}
	}
	return nil
}

// ParseOptionSpec reads "ID:Label" or "Label" (the ID is then assigned from
// the option's position). An ID is 1 to 16 letters, digits, '-' or '_'.
func ParseOptionSpec(spec string) PromptOption {
	if id, label, ok := strings.Cut(spec, ":"); ok {
		id = strings.TrimSpace(id)
		if id != "" && len(id) <= MaxPromptOptionIDLen && promptOptionIDRe.MatchString(id) {
			return PromptOption{ID: id, Label: strings.TrimSpace(label)}
		}
	}
	return PromptOption{Label: strings.TrimSpace(spec)}
}
