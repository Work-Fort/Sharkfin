// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func TestBackupKeepsExternalAccounts(t *testing.T) {
	src, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer src.Close()
	_, err = src.UpsertIdentity("sub-kaz", "kaz", "Kaz", "user", "user")
	require.NoError(t, err)
	kevin, err := src.UpsertExternalIdentity("guest:1", "kevin", "Kevin", "user", "user")
	require.NoError(t, err)
	signIn := domain.ExternalSignIn{IdentityID: kevin.ID, AuthID: "guest:1", Issuer: "https://a.example", Subject: "1"}
	require.NoError(t, src.RecordExternalSignIn(signIn))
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
		if want {
			signIn.IdentityID = got.ID
		}
	}
	signIns, err := dst.ListExternalSignIns()
	require.NoError(t, err)
	require.Equal(t, []domain.ExternalSignIn{signIn}, signIns)
	require.NoError(t, ImportData(dst, b, true), "a restore over it wipes them first")
	signIns, err = dst.ListExternalSignIns()
	require.NoError(t, err)
	require.Len(t, signIns, 1)
}
