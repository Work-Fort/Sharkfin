// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

type supportRow struct{ name, kind, status, notes string }

// readSupportTable reads the table of docs/a2ui-support.md: | `name` | kind | status | notes |.
func readSupportTable(t *testing.T) map[string]supportRow {
	t.Helper()
	b, err := os.ReadFile("../../docs/a2ui-support.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]supportRow{}
	re := regexp.MustCompile("^\\| `([^`]+)` \\| ([^|]+) \\| (supported|limited|refused) \\| (.+) \\|$")
	for _, line := range strings.Split(string(b), "\n") {
		m := re.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		key := strings.TrimSpace(m[2]) + ":" + m[1]
		if _, dup := rows[key]; dup {
			t.Errorf("docs/a2ui-support.md lists %s twice", key)
		}
		rows[key] = supportRow{name: m[1], kind: strings.TrimSpace(m[2]), status: m[3], notes: m[4]}
	}
	return rows
}

// TestSupportTableMatchesTheCode fails when docs/a2ui-support.md and the code
// disagree: a missing or stale row, or a status the code doesn't show.
func TestSupportTableMatchesTheCode(t *testing.T) {
	rows := readSupportTable(t)
	want := map[string]bool{}
	for _, c := range ComponentNames() {
		want["component:"+c] = true
	}
	for _, f := range FunctionNames() {
		want["function:"+f] = true
	}
	for _, m := range []string{"createSurface", "updateComponents", "updateDataModel", "deleteSurface", "callRendererFunction", "callAgentFunction", "agentFunctionResponse"} {
		want["agent to renderer:"+m] = true
	}
	for _, m := range []string{"action", "error", "rendererFunctionResponse", "callAgentFunction"} {
		want["renderer to agent:"+m] = true
	}
	for k := range want {
		if _, ok := rows[k]; !ok {
			t.Errorf("docs/a2ui-support.md has no row for %s", k)
		}
	}
	for k := range rows {
		if !want[k] {
			t.Errorf("docs/a2ui-support.md has a row for %s, which the code doesn't know", k)
		}
	}

	// Messages: what the table says is what the code does.
	cat := `"catalogId":"` + BasicCatalogID + `"`
	create := `{"version":"1.0","createSurface":{"surfaceId":"s","` + strings.TrimPrefix(cat, `"`) + `,"components":[{"id":"root","component":"Text","text":"hi"}]}}`
	upd := `{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"root","component":"Text","text":"ho"}]}}`
	data := `{"version":"1.0","updateDataModel":{"surfaceId":"s","value":{"a":1}}}`
	call := `{"version":"1.0","callRendererFunction":{"functionCallId":"c","callFunction":{"@call":"openUrl","catalogId":"` + BasicCatalogID + `","args":{"url":"https://example.com"}}}}`
	agentCall := `{"version":"1.0","callAgentFunction":{"surfaceId":"s","functionCallId":"c","callFunction":{"@call":"f"}}}`
	agentResp := `{"version":"1.0","agentFunctionResponse":{"functionCallId":"c","value":1}}`
	raw := func(s ...string) []json.RawMessage {
		var out []json.RawMessage
		for _, m := range s {
			out = append(out, json.RawMessage(m))
		}
		return out
	}
	accepted := func(msgs ...string) bool {
		_, errs := Validate(raw(msgs...), Options{})
		return len(errs) == 0
	}
	status := func(k string) string { return rows[k].status }
	check := func(k string, got bool) {
		t.Helper()
		if (status(k) != "refused") != got {
			t.Errorf("docs/a2ui-support.md says %s is %s, but the code accepts it: %v", k, status(k), got)
		}
	}
	check("agent to renderer:createSurface", accepted(create))
	check("agent to renderer:updateComponents", accepted(create, upd))
	check("agent to renderer:updateDataModel", accepted(create, data))
	check("agent to renderer:callAgentFunction", accepted(agentCall))
	if accepted(create, agentResp) {
		t.Error("agentFunctionResponse must be refused in a card")
	}
	_, _, respErr := ParseAgentResponse([]byte(agentResp))
	check("agent to renderer:agentFunctionResponse", respErr == nil)
	inCard := `{"@call":"f","catalogId":"https://agents.example.com/c.json"}`
	card, errs := Validate(raw(strings.Replace(create, `"text":"hi"`, `"text":`+inCard, 1)), Options{})
	if len(errs) > 0 {
		t.Fatalf("a call of an agent function must be accepted in a card: %v", errs)
	}
	parsed, err := ParseAgentCall([]byte(strings.Replace(agentCall, `{"@call":"f"}`, inCard, 1)))
	check("renderer to agent:callAgentFunction", err == nil && parsed.In(string(mustMarshal(card))))
	ans, _ := AnswerRendererCall(raw(call), "s")
	check("agent to renderer:callRendererFunction", ans != nil)
	if status("agent to renderer:callRendererFunction") != "limited" || !strings.Contains(rows["agent to renderer:callRendererFunction"].notes, CodeInvalidFunctionCall) {
		t.Error("callRendererFunction must be limited, naming INVALID_FUNCTION_CALL")
	}
	if status("agent to renderer:deleteSurface") != "limited" || !strings.Contains(rows["agent to renderer:deleteSurface"].notes, "card update") {
		t.Error("deleteSurface must be limited to card update")
	}
	if status("renderer to agent:callAgentFunction") != "limited" || status("agent to renderer:agentFunctionResponse") != "limited" {
		t.Error("agent functions are limited")
	}
	if status("renderer to agent:action") != "supported" || status("renderer to agent:error") != "limited" {
		t.Error("action is supported; error is limited (a report holds no text)")
	}

	// Properties refused on purpose are named in the notes of their component.
	var names []string
	for p := range RefusedProperties() {
		names = append(names, p)
		found := false
		for _, r := range rows {
			if r.kind == "component" && strings.Contains(r.notes, p) && r.status == "limited" {
				found = true
			}
		}
		if !found {
			t.Errorf("the refused property %s is in no limited component row", p)
		}
	}
	sort.Strings(names)
	// A component or function is never listed as refused: if one is, the code must show it.
	for k, r := range rows {
		if (r.kind == "component" || r.kind == "function") && r.status == "refused" {
			t.Errorf("%s is refused in the table, but the catalog accepts it", k)
		}
	}
	if status("function:openUrl") != "limited" || !strings.Contains(rows["function:openUrl"].notes, "button") {
		t.Error("openUrl is limited to a button's action")
	}
	if _, errs := Validate(raw(strings.Replace(create, `"text":"hi"`, `"text":{"@call":"openUrl","args":{"url":"https://example.com"}}`, 1)), Options{}); len(errs) == 0 {
		t.Error("openUrl as a value must be refused, as the table says")
	}
}

func TestSupportTableLinksTheConformancePage(t *testing.T) {
	b, err := os.ReadFile("../../docs/a2ui-support.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://voidable.dev/guides/a2ui-conformance/", "A2UI 1.0 with the basic catalog and agent functions; custom catalogs are not supported"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("docs/a2ui-support.md must contain %q", want)
		}
	}
	if strings.Contains(strings.ToLower(string(b)), "fully compliant") && !strings.Contains(strings.ToLower(string(b)), `not "fully compliant"`) {
		t.Error(`the table must not claim "fully compliant"`)
	}
}
