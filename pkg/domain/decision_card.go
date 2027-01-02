// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A decision card is a question with a header (what it is about), steps (where
// that is now) and options that take a note. Any app can send one: nothing
// here knows who did. All of its text is plain, never Markdown.

// Decision card limits, in bytes except for the number of steps.
const (
	MaxPromptTitleLen       = 500
	MaxPromptSubtitleLen    = 300
	MaxPromptActionLabelLen = 40
	MaxPromptActionURLLen   = 2048
	MaxPromptSteps          = 10
	MaxPromptStepLabelLen   = 80
	MaxPromptVerbLen        = 80
	MaxPromptDetailLen      = 500
	// DefaultPromptActionLabel names the header's link when it has no label.
	DefaultPromptActionLabel = "Open"
)

// States of a PromptStep.
const (
	PromptStepDone     = "done"
	PromptStepCurrent  = "current"
	PromptStepUpcoming = "upcoming"
)

var (
	// ErrPromptNotAnswered is returned when setting the outcome of a question
	// that has no answer, or was withdrawn.
	ErrPromptNotAnswered = errors.New("question is not answered")
	// ErrPromptResponseChanged is returned when an outcome names an answer
	// that is not the question's.
	ErrPromptResponseChanged = errors.New("question has another answer than response_id")
	// ErrInvalidOutcome is wrapped by every outcome validation error.
	ErrInvalidOutcome = errors.New("invalid outcome")
)

// PromptIcons are the icon names a header may use. Clients draw them
// (web/src/components/decision-icon.tsx).
var PromptIcons = []string{"calendar", "chat", "code", "document", "image", "mail", "package", "server", "task", "workflow"}

// PromptHeader names the subject of a question.
type PromptHeader struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	// Icon is one of PromptIcons.
	Icon        string `json:"icon,omitempty"`
	ActionLabel string `json:"action_label,omitempty"`
	// ActionURL is an https URL or a path in the Fort.
	ActionURL string `json:"action_url,omitempty"`
}

// PromptStep is one step of the subject.
type PromptStep struct {
	Label string `json:"label"`
	State string `json:"state"`
}

