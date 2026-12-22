// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func opts(labels ...string) []PromptOption {
	out := make([]PromptOption, len(labels))
	for i, l := range labels {
		out[i] = PromptOption{Label: l}
	}
	return out
}

func TestNormalizePrompt_OneOptionNeedsOther(t *testing.T) {
	if _, err := NormalizePrompt(Prompt{Question: "Ship it?", Options: opts("Approve")}, nil); !errors.Is(err, ErrInvalidPrompt) {
		t.Fatalf("one option without other: got %v, want ErrInvalidPrompt", err)
	}
	p, err := NormalizePrompt(Prompt{Question: "Ship it?", Options: opts("Approve"), Other: true}, nil)
	if err != nil {
		t.Fatalf("one option with other: %v", err)
	}
	if len(p.Options) != 1 || p.Options[0].ID != "A" {
		t.Fatalf("options = %+v", p.Options)
	}
	if _, err := NormalizePrompt(Prompt{Question: "Ship it?", Other: true}, nil); !errors.Is(err, ErrInvalidPrompt) {
		t.Fatalf("no options: got %v", err)
	}
}

func TestNormalizePrompt_Media(t *testing.T) {
	att := []string{"att_a", "att_b", "att_c"}
	base := func() Prompt {
		return Prompt{Question: "Which cut?", Options: opts("One", "Two")}
	}
	cases := []struct {
		name   string
		mutate func(*Prompt)
		ok     bool
	}{
		{"prompt media attached", func(p *Prompt) { p.Media = "att_a" }, true},
		{"prompt media not attached", func(p *Prompt) { p.Media = "att_x" }, false},
		{"option media attached", func(p *Prompt) { p.Options[0].Media = "att_b" }, true},
		{"option media not attached", func(p *Prompt) { p.Options[0].Media = "att_x" }, false},
		{"option image and media", func(p *Prompt) { p.Options[0].Image = "att_b"; p.Options[0].Media = "att_c" }, false},
		{"mixed image and media options", func(p *Prompt) { p.Options[0].Image = "att_b"; p.Options[1].Media = "att_c" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := base()
			tc.mutate(&p)
			_, err := NormalizePrompt(p, att)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && !errors.Is(err, ErrInvalidPrompt) {
				t.Fatalf("got %v, want ErrInvalidPrompt", err)
			}
		})
	}
}

func TestNormalizePrompt_OtherLabel(t *testing.T) {
	p, err := NormalizePrompt(Prompt{Question: "Ship it?", Options: opts("Approve"), Other: true, OtherLabel: "  Notes "}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.OtherLabel != "Notes" {
		t.Fatalf("OtherLabel = %q", p.OtherLabel)
	}
	for name, pr := range map[string]Prompt{
		"without other": {Question: "q", Options: opts("a", "b"), OtherLabel: "Notes"},
		"multi-line":    {Question: "q", Options: opts("a"), Other: true, OtherLabel: "No\ntes"},
		"too long":      {Question: "q", Options: opts("a"), Other: true, OtherLabel: strings.Repeat("x", MaxPromptLabelLen+1)},
		"invalid utf-8": {Question: "q", Options: opts("a"), Other: true, OtherLabel: "\xff"},
	} {
		if _, err := NormalizePrompt(pr, nil); !errors.Is(err, ErrInvalidPrompt) {
			t.Errorf("%s: got %v, want ErrInvalidPrompt", name, err)
		}
	}
}

func TestPromptOption_MediaID(t *testing.T) {
	if got := (PromptOption{Image: "i"}).MediaID(); got != "i" {
		t.Fatalf("image: %q", got)
	}
	if got := (PromptOption{Media: "m"}).MediaID(); got != "m" {
		t.Fatalf("media: %q", got)
	}
	if got := (PromptOption{}).MediaID(); got != "" {
		t.Fatalf("none: %q", got)
	}
}

func TestPromptBody_MediaAndOtherLabel(t *testing.T) {
	p := Prompt{
		Question: "Review this cut", For: []string{"kazw"}, Media: "att_v",
		Options: []PromptOption{{ID: "A", Label: "Approve"}}, Other: true, OtherLabel: "Notes",
	}
	want := "@kazw Review this cut (media)\n- A: Approve\n- Notes: free text answer"
	if got := PromptBody(p); got != want {
		t.Fatalf("body:\n%s\nwant:\n%s", got, want)
	}
	p = Prompt{Question: "Which?", Options: []PromptOption{{ID: "A", Label: "One", Image: "i"}, {ID: "B", Label: "Two", Media: "m"}}, Other: true}
	want = "Which?\n- A: One (picture)\n- B: Two (media)\n- Other: free text answer"
	if got := PromptBody(p); got != want {
		t.Fatalf("body:\n%s\nwant:\n%s", got, want)
	}
}

func TestAnswerSummary_OtherLabel(t *testing.T) {
	p := Prompt{Options: []PromptOption{{ID: "A", Label: "Approve"}}, Other: true, OtherLabel: "Notes"}
	other := "trim the\nintro"
	if got := AnswerSummary(p, nil, &other); got != "Notes - trim the intro" {
		t.Fatalf("summary = %q", got)
	}
	p.OtherLabel = ""
	if got := AnswerSummary(p, nil, &other); got != "Other - trim the intro" {
		t.Fatalf("default summary = %q", got)
	}
}

func TestAnswerText_KeepsLineBreaks(t *testing.T) {
	p := Prompt{Options: []PromptOption{{ID: "A", Label: "Approve"}}, Other: true, OtherLabel: "Notes"}
	other := "0:07 too slow\n0:12 good"
	if got := AnswerText(p, []string{"A"}, &other); got != "A - Approve, Notes - 0:07 too slow\n0:12 good" {
		t.Fatalf("text = %q", got)
	}
}

func TestPromptA2UI_OtherFieldLabel(t *testing.T) {
	label := func(p Prompt) string {
		b, _ := json.Marshal(PromptA2UI(p))
		var msgs []struct {
			UpdateComponents *struct {
				Components []map[string]any `json:"components"`
			} `json:"updateComponents"`
		}
		if err := json.Unmarshal(b, &msgs); err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if m.UpdateComponents == nil {
				continue
			}
			for _, c := range m.UpdateComponents.Components {
				if c["id"] == "other" {
					s, _ := c["label"].(string)
					return s
				}
			}
		}
		return ""
	}
	p := Prompt{Question: "q", Options: []PromptOption{{ID: "A", Label: "Approve"}}, Other: true}
	if got := label(p); got != "Other" {
		t.Fatalf("default label %q", got)
	}
	p.OtherLabel = "Notes"
	if got := label(p); got != "Notes" {
		t.Fatalf("label %q", got)
	}
}

func TestPrompt_JSONKeys(t *testing.T) {
	b, _ := json.Marshal(Prompt{Question: "q", Media: "m", OtherLabel: "Notes", Options: []PromptOption{{ID: "A", Label: "x", Media: "v"}}})
	s := string(b)
	for _, k := range []string{`"media":"m"`, `"other_label":"Notes"`, `"media":"v"`} {
		if !strings.Contains(s, k) {
			t.Errorf("missing %s in %s", k, s)
		}
	}
	b, _ = json.Marshal(Prompt{Question: "q", Options: []PromptOption{{ID: "A", Label: "x"}}})
	if strings.Contains(string(b), "media") || strings.Contains(string(b), "other_label") {
		t.Errorf("empty fields must be omitted: %s", b)
	}
}
