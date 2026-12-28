// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// Startup marks accounts from before the flag, by the configured prefixes only.
func TestStartupMarksExternalAccounts(t *testing.T) {
	for prefix, want := range map[string]map[string]bool{
		"tester:": {"tester:1": true, "TESTER:foo": false, "ext:1": false, "sub-9": false, "gone:1": true},
		"ext:":    {"tester:1": false, "ext:1": true, "EXT:1": false, "sub-9": false, "gone:1": true},
	} {
		t.Run(prefix, func(t *testing.T) {
			forEachDSN(t, func(t *testing.T, dsn string) {
				s := startTwoIssuerServer(t, dsn, "", func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
					cfg.ExtraOIDC[0].Namespace = &auth.Namespace{PrincipalPrefix: prefix, GroupPrefix: "outside:"}
					for authID := range want {
						upsert := store.UpsertIdentity
						if authID == "gone:1" { // already marked, by an issuer since removed
							upsert = store.UpsertExternalIdentity
						}
						_, err := upsert(authID, "user-"+authID, "", "user", "user")
						require.NoError(t, err)
					}
				})
				for authID, external := range want {
					ident, err := s.store.GetIdentityByUsername("user-" + authID)
					require.NoError(t, err)
					require.Equal(t, external, ident.External, authID)
				}
			})
		})
	}
}

// Without a current team list from Hive nobody can tell whether a new name is an
// agent's, so only accounts that already have their name get in.
func TestExternalSignInWithoutTeamList(t *testing.T) {
	king := domain.Team{ID: "1", Slug: "king", SharkfinHandle: "true-king", Members: []domain.TeamMember{
		{Kind: "agent", Principal: "mtls:true-king-lead", Username: "true-king-lead"},
	}}
	for state, saved := range map[string]*domain.TeamSnapshot{
		"none":    nil,
		"expired": {CheckedAt: time.Now().Add(-teams.MaxAge - time.Hour)},
	} {
		t.Run(state, func(t *testing.T) {
			forEachDSN(t, func(t *testing.T, dsn string) {
				hive := teamstest.New(t)
				hive.SetResponse(http.StatusBadGateway, "")
				s := startTwoIssuerServer(t, dsn, "", func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
					cfg.ExtraOIDC[0].Namespace.UsernamePrefix = ""
					_, err := store.UpsertExternalIdentity("tester:sub-old", "olga", "Olga", "user", "user")
					require.NoError(t, err)
					if saved != nil {
						require.NoError(t, store.SaveTeamSnapshot(*saved))
					}
					cfg.Hive = &hive.Config
					cfg.Hive.PollInterval = 20 * time.Millisecond
				})
				status := func(sub, name string) int {
					t.Helper()
					code, _, err := s.outsider(sub, name).do(http.MethodGet, "/api/v1/auth/session", "")
					require.NoError(t, err)
					return code
				}
				login := func(sub, name string) int {
					t.Helper()
					s.testers.user = claimsOf(sub, name)
					authorize := s.location(s.visit(testerHost, "/auth/login", ""))
					req, err := http.NewRequest(http.MethodGet, authorize.String(), nil)
					require.NoError(t, err)
					return s.visit(testerHost, s.location(s.get(req)).RequestURI(), "").StatusCode
				}
				absent := func(names ...string) {
					t.Helper()
					for _, name := range names {
						_, err := s.store.GetIdentityByUsername(name)
						require.Error(t, err, name)
					}
				}

				for _, name := range []string{"true-king-lead", "kevin"} {
					require.Equal(t, http.StatusServiceUnavailable, status("sub-new", name), name)
					require.Equal(t, http.StatusServiceUnavailable, login("sub-new", name), name)
					require.Equal(t, http.StatusServiceUnavailable, status("sub-old", name), "%s: a rename takes a new name", name)
				}
				absent("true-king-lead", "kevin")
				require.Equal(t, http.StatusOK, status("sub-old", "olga"))
				require.Equal(t, http.StatusFound, login("sub-old", "olga"))
				code, body, err := s.as(s.internal.sign(claimsOf("sub-nia", "nia"))).do(http.MethodGet, "/api/v1/auth/session", "")
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, code, "internal users aren't affected: %s", body)

				hive.SetTeams(king)
				require.Eventually(t, func() bool { return status("sub-new", "kevin") == http.StatusOK }, 10*time.Second, 20*time.Millisecond)
				require.Equal(t, http.StatusConflict, status("sub-other", "true-king-lead"))
				require.Equal(t, http.StatusConflict, login("sub-other", "true-king-lead"))
				absent("true-king-lead")
			})
		})
	}
}