// PromptOutcome says what an answer led to. Display only.
type PromptOutcome struct {
	Verb   string `json:"verb,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Steps replace the question's steps; empty keeps those.
	Steps []PromptStep `json:"steps,omitempty"`
}

// plainLine trims s and checks that it is one line of plain text.
func plainLine(name, s string, limit int) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || len(s) > limit || strings.ContainsFunc(s, unicode.IsControl) {
		return "", fmt.Errorf("%s must be one line of at most %d bytes", name, limit)
	}
	return s, nil
}

// validActionURL reports whether raw is an https URL or a path in the Fort.
// Browsers read "\" as "/" and drop tabs and line breaks, so "/\host" would
// leave the Fort: those characters are refused anywhere.
func validActionURL(raw string) bool {
	if len(raw) > MaxPromptActionURLLen || !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(r rune) bool {
		return r == '\\' || unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.HasPrefix(raw, "/") {
		return !strings.HasPrefix(raw, "//") && u.Scheme == "" && u.Host == ""
	}
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

func normalizePromptHeader(h *PromptHeader) (*PromptHeader, error) {
	if h == nil {
		return nil, nil
	}
	out := *h
	var err error
	if out.Title, err = plainLine("header title", h.Title, MaxPromptTitleLen); err != nil {
		return nil, err
	}
	if out.Title == "" {
		return nil, errors.New("header needs a title")
	}
	if out.Subtitle, err = plainLine("header subtitle", h.Subtitle, MaxPromptSubtitleLen); err != nil {
		return nil, err
	}
	if out.ActionLabel, err = plainLine("header action_label", h.ActionLabel, MaxPromptActionLabelLen); err != nil {
		return nil, err
	}
	out.Icon = strings.TrimSpace(h.Icon)
	if out.Icon != "" && !slices.Contains(PromptIcons, out.Icon) {
		return nil, fmt.Errorf("header icon must be one of %s", strings.Join(PromptIcons, ", "))
	}
	out.ActionURL = strings.TrimSpace(h.ActionURL)
	switch {
	case out.ActionURL == "" && out.ActionLabel != "":
		return nil, errors.New("header action_label needs action_url")
	case out.ActionURL != "" && !validActionURL(out.ActionURL):
		return nil, errors.New(`header action_url must be an https URL, or a path that starts with one "/"`)
	case out.ActionURL != "" && out.ActionLabel == "":
		out.ActionLabel = DefaultPromptActionLabel
	}
	return &out, nil
}

func normalizePromptSteps(steps []PromptStep) ([]PromptStep, error) {
	if len(steps) == 0 {
		return nil, nil
	}
	if len(steps) > MaxPromptSteps {
		return nil, fmt.Errorf("at most %d steps", MaxPromptSteps)
	}
	out := make([]PromptStep, len(steps))
	for i, s := range steps {
		label, err := plainLine(fmt.Sprintf("step %d label", i+1), s.Label, MaxPromptStepLabelLen)
		if err != nil {
			return nil, err
		}
		if label == "" {
			return nil, fmt.Errorf("step %d needs a label", i+1)
		}
		switch s.State {
		case PromptStepDone, PromptStepCurrent, PromptStepUpcoming:
		default:
			return nil, fmt.Errorf("step %d state must be %q, %q or %q", i+1, PromptStepDone, PromptStepCurrent, PromptStepUpcoming)
		}
		out[i] = PromptStep{Label: label, State: s.State}
	}
	return out, nil
}

// NormalizePromptOutcome validates an outcome. Nil stays nil; one that says
// nothing is refused.
func NormalizePromptOutcome(o *PromptOutcome) (*PromptOutcome, error) {
	if o == nil {
		return nil, nil
	}
	var out PromptOutcome
	var err error
	if out.Verb, err = plainLine("outcome verb", o.Verb, MaxPromptVerbLen); err == nil {
		if out.Detail, err = plainLine("outcome detail", o.Detail, MaxPromptDetailLen); err == nil {
			out.Steps, err = normalizePromptSteps(o.Steps)
		}
	}
	if err == nil && out.Verb == "" && out.Detail == "" && len(out.Steps) == 0 {
		err = errors.New("verb, detail or steps is required")
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidOutcome, err)
	}
	return &out, nil
}

// normalizeAnswerNote trims a note and checks its size.
func normalizeAnswerNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if !utf8.ValidString(note) || len(note) > MaxPromptOtherLen {
		return "", fmt.Errorf("%w: note must be valid UTF-8 of at most %d bytes", ErrInvalidAnswer, MaxPromptOtherLen)
	}
	return note, nil
}

// ValidateAnswerNote checks the note that came with choices (the result of
// ValidateAnswer) and returns it trimmed. A note is never the free text
// answer: without a choice that takes one it is refused.
func ValidateAnswerNote(p Prompt, choices []string, note string) (string, error) {
	note, err := normalizeAnswerNote(note)
	if err != nil {
		return "", err
	}
	allowed := false
	for _, c := range choices {
		o, ok := p.Option(c)
		if !ok {
			continue
		}
		if o.RequiresNote && note == "" {
			return "", fmt.Errorf("%w: option %s needs a note", ErrInvalidAnswer, o.ID)
		}
		allowed = allowed || o.AllowNote || o.RequiresNote
	}
	if note != "" && !allowed {
		return "", fmt.Errorf("%w: this answer takes no note", ErrInvalidAnswer)
	}
	return note, nil
}

// ValidateResolveNote checks the note of a question resolved elsewhere. The
// resolving service applied its own note rules, but a note needs a choice.
func ValidateResolveNote(choices []string, note string) (string, error) {
	note, err := normalizeAnswerNote(note)
	if err == nil && note != "" && len(choices) == 0 {
		err = fmt.Errorf("%w: note needs choices", ErrInvalidAnswer)
	}
	return note, err
}

// WithNote adds the note to a readable answer, after the choices. On a
// decision card it reads "Approve, with a note: ..." or, when a choice needs
// its note, "Send back: ...".
func WithNote(p Prompt, choices []string, answer, note string) string {
	switch {
	case note == "":
		return answer
	case !p.IsDecisionCard():
		return answer + ". Note: " + note
	}
	for _, c := range choices {
		if o, ok := p.Option(c); ok && o.RequiresNote {
			return answer + ": " + note
		}
	}
	return answer + ", with a note: " + note
}
