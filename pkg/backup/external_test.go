// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func TestBackupKeepsExternalAccounts(t *testing.T) {
	src, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer src.Close()
	_, err = src.UpsertIdentity("sub-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	_, err = src.UpsertExternalIdentity("guest:1", "kevin", "Kevin", "user", "user")
	require.NoError(t, err)
	b, err := ExportData(src)
	require.NoError(t, err)

	dst, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer dst.Close()
	require.NoError(t, ImportData(dst, b, false))
	for name, want := range map[string]bool{"kaz": false, "kevin": true} {
		got, err := dst.GetIdentityByUsername(name)
		require.NoError(t, err)
		require.Equal(t, want, got.External, name)
	}
}
