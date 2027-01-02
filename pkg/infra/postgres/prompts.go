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
	resp, sent, err := s.storePromptResponse(a, &reply)
	if err != nil {
		return domain.PromptResponse{}, domain.SendResult{}, err
	}
	return resp, *sent, nil
}

// ResolvePrompt stores a resolution of a question, with an optional reply
// message, in one transaction. See domain.MessageStore.
func (s *Store) ResolvePrompt(a domain.NewPromptAnswer, reply *domain.NewMessage) (domain.PromptResponse, *domain.SendResult, error) {
	return s.storePromptResponse(a, reply)
}

// storePromptResponse inserts a response (single-answer conflicts return
// domain.ErrPromptAnswered) and, when reply is set, the reply message linked
// to it, all in one transaction.
func (s *Store) storePromptResponse(a domain.NewPromptAnswer, reply *domain.NewMessage) (domain.PromptResponse, *domain.SendResult, error) {
	if a.Kind == "" {
		a.Kind = domain.PromptKindQuestion
	}
	if a.Choices == nil {
		a.Choices = []string{}
	}
	choices, err := json.Marshal(a.Choices)
	if err != nil {
		return domain.PromptResponse{}, nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return domain.PromptResponse{}, nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	respID, err := insertPromptResponseTx(tx, a, string(choices))
	if err != nil {
		return domain.PromptResponse{}, nil, err
	}
	var sent *domain.SendResult
	if reply != nil {
		msgID, seq, err := insertMessageTx(tx, *reply)
		if err != nil {
			return domain.PromptResponse{}, nil, err
		}
		if _, err := tx.Exec("UPDATE message_prompt_responses SET reply_message_id = $1 WHERE id = $2", msgID, respID); err != nil {
			return domain.PromptResponse{}, nil, fmt.Errorf("link answer: %w", err)
		}
		sent = &domain.SendResult{ID: msgID, Seq: seq}
	}
	if err := tx.Commit(); err != nil {
		return domain.PromptResponse{}, nil, fmt.Errorf("commit: %w", err)
	}
	rs, err := queryPromptResponses(s.db, "r.id = $1", respID)
	if err != nil {
		return domain.PromptResponse{}, nil, err
	}
	if len(rs) != 1 {
		return domain.PromptResponse{}, nil, fmt.Errorf("answer %d not found after insert", respID)
	}
	return rs[0], sent, nil
}

// insertPromptResponseTx inserts a response row; a conflict on the
// single-answer index returns domain.ErrPromptAnswered.
func insertPromptResponseTx(tx *sql.Tx, a domain.NewPromptAnswer, choices string) (int64, error) {
	outcome, err := encodePromptOutcome(a.Outcome)
	if err != nil {
		return 0, err
	}
	var respID int64
	err = tx.QueryRow(
		`INSERT INTO message_prompt_responses (message_id, kind, responder_identity_id, choices, other_text, withdrawn, withdraw_reason, note, outcome)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		 ON CONFLICT DO NOTHING
		 RETURNING id`,
		a.MessageID, a.Kind, a.ResponderIdentityID, choices, a.OtherText, a.Withdrawn, a.Reason, a.Note, outcome,
	).Scan(&respID)
	if err == sql.ErrNoRows {
		return 0, domain.ErrPromptAnswered
	}
	if err != nil {
		return 0, fmt.Errorf("insert answer: %w", err)
	}
	return respID, nil
}

// encodePromptOutcome is the stored form of an outcome; nil stores NULL.
func encodePromptOutcome(o *domain.PromptOutcome) (*string, error) {
	if o == nil {
		return nil, nil
	}
	b, err := json.Marshal(o)
	if err != nil {
		return nil, fmt.Errorf("encode outcome: %w", err)
	}
	s := string(b)
	return &s, nil
}

// UpdatePromptOutcome replaces the outcome of a question's answer. See
// domain.MessageStore.
func (s *Store) UpdatePromptOutcome(messageID, responseID int64, o domain.PromptOutcome) (domain.PromptResponse, bool, error) {
	outcome, err := encodePromptOutcome(&o)
	if err != nil {
		return domain.PromptResponse{}, false, err
	}
	rs, err := queryPromptResponses(s.db, "r.message_id = $1", messageID)
	if err != nil {
		return domain.PromptResponse{}, false, err
	}
	if len(rs) == 0 || rs[0].Withdrawn {
		return domain.PromptResponse{}, false, domain.ErrPromptNotAnswered
	}
	if responseID != 0 && rs[0].ID != responseID {
		return domain.PromptResponse{}, false, domain.ErrPromptResponseChanged
	}
	// The comparison is in the statement, so of two equal requests at once only
	// one counts as a change.
	res, err := s.db.Exec("UPDATE message_prompt_responses SET outcome = $1 WHERE id = $2 AND (outcome IS NULL OR outcome <> $3)", *outcome, rs[0].ID, *outcome)
	if err != nil {
		return domain.PromptResponse{}, false, fmt.Errorf("set outcome: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return domain.PromptResponse{}, false, fmt.Errorf("set outcome: %w", err)
	}
	rs[0].Outcome = &o
	return rs[0], n > 0, nil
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
	rs, err := queryPromptResponses(q, "r.message_id IN ("+strings.Join(ph, ",")+")", args...)
	if err != nil {
		return err
	}
	for _, r := range rs {
		if i, ok := idxMap[r.MessageID]; ok {
			messages[i].PromptResponses = append(messages[i].PromptResponses, r)
		}
	}
	return nil
}

// queryPromptResponses returns the responses matching where, ordered by
// message then insertion.
func queryPromptResponses(q promptQuerier, where string, args ...any) ([]domain.PromptResponse, error) {
	rows, err := q.Query(`
		SELECT r.id, r.message_id, i.username, r.choices, r.other_text, r.reply_message_id, rm.seq, r.responded_at, r.withdrawn, r.withdraw_reason, r.note, r.outcome
		FROM message_prompt_responses r
		JOIN identities i ON i.id = r.responder_identity_id
		LEFT JOIN messages rm ON rm.id = r.reply_message_id
		WHERE `+where+`
		ORDER BY r.message_id, r.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("load answers: %w", err)
	}
	defer rows.Close()
	var out []domain.PromptResponse
	for rows.Next() {
		var r domain.PromptResponse
		var choices string
		var outcome *string
		var at time.Time
		if err := rows.Scan(&r.ID, &r.MessageID, &r.Responder, &choices, &r.OtherText, &r.ReplyMessageID, &r.ReplySeq, &at, &r.Withdrawn, &r.Reason, &r.Note, &outcome); err != nil {
			return nil, fmt.Errorf("scan answer: %w", err)
		}
		r.RespondedAt = at.UTC()
		if err := json.Unmarshal([]byte(choices), &r.Choices); err != nil || r.Choices == nil {
			r.Choices = []string{}
		}
		if outcome != nil {
			if err := json.Unmarshal([]byte(*outcome), &r.Outcome); err != nil {
				return nil, fmt.Errorf("read outcome of answer %d: %w", r.ID, err)
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
