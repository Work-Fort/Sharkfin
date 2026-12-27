// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	modeMembers = sharkfinv1.ChannelAudienceMode_CHANNEL_AUDIENCE_MODE_MEMBERS
	modeTeam    = sharkfinv1.ChannelAudienceMode_CHANNEL_AUDIENCE_MODE_TEAM
	modeFort    = sharkfinv1.ChannelAudienceMode_CHANNEL_AUDIENCE_MODE_FORT
)

// audienceNames are the audiences Sharkfin can enforce, as it stores them.
var audienceNames = map[sharkfinv1.ChannelAudienceMode]string{
	modeMembers: domain.AudienceMembers,
	modeTeam:    domain.AudienceTeam,
	modeFort:    domain.AudienceFort,
}

func checkAudienceRequest(mode sharkfinv1.ChannelAudienceMode, members []string) error {
	if audienceNames[mode] == "" {
		return errAudience
	}
	if len(members) > 0 && mode != modeMembers {
		return invalidContext("members can be named only with CHANNEL_AUDIENCE_MODE_MEMBERS.")
	}
	return nil
}

// supportedModes lists the audiences that would really hold for a channel called
// name. A policy rule for the channel would replace the fort-wide one.
func (c *provisionCall) supportedModes(name string) []sharkfinv1.ChannelAudienceMode {
	modes := []sharkfinv1.ChannelAudienceMode{modeMembers, modeTeam}
	if read, _, ok := c.people.pol.PublicRules(name); ok && len(read) > 0 {
		modes = append(modes, modeFort)
	}
	return modes
}

// provisionMembers are the members named in a request, besides the person.
type provisionMembers struct {
	ids    []string
	agents []domain.NewAgentIdentity
	// keys identify them in the digest, with "user:" or "agent:" in front.
	keys []string
	// unusable: one of them is deactivated or never signed in.
	unusable bool
}

// resolveMembers finds the named members among those the person may see and the
// agents of the team, who may never have connected. In a preview any other name
// is an agent that the plan would create. Later it is one that the directory
// doesn't have yet.
func (c *provisionCall) resolveMembers(names []string, preview bool) (*provisionMembers, error) {
	out := &provisionMembers{}
	if len(names) == 0 {
		return out, nil
	}
	view, err := newDirectoryView(c.h.store, c.h.policy, c.actorIdentity(), c.actor.ID)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if name == c.actor.Username {
			continue
		}
		agent := c.team.Agent(name)
		ident := view.find(c.h.store, name)
		if i := slices.IndexFunc(c.team.Members, func(m domain.TeamMember) bool {
			return m.Kind == domain.TeamMemberUser && m.Username == name
		}); i >= 0 && ident == nil {
			// A teammate who never signed in can't be a member yet.
			out.unusable = true
			out.keys = append(out.keys, "user:"+c.team.Members[i].Principal)
			continue
		}
		if agent == nil && ident == nil && !preview {
			if err := c.refresh(); err != nil {
				return nil, err
			}
			team, err := c.h.teams.CurrentTeam(c.team.ID)
			if err != nil || team == nil {
				return nil, provisionUnavailable("The directory doesn't have the team now.")
			}
			if agent = team.Agent(name); agent == nil {
				return nil, provisionUnavailable("The directory doesn't have a named member yet.")
			}
		}
		if agent != nil {
			ident = c.people.idents[agent.Username]
			if ident != nil && ident.Type == domain.IdentityTypeUser {
				return nil, errDelegationDenied // a person has the agent's name
			}
		}
		switch {
		case ident != nil && ident.IsDeactivated():
			out.unusable = true
		case ident != nil && ident.Type == domain.IdentityTypeUser:
			out.ids = append(out.ids, ident.ID)
			out.keys = append(out.keys, "user:"+ident.AuthID)
		case ident != nil:
			out.ids = append(out.ids, ident.ID)
			out.keys = append(out.keys, "agent:"+ident.Username)
		case agent != nil:
			out.agents = append(out.agents, domain.NewAgentIdentity{Username: agent.Username, DisplayName: agent.Username})
			out.keys = append(out.keys, "agent:"+agent.Username)
		default:
			out.keys = append(out.keys, "agent:"+name)
		}
	}
	return out, nil
}

