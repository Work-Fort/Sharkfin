// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
)

// Only admins and a service named by the policy read the usage ranges.
func TestUsageActivityAccess(t *testing.T) {
	const pol = `{
		"groups": {"super_admin": ["kazw"], "human": ["kazw", "nia"], "services": ["pylon", "other"]},
		"sharkfin": [{"id": "usage", "principals": ["pylon"], "capabilities": ["sharkfin:usage:view"]}]
	}`
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, pol)
		service := func(name string) credential {
			i, err := s.store.UpsertIdentity("key:"+name, name, name, "service", "bot")
			require.NoError(t, err)
			token, _, err := auth.NewSessionManager(s.store, time.Hour).CreateKey(i.ID, "api_key", nil)
			require.NoError(t, err)
			return s.as(token)
		}
		const path = "/api/v1/usage/activity"
		now := time.Now().UTC()
		window := "?window_start=" + now.Add(-24*time.Hour).Format(time.RFC3339) + "&window_end=" + now.Add(time.Hour).Format(time.RFC3339)
		get := func(c credential, query string, want int) string {
			t.Helper()
			code, body, err := c.do(http.MethodGet, path+query, "")
			require.NoError(t, err)
			require.Equal(t, want, code, body)
			return body
		}
		admin, nia := s.as(s.internal.sign(claimsOf("sub-1", "kazw"))), s.as(s.internal.sign(claimsOf("sub-nia", "nia")))
		pylon := service("pylon")

		get(s.as(""), window, http.StatusUnauthorized)
		get(s.as("not-a-token"), window, http.StatusUnauthorized)
		get(nia, window, http.StatusForbidden)
		get(s.as(s.testers.sign(claimsOf("sub-ann", "ann"))), window, http.StatusForbidden)
		get(service("other"), window, http.StatusForbidden)
		get(pylon, "", http.StatusBadRequest)

		const none = `{"chat_people_sending":"SMALL_COUNT_BUCKET_ZERO","chat_agents_sending":"SMALL_COUNT_BUCKET_ZERO"}`
		require.Equal(t, none, get(pylon, window, http.StatusOK))
		sender, err := s.store.GetIdentityByUsername("nia")
		require.NoError(t, err)
		ch, err := s.store.CreateChannel("secret", false, []string{sender.ID}, "channel")
		require.NoError(t, err)
		_, _, err = s.store.SendMessage(ch, sender.ID, "x", nil, nil, nil)
		require.NoError(t, err)
		const one = `{"chat_people_sending":"SMALL_COUNT_BUCKET_ONE_TO_FIVE","chat_agents_sending":"SMALL_COUNT_BUCKET_ZERO"}`
		require.Equal(t, one, get(pylon, window, http.StatusOK))
		require.Equal(t, one, get(admin, window, http.StatusOK))
		// The permission doesn't open anything else.
		code, _, err := pylon.do(http.MethodGet, "/api/v1/admin/identities", "")
		require.NoError(t, err)
		require.Equal(t, http.StatusForbidden, code)
	})
}
