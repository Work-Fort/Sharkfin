// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const callOK = `{"version":"1.0","callRendererFunction":{"functionCallId":"c1","callFunction":{"@call":"openUrl","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","args":{"url":"https://example.com"}}}}`

func TestAnswerRendererCall(t *testing.T) {
	ans, errs := AnswerRendererCall([]json.RawMessage{json.RawMessage(callOK)}, "s1")
	if len(errs) > 0 || ans == nil {
		t.Fatalf("valid call: ans=%v errs=%v", ans, errs)
	}
	if err := ValidateRendererMessage(ans.Response); err != nil {
		t.Fatalf("answer breaks renderer_to_agent.json: %v\n%s", err, ans.Response)
	}
	var got struct {
		R struct {
			ID  string `json:"functionCallId"`
			Err struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"rendererFunctionResponse"`
	}
	if err := json.Unmarshal(ans.Response, &got); err != nil {
		t.Fatal(err)
	}
	if got.R.ID != "c1" || got.R.Err.Code != "INVALID_FUNCTION_CALL" || got.R.Err.Message == "" {
		t.Fatalf("answer = %s", ans.Response)
	}
}

func TestAnswerRendererCallEveryFunctionAndCatalogGetsTheSameCode(t *testing.T) {
	args := map[string]string{"openUrl": `{"url":"https://example.com"}`, "required": `{"value":"x"}`, "nope": `{}`}
	for _, call := range []string{"openUrl", "required", "nope"} {
		for _, cat := range []string{"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json", "https://example.com/other.json"} {
			m := `{"version":"1.0","callRendererFunction":{"functionCallId":"x","callFunction":{"@call":"` + call + `","catalogId":"` + cat + `","args":` + args[call] + `}}}`
			ans, errs := AnswerRendererCall([]json.RawMessage{json.RawMessage(m)}, "s1")
			if len(errs) > 0 || ans == nil || !strings.Contains(string(ans.Response), "INVALID_FUNCTION_CALL") {
				t.Errorf("%s %s: %v %v", call, cat, ans, errs)
			}
		}
	}
}

func TestAnswerRendererCallRefusals(t *testing.T) {
	for name, msgs := range map[string][]string{
		"no callFunction":     {`{"version":"1.0","callRendererFunction":{"functionCallId":"c1"}}`},
		"no catalogId":        {`{"version":"1.0","callRendererFunction":{"functionCallId":"c1","callFunction":{"@call":"openUrl"}}}`},
		"no id":               {`{"version":"1.0","callRendererFunction":{"callFunction":{"@call":"openUrl","catalogId":"x"}}}`},
		"two calls":           {callOK, callOK},
		"call with an update": {callOK, `{"version":"1.0","updateDataModel":{"surfaceId":"s1","value":{}}}`},
		"other surface":       {`{"version":"1.0","callRendererFunction":{"surfaceId":"zz","functionCallId":"c1","callFunction":{"@call":"openUrl","catalogId":"x"}}}`},
	} {
		var raw []json.RawMessage
		for _, m := range msgs {
			raw = append(raw, json.RawMessage(m))
		}
		ans, errs := AnswerRendererCall(raw, "s1")
		if ans != nil || len(errs) == 0 {
			t.Errorf("%s: accepted: %v", name, ans)
		}
	}
	if ans, errs := AnswerRendererCall([]json.RawMessage{json.RawMessage(`{"version":"1.0","updateDataModel":{"surfaceId":"s1","value":{}}}`)}, "s1"); ans != nil || errs != nil {
		t.Errorf("not a call: ans=%v errs=%v", ans, errs)
	}
}

func TestAgentFunctionsAreRefusedWithAdvice(t *testing.T) {
	for _, m := range []string{
		`{"version":"1.0","callAgentFunction":{"surfaceId":"s1","functionCallId":"a","callFunction":{"@call":"f"}}}`,
		`{"version":"1.0","agentFunctionResponse":{"functionCallId":"a","value":1}}`,
	} {
		_, errs := Validate([]json.RawMessage{json.RawMessage(m)}, Options{})
		if len(errs) == 0 || !strings.Contains(errs[0].Message, "card update") || !strings.Contains(errs[0].Message, "event") {
			t.Errorf("%s: %v", m, errs)
		}
	}
}

func TestCapabilities(t *testing.T) {
	b, _ := json.Marshal(Capabilities())
	if err := ValidateCapabilities(b); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	var c map[string]struct {
		IDs    []string `json:"supportedCatalogIds"`
		Inline []any    `json:"inlineCatalogs"`
	}
	_ = json.Unmarshal(b, &c)
	if c["1.0"].IDs[0] != "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json" || len(c["1.0"].IDs) != 1 || len(c["1.0"].Inline) != 0 {
		t.Fatalf("capabilities = %s", b)
	}
	if ValidateCapabilities([]byte(`{"supportedCatalogIds":[]}`)) == nil {
		t.Fatal("a flat object must break the schema")
	}
}

func TestErrorReportShape(t *testing.T) {
	for _, c := range []struct{ code, comp, path string }{
		{"VALIDATION_FAILED", "title", "/components/0/text"},
		{"UNALLOWED_PARENT", "", "/components/1"},
	} {
		b, err := ErrorMessage(c.code, "s1", c.path, c.comp)
		if err != nil {
			t.Fatalf("%v: %v", c, err)
		}
		if err := ValidateRendererMessage(b); err != nil {
			t.Errorf("%v: %v\n%s", c, err, b)
		}
	}
	if _, err := ErrorMessage("BOGUS", "s1", "", ""); err == nil {
		t.Error("a code outside the list was accepted")
	}
	if !ReportableCode("VALIDATION_FAILED") || ReportableCode("FUNCTION_FAILED") || ReportableCode("BOGUS") {
		t.Error("reportable codes")
	}
}

// Every code of the spec's list a renderer can report about a card is accepted,
// shaped as renderer_to_agent.json wants it; anything else, FUNCTION_FAILED too, is refused.
func TestErrorReportEverySpecCode(t *testing.T) {
	for _, code := range []string{"VALIDATION_FAILED", "UNALLOWED_PARENT", "UNALLOWED_CHILD", "INTEGRITY_ERROR", "CATALOG_NOT_FOUND", "CATALOG_ERROR",
		"EXPRESSION_ERROR", "EXECUTION_ERROR", "RECURSION_LIMIT_EXCEEDED", "DATA_ERROR", "INVALID_ACTION", "INVALID_RESERVED_KEY"} {
		if !ReportableCode(code) {
			t.Errorf("%s refused", code)
			continue
		}
		for _, path := range []string{"", "/components/0"} {
			b, err := ErrorMessage(code, "s1", path, "c1")
			if err != nil {
				t.Errorf("%s: %v", code, err)
				continue
			}
			if err := ValidateRendererMessage(b); err != nil {
				t.Errorf("%s: %v\n%s", code, err, b)
			}
			hasPath := strings.Contains(string(b), `"path"`)
			withPath := code == "VALIDATION_FAILED" || code == "UNALLOWED_PARENT" || code == "UNALLOWED_CHILD"
			if hasPath != withPath {
				t.Errorf("%s: path present = %v: %s", code, hasPath, b)
			}
		}
	}
	if _, err := ErrorMessage("FUNCTION_FAILED", "s1", "", ""); err == nil {
		t.Error("FUNCTION_FAILED accepted")
	}
}

// The official cases of the pinned commit (vendor/cases), run unchanged.
type specFile struct {
	Schema string `json:"schema"`
	Tests  []struct {
		Description string          `json:"description"`
		Valid       bool            `json:"valid"`
		Data        json.RawMessage `json:"data"`
	} `json:"tests"`
}

func TestOfficialMessageCases(t *testing.T) {
	files, _ := filepath.Glob("vendor/cases/*.json")
	if len(files) != 4 {
		t.Fatalf("expected the 4 vendored case files, got %v", files)
	}
	n := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var sf specFile
		if err := json.Unmarshal(b, &sf); err != nil {
			t.Fatal(err)
		}
		for _, c := range sf.Tests {
			n++
			var err error
			switch sf.Schema {
			case "renderer_to_agent.json":
				err = ValidateRendererMessage(c.Data)
			case "agent_to_renderer.json":
				err = ValidateAgentMessage(c.Data)
			default:
				t.Fatalf("%s: unknown schema %s", f, sf.Schema)
			}
			if c.Valid && err != nil {
				t.Errorf("%s: %s: wrongly refused: %v", f, c.Description, err)
			}
			if !c.Valid && err == nil {
				t.Errorf("%s: %s: wrongly accepted", f, c.Description)
			}
		}
	}
	t.Logf("%d official cases", n)
}
