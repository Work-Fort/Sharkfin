// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const linkPreviewCardColumns = `c.url_hash, c.url, c.site_name, c.title, c.description, c.theme_color, c.card_type, c.image_alt,
	c.image_key, c.image_content_type, c.image_width, c.image_height, c.icon_key, c.icon_content_type, c.icon_width, c.icon_height`

// BeginLinkPreviews implements domain.LinkPreviewStore.
func (s *Store) BeginLinkPreviews(messageID int64, urls []domain.PreviewURL, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.Exec("INSERT INTO message_link_preview_state (message_id) VALUES ($1) ON CONFLICT DO NOTHING", messageID)
	if err != nil {
		return fmt.Errorf("begin link previews: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	for i, u := range urls {
		if _, err := tx.Exec("INSERT INTO message_link_previews (message_id, position, url_hash, url) VALUES ($1, $2, $3, $4)", messageID, i, u.Hash, u.URL); err != nil {
			return fmt.Errorf("store message link: %w", err)
		}
	}
	if _, err := tx.Exec(`UPDATE message_link_preview_state SET pending = TRUE WHERE message_id = $1 AND EXISTS (
			SELECT 1 FROM message_link_previews l WHERE l.message_id = $2 AND NOT EXISTS (
				SELECT 1 FROM link_preview_cache c WHERE c.url_hash = l.url_hash AND c.expires_at > $3))`,
		messageID, messageID, previewTime(now)); err != nil {
		return fmt.Errorf("begin link previews: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// previewTime is a time as the tables of link previews store it, in whole seconds,
// so that its text form sorts.
func previewTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// GetLinkPreviews implements domain.LinkPreviewStore.
func (s *Store) GetLinkPreviews(messageID int64) (domain.LinkPreviews, error) {
	msgs := []domain.Message{{ID: messageID}}
	err := loadLinkPreviews(s.db, msgs)
	return msgs[0].LinkPreviews, err
}

// loadLinkPreviews populates LinkPreviews for a slice of messages.
func loadLinkPreviews(q rowQuerier, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	index := make(map[int64]int, len(messages))
	args := make([]any, len(messages))
	ph := make([]string, len(messages))
	for i, m := range messages {
		index[m.ID], args[i], ph[i] = i, m.ID, fmt.Sprintf("$%d", i+1)
	}
	in := strings.Join(ph, ",")
	settled, err := loadLinkPreviewStates(q, messages, index, in, args)
	if err != nil || !settled {
		return err
	}
	rows, err := q.Query(`SELECT l.message_id, l.position, `+linkPreviewCardColumns+`
		FROM message_link_previews l JOIN link_preview_cache c ON c.url_hash = l.url_hash
		WHERE c.status = 'ready' AND l.message_id IN (`+in+`)
		ORDER BY l.message_id, l.position`, args...)
	if err != nil {
		return fmt.Errorf("load link previews: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p domain.LinkPreview
		if err := rows.Scan(&id, &p.Position, &p.Hash, &p.URL, &p.SiteName, &p.Title, &p.Description, &p.ThemeColor, &p.CardType, &p.ImageAlt,
			&p.Image.Key, &p.Image.ContentType, &p.Image.Width, &p.Image.Height, &p.Icon.Key, &p.Icon.ContentType, &p.Icon.Width, &p.Icon.Height); err != nil {
			return fmt.Errorf("scan link preview: %w", err)
		}
		if lp := &messages[index[id]].LinkPreviews; !lp.Pending && !lp.Removed {
			lp.Items = append(lp.Items, p)
		}
	}
	return rows.Err()
}

// loadLinkPreviewStates reports whether any of the messages may have previews.
func loadLinkPreviewStates(q rowQuerier, messages []domain.Message, index map[int64]int, in string, args []any) (settled bool, err error) {
	rows, err := q.Query("SELECT message_id, pending, removed FROM message_link_preview_state WHERE message_id IN ("+in+")", args...)
	if err != nil {
		return false, fmt.Errorf("load link preview states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var p domain.LinkPreviews
		if err := rows.Scan(&id, &p.Pending, &p.Removed); err != nil {
			return false, fmt.Errorf("scan link preview state: %w", err)
		}
		messages[index[id]].LinkPreviews = p
		settled = settled || (!p.Pending && !p.Removed)
	}
	return settled, rows.Err()
}

// ListPreviewURLs implements domain.LinkPreviewStore.
func (s *Store) ListPreviewURLs(messageID int64) ([]domain.PreviewURL, error) {
	rows, err := s.db.Query("SELECT url_hash, url FROM message_link_previews WHERE message_id = $1 ORDER BY position", messageID)
	if err != nil {
		return nil, fmt.Errorf("list message links: %w", err)
	}
	defer rows.Close()
	var out []domain.PreviewURL
	for rows.Next() {
		var u domain.PreviewURL
		if err := rows.Scan(&u.Hash, &u.URL); err != nil {
			return nil, fmt.Errorf("scan message link: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SettleLinkPreviews implements domain.LinkPreviewStore.
func (s *Store) SettleLinkPreviews(messageID int64) (bool, error) {
	res, err := s.db.Exec("UPDATE message_link_preview_state SET pending = FALSE WHERE message_id = $1 AND pending AND NOT removed", messageID)
	if err != nil {
		return false, fmt.Errorf("settle link previews: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RemoveLinkPreviews implements domain.LinkPreviewStore.
func (s *Store) RemoveLinkPreviews(messageID int64, identityID string, now time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO message_link_preview_state (message_id, pending, removed, removed_at, removed_by) VALUES ($1, FALSE, TRUE, $2, $3)
		ON CONFLICT (message_id) DO UPDATE SET pending = FALSE, removed = TRUE, removed_at = excluded.removed_at, removed_by = excluded.removed_by
		WHERE NOT message_link_preview_state.removed`, messageID, previewTime(now), identityID)
	if err != nil {
		return false, fmt.Errorf("remove link previews: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.Exec("DELETE FROM message_link_previews WHERE message_id = $1", messageID); err != nil {
		return false, fmt.Errorf("delete message links: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

// ListPendingLinkPreviews implements domain.LinkPreviewStore.
func (s *Store) ListPendingLinkPreviews(afterID int64, limit int) ([]int64, error) {
	rows, err := s.db.Query("SELECT message_id FROM message_link_preview_state WHERE pending AND message_id > $1 ORDER BY message_id LIMIT $2", afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending link previews: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan pending link previews: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LinkPreviewFresh implements domain.LinkPreviewStore.
func (s *Store) LinkPreviewFresh(hash string, now time.Time) (bool, error) {
	var fresh bool
	if err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM link_preview_cache WHERE url_hash = $1 AND expires_at > $2)", hash, previewTime(now)).Scan(&fresh); err != nil {
		return false, fmt.Errorf("find link preview: %w", err)
	}
	return fresh, nil
}

// SaveLinkPreview implements domain.LinkPreviewStore.
func (s *Store) SaveLinkPreview(p domain.CachedLinkPreview) ([]string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	var status, image, icon string
	err = tx.QueryRow("SELECT status, image_key, icon_key FROM link_preview_cache WHERE url_hash = $1 FOR UPDATE", p.Hash).Scan(&status, &image, &icon)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("find link preview: %w", err)
	}
	if status == domain.LinkPreviewReady && p.Status != domain.LinkPreviewReady {
		if _, err := tx.Exec("UPDATE link_preview_cache SET expires_at = $1 WHERE url_hash = $2", previewTime(p.ExpiresAt), p.Hash); err != nil {
			return nil, fmt.Errorf("keep link preview: %w", err)
		}
		image, icon = "", ""
	} else if _, err := tx.Exec(`INSERT INTO link_preview_cache (url_hash, url, status, site_name, title, description, theme_color, card_type, image_alt,
			image_key, image_content_type, image_width, image_height, icon_key, icon_content_type, icon_width, icon_height, fetched_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
		ON CONFLICT (url_hash) DO UPDATE SET url = excluded.url, status = excluded.status, site_name = excluded.site_name, title = excluded.title,
			description = excluded.description, theme_color = excluded.theme_color, card_type = excluded.card_type, image_alt = excluded.image_alt,
			image_key = excluded.image_key, image_content_type = excluded.image_content_type, image_width = excluded.image_width, image_height = excluded.image_height,
			icon_key = excluded.icon_key, icon_content_type = excluded.icon_content_type, icon_width = excluded.icon_width, icon_height = excluded.icon_height,
			fetched_at = excluded.fetched_at, expires_at = excluded.expires_at`,
		p.Hash, p.URL, p.Status, p.SiteName, p.Title, p.Description, p.ThemeColor, p.CardType, p.ImageAlt,
		p.Image.Key, p.Image.ContentType, p.Image.Width, p.Image.Height, p.Icon.Key, p.Icon.ContentType, p.Icon.Width, p.Icon.Height,
		previewTime(p.FetchedAt), previewTime(p.ExpiresAt)); err != nil {
		return nil, fmt.Errorf("save link preview: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return previewKeys(nil, image, icon), nil
}

func previewKeys(to []string, keys ...string) []string {
	for _, k := range keys {
		if k != "" {
			to = append(to, k)
		}
	}
	return to
}

// PruneLinkPreviews implements domain.LinkPreviewStore.
func (s *Store) PruneLinkPreviews(before time.Time, limit int) (n int, unused []string, err error) {
	rows, err := s.db.Query(`DELETE FROM link_preview_cache WHERE url_hash IN (
			SELECT c.url_hash FROM link_preview_cache c WHERE c.expires_at < $1
				AND NOT EXISTS (SELECT 1 FROM message_link_previews l WHERE l.url_hash = c.url_hash)
			ORDER BY c.expires_at LIMIT $2)
		RETURNING image_key, icon_key`, previewTime(before), limit)
	if err != nil {
		return 0, nil, fmt.Errorf("prune link previews: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var image, icon string
		if err := rows.Scan(&image, &icon); err != nil {
			return n, unused, fmt.Errorf("scan pruned link preview: %w", err)
		}
		n++
		unused = previewKeys(unused, image, icon)
	}
	return n, unused, rows.Err()
}
