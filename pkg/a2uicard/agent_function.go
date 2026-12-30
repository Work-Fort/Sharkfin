// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Codes of the errors Sharkfin itself answers a callAgentFunction with, beside
// CodeInvalidFunctionCall.
const (
	CodeAgentOffline = "AGENT_OFFLINE"
	CodeTimeout      = "TIMEOUT"
)

// AgentCall is a valid callAgentFunction message (renderer_to_agent.json).
type AgentCall struct {
	SurfaceID      string
	FunctionCallID string
	Name           string
	CatalogID      string
	args           map[string]any
	// Raw is the message as JSON with sorted keys and no unknown ones.
	Raw json.RawMessage
}

// specCatalogs prefixes the catalogs of the A2UI project. They hold functions
// of a renderer, so none but the basic one, which the renderer has, is of use.
const specCatalogs = "https://a2ui.org/"

// agentFunction says whether a call (an object with @call) in a component is
// one of a function of the agent, and of which catalog: it names a catalog of
// its own, and a function the basic catalog doesn't have, which the renderer
// would run itself.
func agentFunction(sc *compiled, call map[string]any) (name, catalogID string, ok bool) {
	name, _ = call["@call"].(string)
	catalogID, _ = call["catalogId"].(string)
	if name == "" || name[0] == '@' || catalogID == "" || strings.HasPrefix(catalogID, specCatalogs) {
		return "", "", false
	}
	if _, basic := sc.functions[name]; basic {
		return "", "", false
	}
	return name, catalogID, true
}

// exactKeys refuses an object that lacks a required key or has one that is
// neither required nor optional. encoding/json would ignore case and unknown
// keys.
func exactKeys(obj map[string]any, what string, required, optional []string) error {
	known := map[string]bool{}
	for _, k := range required {
		known[k] = true
		if _, ok := obj[k]; !ok {
			return fmt.Errorf("%s needs %q", what, k)
		}
	}
	for _, k := range optional {
		known[k] = true
	}
	for k := range obj {
		if !known[k] {
			return fmt.Errorf("%s has an unknown key %q", what, k)
		}
	}
	return nil
}

func parseMessage(raw []byte, kind string) (map[string]any, map[string]any, error) {
	v, err := parseJSON(raw)
	if err != nil {
		return nil, nil, errors.New("not valid JSON")
	}
	msg, ok := v.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("the message must be an object holding version and %s", kind)
	}
	if err := exactKeys(msg, "the message", []string{"version", kind}, nil); err != nil {
		return nil, nil, err
	}
	if d := depth(msg); d > MaxJSONDepth {
		return nil, nil, fmt.Errorf("the message nests %d JSON levels deep; the limit is %d", d, MaxJSONDepth)
	}
	body, ok := msg[kind].(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("%s must be an object", kind)
	}
	return msg, body, nil
}

// ParseAgentCall checks a callAgentFunction message: the official schema, no
// unknown keys, no system function, and a resolved catalogId, which Sharkfin
// requires though the schema doesn't.
func ParseAgentCall(raw []byte) (*AgentCall, error) {
	msg, body, err := parseMessage(raw, "callAgentFunction")
	if err != nil {
		return nil, err
	}
	if err := exactKeys(body, "callAgentFunction", []string{"surfaceId", "functionCallId", "callFunction"}, nil); err != nil {
		return nil, err
	}
	fn, ok := body["callFunction"].(map[string]any)
	if !ok {
		return nil, errors.New("callFunction must be an object")
	}
	if err := exactKeys(fn, "callFunction", []string{"@call", "catalogId"}, []string{"args"}); err != nil {
		return nil, err
	}
	name, _ := fn["@call"].(string)
	if name == "" || name[0] == '@' {
		return nil, errors.New("@call must name a function of the agent: not empty, and no system function (@...)")
	}
	catalogID, _ := fn["catalogId"].(string)
	if catalogID == "" {
		return nil, errors.New("catalogId must be the resolved catalog, not empty")
	}
	args := map[string]any{}
	if a, sent := fn["args"]; sent {
		if args, ok = a.(map[string]any); !ok {
			return nil, errors.New("args must be an object")
		}
	}
	if err := ValidateRendererMessage(raw); err != nil {
		return nil, errors.New("the message breaks the A2UI schema renderer_to_agent.json")
	}
	c := &AgentCall{Name: name, CatalogID: catalogID, args: args, Raw: mustMarshal(msg)}
	c.SurfaceID, _ = body["surfaceId"].(string)
	c.FunctionCallID, _ = body["functionCallId"].(string)
	return c, nil
}

