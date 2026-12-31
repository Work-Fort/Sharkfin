// SPDX-License-Identifier: Apache-2.0
package backup_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/backup"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// A restore keeps rules, cutoffs and grants, and a revoked grant stays revoked.
func TestSetupGrantsSurviveRestore(t *testing.T) {
	src := newTestStore(t)
	admin, err := src.UpsertIdentity("sub-root", "root", "Root", "user", "super_admin")
	require.NoError(t, err)
	by := domain.SetupGrantActor{ID: admin.ID, Username: "root", Kind: "user"}
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cutoff := domain.SetupGrantCutoff{DirectoryEpoch: "e", OptInAfterSeq: 3, CutoffDigest: "d"}
	_, err = src.ChangeSetupGrantRules(domain.SetupGrantChange{
		Admin: by, Key: "k", RequestHash: "h", ServicePrincipal: "flow", Operations: []string{"create"}, Enable: true, Cutoff: &cutoff, At: at,
		Response: func([]domain.SetupGrantRule, int64) (string, error) { return "{}", nil },
	})
	require.NoError(t, err)
	for _, team := range []string{"t1", "t2"} {
		ok, err := src.IssueSetupGrant(domain.SetupGrantKey{ServicePrincipal: "flow", Operation: "create", TeamID: team}, cutoff, at)
		require.NoError(t, err)
		require.True(t, ok)
	}
	revoked := domain.SetupGrantKey{ServicePrincipal: "flow", Operation: "create", TeamID: "t2"}
	_, err = src.RevokeSetupGrant(revoked, by, at)
	require.NoError(t, err)

	data, err := backup.ExportData(src)
	require.NoError(t, err)
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	var read backup.Backup
	require.NoError(t, json.Unmarshal(raw, &read))
	dst := newTestStore(t)
	require.NoError(t, backup.ImportData(dst, &read, false))

	again, err := backup.ExportData(dst)
	require.NoError(t, err)
	require.Equal(t, read.SetupGrants, func() *backup.BackupSetupGrants {
		raw, err := json.Marshal(again)
		require.NoError(t, err)
		var b backup.Backup
		require.NoError(t, json.Unmarshal(raw, &b))
		return b.SetupGrants
	}())
	require.EqualValues(t, 1, again.SetupGrants.Revision)
	ok, err := dst.IssueSetupGrant(revoked, cutoff, at)
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, dst.WipeAll())
	empty, err := backup.ExportData(dst)
	require.NoError(t, err)
	require.Nil(t, empty.SetupGrants)
}
