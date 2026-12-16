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

type promptQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// AnswerPrompt stores an answer and its answer message in one transaction.
// See domain.MessageStore.
func (s *Store) AnswerPrompt(a domain.NewPromptAnswer, reply domain.NewMessage) (domain.PromptResponse, domain.SendResult, error) {
	if a.Kind == "" {
		a.Kind = domain.PromptKindQuestion
	}
	choices, err := json.Marshal(a.Choices)
	if err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var respID int64
	err = tx.QueryRow(
		`INSERT INTO message_prompt_responses (message_id, kind, responder_identity_id, choices, other_text)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT DO NOTHING
		 RETURNING id`,
		a.MessageID, a.Kind, a.ResponderIdentityID, string(choices), a.OtherText,
	).Scan(&respID)
	if err == sql.ErrNoRows {
		return domain.PromptResponse{}, domain.SendResult{}, domain.ErrPromptAnswered
	}
	if err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, fmt.Errorf("insert answer: %w", err)
	}
	msgID, seq, err := insertMessageTx(tx, reply)
	if err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, err
	}
	if _, err := tx.Exec("UPDATE message_prompt_responses SET reply_message_id = $1 WHERE id = $2", msgID, respID); err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, fmt.Errorf("link answer: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, fmt.Errorf("commit: %w", err)
	}
	msgs := []domain.Message{{ID: a.MessageID}}
	if err := loadPromptResponses(s.db, msgs); err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, err
	}
	for _, r := range msgs[0].PromptResponses {
		if r.ReplyMessageID != nil && *r.ReplyMessageID == msgID {
			return r, domain.SendResult{ID: msgID, Seq: seq}, nil
		}
	}
	return domain.PromptResponse{}, domain.SendResult{}, fmt.Errorf("answer %d not found after insert", respID)
}

// ListPromptResponses returns the answers to a message, oldest first.
func (s *Store) ListPromptResponses(messageID int64) ([]domain.PromptResponse, error) {
	msgs := []domain.Message{{ID: messageID}}
	if err := loadPromptResponses(s.db, msgs); err != nil {
		return nil, err
	}
	return msgs[0].PromptResponses, nil
}

// loadPromptResponses populates PromptResponses for messages.
func loadPromptResponses(q promptQuerier, messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	idxMap := make(map[int64]int, len(messages))
	args := make([]any, len(messages))
	ph := make([]string, len(messages))
	for i, m := range messages {
		idxMap[m.ID] = i
		args[i] = m.ID
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	rows, err := q.Query(`
		SELECT r.message_id, i.username, r.choices, r.other_text, r.reply_message_id, rm.seq, r.responded_at
		FROM message_prompt_responses r
		JOIN identities i ON i.id = r.responder_identity_id
		LEFT JOIN messages rm ON rm.id = r.reply_message_id
		WHERE r.message_id IN (`+strings.Join(ph, ",")+`)
		ORDER BY r.message_id, r.id`, args...)
	if err != nil {
		return fmt.Errorf("load answers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r domain.PromptResponse
		var choices string
		var at time.Time
		if err := rows.Scan(&r.MessageID, &r.Responder, &choices, &r.OtherText, &r.ReplyMessageID, &r.ReplySeq, &at); err != nil {
			return fmt.Errorf("scan answer: %w", err)
		}
		r.RespondedAt = at.UTC()
		if err := json.Unmarshal([]byte(choices), &r.Choices); err != nil || r.Choices == nil {
			r.Choices = []string{}
		}
		if i, ok := idxMap[r.MessageID]; ok {
			messages[i].PromptResponses = append(messages[i].PromptResponses, r)
		}
	}
	return rows.Err()
}
