// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// The routes on the real server, and who gets which part of the answer.
func TestStorageUsageAccess(t *testing.T) {
	const pol = `{
		"groups": {"super_admin": ["kazw"], "human": ["kazw", "nia"], "services": ["billing"]},
		"sharkfin": [{"id": "storage", "principals": ["billing"], "capabilities": ["sharkfin:storage:view"]}]
	}`
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, pol)
		const usage = "/v1/storage/usage"
		call := func(c credential, want int) string {
			t.Helper()
			code, got, err := c.do(http.MethodGet, usage, "")
			require.NoError(t, err)
			require.Equal(t, want, code, got)
			return got
		}
		admin, nia := s.as(s.internal.sign(claimsOf("sub-1", "kazw"))), s.as(s.internal.sign(claimsOf("sub-nia", "nia")))
		svc, err := s.store.UpsertIdentity("key:billing", "billing", "billing", "service", "bot")
		require.NoError(t, err)
		token, _, err := auth.NewSessionManager(s.store, time.Hour).CreateKey(svc.ID, "api_key", nil)
		require.NoError(t, err)
		billing := s.as(token)

		call(admin, http.StatusOK)
		boss, err := s.store.GetIdentityByUsername("kazw")
		require.NoError(t, err)
		ch, err := s.store.CreateChannel("secret", false, []string{boss.ID}, "channel")
		require.NoError(t, err)
		require.NoError(t, s.store.CreateAttachment(&domain.Attachment{
			ID: "att_00000000000000000000000000000001", UploaderIdentityID: boss.ID, ChannelID: ch, Backend: "fs", ObjectKey: "media/1",
			Filename: "a.mp4", ContentType: "video/mp4", SizeBytes: 1234, SHA256: "x",
		}))
		_, _, err = s.store.SendMessageWithAttachments(ch, boss.ID, "", nil, nil, nil, []string{"att_00000000000000000000000000000001"})
		require.NoError(t, err)

		call(s.as(""), http.StatusUnauthorized)
		got := call(billing, http.StatusOK)
		require.Contains(t, got, `"live_bytes":"1234"`)
		require.NotContains(t, got, "secret")
		call(s.as(s.testers.sign(claimsOf("sub-ann", "ann"))), http.StatusForbidden) // in no group
		got = call(nia, http.StatusOK)
		require.Contains(t, got, `"fort_totals_withheld":true`)
		require.NotContains(t, got, "1234")
		require.NotContains(t, got, "secret")
		require.Contains(t, call(admin, http.StatusOK), `"name":"secret"`)
	})
}
