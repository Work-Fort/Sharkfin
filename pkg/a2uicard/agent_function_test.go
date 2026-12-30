// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const agentCatalog = "https://agents.example.com/orders.json"

// The official cases of the message run against ParseAgentCall. It also needs a
// catalogId, which the schema leaves optional.
func TestAgentCallOfficialCases(t *testing.T) {
	b, err := os.ReadFile("vendor/cases/call_agent_function_message.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Tests []struct {
			Description string          `json:"description"`
			Valid       bool            `json:"valid"`
			Data        json.RawMessage `json:"data"`
		} `json:"tests"`
	}
	if err := json.Unmarshal(b, &file); err != nil || len(file.Tests) != 8 {
		t.Fatalf("%d cases, %v", len(file.Tests), err)
	}
	for _, c := range file.Tests {
		_, err := ParseAgentCall(c.Data)
		if c.Valid && !strings.Contains(string(c.Data), "catalogId") {
			if err == nil || !strings.Contains(err.Error(), "catalogId") {
				t.Errorf("%s: err = %v, want one about catalogId", c.Description, err)
			}
			continue
		}
		if (err == nil) != c.Valid {
			t.Errorf("%s: err = %v, valid %v", c.Description, err, c.Valid)
		}
	}
}

func cardWith(text string) []json.RawMessage {
	return []json.RawMessage{json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"s","dataModel":{"d":{"@@call":"inData"}},"components":[{"id":"root","component":"Text","text":` + text + `}]}}`)}
}

func TestAgentFunctionsInACard(t *testing.T) {
	call := func(name, catalog string) string { return `{"@call":"` + name + `","catalogId":"` + catalog + `"}` }
	for text, ok := range map[string]bool{
		call("lookup", agentCatalog): true,
		`{"@call":"formatString","args":{"value":` + call("lookup", agentCatalog) + `}}`: true,
		`{"@call":"lookup"}`:           false, // a typo of a basic function
		call("lookup", ""):             false,
		call("lookup", BasicCatalogID): false,
		// Another catalog of the specification holds functions of a renderer.
		call("lookup", "https://a2ui.org/catalogs/v10/allowed_callers"): false,
		call("@lookup", agentCatalog):                                   false,
		// A basic function keeps its rules, whatever catalog is named.
		`{"@call":"openUrl","catalogId":"` + agentCatalog + `","args":{"url":"https://example.com"}}`: false,
	} {
		if _, errs := Validate(cardWith(text), Options{}); (len(errs) == 0) != ok {
			t.Errorf("%s: errs = %v, want accepted %v", text, errs, ok)
		}
	}
	button := func(fn string) []json.RawMessage {
		return []json.RawMessage{json.RawMessage(`{"version":"1.0","createSurface":{"surfaceId":"s","components":[{"id":"root","component":"Button","child":"t","action":{"functionCall":` + fn + `}},{"id":"t","component":"Text","text":"Go"}]}}`)}
	}
	if _, errs := Validate(button(call("lookup", agentCatalog)), Options{}); len(errs) > 0 {
		t.Errorf("a button may call an agent function: %v", errs)
	}
	if _, errs := Validate(button(`{"@call":"formatDate","catalogId":"`+agentCatalog+`","args":{"value":"x","format":"y"}}`), Options{}); len(errs) == 0 {
		t.Error("a button may not call another basic function")
	}
}

func TestAgentCallFitsTheStoredCard(t *testing.T) {
	stored := `{"@call":"lookup","catalogId":"` + agentCatalog + `","args":{"q":{"@path":"/q"},"opts":{"open":true,"tags":["a",{"@path":"/t"}]},"n":1,"at":{"@@call":"x"}}}`
	card, errs := Validate(cardWith(stored), Options{})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for args, want := range map[string]bool{
		`{"q":"Ada","opts":{"open":true,"tags":["a",null]},"n":1.0,"at":{"@@call":"x"}}`:  true,
		`{"q":{"any":[1]},"opts":{"open":true,"tags":["a",1]},"n":1,"at":{"@@call":"x"}}`: true,
		`{"opts":{"open":true,"tags":["a","b"]},"n":1,"at":{"@@call":"x"}}`:               true, // nothing at /q
		`{"q":"Ada","opts":{"open":false,"tags":["a","b"]},"n":1,"at":{"@@call":"x"}}`:    false,
		`{"q":"Ada","opts":{"open":true,"tags":["a"]},"n":1,"at":{"@@call":"x"}}`:         false,
		`{"q":"Ada","opts":{"open":true,"tags":["a","b"]},"n":"1","at":{"@@call":"x"}}`:   false,
		`{"q":"Ada","opts":{"open":true,"tags":["a","b"]},"at":{"@@call":"x"}}`:           false,
		`{"q":"Ada","opts":{"open":true,"tags":["a","b"],"x":1},"n":1,"at":{}}`:           false,
		`{}`: false,
	} {
		msg := `{"version":"1.0","callAgentFunction":{"surfaceId":"s","functionCallId":"","callFunction":{"@call":"lookup","catalogId":"` + agentCatalog + `","args":` + args + `}}}`
		c, err := ParseAgentCall([]byte(msg))
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		if got := c.In(string(mustMarshal(card))); got != want {
			t.Errorf("%s: fits = %v, want %v", args, got, want)
		}
	}
}

func TestAgentErrorResponseIsValid(t *testing.T) {
	id, _, err := ParseAgentResponse(AgentErrorResponse("fc", CodeTimeout, "late"))
	if err != nil || id != "fc" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
}
