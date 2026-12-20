// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

func card(components string, extra ...string) []json.RawMessage {
	e := ""
	if len(extra) > 0 {
		e = "," + extra[0]
	}
	return []json.RawMessage{json.RawMessage(fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"main","components":[%s]%s}}`, components, e))}
}

var attOpts = Options{Attachments: map[string]string{"a.png": "att_1", "b.mp4": "att_2", "c.mp3": "att_3", "dup.png": ""}}

// one valid card per basic component.
var perComponent = map[string]string{
	"Text":          `{"id":"root","component":"Text","text":"hi **there**"}`,
	"Image":         `{"id":"root","component":"Image","url":"attachment:a.png"}`,
	"Icon":          `{"id":"root","component":"Icon","name":"home"}`,
	"Video":         `{"id":"root","component":"Video","url":"attachment:b.mp4"}`,
	"AudioPlayer":   `{"id":"root","component":"AudioPlayer","url":"attachment:c.mp3"}`,
	"Row":           `{"id":"root","component":"Row","children":["t"]},{"id":"t","component":"Text","text":"x"}`,
	"Column":        `{"id":"root","component":"Column","children":["t"]},{"id":"t","component":"Text","text":"x"}`,
	"List":          `{"id":"root","component":"List","children":["t"]},{"id":"t","component":"Text","text":"x"}`,
	"Card":          `{"id":"root","component":"Card","child":"t"},{"id":"t","component":"Text","text":"x"}`,
	"Tabs":          `{"id":"root","component":"Tabs","tabs":[{"title":"One","child":"t"}]},{"id":"t","component":"Text","text":"x"}`,
	"Modal":         `{"id":"root","component":"Modal","trigger":"t","content":"c"},{"id":"t","component":"Text","text":"open"},{"id":"c","component":"Text","text":"body"}`,
	"Divider":       `{"id":"root","component":"Divider"}`,
	"Button":        `{"id":"root","component":"Button","child":"t","action":{"event":{"name":"go"}}},{"id":"t","component":"Text","text":"Go"}`,
	"TextField":     `{"id":"root","component":"TextField","label":"Name","value":""}`,
	"CheckBox":      `{"id":"root","component":"CheckBox","label":"Ok","value":true}`,
	"ChoicePicker":  `{"id":"root","component":"ChoicePicker","label":"Pick","options":[{"label":"A","value":"a"}],"value":[]}`,
	"Slider":        `{"id":"root","component":"Slider","label":"N","min":0,"max":10,"value":3}`,
	"DateTimeInput": `{"id":"root","component":"DateTimeInput","value":"2026-12-20"}`,
}

func TestEveryBasicComponentHasACard(t *testing.T) {
	names := ComponentNames()
	for _, n := range names {
		if _, ok := perComponent[n]; !ok {
			t.Errorf("no card for %s", n)
		}
	}
	for n, c := range perComponent {
		t.Run(n, func(t *testing.T) {
			got, errs := Validate(card(c), attOpts)
			if len(errs) > 0 {
				t.Fatalf("refused: %v", errs)
			}
			if got.SurfaceID != "main" || len(got.Messages) != 1 {
				t.Fatalf("card = %+v", got)
			}
		})
	}
}

func TestButtonWithEventAction(t *testing.T) {
	_, errs := Validate(card(`{"id":"root","component":"Button","child":"t","action":{"event":{"name":"go","context":{"a":1}}}},{"id":"t","component":"Text","text":"Go"}`), attOpts)
	if len(errs) > 0 {
		t.Fatalf("event action refused: %v", errs)
	}
}

func mustRefuse(t *testing.T, errs Errors, contains, path string) {
	t.Helper()
	if len(errs) == 0 {
		t.Fatalf("card accepted, want refusal containing %q", contains)
	}
	for _, e := range errs {
		if strings.Contains(e.Message, contains) && (path == "" || e.Path == path) {
			if e.Code != CodeValidationFailed || e.SurfaceID != "main" && e.SurfaceID != "" {
				t.Errorf("bad error shape: %+v", e)
			}
			return
		}
	}
	t.Fatalf("no error containing %q at %q in %v", contains, path, errs)
}

func TestRefusals(t *testing.T) {
	text := `{"id":"root","component":"Text","text":"x"}`
	cases := []struct {
		name     string
		msgs     []json.RawMessage
		contains string
		path     string
	}{
		{"v0.9", []json.RawMessage{json.RawMessage(`{"version":"v0.9","createSurface":{"surfaceId":"main","catalogId":"x"}}`)}, "only A2UI v1.0", "/0/version"},
		{"missing version", []json.RawMessage{json.RawMessage(`{"createSurface":{"surfaceId":"main"}}`)}, "missing version", "/0/version"},
		{"two surfaces", append(card(text), card(text)...), "more than one createSurface", ""},
		{"updateDataModel", []json.RawMessage{json.RawMessage(`{"version":"1.0","updateDataModel":{"surfaceId":"main","value":1}}`)}, "comes before createSurface", ""},
		{"deleteSurface", []json.RawMessage{json.RawMessage(`{"version":"1.0","deleteSurface":{"surfaceId":"main"}}`)}, "deleteSurface is refused", ""},
		{"function call message", []json.RawMessage{json.RawMessage(`{"version":"1.0","callRendererFunction":{"surfaceId":"main"}}`)}, "", ""},
		{"inline catalog id", []json.RawMessage{json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://evil.example/c.json","components":[` + text + `]}}`)}, "only the basic v1.0 catalog", "/0/createSurface/catalogId"},
		{"empty components", []json.RawMessage{json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"main"}}`)}, "needs its components", ""},
		{"openUrl javascript", card(`{"id":"root","component":"Text","text":{"@call":"openUrl","args":{"url":"javascript:alert(1)"}}}`), "only as a button's action", ""},
		{"openUrl data", card(`{"id":"root","component":"Text","text":{"@call":"openUrl","args":{"url":"data:text/html,x"}}}`), "only as a button's action", ""},
		{"openUrl relative", card(`{"id":"root","component":"Text","text":{"@call":"openUrl","args":{"url":"/x"}}}`), "only as a button's action", ""},
		{"openUrl https on a text", card(`{"id":"root","component":"Text","text":{"@call":"openUrl","args":{"url":"https://example.com"}}}`), "only as a button's action", "/0/createSurface/components/0/text"},
		{"button openUrl file", card(btn("file:///etc/passwd")), "only https and http", "/0/createSurface/components/0/action/functionCall/args/url"},
		{"button other function", card(`{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"formatString","args":{"value":"x"}}}},{"id":"t","component":"Text","text":"Go"}`), "may only call openUrl", ""},
		{"password field", card(`{"id":"root","component":"TextField","label":"p","value":"","variant":"obscured"}`), "password", "/0/createSurface/components/0/variant"},
		{"remote image", card(`{"id":"root","component":"Image","url":"https://tracker.example/a.png"}`), "remote media is refused", "/0/createSurface/components/0/url"},
		{"remote video poster", card(`{"id":"root","component":"Video","url":"attachment:b.mp4","posterUrl":"https://x.example/p.png"}`), "remote media is refused", ""},
		{"video poster from an attachment", card(`{"id":"root","component":"Video","url":"attachment:b.mp4","posterUrl":"attachment:a.png"}`), "posterUrl is refused", "/0/createSurface/components/0/posterUrl"},
		{"bound image url", card(`{"id":"root","component":"Image","url":{"@path":"/u"}}`, `"dataModel":{"u":"https://x.example/a.png"}`), "literal string", ""},
		{"computed image url", card(`{"id":"root","component":"Image","url":{"@call":"formatString","args":{"value":"https://x.example/${/u}"}}}`), "literal string", ""},
		{"unknown attachment", card(`{"id":"root","component":"Image","url":"attachment:nope.png"}`), "not an attachment of this message", ""},
		{"duplicate attachment name", card(`{"id":"root","component":"Image","url":"attachment:dup.png"}`), "two attachments", ""},
		{"no root", card(`{"id":"r","component":"Text","text":"x"}`), `"root"`, ""},
		{"dangling child", card(`{"id":"root","component":"Card","child":"gone"}`), "not defined", ""},
		{"cycle", card(`{"id":"root","component":"Card","child":"a"},{"id":"a","component":"Card","child":"root"}`), "cycle", ""},
		{"orphan", card(text + `,{"id":"o","component":"Text","text":"x"}`), "not reachable", ""},
		{"unknown component", card(`{"id":"root","component":"Chart"}`), "unknown component", ""},
		{"bad property type", card(`{"id":"root","component":"Text","text":5}`), "", "/0/createSurface/components/0/text"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errs := Validate(c.msgs, attOpts)
			mustRefuse(t, errs, c.contains, c.path)
		})
	}
}

func TestLimits(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"id":"root","component":"Column","children":[`)
	for i := 0; i < MaxComponents; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `"t%d"`, i)
	}
	sb.WriteString(`]}`)
	for i := 0; i < MaxComponents; i++ {
		fmt.Fprintf(&sb, `,{"id":"t%d","component":"Text","text":"x"}`, i)
	}
	_, errs := Validate(card(sb.String()), attOpts)
	mustRefuse(t, errs, "the limit is 1000", "")

	// A chain of cards deeper than MaxDepth.
	sb.Reset()
	for i := 0; i <= MaxDepth+1; i++ {
		id := fmt.Sprintf("c%d", i)
		if i == 0 {
			id = "root"
		}
		if i > 0 {
			sb.WriteString(",")
		}
		if i == MaxDepth+1 {
			fmt.Fprintf(&sb, `{"id":"%s","component":"Text","text":"x"}`, id)
		} else {
			fmt.Fprintf(&sb, `{"id":"%s","component":"Card","child":"c%d"}`, id, i+1)
		}
	}
	_, errs = Validate(card(sb.String()), attOpts)
	mustRefuse(t, errs, "levels deep", "")

	// At the limit is fine.
	sb.Reset()
	for i := 0; i < MaxDepth; i++ {
		id := fmt.Sprintf("c%d", i)
		if i == 0 {
			id = "root"
		}
		if i > 0 {
			sb.WriteString(",")
		}
		if i == MaxDepth-1 {
			fmt.Fprintf(&sb, `{"id":"%s","component":"Text","text":"x"}`, id)
		} else {
			fmt.Fprintf(&sb, `{"id":"%s","component":"Card","child":"c%d"}`, id, i+1)
		}
	}
	if _, errs = Validate(card(sb.String()), attOpts); len(errs) > 0 {
		t.Fatalf("depth %d refused: %v", MaxDepth, errs)
	}
}

