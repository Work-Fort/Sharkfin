// SPDX-License-Identifier: Apache-2.0

// Package a2uicard validates the A2UI v1.0 card an agent sends with a message.
package a2uicard

import "fmt"

// Error is one problem with a card, shaped like the A2UI v1.0 error message
// (code, surfaceId, path as a JSON pointer, message) so an agent can correct
// itself.
type Error struct {
	Code      string `json:"code"`
	SurfaceID string `json:"surfaceId,omitempty"`
	Path      string `json:"path"`
	Message   string `json:"message"`

	// Policy marks a refusal that is Sharkfin's choice, not a protocol error.
	Policy bool `json:"-"`
}

// CodeValidationFailed is the spec's code for every problem reported here.
const CodeValidationFailed = "VALIDATION_FAILED"

func (e Error) Error() string {
	return fmt.Sprintf("%s: %s: %s", e.Code, e.Path, e.Message)
}

// Errors is a list of problems; it is an error when not empty.
type Errors []Error

func (e Errors) Error() string {
	if len(e) == 0 {
		return "a2ui: no errors"
	}
	s := "a2ui card invalid: " + e[0].Error()
	if len(e) > 1 {
		s += fmt.Sprintf(" (and %d more)", len(e)-1)
	}
	return s
}
