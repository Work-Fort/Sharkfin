// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"strings"
	"time"
)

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
// username, users by external subject. Pass GrantName as the username, so that
// an external account can't pass for an agent.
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
	Projects       []Project    `json:"projects,omitempty"`
}

// Project is a Hive project, owned by one team. Name can change.
type Project struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	SharkfinHandle string `json:"sharkfin_handle,omitempty"`
	// EligibleHolderAgentIDs are the agents that may hold SharkfinHandle.
	EligibleHolderAgentIDs []string `json:"eligible_holder_agent_ids,omitempty"`
}

// Agent returns the member of the team that is the agent with the given ID or
// username, or nil.
func (t *Team) Agent(name string) *TeamMember {
	for i := range t.Members {
		if m := &t.Members[i]; m.Kind == TeamMemberAgent && name != "" && (m.Username == name || m.AgentID() == name) {
			return m
		}
	}
	return nil
}

// AgentID returns the agent's ID, which is the name its certificate has.
func (m TeamMember) AgentID() string {
	if id := strings.TrimPrefix(m.Principal, AuthIDPrefixMTLS); id != "" {
		return id
	}
	return m.Username
}

// HandleOwner returns the project as an owner of its handle: a team whose only
// members are the agents that may hold it. owner is the team of the project.
func (p *Project) HandleOwner(owner *Team) *Team {
	t := &Team{ID: p.ID, Slug: p.Name, DisplayName: p.Name, SharkfinHandle: p.SharkfinHandle}
	for _, id := range p.EligibleHolderAgentIDs {
		m := TeamMember{Kind: TeamMemberAgent, Principal: id, Username: id}
		if agent := owner.Agent(id); agent != nil {
			m = *agent
		}
		m.CanHoldHandle = true
		t.Members = append(t.Members, m)
	}
	return t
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

// TeamGroupSuffix ends the name of a team's broadcast mention group:
// team "workfort" gets @workfort-team.
const TeamGroupSuffix = "-team"

// TeamGroupSlug returns the name of the broadcast mention group of the team.
func TeamGroupSlug(teamSlug string) string { return teamSlug + TeamGroupSuffix }

// MemberUsernames returns the usernames of the active identities that are
// members of the team, in the order of idents.
func (t *Team) MemberUsernames(idents []Identity) []string {
	var out []string
	for _, i := range idents {
		if !i.IsDeactivated() && t.HasMember(i.AuthID, i.GrantName()) {
			out = append(out, i.Username)
		}
	}
	return out
}
