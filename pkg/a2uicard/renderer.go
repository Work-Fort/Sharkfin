// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"fmt"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// BasicCatalogID is the catalog the renderer (and so Sharkfin) supports: the
// only one.
const BasicCatalogID = "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"

// CodeInvalidFunctionCall answers a function call the renderer won't run.
const CodeInvalidFunctionCall = "INVALID_FUNCTION_CALL"

// Capabilities is the renderer capabilities object (renderer_capabilities.json):
// version 1.0, the basic catalog, no inline catalogs.
func Capabilities() map[string]any {
	return map[string]any{"1.0": map[string]any{"supportedCatalogIds": []string{BasicCatalogID}}}
}

func validateAgainst(pick func(*compiled) interface {
	Validate(any) error
}, raw []byte) error {
	sc, err := schemas()
	if err != nil {
		return err
	}
	inst, err := parseJSON(raw)
	if err != nil {
		return err
	}
	return pick(sc).Validate(inst)
}

// ValidateRendererMessage checks a renderer-to-agent message against the
// official renderer_to_agent.json.
func ValidateRendererMessage(raw []byte) error {
	return validateAgainst(func(c *compiled) interface{ Validate(any) error } { return c.renderer }, raw)
}

// ValidateAgentMessage checks an agent-to-renderer message against the
// official agent_to_renderer.json; a callRendererFunction of a function of the
// basic catalog is also checked against that function's schema.
func ValidateAgentMessage(raw []byte) error {
	if err := validateAgainst(func(c *compiled) interface{ Validate(any) error } { return c.envelope }, raw); err != nil {
		return err
	}
	var m struct {
		Call *struct {
			Fn map[string]any `json:"callFunction"`
		} `json:"callRendererFunction"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Call == nil {
		return nil
	}
	sc, err := schemas()
	if err != nil {
		return err
	}
	// The official case "nested object in a single value": an argument of a
	// call is one value (a literal, an array, a @path or a @call), not an
	// object of its own. The schemas of the pinned commit don't say so; this
	// rule does.
	if args, ok := m.Call.Fn["args"].(map[string]any); ok {
		for k, v := range args {
			if o, ok := v.(map[string]any); ok {
				_, p := o["@path"]
				_, c := o["@call"]
				if !p && !c {
					return fmt.Errorf("args/%s: an argument is a single value, not a nested object", k)
				}
			}
		}
	}
	name, _ := m.Call.Fn["@call"].(string)
	id, _ := m.Call.Fn["catalogId"].(string)
	fs, known := sc.functions[name]
	if !known || !basicCatalogIDs[id] {
		return nil // answered with INVALID_FUNCTION_CALL
	}
	inst, err := parseJSON(mustMarshal(m.Call.Fn))
	if err != nil {
		return err
	}
	return fs.Validate(inst)
}

// ValidateCapabilities checks a capabilities object against the official
// renderer_capabilities.json.
func ValidateCapabilities(raw []byte) error {
	return validateAgainst(func(c *compiled) interface{ Validate(any) error } { return c.caps }, raw)
}

// RendererCallAnswer is the server's answer to a callRendererFunction.
type RendererCallAnswer struct {
	FunctionCallID string
	// Response is the rendererFunctionResponse message (renderer_to_agent.json).
	Response json.RawMessage
}

// AnswerRendererCall answers a card update that is one callRendererFunction.
// No function of the basic catalog may be called by an agent (none is marked
// agentOnly or rendererOrAgent), and no other catalog is accepted, so the
// answer is always the error INVALID_FUNCTION_CALL. It returns nil, nil when
// msgs holds no call, and the problems of one that breaks the schema, is not
// alone or names another surface.
func AnswerRendererCall(msgs []json.RawMessage, surfaceID string) (*RendererCallAnswer, Errors) {
	call := -1
	for i, m := range msgs {
		var obj map[string]json.RawMessage
		if json.Unmarshal(m, &obj) == nil {
			if _, ok := obj["callRendererFunction"]; ok {
				call = i
				break
			}
		}
	}
	if call < 0 {
		return nil, nil
	}
	fail := func(path, msg string, policy bool) (*RendererCallAnswer, Errors) {
		return nil, Errors{{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: path, Message: msg, Policy: policy}}
	}
	if len(msgs) != 1 {
		return fail(fmt.Sprintf("/%d/callRendererFunction", call), "callRendererFunction stands alone: send it by itself, not with other messages", true)
	}
	if err := ValidateAgentMessage(msgs[0]); err != nil {
		if ve, ok := err.(*jsonschema.ValidationError); ok {
			return nil, schemaErrors(ve, surfaceID, "/0")
		}
		return fail("/0", err.Error(), false)
	}
	var m struct {
		Call struct {
			SurfaceID string `json:"surfaceId"`
			ID        string `json:"functionCallId"`
			Fn        struct {
				Name string `json:"@call"`
			} `json:"callFunction"`
		} `json:"callRendererFunction"`
	}
	if err := json.Unmarshal(msgs[0], &m); err != nil {
		return fail("/0", err.Error(), false)
	}
	if m.Call.SurfaceID != "" && m.Call.SurfaceID != surfaceID {
		return fail("/0/callRendererFunction/surfaceId", fmt.Sprintf("callRendererFunction is for surface %q, but the card's surface is %q", m.Call.SurfaceID, surfaceID), false)
	}
	resp, _ := json.Marshal(map[string]any{
		"version": "1.0",
		"rendererFunctionResponse": map[string]any{
			"functionCallId": m.Call.ID,
			"error": map[string]any{
				"code":    CodeInvalidFunctionCall,
				"message": fmt.Sprintf("function %q of this catalog can't be called by an agent: no function of the basic catalog is agentOnly or rendererOrAgent. Use a button with an event, then card update.", m.Call.Fn.Name),
			},
		},
	})
	if err := ValidateRendererMessage(resp); err != nil {
		return fail("", "internal: answer breaks renderer_to_agent.json: "+err.Error(), false)
	}
	return &RendererCallAnswer{FunctionCallID: m.Call.ID, Response: resp}, nil
}

// reportable are the codes of the spec's error list (a2ui_protocol.md, section
// error) a renderer can report about a card. A report holds no text, so no code
// can carry what someone typed. FUNCTION_FAILED is not one of them.
var reportable = map[string]bool{
	"VALIDATION_FAILED": true, "UNALLOWED_PARENT": true, "UNALLOWED_CHILD": true,
	"INTEGRITY_ERROR": true, "CATALOG_NOT_FOUND": true, "CATALOG_ERROR": true,
	"EXPRESSION_ERROR": true, "EXECUTION_ERROR": true, "RECURSION_LIMIT_EXCEEDED": true,
	"DATA_ERROR": true, "INVALID_ACTION": true, "INVALID_RESERVED_KEY": true,
}

// ReportableCode says whether code may be stored in a card error report.
func ReportableCode(code string) bool { return reportable[code] }

// ErrorMessage builds the spec's `error` message (renderer_to_agent.json) for
// a card error: the code, the surface, the JSON pointer path when known, and
// a message the server writes itself. componentID, when known, is named in it.
func ErrorMessage(code, surfaceID, path, componentID string) (json.RawMessage, error) {
	if !ReportableCode(code) {
		return nil, fmt.Errorf("error code %q is not one a card error report may carry", code)
	}
	msg := "the card failed to draw"
	if componentID != "" {
		msg += " at component " + componentID
	}
	e := map[string]any{"code": code, "surfaceId": surfaceID, "message": msg}
	// Only the first three codes carry a path in the spec's shape.
	if code == "VALIDATION_FAILED" || code == "UNALLOWED_PARENT" || code == "UNALLOWED_CHILD" {
		e["path"] = path
	}
	b, _ := json.Marshal(map[string]any{"version": "1.0", "error": e})
	if err := ValidateRendererMessage(b); err != nil {
		return nil, err
	}
	return b, nil
}
