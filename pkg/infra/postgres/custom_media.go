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

const customMediaColumns = `m.num, m.id, m.kind, m.scope, m.team_id, m.name, m.alt_text, m.animated, m.width, m.height, m.bytes,
	m.sha256, m.object_key, m.still_key, m.created_by, m.created_at, m.retired_at, COALESCE(cb.username, ''), COALESCE(rb.username, '')`

const customMediaFrom = ` FROM custom_media m LEFT JOIN identities cb ON cb.id = m.created_by LEFT JOIN identities rb ON rb.id = m.retired_by `

func scanCustomMedia(r rowScanner) (*domain.CustomMedia, error) {
	var m domain.CustomMedia
	var retiredAt sql.NullTime
	if err := r.Scan(&m.Num, &m.ID, &m.Kind, &m.Scope, &m.TeamID, &m.Name, &m.AltText, &m.Animated, &m.Width, &m.Height, &m.Bytes,
		&m.SHA256, &m.ObjectKey, &m.StillKey, &m.CreatedByID, &m.CreatedAt, &retiredAt, &m.CreatedBy, &m.RetiredBy); err != nil {
		return nil, err
	}
	if retiredAt.Valid {
		m.RetiredAt = &retiredAt.Time
	}
	return &m, nil
}

type rowGetter interface {
	QueryRow(query string, args ...any) *sql.Row
}

func getCustomMedia(q rowGetter, id, lock string) (*domain.CustomMedia, error) {
	m, err := scanCustomMedia(q.QueryRow("SELECT "+customMediaColumns+customMediaFrom+"WHERE m.id = $1"+lock, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrCustomMediaNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get custom media: %w", err)
	}
	return m, nil
}

// customMediaTx runs fn in a transaction that is alone in changing names and
// numbers of assets.
func (s *Store) customMediaTx(what string, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('sharkfin.custom_media'))"); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := fn(tx); err != nil {
		var refused *domain.CustomMediaError
		if errors.As(err, &refused) {
			return err
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func checkCustomMediaName(tx *sql.Tx, m *domain.CustomMedia, name string) error {
	var taken bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM custom_media WHERE scope = $1 AND team_id = $2 AND name = $3 AND retired_at IS NULL AND id != $4)",
		m.Scope, m.TeamID, name, m.ID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return domain.ErrCustomMediaName
	}
	return nil
}

// CreateCustomMedia stores an asset whose name is free, below the quota.
func (s *Store) CreateCustomMedia(m *domain.CustomMedia) error {
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	return s.customMediaTx("create custom media", func(tx *sql.Tx) error {
		if err := checkCustomMediaName(tx, m, m.Name); err != nil {
			return err
		}
		limits, err := customMediaLimits(tx)
		if err != nil {
			return err
		}
		var active int
		if err := tx.QueryRow("SELECT COUNT(*) FROM custom_media WHERE retired_at IS NULL").Scan(&active); err != nil {
			return err
		}
		if active >= limits.MaxAssets {
			return domain.ErrCustomMediaQuota
		}
		return tx.QueryRow(`INSERT INTO custom_media
			(id, kind, scope, team_id, name, alt_text, animated, width, height, bytes, sha256, object_key, still_key, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING num`,
			m.ID, m.Kind, m.Scope, m.TeamID, m.Name, m.AltText, m.Animated, m.Width, m.Height, m.Bytes, m.SHA256, m.ObjectKey, m.StillKey, m.CreatedByID, m.CreatedAt.UTC()).Scan(&m.Num)
	})
}

// GetCustomMedia returns an asset, also a retired one.
func (s *Store) GetCustomMedia(id string) (*domain.CustomMedia, error) {
	return getCustomMedia(s.db, id, "")
}