// audience says who could really use the channel. Its digest covers these people
// and agents and the rules that let them in. Agents a plan would create count
// from the start, so that creating them doesn't change it.
func (c *provisionCall) audience(mode sharkfinv1.ChannelAudienceMode, name string, members *provisionMembers, planned []string) *commonv1.EffectiveAudience {
	out := &commonv1.EffectiveAudience{}
	who := map[string]bool{}
	var rules []string
	switch mode {
	case modeMembers:
		out.Scope = commonv1.AudienceScope_AUDIENCE_SCOPE_MEMBERS
		who["user:"+c.actor.AuthID] = true
		for _, k := range members.keys {
			who[k] = true
		}
	case modeTeam:
		out.Scope = commonv1.AudienceScope_AUDIENCE_SCOPE_TEAM
		rules = []string{"team:" + c.team.ID}
		for _, m := range c.team.Members {
			if m.Kind == domain.TeamMemberUser {
				who["user:"+m.Principal] = true
			} else {
				who["agent:"+m.AgentID()] = true
			}
		}
		for _, id := range planned {
			who["agent:"+strings.TrimPrefix(id, domain.AuthIDPrefixMTLS)] = true
		}
	case modeFort:
		out.Scope = commonv1.AudienceScope_AUDIENCE_SCOPE_FORT
		read, write, _ := c.people.pol.PublicRules(name)
		for _, list := range [][]string{read, write} {
			list = slices.Clone(list)
			slices.Sort(list)
			rules = append(rules, strings.Join(slices.Compact(list), "\n"))
		}
		c.fortReaders(name, planned, who)
	}
	keys := slices.Sorted(maps.Keys(who))
	for _, k := range keys {
		if strings.HasPrefix(k, "user:") {
			out.HumanCount++
		} else {
			out.AgentCount++
		}
	}
	b, _ := json.Marshal([]any{"v1", audienceNames[mode], rules, keys}) // strings always encode
	sum := sha256.Sum256(b)
	out.Digest = hex.EncodeToString(sum[:])

	count := fmt.Sprintf("%d people and %d agents", out.HumanCount, out.AgentCount)
	switch mode {
	case modeMembers:
		out.Summary = "Only the named members: " + count + "."
	case modeTeam:
		out.Summary = "Everyone in the team, also when that changes: " + count + " now."
	case modeFort:
		out.Summary = "Everyone in the fort who may read public channels: " + count + " now."
	}
	return out
}

// fortReaders adds everyone who may read a public channel called name. People
// count as signed in: which groups their login gives is only known while they
// are, and must not change the digest.
func (c *provisionCall) fortReaders(name string, planned []string, who map[string]bool) {
	pol := c.people.pol
	reads := func(p policy.Person) bool { return pol == nil || pol.CanChannelAccess(p, "", name, true, "read") }
	for i := range c.people.list {
		ident := &c.people.list[i]
		if ident.IsDeactivated() || c.h.actors.external.Has(ident.AuthID) {
			continue
		}
		p := c.people.subject(ident).Person
		p.TokenGroups = nil
		switch ident.Type {
		case domain.IdentityTypeUser:
			p.TokenGroups = []string{"human"}
			if reads(p) {
				who["user:"+ident.AuthID] = true
			}
		case domain.IdentityTypeAgent:
			if reads(p) {
				who["agent:"+ident.Username] = true
			}
		}
	}
	addAgent := func(username string) {
		if ident := c.people.idents[username]; ident == nil && reads(policy.Person{Subject: domain.AuthIDPrefixMTLS + username, Username: username}) {
			who["agent:"+username] = true
		}
	}
	list, _ := c.h.teams.Teams()
	for i := range list {
		for _, m := range list[i].Members {
			if m.Kind == domain.TeamMemberAgent {
				addAgent(m.Username)
			}
		}
	}
	for _, id := range planned {
		addAgent(strings.TrimPrefix(id, domain.AuthIDPrefixMTLS))
	}
}
