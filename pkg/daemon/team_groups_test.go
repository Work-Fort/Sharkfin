// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func (e *teamEnv) group(slug string) *domain.MentionGroup {
	e.t.Helper()
	g, err := e.store.GetMentionGroup(slug)
	if err != nil {
		return nil
	}
	return g
}

func (e *teamEnv) mentioned(body string) []string {
	e.t.Helper()
	ids, _ := resolveMentions(e.store, e.channel, e.idents["root"].ID, body)
	var names []string
	for _, id := range ids {
		for name, ident := range e.idents {
			if ident.ID == id {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names
}

func TestTeamGroupNotifiesEveryMember(t *testing.T) {
	e := newTeamEnv(t)
	// Users match by OIDC subject, agents by username.
	user, err := e.store.UpsertIdentity("oidc-sub-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	e.idents["kaz"] = user
	e.poll(domain.Team{ID: "t1", Slug: "workfort", Members: []domain.TeamMember{
		agentMember("a", false), agentMember("b", true),
		{Kind: "user", Principal: "oidc-sub-kaz"},
	}})

	g := e.group("workfort-team")
	require.NotNil(t, g, "@workfort-team was not created")
	require.Equal(t, domain.MentionGroupModeBroadcast, g.Mode)
	require.Equal(t, []string{"a", "b", "kaz"}, g.Members)
	require.Equal(t, []string{"a", "b", "kaz"}, e.mentioned("hello @workfort-team"))

	ids, _, unresolved, err := resolveMentionList(e.store, []string{"workfort-team"})
	require.NoError(t, err)
	require.Empty(t, unresolved)
	require.Len(t, ids, 3)

	// Nobody can edit the members by hand: the group belongs to the bot.
	require.Equal(t, handlesBotUsername, g.CreatedBy)
}

func TestTeamGroupFollowsTheSnapshot(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", false), agentMember("b", false)))
	require.Equal(t, []string{"a", "b"}, e.group("core-team").Members)

	e.poll(coreTeam(agentMember("b", false), agentMember("c", false)))
	require.Equal(t, []string{"b", "c"}, e.group("core-team").Members)
	require.Equal(t, []string{"b", "c"}, e.mentioned("@core-team ping"))

	// A deactivated identity is not notified.
	_, err := e.store.SetIdentityDeactivated("c", true)
	require.NoError(t, err)
	e.poll(coreTeam(agentMember("b", false), agentMember("c", false)))
	require.Equal(t, []string{"b"}, e.group("core-team").Members)

	// A team that leaves Hive takes its group with it.
	e.poll()
	require.Nil(t, e.group("core-team"))
}

func TestTeamGroupKeptWhileSnapshotIsStale(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", false)))
	e.expire()
	e.groups.svc.teams = e.dir
	e.groups.run()
	require.Equal(t, []string{"a"}, e.group("core-team").Members)
}

func TestTeamGroupExistingNamesWin(t *testing.T) {
	e := newTeamEnv(t)
	_, err := e.store.UpsertIdentity("mtls:ops-team", "ops-team", "ops-team", "agent", "agent")
	require.NoError(t, err)
	gid, err := e.store.CreateMentionGroup("qa-team", e.idents["root"].ID)
	require.NoError(t, err)
	require.NoError(t, e.store.AddMentionGroupMember(gid, e.idents["d"].ID))

	members := []domain.TeamMember{agentMember("a", true)}
	e.poll(
		domain.Team{ID: "t1", Slug: "ops", Members: members},
		domain.Team{ID: "t2", Slug: "qa", Members: members},
		// A team handle of the same name wins too.
		domain.Team{ID: "t3", Slug: "dev", SharkfinHandle: "dev-team", Members: members},
	)
	require.Nil(t, e.group("ops-team"), "a username must not become a group")
	qa := e.group("qa-team")
	require.Equal(t, "root", qa.CreatedBy)
	require.Equal(t, []string{"d"}, qa.Members)
	require.Equal(t, domain.MentionGroupModeExclusive, e.group("dev-team").Mode)

	// The user's group survives the team leaving Hive.
	e.poll()
	require.Equal(t, []string{"d"}, e.group("qa-team").Members)
	require.NotNil(t, e.group("dev-team"))
}

func TestTeamGroupNoHive(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	_, err := store.UpsertIdentity("mtls:a", "a", "a", "agent", "admin")
	require.NoError(t, err)
	svc := &handleService{store: store, hub: hub}
	newTeamGroups(svc).run()
	groups, err := store.ListMentionGroups()
	require.NoError(t, err)
	require.Empty(t, groups)
}

// Presence notifications and webhooks go to every member of a mentioned
// group, not to the group's slug.
func TestTeamGroupMentionReachesEveryRecipient(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", false), agentMember("b", false)))
	ids, names := resolveMentions(e.store, e.channel, e.idents["root"].ID, "@core-team ping")
	got := computeRecipients(domain.MessageEvent{
		ChannelType: "channel", From: "root", Mentions: names, MentionIdentityIDs: ids,
	}, e.channel, e.store)
	slices.Sort(got)
	require.Equal(t, []string{"a", "b"}, got)
}

// A group member that is not in the identity list (for example a row that
// went away between reads) must not wedge the group: the other changes still
// apply and the reconcile does not fail on every poll.
func TestTeamGroupMemberWithoutIdentityRow(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", false), agentMember("b", false)))
	require.Equal(t, []string{"a", "b"}, e.group("core-team").Members)

	idents, err := e.store.ListIdentities()
	require.NoError(t, err)
	idents = slices.DeleteFunc(idents, func(i domain.Identity) bool { return i.Username == "b" })
	bot, err := e.groups.svc.botIdentity()
	require.NoError(t, err)

	team := coreTeam(agentMember("a", false), agentMember("c", false))
	list := []domain.Team{team}
	require.NoError(t, e.groups.reconcile(&list[0], "core-team", list, idents, bot))
	require.Equal(t, []string{"a", "c"}, e.group("core-team").Members)
}
