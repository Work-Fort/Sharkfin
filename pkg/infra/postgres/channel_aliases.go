// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"
	"sort"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type aliasQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

// aliasOwner returns the channel ID that holds alias, or 0 when none does.
func aliasOwner(q aliasQueryer, alias string) (int64, error) {
	var id int64
	err := q.QueryRow("SELECT channel_id FROM channel_aliases WHERE alias = $1", alias).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("lookup channel alias: %w", err)
	}
	return id, nil
}

// liveNameTaken reports whether any live channel's name equals alias
// case-insensitively.
func liveNameTaken(q aliasQueryer, alias string) (bool, error) {
	var n int
	if err := q.QueryRow("SELECT COUNT(*) FROM channels WHERE LOWER(name) = $1", alias).Scan(&n); err != nil {
		return false, fmt.Errorf("check live channel name: %w", err)
	}
	return n > 0, nil
}

// channelAliases returns the sorted aliases of one channel.
func channelAliases(q aliasQueryer, channelID int64) ([]string, error) {
	rows, err := q.Query("SELECT alias FROM channel_aliases WHERE channel_id = $1 ORDER BY alias", channelID)
	if err != nil {
		return nil, fmt.Errorf("list channel aliases: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, fmt.Errorf("scan channel alias: %w", err)
		}
		out = append(out, a)
	}
	sort.Strings(out)
	return out, rows.Err()
}

// aliasesByChannel returns every channel's sorted aliases keyed by channel ID.
func aliasesByChannel(q aliasQueryer) (map[int64][]string, error) {
	rows, err := q.Query("SELECT channel_id, alias FROM channel_aliases")
	if err != nil {
		return nil, fmt.Errorf("list channel aliases: %w", err)
	}
	defer rows.Close()
	out := make(map[int64][]string)
	for rows.Next() {
		var id int64
		var a string
		if err := rows.Scan(&id, &a); err != nil {
			return nil, fmt.Errorf("scan channel alias: %w", err)
		}
		out[id] = append(out[id], a)
	}
	for _, v := range out {
		sort.Strings(v)
	}
	return out, rows.Err()
}

func (s *Store) withAliases(ch *domain.Channel) (*domain.Channel, error) {
	aliases, err := channelAliases(s.db, ch.ID)
	if err != nil {
		return nil, err
	}
	ch.Aliases = aliases
	return ch, nil
}

func (s *Store) hydrateListAliases(channels []domain.ChannelWithMembership) error {
	if len(channels) == 0 {
		return nil
	}
	m, err := aliasesByChannel(s.db)
	if err != nil {
		return err
	}
	for i := range channels {
		channels[i].Aliases = m[channels[i].ID]
	}
	return nil
}

// getChannelByAlias resolves a former channel name to its live channel.
func (s *Store) getChannelByAlias(ref string) (*domain.Channel, error) {
	id, err := aliasOwner(s.db, domain.NormalizeChannelAlias(ref))
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, fmt.Errorf("%w: %s", domain.ErrChannelNotFound, ref)
	}
	return s.GetChannelByID(id)
}

// AddChannelAlias records alias as a name that resolves to channelID.
func (s *Store) AddChannelAlias(channelID int64, alias string) error {
	alias = domain.NormalizeChannelAlias(alias)
	if err := domain.ValidateChannelName(alias); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var chType string
	err = tx.QueryRow("SELECT type FROM channels WHERE id = $1 FOR UPDATE", channelID).Scan(&chType)
	if err == sql.ErrNoRows {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, channelID)
	}
	if err != nil {
		return fmt.Errorf("get channel for alias: %w", err)
	}
	if chType != "channel" {
		return domain.ErrCannotRenameDM
	}
	taken, err := liveNameTaken(tx, alias)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: %s", domain.ErrChannelExists, alias)
	}
	owner, err := aliasOwner(tx, alias)
	if err != nil {
		return err
	}
	if owner == channelID {
		return nil
	}
	if owner != 0 {
		return fmt.Errorf("%w: %s", domain.ErrChannelExists, alias)
	}
	if _, err := tx.Exec("INSERT INTO channel_aliases (alias, channel_id) VALUES ($1, $2)", alias, channelID); err != nil {
		return fmt.Errorf("insert channel alias: %w", err)
	}
	return tx.Commit()
}

// RemoveChannelAlias deletes an alias, freeing the name for reuse.
func (s *Store) RemoveChannelAlias(alias string) error {
	alias = domain.NormalizeChannelAlias(alias)
	res, err := s.db.Exec("DELETE FROM channel_aliases WHERE alias = $1", alias)
	if err != nil {
		return fmt.Errorf("delete channel alias: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete channel alias rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %s", domain.ErrChannelAliasNotFound, alias)
	}
	return nil
}

// ListChannelAliases returns all aliases ordered by channel name, then alias.
func (s *Store) ListChannelAliases() ([]domain.ChannelAlias, error) {
	rows, err := s.db.Query(`
		SELECT a.alias, a.channel_id, c.uuid, c.name, a.created_at
		FROM channel_aliases a
		JOIN channels c ON c.id = a.channel_id
		ORDER BY c.name, a.alias
	`)
	if err != nil {
		return nil, fmt.Errorf("list channel aliases: %w", err)
	}
	defer rows.Close()
	var out []domain.ChannelAlias
	for rows.Next() {
		var a domain.ChannelAlias
		if err := rows.Scan(&a.Alias, &a.ChannelID, &a.ChannelUUID, &a.ChannelName, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan channel alias: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// renameAliases keeps channel_aliases consistent inside a rename transaction:
// the target name must not be another channel's alias, a self-alias of the
// target is dropped, and the old name becomes an alias.
func renameAliases(tx *sql.Tx, id int64, oldName, newName string) error {
	newAlias := domain.NormalizeChannelAlias(newName)
	owner, err := aliasOwner(tx, newAlias)
	if err != nil {
		return err
	}
	if owner != 0 && owner != id {
		return fmt.Errorf("%w: %s", domain.ErrChannelExists, newName)
	}
	if owner == id {
		if _, err := tx.Exec("DELETE FROM channel_aliases WHERE alias = $1", newAlias); err != nil {
			return fmt.Errorf("drop self alias: %w", err)
		}
	}
	return nil
}

// recordOldNameAlias inserts the pre-rename name as an alias after the rename.
func recordOldNameAlias(tx *sql.Tx, id int64, oldName, newName string) error {
	oldAlias := domain.NormalizeChannelAlias(oldName)
	if oldAlias == domain.NormalizeChannelAlias(newName) {
		return nil
	}
	taken, err := liveNameTaken(tx, oldAlias)
	if err != nil {
		return err
	}
	if taken {
		return nil
	}
	if _, err := tx.Exec("INSERT INTO channel_aliases (alias, channel_id) VALUES ($1, $2) ON CONFLICT (alias) DO NOTHING", oldAlias, id); err != nil {
		return fmt.Errorf("record channel alias: %w", err)
	}
	return nil
}

// rejectAliasName returns ErrChannelExists when name is held as an alias.
func rejectAliasName(q aliasQueryer, name string) error {
	owner, err := aliasOwner(q, domain.NormalizeChannelAlias(name))
	if err != nil {
		return err
	}
	if owner != 0 {
		return fmt.Errorf("%w: %s", domain.ErrChannelExists, name)
	}
	return nil
}
