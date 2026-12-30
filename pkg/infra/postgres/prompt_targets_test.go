// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// TestPromptTargetsMigration upgrades a database at 062 with cards of every kind.
func TestPromptTargetsMigration(t *testing.T) {
	dsn := os.Getenv("SHARKFIN_DB")
	if dsn == "" {
		t.Skip("SHARKFIN_DB is not set")
	}
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer admin.Close()
	scratch := fmt.Sprintf("sf_mig063_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + scratch); err != nil {
		t.Skipf("cannot create scratch database: %v", err)
	}
	defer admin.Exec("DROP DATABASE IF EXISTS " + scratch + " WITH (FORCE)")
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + scratch
	db, err := sql.Open("pgx", u.String())
	require.NoError(t, err)
	defer db.Close()

	before := fstest.MapFS{}
	files, err := fs.Glob(embedMigrations, "migrations/*.sql")
	require.NoError(t, err)
	for _, f := range files {
		name := strings.TrimPrefix(f, "migrations/")
		if name[:3] > "062" {
			continue
		}
		data, err := fs.ReadFile(embedMigrations, f)
		require.NoError(t, err)
		before[name] = &fstest.MapFile{Data: data}
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, before)
	require.NoError(t, err)
	_, err = provider.Up(t.Context())
	require.NoError(t, err)
	exec := func(query string) {
		t.Helper()
		_, err := db.Exec(query)
		require.NoError(t, err, query)
	}
	for _, name := range []string{"alice", "bob"} {
		exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('id-" + name + "', 'sub-" + name + "', '" + name + "', '', 'user')")
	}
	// Someone who came after the cards, with a name that another person had before.
	exec("INSERT INTO identities (id, auth_id, username, display_name, type, created_at) VALUES ('id-recycled', 'sub-recycled', 'recycled', '', 'user', '2026-06-01 00:00:01')")
	exec("INSERT INTO channels (id, uuid, name, public, type) VALUES (1000, '6f1c1a52-6f0e-4c39-9d0b-0a4f3a1f7a01', 'old', TRUE, 'channel')")
	card := func(kind, names string) string {
		return `{"a2ui_prompt":{"kind":"` + kind + `","options":[{"id":"A"},{"id":"B"}]` + names + `}}`
	}
	for i, metadata := range []string{
		1:  card("question", `,"for":["alice"]`),
		2:  card("question", `,"for":["alice","nobody"]`),
		3:  card("question", `,"for":["nobody"]`),
		4:  card("question", ""),
		5:  card("question", `,"for":[]`),
		6:  card("checklist", `,"for":["alice"]`),
		7:  card("checklist", `,"for":["alice"]`),
		8:  card("question", `,"for":["alice"]`),
		9:  card("question", `,"for":["alice"]`),
		10: card("checklist", ""),
		11: card("other", `,"for":["alice"]`),
		12: `not JSON "a2ui_prompt"`,
		13: `{"for":["alice"],"a2ui_card":{}}`,
		14: card("question", `,"for":["recycled"]`),
		15: card("checklist", `,"for":["recycled","alice"]`),
		16: card("question", `,"for":["recycled"]`),
	} {
		if i == 0 {
			continue
		}
		exec(fmt.Sprintf("INSERT INTO messages (id, channel_id, seq, identity_id, body, metadata) VALUES (%d, 1000, %d, 'id-bob', 'Q', '%s')", i, i, metadata))
	}
	exec("UPDATE messages SET created_at = '2026-06-01 00:00:00' WHERE id IN (14, 15)")
	exec("UPDATE messages SET created_at = '2026-06-01 00:00:01' WHERE id = 16")
	exec("UPDATE identities SET created_at = '2026-01-01 00:00:00' WHERE id IN ('id-alice', 'id-bob')")
	exec("INSERT INTO channel_members (channel_id, identity_id) VALUES (1000, 'id-alice')")
	exec("INSERT INTO message_checklist_items (message_id, item_id, checked) VALUES (6, 'A', TRUE), (7, 'A', TRUE), (7, 'B', TRUE)")
	exec("INSERT INTO message_prompt_responses (message_id, responder_identity_id) VALUES (8, 'id-alice')")
	exec("INSERT INTO message_prompt_responses (message_id, responder_identity_id, withdrawn) VALUES (9, 'id-bob', TRUE)")

	require.NoError(t, runMigrations(db))

	rows, err := db.Query("SELECT message_id, position, username, COALESCE(identity_id, ''), untargeted, items FROM prompt_targets ORDER BY message_id, position")
	require.NoError(t, err)
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id, position, items int
		var username, identity string
		var untargeted bool
		require.NoError(t, rows.Scan(&id, &position, &username, &identity, &untargeted, &items))
		got = append(got, fmt.Sprintf("%d.%d %s=%s %t %d", id, position, username, identity, untargeted, items))
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []string{
		"1.0 alice=id-alice false 0",
		"2.0 alice=id-alice false 0", "2.1 nobody= false 0",
		"3.0 nobody= false 0",
		"4.0 = true 0",
		"5.0 = true 0",
		"6.0 alice=id-alice false 2",
		"7.0 alice=id-alice false 2",
		"8.0 alice=id-alice false 0",
		"9.0 alice=id-alice false 0",
		"10.0 = true 2",
		"14.0 recycled= false 0",
		"15.0 recycled= false 2", "15.1 alice=id-alice false 2",
		"16.0 recycled=id-recycled false 0",
	}, got)

	// A person who takes the name later gets none of the old cards.
	exec("INSERT INTO identities (id, auth_id, username, display_name, type) VALUES ('id-nobody', 'sub-nobody', 'nobody', '', 'user')")
	s := &Store{db: db}
	list := func(identity string, scope domain.DecisionScope) (ids []int64, open int) {
		page, err := s.ListDecisions(domain.DecisionQuery{
			IdentityID: identity, Scope: scope, Limit: 50,
			Readable: func(*domain.Channel, bool) bool { return true },
		})
		require.NoError(t, err)
		for _, d := range page.Decisions {
			ids = append(ids, d.Message.ID)
		}
		return ids, page.OpenCount
	}
	ids, open := list("id-alice", domain.DecisionsForMe)
	require.Equal(t, []int64{15, 1, 2, 6}, ids)
	require.Equal(t, 4, open)
	ids, open = list("id-alice", domain.DecisionsUntargeted)
	require.Equal(t, []int64{4, 5, 10}, ids)
	require.Equal(t, 4, open)
	// The sender has every open card once, whomever it names, and none counts.
	ids, open = list("id-bob", domain.DecisionsSent)
	require.Equal(t, []int64{14, 15, 16, 1, 2, 3, 4, 5, 6, 10}, ids)
	require.Zero(t, open)
	ids, open = list("id-recycled", domain.DecisionsForMe)
	require.Equal(t, []int64{16}, ids)
	require.Equal(t, 1, open)
	ids, open = list("id-nobody", domain.DecisionsForMe)
	require.Empty(t, ids)
	require.Zero(t, open)
}
