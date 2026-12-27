// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"io/fs"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestCustomMedia(t *testing.T) {
	storetest.CustomMedia(t, func(t *testing.T) domain.Store { return newTestStore(t) })
}

// Going back removes the catalog and custom reactions, and leaves the others.
func TestCustomMediaMigrationDown(t *testing.T) {
	s := newTestStore(t)
	alice, err := s.UpsertIdentity("sub-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	ch, err := s.CreateChannel("migrating-down", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	m := &domain.CustomMedia{ID: "cm_1", Kind: domain.CustomMediaEmoji, Scope: domain.CustomMediaScopeFort, Name: "wave", AltText: "x", CreatedByID: alice.ID}
	require.NoError(t, s.CreateCustomMedia(m))
	id, _, err := s.SendMessage(ch, alice.ID, "hi", nil, nil, nil)
	require.NoError(t, err)
	_, err = s.AddCustomReaction(id, alice.ID, m.ID)
	require.NoError(t, err)
	_, err = s.AddReaction(id, alice.ID, "👍")
	require.NoError(t, err)

	files, err := fs.Sub(embedMigrations, "migrations")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, s.db, files)
	require.NoError(t, err)
	_, err = provider.DownTo(t.Context(), 54)
	require.NoError(t, err)
	var n int
	require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM message_reactions").Scan(&n))
	require.Equal(t, 1, n)
	_, err = provider.Up(t.Context())
	require.NoError(t, err)
	l, err := s.GetCustomMediaLimits()
	require.NoError(t, err)
	require.Equal(t, domain.DefaultCustomMediaLimits, l)
}
