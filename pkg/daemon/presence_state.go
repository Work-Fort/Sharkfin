// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Presence states accepted by set_state.
const (
	PresenceStateActive  = "active"
	PresenceStateIdle    = "idle"
	PresenceStateWaking  = "waking"
	PresenceStateWorking = "working"

	// maxWorkItemBytes bounds the optional work item reference.
	maxWorkItemBytes = 128
)

// PresenceState is a user's structured runtime presence state. It lives in
// memory only (Hub) and is reset when the daemon restarts.
type PresenceState struct {
	State     string
	WorkItem  string
	UpdatedAt time.Time
}

// PresenceConnections counts a user's live connections per surface.
type PresenceConnections struct {
	WS       int  `json:"ws"`
	Watch    int  `json:"watch"`
	Presence bool `json:"presence"`
}

// PresenceSnapshot is the live presence view of one user.
type PresenceSnapshot struct {
	Online      bool
	State       string
	WorkItem    string
	LastSeen    *time.Time
	Connections PresenceConnections
}

// ValidatePresenceState normalizes and validates a set_state request. It
// returns the trimmed state and work item.
func ValidatePresenceState(state, workItem string) (string, string, error) {
	state = strings.TrimSpace(state)
	switch state {
	case PresenceStateActive, PresenceStateIdle, PresenceStateWaking, PresenceStateWorking:
	default:
		return "", "", fmt.Errorf("state must be one of 'active', 'idle', 'waking', 'working'")
	}
	workItem = strings.TrimSpace(workItem)
	if len(workItem) > maxWorkItemBytes {
		return "", "", fmt.Errorf("work_item must be at most %d bytes", maxWorkItemBytes)
	}
	for _, r := range workItem {
		if unicode.IsControl(r) {
			return "", "", fmt.Errorf("work_item must not contain control characters")
		}
	}
	return state, workItem, nil
}
