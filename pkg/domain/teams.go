// SPDX-License-Identifier: Apache-2.0
package domain

import "time"

// Team member kinds.
const (
	TeamMemberAgent = "agent"
	TeamMemberUser  = "user"
)

// TeamMember is one member of a Hive team.
type TeamMember struct {
	Kind          string `json:"kind"`
	Principal     string `json:"principal"`
	Username      string `json:"username"`
	CanHoldHandle bool   `json:"can_hold_handle"`
}

// Matches reports whether the member is the given caller: agents match by
// username, users by external subject.
func (m TeamMember) Matches(subject, username string) bool {
	switch m.Kind {
	case TeamMemberAgent:
		return username != "" && m.Username == username
	case TeamMemberUser:
		return subject != "" && m.Principal == subject
	}
	return false
}

// Team is a Hive team.
type Team struct {
	ID             string       `json:"id"`
	Slug           string       `json:"slug"`
	DisplayName    string       `json:"display_name"`
	SharkfinHandle string       `json:"sharkfin_handle"`
	Members        []TeamMember `json:"members"`
}

// HasMember reports whether the caller belongs to the team.
func (t *Team) HasMember(subject, username string) bool {
	for _, m := range t.Members {
		if m.Matches(subject, username) {
			return true
		}
	}
	return false
}

// CanHoldHandle reports whether the caller is a member allowed to hold the
// team's handle.
func (t *Team) CanHoldHandle(subject, username string) bool {
	for _, m := range t.Members {
		if m.CanHoldHandle && m.Matches(subject, username) {
			return true
		}
	}
	return false
}

// TeamSnapshot is the team directory as of CheckedAt, the last time Hive
// confirmed it. ETag is opaque.
type TeamSnapshot struct {
	ETag      string
	Teams     []Team
	CheckedAt time.Time
}
