// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

// Restored identities must keep accepting their own sign-ins.
func TestImportKeepsSignIns(t *testing.T) {
	src, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer src.Close()
	logins := []struct{ authID, name, identType string }{
		{"sub-pat", "pat", "user"},
		{"mtls:bot", "bot", "agent"},
		{domain.AlertmanagerAuthID, domain.AlertmanagerUsername, "service"},
		{domain.HandlesBotAuthID, domain.HandlesBotUsername, "service"},
	}
	for _, l := range logins {
		_, err := src.UpsertIdentity(l.authID, l.name, l.name, l.identType, l.identType)
		require.NoError(t, err)
	}
	full, err := ExportData(src)
	require.NoError(t, err)

	// A backup from before auth IDs were exported.
	old, err := ExportData(src)
	require.NoError(t, err)
	for i := range old.Users {
		old.Users[i].AuthID = ""
	}

	for name, b := range map[string]*Backup{"current": full, "old": old} {
		t.Run(name, func(t *testing.T) {
			dst, err := sqlite.Open(":memory:")
			require.NoError(t, err)
			defer dst.Close()
			require.NoError(t, ImportData(dst, b, false))
			for _, l := range logins {
				restored, err := dst.GetIdentityByUsername(l.name)
				require.NoError(t, err)
				got, err := dst.UpsertIdentity(l.authID, l.name, l.name, l.identType, l.identType)
				if name == "old" && l.identType == "user" {
					require.ErrorIs(t, err, domain.ErrIdentityConflict, "a person's subject is unknown")
					continue
				}
				require.NoError(t, err, l.name)
				require.Equal(t, restored.ID, got.ID)
			}
		})
	}
}
