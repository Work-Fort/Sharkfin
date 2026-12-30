// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const agentsOptedIn = `{` + strictPolicyBase + `, "agent_dms": [{"from": ["type:agent"], "to": ["type:agent"]}]}`

// newAgentEnv is newStrictEnv with a second agent, helper, in builder's team.
func newAgentEnv(t *testing.T, pe *provisionEnv, raw string) *strictEnv {
	t.Helper()
	ident, err := pe.store.UpsertIdentity("uuid-helper", "helper", "helper", "agent", domain.RoleAgent)
	require.NoError(t, err)
	require.NoError(t, pe.store.SetUserRole("helper", domain.RoleAgent))
	pe.ids["helper"] = ident.ID
	pe.changeTeam(func(team *domain.Team) { team.Members = append(team.Members, agentMember("helper", false)) })
	return newStrictEnv(t, pe, raw)
}

func eachAgentEnv(t *testing.T, raw string, run func(t *testing.T, e *strictEnv, op strictOps)) {
	for _, op := range strictTransports {
		t.Run(op.name, func(t *testing.T) {
			eachProvisionStore(t, func(t *testing.T, pe *provisionEnv) { run(t, newAgentEnv(t, pe, raw), op) })
		})
	}
}

func (e *strictEnv) leaveTeams() {
	e.changeTeam(func(team *domain.Team) { team.Members = nil })
}

// open opens a direct message, which REST can't.
func (e *strictEnv) open(op strictOps, who, whom string) (ok bool, answer string) {
	e.t.Helper()
	if op.name == "mcp" {
		return e.tool(who, e.mcp.handleDMOpen, obj{"username": whom})
	}
	return e.call(e.conn(who), "dm_open", obj{"username": whom})
}

func (e *strictEnv) checkOpen(op strictOps, want bool, who, whom string) {
	e.t.Helper()
	ok, answer := e.open(op, who, whom)
	require.Equal(e.t, want, ok, "%s opens %s: %s", who, whom, answer)
	if !want {
		require.Contains(e.t, answer, "permission denied by policy: message "+whom)
	}
}

func (e *strictEnv) checkSend(op strictOps, want bool, who, dm string) {
	e.t.Helper()
	e.check(want, dm, who+" sends", func() (bool, string) { return op.send(e, who, dm) })
}

func (e *strictEnv) checkRead(op strictOps, who, dm string) {
	e.t.Helper()
	for _, tr := range parityTransports {
		if tr.name == op.name {
			ok, answer := tr.read(e.parityEnv, who, dm)
			require.True(e.t, ok, answer)
			require.Contains(e.t, answer, "hi")
		}
	}
}

func TestAgentDM_BetweenAgents(t *testing.T) {
	denied := map[string]string{
		"teammates, dms omitted": `{` + strictPolicyBase + `}`,
		"wildcard dms":           `{` + strictPolicyBase + `, "dms": [{"from": ["*"], "to": ["*"]}]}`,
		"empty opt-in":           `{` + strictPolicyBase + `, "agent_dms": []}`,
		"other agents":           `{` + strictPolicyBase + `, "agent_dms": [{"from": ["else"], "to": ["type:agent"]}]}`,
	}
	eachAgentEnv(t, agentsOptedIn, func(t *testing.T, e *strictEnv, op strictOps) {
		e.checkOpen(op, true, "builder", "helper")
		dm := e.dm("builder", "helper")
		last := func() int64 { return maxSeq(e.messages(dm)) }
		e.checkSend(op, true, "builder", dm)
		plain := last()
		e.check(true, dm, "ask", func() (bool, string) { return op.ask(e, "builder", dm, "helper") })
		question := last()
		ok, answer := e.request("builder", "POST", dm+"/ask", obj{"question": "Do", "checklist": true, "for": []string{"helper"}, "options": []obj{{"id": "A", "label": "a"}}})
		require.True(t, ok, answer)
		checklist := last()
		e.check(true, dm, "card", func() (bool, string) { return op.card(e, "builder", dm, "helper") })
		card := last()
		e.check(true, dm, "react", func() (bool, string) { return op.react(e, "helper", dm, plain) })
		e.checkSend(op, true, "helper", dm)

		for name, raw := range denied {
			e.setPolicy(raw) // the connections stay open
			for who, whom := range map[string]string{"builder": "helper", "helper": "builder"} {
				what := name + ": " + who
				e.checkOpen(op, false, who, whom)
				e.checkSend(op, false, who, dm)
				e.check(false, dm, what+" asks", func() (bool, string) { return op.ask(e, who, dm, whom) })
				e.check(false, dm, what+" sends a card", func() (bool, string) { return op.card(e, who, dm, whom) })
				e.check(false, dm, what+" reacts", func() (bool, string) { return op.react(e, who, dm, plain) })
				e.check(false, dm, what+" removes a reaction", func() (bool, string) { return op.unreact(e, who, dm, plain) })
				e.checkRead(op, who, dm)
				// The limit is on direct messages only.
				e.check(true, e.room, what+" asks in a channel", func() (bool, string) { return op.ask(e, "builder", e.room, "helper") })
				e.check(true, e.room, what+" asks anyone", func() (bool, string) { return op.ask(e, "builder", e.room) })
			}
			e.check(false, dm, name+": answer", func() (bool, string) { return op.answer(e, "helper", dm, question) })
			e.check(false, dm, name+": tick", func() (bool, string) { return op.tick(e, "helper", dm, checklist) })
			e.check(false, dm, name+": edit", func() (bool, string) { return op.edit(e, "builder", dm, card) })
		}

		e.setPolicy(agentsOptedIn)
		e.checkSend(op, true, "builder", dm)
		e.check(true, dm, "answer", func() (bool, string) { return op.answer(e, "helper", dm, question) })
		e.rel.SetPolicy(nil, nil)
		e.checkOpen(op, false, "builder", "helper")
		e.checkSend(op, false, "builder", dm)
	})
}