// In says whether a component of the stored card makes this call: the same
// surface, function and resolved catalog, with arguments that fit. The card
// need not declare the function elsewhere.
func (c *AgentCall) In(card string) bool {
	sc, err := schemas()
	if err != nil {
		return false
	}
	var stored Card
	if json.Unmarshal([]byte(card), &stored) != nil || stored.SurfaceID != c.SurfaceID {
		return false
	}
	for _, raw := range stored.Messages {
		v, err := parseJSON(raw)
		if err != nil {
			return false
		}
		msg, _ := v.(map[string]any)
		create, _ := msg["createSurface"].(map[string]any)
		// Only components make calls: an object in the data model is data.
		if c.madeBy(sc, create["components"]) {
			return true
		}
	}
	return false
}

func (c *AgentCall) madeBy(sc *compiled, v any) bool {
	switch t := v.(type) {
	case map[string]any:
		if name, catalogID, ok := agentFunction(sc, t); ok && name == c.Name && catalogID == c.CatalogID {
			args, _ := t["args"].(map[string]any)
			if fitsObject(args, c.args) {
				return true
			}
		}
		for _, x := range t {
			if c.madeBy(sc, x) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if c.madeBy(sc, x) {
				return true
			}
		}
	}
	return false
}

// dynamic says whether a value in a card is computed by the renderer.
func dynamic(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	_, path := m["@path"]
	_, call := m["@call"]
	return path || call
}

// fits says whether got can be what the renderer made of want: a literal is the
// same, and a binding or a call can be any value.
func fits(want, got any) bool {
	if dynamic(want) {
		return true
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		return ok && fitsObject(w, g)
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !fits(w[i], g[i]) {
				return false
			}
		}
		return true
	case json.Number:
		g, ok := got.(json.Number)
		if !ok {
			return false
		}
		a, errA := w.Float64()
		b, errB := g.Float64()
		return errA == nil && errB == nil && a == b
	}
	return want == got
}

func fitsObject(want, got map[string]any) bool {
	seen := 0
	for k, w := range want {
		g, ok := got[k]
		if !ok && strings.HasPrefix(k, "@@") {
			g, ok = got[k[1:]] // "@@x" in a card is the key "@x"
		}
		if !ok {
			if dynamic(w) {
				continue // a binding to nothing has no value to send
			}
			return false
		}
		if !fits(w, g) {
			return false
		}
		seen++
	}
	return seen == len(got)
}

// ParseAgentResponse checks an agentFunctionResponse message against the
// official agent_to_renderer.json (exactly one of value, which may be null, and
// error) and returns its functionCallId and its JSON.
func ParseAgentResponse(raw []byte) (functionCallID string, response json.RawMessage, err error) {
	msg, body, err := parseMessage(raw, "agentFunctionResponse")
	if err != nil {
		return "", nil, err
	}
	if err := exactKeys(body, "agentFunctionResponse", []string{"functionCallId"}, []string{"value", "error"}); err != nil {
		return "", nil, err
	}
	_, hasValue := body["value"]
	_, hasError := body["error"]
	if hasValue == hasError {
		return "", nil, errors.New("agentFunctionResponse needs exactly one of value (null for a function that returns nothing) and error")
	}
	if err := ValidateAgentMessage(raw); err != nil {
		return "", nil, errors.New("the message breaks the A2UI schema agent_to_renderer.json: version must be \"1.0\", functionCallId a string, and error an object with the strings code and message")
	}
	functionCallID, _ = body["functionCallId"].(string)
	return functionCallID, mustMarshal(msg), nil
}

// AgentErrorResponse is the agentFunctionResponse Sharkfin answers a call with
// when the agent gave none.
func AgentErrorResponse(functionCallID, code, message string) json.RawMessage {
	return mustMarshal(map[string]any{
		"version": "1.0",
		"agentFunctionResponse": map[string]any{
			"functionCallId": functionCallID,
			"error":          map[string]any{"code": code, "message": message},
		},
	})
}