func TestAttachmentNamesBecomeIDs(t *testing.T) {
	got, errs := Validate(card(`{"id":"root","component":"Image","url":"attachment:a.png"}`), attOpts)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if s := string(got.Messages[0]); !strings.Contains(s, `"attachment:att_1"`) || strings.Contains(s, "a.png") {
		t.Fatalf("stored = %s", s)
	}
}

func TestParseMessages(t *testing.T) {
	msg := `{"version":"1.0","createSurface":{"surfaceId":"main"}}`
	for name, in := range map[string]string{"array": "[" + msg + "]", "lines": msg + "\n" + msg + "\n"} {
		got, err := ParseMessages([]byte(in))
		if err != nil || len(got) == 0 {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	if _, err := ParseMessages([]byte("  ")); err == nil {
		t.Error("empty accepted")
	}
	if _, err := ParseMessages([]byte("{nope")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestSurfaceIDsAreScopedToTheMessage(t *testing.T) {
	a, e1 := Validate(card(`{"id":"root","component":"Text","text":"A"}`), attOpts)
	b, e2 := Validate(card(`{"id":"root","component":"Text","text":"B"}`), attOpts)
	if len(e1)+len(e2) > 0 || a.SurfaceID != b.SurfaceID {
		t.Fatalf("%v %v", e1, e2)
	}
}

// A component first reached by a short path and again by a long one counts at
// the longest.
func TestDepthUsesLongestPathToSharedComponent(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"id":"root","component":"Column","children":["s","c0"]},{"id":"s","component":"Card","child":"t"},{"id":"t","component":"Text","text":"x"}`)
	const chain = 30
	for i := 0; i < chain; i++ {
		next := fmt.Sprintf("c%d", i+1)
		if i == chain-1 {
			next = "s"
		}
		fmt.Fprintf(&sb, `,{"id":"c%d","component":"Card","child":"%s"}`, i, next)
	}
	_, errs := Validate(card(sb.String()), attOpts)
	mustRefuse(t, errs, "levels deep", "")
}

// A component used twice is drawn twice, with its children; the count must
// not take exponential time.
func TestDrawnComponentsCountSharedUses(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"id":"root","component":"Row","children":["a0","a0"]}`)
	const levels = 30
	for i := 0; i < levels; i++ {
		if i == levels-1 {
			fmt.Fprintf(&sb, `,{"id":"a%d","component":"Text","text":"x"}`, i)
		} else {
			fmt.Fprintf(&sb, `,{"id":"a%d","component":"Row","children":["a%d","a%d"]}`, i, i+1, i+1)
		}
	}
	start := time.Now()
	_, errs := Validate(card(sb.String()), attOpts)
	mustRefuse(t, errs, "drawn", "")
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
}

func btn(url string) string {
	return `{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"openUrl","args":{"url":` + strconv.Quote(url) + `}}}},{"id":"t","component":"Text","text":"Go"}`
}

func TestOpenURLAccepted(t *testing.T) {
	for _, u := range []string{"https://example.com/a?b=c", "http://example.com"} {
		if _, errs := Validate(card(btn(u)), attOpts); len(errs) > 0 {
			t.Errorf("%s refused: %v", u, errs)
		}
	}
	// An address that comes from the data model is accepted here: the web
	// app checks it when clicked.
	bound := `{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"openUrl","args":{"url":{"@path":"/u"}}}}},{"id":"t","component":"Text","text":"Go"}`
	if _, errs := Validate(card(bound, `"dataModel":{"u":"javascript:alert(1)"}`), attOpts); len(errs) > 0 {
		t.Errorf("bound address refused: %v", errs)
	}
}

func upd(kind, body string) json.RawMessage {
	return json.RawMessage(`{"version":"1.0","` + kind + `":{"surfaceId":"main",` + body + `}}`)
}

func create(components string) json.RawMessage {
	return json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"` + components + `}}`)
}

func TestSeveralMessages(t *testing.T) {
	msgs := []json.RawMessage{
		create(""),
		upd("updateComponents", `"components":[{"id":"root","component":"Column","children":["a"]},{"id":"a","component":"Text","text":"old"}]`),
		upd("updateComponents", `"components":[{"id":"a","component":"Text","text":{"@path":"/greeting"}}]`),
		upd("updateDataModel", `"value":{"greeting":"hi","n":[1]}`),
		upd("updateDataModel", `"path":"/n/-","value":2`),
		upd("updateDataModel", `"path":"/x/y","value":true`),
	}
	got, errs := Validate(msgs, attOpts)
	if len(errs) > 0 {
		t.Fatalf("refused: %v", errs)
	}
	if len(got.Messages) != 1 {
		t.Fatalf("stored %d messages, want 1", len(got.Messages))
	}
	s := string(got.Messages[0])
	for _, want := range []string{`"@path":"/greeting"`, `"n":[1,2]`, `"x":{"y":true}`} {
		if !strings.Contains(s, want) {
			t.Errorf("stored card lacks %s: %s", want, s)
		}
	}
	if strings.Contains(s, `"old"`) {
		t.Errorf("component was not replaced: %s", s)
	}
}

func TestSeveralMessagesRefused(t *testing.T) {
	root := `{"id":"root","component":"Text","text":"x"}`
	cases := []struct {
		name     string
		msgs     []json.RawMessage
		contains string
	}{
		{"still incomplete", []json.RawMessage{create(""), upd("updateComponents", `"components":[{"id":"root","component":"Card","child":"later"}]`)}, "not defined"},
		{"never gets components", []json.RawMessage{create("")}, "needs its components"},
		{"other surface", []json.RawMessage{create(`,"components":[` + root + `]`), json.RawMessage(`{"version":"1.0","updateComponents":{"surfaceId":"other","components":[{"id":"root","component":"Text","text":"x"}]}}`)}, "one surface"},
		{"duplicate id in one update", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateComponents", `"components":[{"id":"root","component":"Text","text":"A"},{"id":"root","component":"Text","text":"B"}]`)}, "duplicate component id"},
		{"update brings a remote image", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateComponents", `"components":[{"id":"root","component":"Image","url":"https://t.example/a.png"}]`)}, "remote media is refused"},
		{"update brings an orphan", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateComponents", `"components":[{"id":"o","component":"Text","text":"x"}]`)}, "not reachable"},
		{"update brings a javascript link", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateComponents", `"components":[`+strings.Replace(btn("javascript:x"), `"id":"t"`, `"id":"t"`, 1)+`]`)}, "only https and http"},
		{"update brings password field", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateComponents", `"components":[{"id":"root","component":"TextField","label":"p","value":"","variant":"obscured"}]`)}, "password"},
		{"deep data model", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateDataModel", `"value":`+strings.Repeat(`{"a":`, 40)+`1`+strings.Repeat(`}`, 40))}, "deeper"},
		{"bad data path", []json.RawMessage{create(`,"components":[` + root + `]`), upd("updateDataModel", `"path":"/a~2","value":1`)}, "path"},
		{"update first", []json.RawMessage{upd("updateComponents", `"components":[`+root+`]`), create("")}, "before createSurface"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errs := Validate(c.msgs, attOpts)
			mustRefuse(t, errs, c.contains, "")
		})
	}
}

func TestOpenURLOnlyAsButtonAction(t *testing.T) {
	where := map[string]string{
		"text value":       `{"id":"root","component":"Text","text":{"@call":"openUrl","args":{"url":"https://example.com"}}}`,
		"formatString":     `{"id":"root","component":"Text","text":{"@call":"formatString","args":{"value":{"@call":"openUrl","args":{"url":"https://example.com"}}}}}`,
		"textfield label":  `{"id":"root","component":"TextField","label":{"@call":"openUrl","args":{"url":"https://example.com"}},"value":""}`,
		"checks condition": `{"id":"root","component":"TextField","label":"x","value":"","@checks":[{"condition":{"@call":"openUrl","args":{"url":"https://example.com"}},"message":"m"}]}`,
		"nested url":       `{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"openUrl","args":{"url":{"@call":"openUrl","args":{"url":"https://example.com"}}}}}},{"id":"t","component":"Text","text":"Go"}`,
	}
	for name, c := range where {
		t.Run(name, func(t *testing.T) {
			_, errs := Validate(card(c), attOpts)
			mustRefuse(t, errs, "only as a button's action", "")
		})
	}
}

func TestUpdatedDataModelMustBeAnObject(t *testing.T) {
	root := `{"id":"root","component":"Text","text":"x"}`
	for _, v := range []string{`5`, `[1]`, `"s"`} {
		t.Run(v, func(t *testing.T) {
			_, errs := Validate([]json.RawMessage{create(`,"components":[` + root + `]`), upd("updateDataModel", `"value":`+v)}, attOpts)
			mustRefuse(t, errs, "", "")
		})
	}
}

func TestErrorsPointAtTheMessageTheComponentCameFrom(t *testing.T) {
	root := `{"id":"root","component":"Column","children":["a"]}`
	msgs := []json.RawMessage{
		create(`,"components":[` + root + `,{"id":"a","component":"Text","text":"x"}]`),
		upd("updateComponents", `"components":[{"id":"b","component":"Text","text":"y"},{"id":"a","component":"Image","url":"https://t.example/a.png"}]`),
	}
	_, errs := Validate(msgs, attOpts)
	mustRefuse(t, errs, "remote media is refused", "/1/updateComponents/components/1/url")

	// Whole-card problems say so.
	_, errs = Validate([]json.RawMessage{create(`,"components":[{"id":"r","component":"Text","text":"x"}]`), upd("updateComponents", `"components":[{"id":"q","component":"Text","text":"y"}]`)}, attOpts)
	mustRefuse(t, errs, "finished card", "")
}

func TestOpenURLInsideAFormatStringExpression(t *testing.T) {
	fs := func(v string) string { return `{"@call":"formatString","args":{"value":` + v + `}}` }
	refused := map[string]string{
		"text":    `{"id":"root","component":"Text","text":` + fs(`"Hi ${openUrl(url: 'https://example.com')}"`) + `}`,
		"label":   `{"id":"root","component":"TextField","label":` + fs(`"${openUrl(url: 'https://example.com')}"`) + `,"value":""}`,
		"spacing": `{"id":"root","component":"Text","text":` + fs(`"a ${ openUrl (url: 'https://example.com')}"`) + `}`,
		"nested":  `{"id":"root","component":"Text","text":` + fs(`"${ upper(value: openUrl(url: 'https://example.com')) }"`) + `}`,
		"button address": `{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"openUrl","args":{"url":` +
			fs(`"https://x.example/${openUrl(url: 'https://example.com')}"`) + `}}}},{"id":"t","component":"Text","text":"Go"}`,
	}
	for name, c := range refused {
		t.Run("refused "+name, func(t *testing.T) {
			_, errs := Validate(card(c), attOpts)
			mustRefuse(t, errs, "openUrl", "")
			for _, e := range errs {
				if e.Path == "" {
					t.Errorf("error without a path: %+v", e)
				}
			}
		})
	}
	ok := map[string]string{
		"escaped":      `{"id":"root","component":"Text","text":` + fs(`"Write \\${openUrl(url: 'x')} to call it"`) + `}`,
		"ordinary":     `{"id":"root","component":"Text","text":` + fs(`"Use openUrl(x) from a button, ${/name}"`) + `}`,
		"plain string": `{"id":"root","component":"Text","text":"openUrl is a function"}`,
	}
	for name, c := range ok {
		t.Run("accepted "+name, func(t *testing.T) {
			if _, errs := Validate(card(c), attOpts); len(errs) > 0 {
				t.Fatalf("refused: %v", errs)
			}
		})
	}
}

func TestUpdateOfStoredCardDropsUnreachable(t *testing.T) {
	stored := create(`,"components":[{"id":"root","component":"Column","children":["title","name","note"]},{"id":"title","component":"Text","text":"T"},{"id":"name","component":"TextField","label":"n","value":""},{"id":"note","component":"Text","text":"N"}]`)
	opts := Options{PruneStored: true}

	// remove one field: send the parent without it
	card, errs := Validate([]json.RawMessage{stored, upd("updateComponents", `"components":[{"id":"root","component":"Column","children":["title","note"]}]`)}, opts)
	if len(errs) > 0 {
		t.Fatalf("refused: %v", errs)
	}
	if s := string(card.Messages[0]); strings.Contains(s, `"name"`) {
		t.Errorf("name kept: %s", s)
	}

	// replace a form (nested) with one text: nested children go too
	card, errs = Validate([]json.RawMessage{stored, upd("updateComponents", `"components":[{"id":"root","component":"Text","text":"done"}]`)}, opts)
	if len(errs) > 0 {
		t.Fatalf("refused: %v", errs)
	}
	if s := string(card.Messages[0]); strings.Contains(s, `"title"`) || strings.Contains(s, `"note"`) {
		t.Errorf("children kept: %s", s)
	}

	// a component in this update that can't be reached is still refused
	_, errs = Validate([]json.RawMessage{stored, upd("updateComponents", `"components":[{"id":"root","component":"Column","children":["title"]},{"id":"x","component":"Text","text":"x"}]`)}, opts)
	mustRefuse(t, errs, "not reachable", "/1/updateComponents/components/1")

	// a send (no PruneStored) keeps the rule
	_, errs = Validate([]json.RawMessage{stored, upd("updateComponents", `"components":[{"id":"root","component":"Column","children":["title","note"]}]`)}, Options{})
	mustRefuse(t, errs, "not reachable", "")

	// the ID of a dropped component can be used again later
	card, errs = Validate([]json.RawMessage{stored, upd("updateComponents", `"components":[{"id":"root","component":"Column","children":["title","name"]},{"id":"name","component":"Text","text":"again"}]`)}, opts)
	if len(errs) > 0 {
		t.Fatalf("refused: %v", errs)
	}
}