// An agent may write to a person who may write to it, whoever starts.
func TestAgentDM_PersonDecides(t *testing.T) {
	raw := `{` + strictPolicyBase + `, "dms": [{"from": ["person-one"], "to": ["builder"]}, {"from": ["person-two"], "to": ["helper"]}, {"from": ["builder"], "to": ["person-two"]}]}`
	eachAgentEnv(t, raw, func(t *testing.T, e *strictEnv, op strictOps) {
		e.leaveTeams()
		e.checkOpen(op, true, "builder", "person-one")
		one := e.dm("builder", "person-one")
		e.checkSend(op, true, "builder", one)
		e.check(true, one, "react", func() (bool, string) { return op.react(e, "builder", one, 1) })
		e.checkSend(op, true, "person-one", one)

		e.checkOpen(op, false, "builder", "person-two") // builder's own rule doesn't count
		e.checkOpen(op, false, "person-two", "builder")
		two := e.dm("builder", "person-two")
		e.checkSend(op, false, "builder", two)
		e.checkSend(op, false, "person-two", two)

		// Neither the open thread nor its messages keep the right.
		e.setPolicy(`{` + strictPolicyBase + `, "dms": []}`)
		for who, whom := range map[string]string{"builder": "person-one", "person-one": "builder"} {
			e.checkOpen(op, false, who, whom)
			e.checkSend(op, false, who, one)
			e.check(false, one, "react", func() (bool, string) { return op.react(e, who, one, 1) })
			e.checkRead(op, who, one)
		}

		// A shared team is known without a sign-in.
		e.changeTeam(func(team *domain.Team) {
			team.Members = []domain.TeamMember{userMember("person-one"), agentMember("builder", false)}
		})
		e.checkSend(op, true, "builder", one)
		e.checkSend(op, true, "person-one", one)
		e.leaveTeams()
		e.checkSend(op, false, "builder", one)

		// So is a stored super admin.
		require.NoError(t, e.store.SetUserRole("root", domain.RoleSuperAdmin))
		e.checkOpen(op, true, "builder", "root")
	})
}

func TestAgentDM_StrictAgent(t *testing.T) {
	strict := `{` + strictPolicyBase + `, "strict_senders": ["builder"]%s}`
	eachAgentEnv(t, fmt.Sprintf(strict, ""), func(t *testing.T, e *strictEnv, op strictOps) {
		dm := e.dm("builder", "person-one")
		e.checkSend(op, true, "person-one", dm)
		e.checkOpen(op, false, "builder", "person-one")
		e.checkSend(op, false, "builder", dm)

		e.leaveTeams()
		e.setPolicy(fmt.Sprintf(strict, `, "dms": [{"from": ["builder"], "to": ["person-one"]}]`))
		e.checkSend(op, false, "builder", dm) // person-one may not
		e.setPolicy(fmt.Sprintf(strict, `, "dms": [{"from": ["builder"], "to": ["person-one"]}, {"from": ["person-one"], "to": ["builder"]}]`))
		e.checkOpen(op, true, "builder", "person-one")
		e.checkSend(op, true, "builder", dm)

		e.setPolicy(fmt.Sprintf(strict, `, "agent_dms": [{"from": ["type:agent"], "to": ["type:agent"]}]`))
		e.checkOpen(op, false, "builder", "helper")
		e.checkOpen(op, true, "helper", "builder")
	})
}

