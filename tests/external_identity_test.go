// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// Outside users with sub-kevin and sub-fan are in team king. true-king-fan also
// fits the pattern for the team's own agents.
const externalPolicy = `{
	"groups": {"super_admin": ["kazw"], "human": ["nia"], "agent-operations": ["true-king-*"]},
	"channels": [
		{"channel": "king-room", "read": ["team:king", "group:human"], "write": ["team:king", "group:human"]},
		{"channel": "secret", "read": ["true-king-*", "kevin", "true-king-fan"], "manage": ["true-king-*"]}
	]
}`

func startExternalServer(t *testing.T, dsn string) *twoIssuerServer {
	return startTwoIssuerServer(t, dsn, externalPolicy, func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
		cfg.ExtraOIDC[0].Namespace = &auth.Namespace{
			PrincipalPrefix: auth.DefaultPrincipalPrefix, UsernamePrefix: auth.DefaultUsernamePrefix, GroupPrefix: auth.DefaultGroupPrefix,
		}
		cfg.BootstrapSuperAdmins = auth.ParseBootstrapSuperAdmins("boss")
		owner, err := store.UpsertIdentity("sub-owner", "owner", "Owner", "user", "user")
		require.NoError(t, err)
		_, err = store.UpsertIdentity("sub-1", "kazw", "Kaz", "user", "user")
		require.NoError(t, err)
		_, err = store.CreateMentionGroupWithMode("ops-role", owner.ID, domain.MentionGroupModeExclusive)
		require.NoError(t, err)
		for _, name := range []string{"king-room", "open"} {
			_, err = store.CreateChannel(name, true, []string{owner.ID}, "channel")
			require.NoError(t, err)
		}
		hive := teamstest.New(t)
		hive.SetTeams(domain.Team{ID: "1", Slug: "king", SharkfinHandle: "true-king", Members: []domain.TeamMember{
			{Kind: "user", Principal: "tester:sub-kevin"}, {Kind: "user", Principal: "tester:sub-fan"},
			{Kind: "agent", Principal: "mtls:true-king-lead", Username: "true-king-lead", CanHoldHandle: true},
		}})
		cfg.Hive = &hive.Config
	})
}

func (s *twoIssuerServer) outsider(sub, name string) credential {
	return s.as(s.testers.sign(map[string]any{
		"sub": sub, "preferred_username": name, "groups": []string{"admin", "super_admin", "human", "agent-operations"},
	}))
}

func TestExternalUserHasPlainUsername(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startExternalServer(t, dsn)
		kevin := s.outsider("sub-kevin", "kevin")
		require.Eventually(t, func() bool {
			code, _, err := kevin.do(http.MethodGet, "/api/v1/channels", "")
			return err == nil && code == http.StatusOK
		}, 5*time.Second, 20*time.Millisecond)
		info := s.session(http.MethodGet, kevin.token, http.StatusOK)
		require.Equal(t, "kevin", info.Identity.Username)
		require.Equal(t, "user", info.Identity.Role)
		ident := s.identityOf(kevin.token)
		require.True(t, ident.External)
		require.Equal(t, "tester:sub-kevin", ident.AuthID)

		must := func(c credential, method, path, body string) string {
			t.Helper()
			code, out, err := c.do(method, path, body)
			require.NoError(t, err)
			require.Less(t, code, 300, "%s %s: %s", method, path, out)
			return out
		}
		nia := s.as(s.internal.sign(claimsOf("sub-nia", "nia")))
		for _, c := range []credential{kevin, nia} {
			must(c, http.MethodPost, "/api/v1/channels/king-room/join", "")
		}
		require.False(t, s.identityOf(nia.token).External)
		must(nia, http.MethodPost, "/api/v1/channels/king-room/messages", `{"body":"hi @kevin"}`)
		ch, err := s.store.GetChannelByName("king-room")
		require.NoError(t, err)
		msgs, err := s.store.GetMessages(ch.ID, nil, nil, 50, nil)
		require.NoError(t, err)
		require.NotEmpty(t, msgs)
		require.Equal(t, []string{"kevin"}, msgs[len(msgs)-1].Mentions)

		// The name in a rule means somebody else, also in a session.
		session := s.as(s.session(http.MethodPost, kevin.token, http.StatusCreated).Token)
		for _, c := range []credential{kevin, session} {
			for _, channel := range []string{"secret", "open"} {
				code, body, err := c.do(http.MethodGet, "/api/v1/channels/"+channel+"/messages", "")
				require.NoError(t, err)
				require.Equal(t, http.StatusForbidden, code, body)
			}
		}
	})
}

