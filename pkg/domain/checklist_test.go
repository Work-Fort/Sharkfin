// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizePromptChecklist(t *testing.T) {
	p, err := NormalizePrompt(Prompt{Kind: PromptKindChecklist, Question: "Steps", Options: []PromptOption{{Label: "Only"}}}, nil)
	if err != nil {
		t.Fatalf("one item: %v", err)
	}
	if p.Mode != PromptModeChecklist || p.Options[0].ID != "A" || !p.IsChecklist() {
		t.Fatalf("normalized = %+v", p)
	}
	if _, err := NormalizePrompt(Prompt{Kind: PromptKindChecklist, Mode: PromptModeMulti, Question: "q", Options: []PromptOption{{Label: "x"}}}, nil); err == nil {
		t.Fatal("checklist with mode multi accepted")
	}
	if _, err := NormalizePrompt(Prompt{Kind: PromptKindChecklist, Question: "q"}, nil); err == nil || !strings.Contains(err.Error(), "checklist items") {
		t.Fatalf("no items: %v", err)
	}
	if _, err := NormalizePrompt(Prompt{Kind: "poll", Question: "q", Options: []PromptOption{{Label: "x"}, {Label: "y"}}}, nil); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestChecklistTexts(t *testing.T) {
	p := Prompt{Kind: PromptKindChecklist, Mode: PromptModeChecklist, Question: "Steps", For: []string{"kazw"},
		Options: []PromptOption{{ID: "A", Label: "Tag"}, {ID: "B", Label: "Deploy"}}}
	if got, want := PromptBody(p), "@kazw Steps\n- [ ] A: Tag\n- [ ] B: Deploy"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if got := ChecklistTickBody("@asker", "rel", 3, p.Options[1], false, 0, 2); got != "@asker Unchecked [0/2] on #rel#3: B - Deploy" {
		t.Errorf("untick = %q", got)
	}
	if got := ChecklistCompleteBody("@asker", "rel", 3, p); got != "@asker Completed checklist #rel#3 (2/2): A - Tag, B - Deploy" {
		t.Errorf("complete = %q", got)
	}
	state := []ChecklistItemState{{ItemID: "B", Checked: true, CheckedAt: time.Now()}, {ItemID: "A"}, {ItemID: "Z", Checked: true}}
	if ChecklistDone(p, state) != 1 {
		t.Errorf("done = %d", ChecklistDone(p, state))
	}
	if ids := ChecklistCheckedIDs(p, state); len(ids) != 1 || ids[0] != "B" {
		t.Errorf("checked = %v", ids)
	}
	a2ui := PromptA2UI(p)
	if len(a2ui) != 2 {
		t.Fatalf("a2ui = %v", a2ui)
	}
	if _, err := ValidateChecklistNote(p, nil, nil); err == nil {
		t.Error("note without other accepted")
	}
}