// Login-token groups give a person rights, and take them, only while that
// person is the caller. An agent's message can't rely on them.
func TestAgentDM_SignInGroups(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, pe *provisionEnv) {
		e := newAgentEnv(t, pe, `{`+strictPolicyBase+`, "dms": [{"from": ["group:sso"], "to": ["*"]}]}`)
		e.leaveTeams()
		name := e.dm("builder", "person-one")
		dm, err := e.store.GetChannelByName(name)
		require.NoError(t, err)
		may := func(who string, groups ...string) bool {
			t.Helper()
			caller, whom := e.identity(who), map[string]string{"builder": "person-one", "person-one": "builder"}[who]
			caller.Groups = groups
			_, writeErr := requireDMPeer(e.store, e.rel, caller, dm, e.ids[who])
			_, openErr := resolveDMTarget(e.store, e.rel, caller, e.ids[who], whom)
			require.Equal(t, writeErr == nil, openErr == nil)
			return writeErr == nil
		}
		require.True(t, may("person-one", "sso"))
		require.False(t, may("person-one"))
		_, _, err = e.store.SendMessage(dm.ID, e.ids["person-one"], "hi", nil, nil, nil)
		require.NoError(t, err)
		require.False(t, may("builder"), "only the person's sign-in gives it")
		require.False(t, may("builder", "sso"), "the agent's own groups don't count")

		e.setPolicy(`{` + strictPolicyBase + `, "strict_senders": ["group:sso"]}`)
		require.False(t, may("person-one", "sso"))
		require.False(t, may("builder"), "the person may be strict")
		e.setPolicy(`{` + strictPolicyBase + `, "strict_senders": ["group:sso"], "dms": [{"from": ["person-one"], "to": ["builder"]}]}`)
		require.True(t, may("person-one", "sso"))
		require.True(t, may("builder"), "a rule that names the person settles it")
	})
}

// The stored type counts, not the one a connection started with, and a
// service is neither an agent nor a person.
func TestAgentDM_StoredTypes(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, pe *provisionEnv) {
		e := newAgentEnv(t, pe, `{`+strictPolicyBase+`}`)
		op := strictTransports[1]
		require.Equal(t, "ws", op.name)
		dm := e.dm("builder", "person-one")
		e.checkSend(op, true, "builder", dm)
		e.checkSend(op, true, "person-one", dm) // connects, which stores the type of the sign-in
		require.NoError(t, e.store.SetUserType("person-one", domain.IdentityTypeAgent))
		e.checkSend(op, false, "builder", dm)
		e.checkSend(op, false, "person-one", dm)
		e.checkOpen(op, false, "builder", "person-one")
		require.NoError(t, e.store.SetUserType("person-one", domain.IdentityTypeService))
		e.checkSend(op, true, "builder", dm)
		e.checkSend(op, true, "person-one", dm)

		e.leaveTeams()
		e.setPolicy(`{` + strictPolicyBase + `, "dms": [{"from": ["builder"], "to": ["person-one"]}]}`)
		e.checkSend(op, true, "builder", dm)
		e.checkSend(op, false, "person-one", dm)
	})
}

// An agent that can't see everyone doesn't learn which names exist.
func TestAgentDM_UnknownNames(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, pe *provisionEnv) {
		e := newAgentEnv(t, pe, `{`+strictPolicyBase+`, "directory": {"read": ["root"]}}`)
		for _, op := range strictTransports[1:] {
			e.checkOpen(op, false, "builder", "helper")
			e.checkOpen(op, false, "builder", "nobody-here")
		}
		e.setPolicy(`{` + strictPolicyBase + `}`)
		for _, op := range strictTransports[1:] {
			ok, answer := e.open(op, "builder", "nobody-here")
			require.False(t, ok)
			require.Contains(t, answer, "user not found")
		}
	})
}