func TestExternalUserCannotEscalateByUsername(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startExternalServer(t, dsn)
		fan := s.outsider("sub-fan", "true-king-fan")
		require.Eventually(t, func() bool {
			code, _, err := fan.do(http.MethodGet, "/api/v1/channels", "")
			return err == nil && code == http.StatusOK
		}, 5*time.Second, 20*time.Millisecond, "no access through its team")

		// Taken or reserved names, also as a rename of an existing account.
		for _, name := range []string{"kazw", "KazW", "boss", "true-king", "true-king-lead", "True-King-Lead", "king-team", "ops-role", "all", domain.HandlesBotUsername} {
			for _, sub := range []string{"sub-kevin", "sub-fan"} {
				code, body, err := s.outsider(sub, name).do(http.MethodGet, "/api/v1/auth/session", "")
				require.NoError(t, err)
				require.Equal(t, http.StatusConflict, code, "%s: %s", name, body)
			}
		}
		s.testers.user = claimsOf("sub-kevin", "true-king-lead")
		authorize := s.location(s.visit(testerHost, "/auth/login", ""))
		req, err := http.NewRequest(http.MethodGet, authorize.String(), nil)
		require.NoError(t, err)
		callback := s.location(s.get(req))
		require.Equal(t, http.StatusConflict, s.visit(testerHost, callback.RequestURI(), "").StatusCode)
		for _, name := range []string{"boss", "true-king-lead"} {
			_, err := s.store.GetIdentityByUsername(name)
			require.Error(t, err, name)
		}

		// A name that fits "true-king-*" gives none of the agents' rights.
		session := s.as(s.session(http.MethodPost, fan.token, http.StatusCreated).Token)
		require.Equal(t, "user", s.session(http.MethodGet, fan.token, http.StatusOK).Identity.Role)
		for _, c := range []credential{fan, session} {
			for _, r := range []struct{ method, path, body string }{
				{http.MethodGet, "/api/v1/channels/secret/messages", ""},
				{http.MethodPost, "/api/v1/channels/secret/join", ""},
				{http.MethodGet, "/api/v1/admin/policy", ""},
				{http.MethodGet, "/api/v1/api-keys", ""},
				{http.MethodPost, hooksPath, `{"url":"http://new.invalid/"}`},
				{http.MethodPost, "/api/v1/handles/true-king/claim", ""},
				{http.MethodPost, "/api/v1/handles/fresh/claim", ""},
			} {
				code, body, err := c.do(r.method, r.path, r.body)
				require.NoError(t, err)
				require.Equal(t, http.StatusForbidden, code, "%s %s: %s", r.method, r.path, body)
			}
			ok, body := c.ws(t).call("mention_group_create", map[string]string{"slug": "mine"})
			require.False(t, ok, body)
			ok, body = c.mcp(t)("mention_group_create", map[string]any{"slug": "mine"})
			require.False(t, ok, body)
			ok, body = c.ws(t).call("dm_open", map[string]string{"username": "kazw"})
			require.False(t, ok, body)
			_, list := c.ws(t).call("user_list", nil)
			require.False(t, strings.Contains(list, `"kazw"`), list)
		}
	})
}
