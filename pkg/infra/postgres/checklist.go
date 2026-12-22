// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ToggleChecklistItem ticks or unticks a checklist item in one transaction.
// See domain.MessageStore.
func (s *Store) ToggleChecklistItem(t domain.ChecklistToggle) (domain.ChecklistToggleResult, error) {
	var res domain.ChecklistToggleResult
	tx, err := s.db.Begin()
	if err != nil {
		return res, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Lock the checklist message so concurrent ticks of the last items
	// serialize and exactly one of them completes the checklist.
	if _, err := tx.Exec("SELECT id FROM messages WHERE id = $1 FOR UPDATE", t.MessageID); err != nil {
		return res, fmt.Errorf("lock checklist: %w", err)
	}
	var locked int
	if err := tx.QueryRow("SELECT COUNT(*) FROM message_prompt_responses WHERE message_id = $1", t.MessageID).Scan(&locked); err != nil {
		return res, fmt.Errorf("check checklist lock: %w", err)
	}
	if locked > 0 {
		return res, domain.ErrPromptAnswered
	}

	var current sql.NullBool
	err = tx.QueryRow("SELECT checked FROM message_checklist_items WHERE message_id = $1 AND item_id = $2", t.MessageID, t.ItemID).Scan(&current)
	if err != nil && err != sql.ErrNoRows {
		return res, fmt.Errorf("read checklist item: %w", err)
	}
	was := current.Valid && current.Bool
	if was == t.Checked {
		state, err := queryChecklistState(tx, "message_id = $1", t.MessageID)
		if err != nil {
			return res, err
		}
		res.State = state[t.MessageID]
		res.Total = len(t.ItemIDs)
		res.Done = countChecked(t.ItemIDs, res.State)
		return res, nil
	}

	if _, err := tx.Exec(`
		INSERT INTO message_checklist_items (message_id, item_id, checked, checked_by_id, checked_by_username, checked_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (message_id, item_id) DO UPDATE SET
			checked = excluded.checked,
			checked_by_id = excluded.checked_by_id,
			checked_by_username = excluded.checked_by_username,
			checked_at = excluded.checked_at`,
		t.MessageID, t.ItemID, t.Checked, t.ResponderIdentityID, t.ResponderUsername,
	); err != nil {
		return res, fmt.Errorf("upsert checklist item: %w", err)
	}
	state, err := queryChecklistState(tx, "message_id = $1", t.MessageID)
	if err != nil {
		return res, err
	}
	res.Changed = true
	res.State = state[t.MessageID]
	res.Total = len(t.ItemIDs)
	res.Done = countChecked(t.ItemIDs, res.State)

	reply, answer, err := t.Build(res.State, res.Done, res.Total)
	if err != nil {
		return res, err
	}
	msgID, seq, err := insertMessageTx(tx, reply)
	if err != nil {
		return res, err
	}
	res.Reply = reply
	res.Sent = domain.SendResult{ID: msgID, Seq: seq}

	var respID int64
	if answer != nil {
		if answer.Choices == nil {
			answer.Choices = []string{}
		}
		choices, err := json.Marshal(answer.Choices)
		if err != nil {
			return res, err
		}
		respID, err = insertPromptResponseTx(tx, domain.NewPromptAnswer{
			MessageID: answer.MessageID, Kind: answer.Kind, ResponderIdentityID: answer.ResponderIdentityID, OtherText: answer.OtherText,
		}, string(choices))
		if err != nil {
			return res, err
		}
		if _, err := tx.Exec("UPDATE message_prompt_responses SET reply_message_id = $1 WHERE id = $2", msgID, respID); err != nil {
			return res, fmt.Errorf("link answer: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("commit: %w", err)
	}
	if respID != 0 {
		rs, err := queryPromptResponses(s.db, "r.id = $1", respID)
		if err != nil {
			return res, err
		}
		if len(rs) != 1 {
			return res, fmt.Errorf("answer %d not found after insert", respID)
		}
		res.Response = &rs[0]
	}
	return res, nil
}

// ListChecklistState returns the item states of a checklist message.
func (s *Store) ListChecklistState(messageID int64) ([]domain.ChecklistItemState, error) {
	state, err := queryChecklistState(s.db, "message_id = $1", messageID)
	if err != nil {
		return nil, err
	}
	return state[messageID], nil
}

// loadChecklistState populates ChecklistState for messages.
func loadChecklistState(q promptQuerier, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	args := make([]any, len(messages))
	ph := make([]string, len(messages))
	for i, m := range messages {
		args[i] = m.ID
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	state, err := queryChecklistState(q, "message_id IN ("+strings.Join(ph, ",")+")", args...)
	if err != nil {
		return err
	}
	for i := range messages {
		if st, ok := state[messages[i].ID]; ok {
			messages[i].ChecklistState = st
		}
	}
	return nil
}

func queryChecklistState(q promptQuerier, where string, args ...any) (map[int64][]domain.ChecklistItemState, error) {
	rows, err := q.Query(`
		SELECT message_id, item_id, checked, checked_by_username, checked_at
		FROM message_checklist_items
		WHERE `+where+`
		ORDER BY message_id, checked_at, item_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("load checklist state: %w", err)
	}
	defer rows.Close()
	out := map[int64][]domain.ChecklistItemState{}
	for rows.Next() {
		var id int64
		var st domain.ChecklistItemState
		var at time.Time
		if err := rows.Scan(&id, &st.ItemID, &st.Checked, &st.CheckedBy, &at); err != nil {
			return nil, fmt.Errorf("scan checklist item: %w", err)
		}
		st.CheckedAt = at.UTC()
		out[id] = append(out[id], st)
	}
	return out, rows.Err()
}

func countChecked(itemIDs []string, state []domain.ChecklistItemState) int {
	valid := make(map[string]bool, len(itemIDs))
	for _, id := range itemIDs {
		valid[id] = true
	}
	n := 0
	for _, st := range state {
		if st.Checked && valid[st.ItemID] {
			n++
		}
	}
	return n
}