// ListCustomMedia returns assets, newest first.
func (s *Store) ListCustomMedia(f domain.CustomMediaFilter) ([]domain.CustomMedia, error) {
	where := []string{"TRUE"}
	var args []any
	arg := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "%", fmt.Sprintf("$%d", len(args))))
	}
	if f.Kind != "" {
		arg("m.kind = %", f.Kind)
	}
	if f.Query != "" {
		escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(f.Query))
		arg(`(m.name LIKE % ESCAPE '\' OR LOWER(m.alt_text) LIKE % ESCAPE '\')`, "%"+escaped+"%")
	}
	if !f.IncludeRetired {
		where = append(where, "m.retired_at IS NULL")
	}
	if f.CreatedByID != "" {
		arg("m.created_by = %", f.CreatedByID)
	}
	if a := f.Audience; a != nil {
		scopes := []string{"FALSE"}
		if a.Fort {
			scopes = append(scopes, "m.scope = 'fort'")
		}
		for _, id := range a.TeamIDs {
			args = append(args, id)
			scopes = append(scopes, fmt.Sprintf("(m.scope = 'team' AND m.team_id = %s%d)", "$", len(args)))
		}
		where = append(where, "("+strings.Join(scopes, " OR ")+")")
	}
	if f.BeforeNum > 0 {
		arg("m.num < %", f.BeforeNum)
	}
	args = append(args, f.Limit)
	rows, err := s.db.Query("SELECT "+customMediaColumns+customMediaFrom+"WHERE "+strings.Join(where, " AND ")+
		fmt.Sprintf(" ORDER BY m.num DESC LIMIT $%d", len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("list custom media: %w", err)
	}
	defer rows.Close()
	var out []domain.CustomMedia
	for rows.Next() {
		m, err := scanCustomMedia(rows)
		if err != nil {
			return nil, fmt.Errorf("scan custom media: %w", err)
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// UpdateCustomMedia changes the name and alt text of an active asset.
func (s *Store) UpdateCustomMedia(id string, name, altText *string) (m *domain.CustomMedia, changed bool, err error) {
	err = s.customMediaTx("update custom media", func(tx *sql.Tx) error {
		if m, err = getCustomMedia(tx, id, ""); err != nil {
			return err
		}
		if m.Retired() {
			return domain.ErrCustomMediaRetired
		}
		if name != nil && *name != m.Name {
			if err := checkCustomMediaName(tx, m, *name); err != nil {
				return err
			}
			m.Name, changed = *name, true
		}
		if altText != nil && *altText != m.AltText {
			m.AltText, changed = *altText, true
		}
		if !changed {
			return nil
		}
		_, err := tx.Exec("UPDATE custom_media SET name = $1, alt_text = $2 WHERE id = $3", m.Name, m.AltText, id)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return m, changed, nil
}

// RetireCustomMedia retires an asset for good.
func (s *Store) RetireCustomMedia(id, byID string) (m *domain.CustomMedia, changed bool, err error) {
	err = s.customMediaTx("retire custom media", func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE custom_media SET retired_at = $1, retired_by = $2 WHERE id = $3 AND retired_at IS NULL", time.Now().UTC(), byID, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = n > 0
		m, err = getCustomMedia(tx, id, "")
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return m, changed, nil
}

func customMediaLimits(q rowGetter) (domain.CustomMediaLimits, error) {
	var l domain.CustomMediaLimits
	err := q.QueryRow(`SELECT emoji_max_bytes, emoji_max_dimension, sticker_max_bytes, sticker_max_dimension, max_frames, max_total_pixels, max_assets
		FROM custom_media_limits WHERE id = 1`).Scan(&l.EmojiMaxBytes, &l.EmojiMaxDimension, &l.StickerMaxBytes, &l.StickerMaxDimension, &l.MaxFrames, &l.MaxTotalPixels, &l.MaxAssets)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DefaultCustomMediaLimits, nil
	}
	if err != nil {
		return l, fmt.Errorf("get custom media limits: %w", err)
	}
	return l, nil
}

// GetCustomMediaLimits returns the defaults when none are stored.
func (s *Store) GetCustomMediaLimits() (domain.CustomMediaLimits, error) {
	return customMediaLimits(s.db)
}

// SetCustomMediaLimits replaces all limits.
func (s *Store) SetCustomMediaLimits(l domain.CustomMediaLimits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT INTO custom_media_limits
		(id, emoji_max_bytes, emoji_max_dimension, sticker_max_bytes, sticker_max_dimension, max_frames, max_total_pixels, max_assets)
		VALUES (1, $1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET emoji_max_bytes = excluded.emoji_max_bytes, emoji_max_dimension = excluded.emoji_max_dimension,
			sticker_max_bytes = excluded.sticker_max_bytes, sticker_max_dimension = excluded.sticker_max_dimension,
			max_frames = excluded.max_frames, max_total_pixels = excluded.max_total_pixels, max_assets = excluded.max_assets`,
		l.EmojiMaxBytes, l.EmojiMaxDimension, l.StickerMaxBytes, l.StickerMaxDimension, l.MaxFrames, l.MaxTotalPixels, l.MaxAssets); err != nil {
		return fmt.Errorf("set custom media limits: %w", err)
	}
	return nil
}

// AddCustomReaction adds a reaction with an active custom emoji.
func (s *Store) AddCustomReaction(messageID int64, identityID, mediaID string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("add custom reaction: %w", err)
	}
	defer tx.Rollback()
	// As in AddReaction.
	if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('sharkfin.message_reactions'))"); err != nil {
		return false, fmt.Errorf("add custom reaction: %w", err)
	}
	m, err := getCustomMedia(tx, mediaID, " FOR SHARE OF m")
	if err != nil {
		return false, err
	}
	if err := domain.CheckCustomEmoji(m); err != nil {
		return false, err
	}
	res, err := tx.Exec("INSERT INTO message_reactions (message_id, identity_id, emoji, custom_emoji_id) VALUES ($1, $2, $3, $3) ON CONFLICT DO NOTHING",
		messageID, identityID, mediaID)
	if err != nil {
		return false, fmt.Errorf("add custom reaction: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("add custom reaction: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("add custom reaction: %w", err)
	}
	return n > 0, nil
}

// insertCustomContent checks and stores the custom media of a message.
func insertCustomContent(tx *sql.Tx, msgID int64, m *domain.NewMessage) error {
	known := map[string]*domain.CustomMedia{}
	if err := m.CheckCustomMedia(func(id string) (*domain.CustomMedia, error) {
		if a := known[id]; a != nil {
			return a, nil
		}
		a, err := getCustomMedia(tx, id, " FOR SHARE OF m")
		known[id] = a
		return a, err
	}); err != nil {
		return err
	}
	for _, s := range m.EmojiSpans {
		if _, err := tx.Exec("INSERT INTO message_custom_emojis (message_id, start_offset, end_offset, media_id, fallback_name) VALUES ($1, $2, $3, $4, $5)",
			msgID, s.Start, s.End, s.AssetID, s.FallbackName); err != nil {
			return fmt.Errorf("insert custom emoji: %w", err)
		}
	}
	if m.StickerID != "" {
		if _, err := tx.Exec("INSERT INTO message_stickers (message_id, media_id) VALUES ($1, $2)", msgID, m.StickerID); err != nil {
			return fmt.Errorf("insert sticker: %w", err)
		}
	}
	return nil
}

// loadCustomMedia returns the assets with these IDs.
func loadCustomMedia(q rowQuerier, ids map[string]bool) (map[string]*domain.CustomMedia, error) {
	out := make(map[string]*domain.CustomMedia, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var args []any
	var ph []string
	for id := range ids {
		args = append(args, id)
		ph = append(ph, fmt.Sprintf("$%d", len(args)))
	}
	rows, err := q.Query("SELECT "+customMediaColumns+customMediaFrom+"WHERE m.id IN ("+strings.Join(ph, ",")+")", args...)
	if err != nil {
		return nil, fmt.Errorf("load custom media: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanCustomMedia(rows)
		if err != nil {
			return nil, fmt.Errorf("scan custom media: %w", err)
		}
		out[m.ID] = m
	}
	return out, rows.Err()
}

// loadCustomContent populates the emoji spans and stickers of messages.
func loadCustomContent(q rowQuerier, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	index := make(map[int64]int, len(messages))
	args := make([]any, len(messages))
	ph := make([]string, len(messages))
	for i, m := range messages {
		index[m.ID] = i
		args[i] = m.ID
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	in := strings.Join(ph, ",")
	stickers := map[int]string{}
	ids := map[string]bool{}
	// A sticker is a row without offsets.
	rows, err := q.Query(`SELECT message_id, start_offset, end_offset, media_id, fallback_name FROM message_custom_emojis WHERE message_id IN (`+in+`)
		UNION ALL SELECT message_id, -1, -1, media_id, '' FROM message_stickers WHERE message_id IN (`+in+`)
		ORDER BY 1, 2`, args...)
	if err != nil {
		return fmt.Errorf("load custom content: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var msgID int64
		var s domain.CustomEmojiSpan
		if err := rows.Scan(&msgID, &s.Start, &s.End, &s.AssetID, &s.FallbackName); err != nil {
			return fmt.Errorf("scan custom content: %w", err)
		}
		i := index[msgID]
		ids[s.AssetID] = true
		if s.Start < 0 {
			stickers[i] = s.AssetID
		} else {
			messages[i].EmojiSpans = append(messages[i].EmojiSpans, s)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	rows.Close()
	known, err := loadCustomMedia(q, ids)
	if err != nil {
		return err
	}
	for i := range messages {
		for j := range messages[i].EmojiSpans {
			messages[i].EmojiSpans[j].Media = known[messages[i].EmojiSpans[j].AssetID]
		}
	}
	for i, id := range stickers {
		messages[i].Sticker = known[id]
	}
	return nil
}

// loadCustomContents is loadCustomContent for messages that may repeat.
func loadCustomContents(q rowQuerier, messages []domain.Message) (map[int64]domain.CustomContent, error) {
	seen := map[int64]domain.CustomContent{}
	var unique []domain.Message
	for _, m := range messages {
		if _, ok := seen[m.ID]; !ok {
			seen[m.ID] = domain.CustomContent{}
			unique = append(unique, m)
		}
	}
	if err := loadCustomContent(q, unique); err != nil {
		return nil, err
	}
	for _, m := range unique {
		seen[m.ID] = m.CustomContent
	}
	return seen, nil
}

// loadReactionMedia resolves custom reactions, whose groups have the asset's
// ID as their emoji, to its current name.
func loadReactionMedia(q rowQuerier, messages []domain.Message, ids map[string]bool) error {
	known, err := loadCustomMedia(q, ids)
	if err != nil {
		return err
	}
	for i := range messages {
		for j := range messages[i].Reactions {
			g := &messages[i].Reactions[j]
			if m := known[g.Emoji]; m != nil {
				g.Emoji, g.Custom = ":"+m.Name+":", m
			}
		}
	}
	return nil
}
