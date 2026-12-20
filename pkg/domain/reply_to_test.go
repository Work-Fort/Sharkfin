// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeReplyTo(t *testing.T) {
	got, err := NormalizeReplyTo([]string{" @flow ", "kazw", "FLOW", "@sharkfin-lead"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"flow", "kazw", "sharkfin-lead"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got, err := NormalizeReplyTo(nil); err != nil || got != nil {
		t.Fatalf("nil: got %v, %v", got, err)
	}
	for _, bad := range [][]string{{""}, {"@"}, {"a b"}, {"a\nb"}, {"a\x00"}, {"a.b"}, {"@@a"}} {
		if _, err := NormalizeReplyTo(bad); !errors.Is(err, ErrInvalidReplyTo) {
			t.Errorf("%q: err = %v, want ErrInvalidReplyTo", bad, err)
		}
	}
	many := make([]string, MaxReplyTo+1)
	for i := range many {
		many[i] = fmt.Sprintf("u%d", i)
	}
	if _, err := NormalizeReplyTo(many); !errors.Is(err, ErrInvalidReplyTo) {
		t.Fatalf("11 targets: err = %v", err)
	}
	if _, err := NormalizeReplyTo(many[:MaxReplyTo]); err != nil {
		t.Fatalf("10 targets: %v", err)
	}
}

func TestMergeReplyToMetadata(t *testing.T) {
	if got, err := MergeReplyToMetadata(`{"x":1}`, nil); err != nil || got != `{"x":1}` {
		t.Fatalf("empty reply_to: %q, %v", got, err)
	}
	got, err := MergeReplyToMetadata("", []string{"a"})
	if err != nil || got != `{"reply_to":["a"]}` {
		t.Fatalf("empty metadata: %q, %v", got, err)
	}
	got, err = MergeReplyToMetadata(`{"a2ui":[1],"sender":"s","reply_to":["old"],"custom":{"k":true}}`, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(got), &obj); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(obj["reply_to"], []any{"a", "b"}) || obj["sender"] != "s" || obj["custom"] == nil || obj["a2ui"] == nil {
		t.Fatalf("merge clobbered keys: %s", got)
	}
	if _, err := MergeReplyToMetadata(`[1]`, []string{"a"}); err == nil {
		t.Fatal("non-object metadata accepted")
	}
}

func TestParseReplyTo(t *testing.T) {
	if got := ParseReplyTo(`{"reply_to":["@flow"," kazw","bad target","flow"]}`); !reflect.DeepEqual(got, []string{"flow", "kazw"}) {
		t.Fatalf("got %v", got)
	}
	for _, m := range []string{"", "not json", `{}`, `{"reply_to":"flow"}`, `{"reply_to":[]}`, `{"reply_to":[1]}`} {
		if got := ParseReplyTo(m); got != nil {
			t.Errorf("%q: got %v, want nil", m, got)
		}
	}
}

func TestFormatReplyMentionPrefix(t *testing.T) {
	if got := FormatReplyMentionPrefix("asker", nil); got != "@asker" {
		t.Fatal(got)
	}
	if got := FormatReplyMentionPrefix("asker", []string{"flow", "kazw"}); got != "@flow @kazw" {
		t.Fatal(got)
	}
}

func TestApplyReplyTo(t *testing.T) {
	// Explicit field overrides metadata.reply_to.
	m := `{"reply_to":["old"],"k":1}`
	got, err := ApplyReplyTo(&m, []string{"@new"})
	if err != nil || ParseReplyTo(*got)[0] != "new" {
		t.Fatalf("override: %v, %v", got, err)
	}
	// metadata.reply_to alone is validated and normalized.
	m = `{"reply_to":["@a","A"]}`
	if got, err = ApplyReplyTo(&m, nil); err != nil || *got != `{"reply_to":["a"]}` {
		t.Fatalf("normalize: %v, %v", got, err)
	}
	m = `{"reply_to":["a b"]}`
	if _, err = ApplyReplyTo(&m, nil); !errors.Is(err, ErrInvalidReplyTo) {
		t.Fatalf("invalid metadata.reply_to: %v", err)
	}
	m = `{"reply_to":"a"}`
	if _, err = ApplyReplyTo(&m, nil); !errors.Is(err, ErrInvalidReplyTo) {
		t.Fatalf("non-array metadata.reply_to: %v", err)
	}
	if _, err = ApplyReplyTo(nil, []string{"bad target"}); !errors.Is(err, ErrInvalidReplyTo) {
		t.Fatalf("invalid field: %v", err)
	}
	// Nothing to do: metadata unchanged.
	m = `{"k":1}`
	if got, err = ApplyReplyTo(&m, nil); err != nil || got != &m {
		t.Fatalf("passthrough: %v, %v", got, err)
	}
	if got, err = ApplyReplyTo(nil, nil); err != nil || got != nil {
		t.Fatalf("nil: %v, %v", got, err)
	}
}

type fakeHandles struct {
	h   []string
	err error
}

func (f fakeHandles) ListHeldHandles(string) ([]string, error) { return f.h, f.err }

func TestApplyReplyToForSender(t *testing.T) {
	agent := &Identity{ID: "a", Type: "agent"}
	ch := &Channel{Name: "sharkfin", Type: "channel"}
	meta := `{"x":1}`
	reply := func(m *string) []string { return ParseReplyToPtr(m) }
	for name, tc := range map[string]struct {
		store  fakeHandles
		meta   *string
		replyT []string
		sender *Identity
		ch     *Channel
		want   []string
	}{
		"holder":        {store: fakeHandles{h: []string{"sharkfin"}}, sender: agent, ch: ch, want: []string{"sharkfin"}},
		"explicit wins": {store: fakeHandles{h: []string{"sharkfin"}}, replyT: []string{"bob"}, sender: agent, ch: ch, want: []string{"bob"}},
		"metadata wins": {store: fakeHandles{h: []string{"sharkfin"}}, meta: strp(`{"reply_to":["me"]}`), sender: agent, ch: ch, want: []string{"me"}},
		"person":        {store: fakeHandles{h: []string{"sharkfin"}}, sender: &Identity{Type: "user"}, ch: ch},
		"service":       {store: fakeHandles{h: []string{"sharkfin"}}, sender: &Identity{Type: "service"}, ch: ch},
		"none held":     {sender: agent, ch: ch},
		"channel match": {store: fakeHandles{h: []string{"alpha", "Sharkfin"}}, sender: agent, ch: ch, want: []string{"Sharkfin"}},
		"first by name": {store: fakeHandles{h: []string{"zed", "Beta", "gamma"}}, sender: agent, ch: ch, want: []string{"Beta"}},
		"dm":            {store: fakeHandles{h: []string{"sharkfin"}}, sender: agent, ch: &Channel{Name: "dm-x", Type: "dm"}},
		"metadata kept": {store: fakeHandles{h: []string{"sharkfin"}}, meta: &meta, sender: agent, ch: ch, want: []string{"sharkfin"}},
		"lookup fails":  {store: fakeHandles{err: errors.New("boom")}, meta: &meta, sender: agent, ch: ch},
	} {
		t.Run(name, func(t *testing.T) {
			var logged error
			got, err := ApplyReplyToForSender(tc.store, tc.meta, tc.replyT, tc.sender, tc.ch, func(e error) { logged = e })
			if err != nil {
				t.Fatal(err)
			}
			if r := reply(got); strings.Join(r, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("reply_to = %v, want %v", r, tc.want)
			}
			if name == "lookup fails" && logged == nil {
				t.Fatal("lookup error not reported")
			}
			if tc.meta == &meta && (got == nil || !strings.Contains(*got, `"x":1`)) {
				t.Fatalf("metadata lost: %v", got)
			}
		})
	}
}

func strp(s string) *string { return &s }
