// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// An external account named like a Hive agent, as when the agent was added
// after the account, never holds a handle.
func TestExternalAccountHoldsNoHandle(t *testing.T) {
	team := domain.Team{ID: "t1", Slug: "king", SharkfinHandle: "true-king", Members: []domain.TeamMember{
		{Kind: "agent", Principal: "mtls:true-king-lead", Username: "true-king-lead", CanHoldHandle: true},
		{Kind: "agent", Principal: "mtls:a", Username: "a", CanHoldHandle: true},
	}}
	e := newTeamEnv(t, team)
	ident, err := e.store.UpsertExternalIdentity("tester:1", "true-king-lead", "Eve", "user", "user")
	require.NoError(t, err)
	caller := auth.Identity{ID: "tester:1", Username: "true-king-lead", Type: "user", External: true}
	for _, slug := range []string{"true-king", "free-handle"} {
		_, err = e.svc.Claim(caller, ident, slug)
		require.ErrorIs(t, err, errHandleClaimDenied, slug)
		_, err = e.svc.Claim(auth.Identity{ID: "tester:1", Username: "true-king-lead", Type: "user"}, ident, slug)
		require.ErrorIs(t, err, errHandleClaimDenied, "%s: the stored flag is enough", slug)
	}

	// Nor does it get one when the holder goes away, or a place in the team group.
	require.NoError(t, e.claim("a", "true-king"))
	e.presence.online["true-king-lead"] = true
	e.poll(team)
	require.Equal(t, "a", e.holder("true-king"))
	require.False(t, e.svc.mayKeep(&team, ident))
	g, err := e.store.GetMentionGroup("king-team")
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, g.Members)
}

func TestExternalAccountIsNoAdministratorByName(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	_, err := store.UpsertIdentity("sub-owner", "owner", "Owner", "user", "user")
	require.NoError(t, err)
	eve, err := store.UpsertExternalIdentity("tester:1", "kazw", "Eve", "user", "user")
	require.NoError(t, err)
	pol, err := policy.Parse([]byte(`{"groups": {"super_admin": ["kazw"], "admin": ["kaz*"]}, "channels": [{"channel": "x", "manage": ["kazw"]}]}`))
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(pol, nil)
	boot := auth.ParseBootstrapSuperAdmins("kazw")

	super, err := isSuperAdminIdentity(store, boot, rel, eve)
	require.NoError(t, err)
	require.False(t, super)
	require.False(t, rel.Current().HoldsEverything(targetPerson(*eve)))
	require.Equal(t, "user", policyRole(rel.Current(), boot, eve, nil))
	require.True(t, targetPerson(*eve).External)
	stale := *eve
	stale.Role = domain.RoleSuperAdmin
	require.True(t, subjectOf(&stale).External)
	require.Empty(t, subjectOf(&stale).Granted)

	status, err := validateRoleAssignment(store, boot, rel, domain.RoleSuperAdmin, "kazw", domain.RoleSuperAdmin)
	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, status)
}
