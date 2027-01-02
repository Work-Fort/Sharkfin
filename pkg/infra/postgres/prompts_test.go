// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/storetest"
)

func TestAnswerPrompt(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	kaz := upsertIdentity(t, s, "uuid-kaz", "kaz")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	chID, err := s.CreateChannel("ask", true, []string{asker, kaz, bob}, "channel")
	require.NoError(t, err)
	qID, _, err := s.SendMessage(chID, asker, "question", nil, nil, nil)
	require.NoError(t, err)

	reply := func(who string) domain.NewMessage {
		return domain.NewMessage{ChannelID: chID, IdentityID: who, Body: "@asker Answer", MentionIdentityIDs: []string{asker}}
	}
	other := "free"
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			who := kaz
			if i%2 == 1 {
				who = bob
			}
			_, _, errs[i] = s.AnswerPrompt(domain.NewPromptAnswer{
				MessageID: qID, ResponderIdentityID: who, Choices: []string{"A"}, OtherText: &other,
			}, reply(who))
		}(i)
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else {
			require.True(t, errors.Is(err, domain.ErrPromptAnswered), err.Error())
		}
	}
	require.Equal(t, 1, won)

	rs, err := s.ListPromptResponses(qID)
	require.NoError(t, err)
	require.Len(t, rs, 1)
	require.Equal(t, []string{"A"}, rs[0].Choices)
	require.Equal(t, "free", *rs[0].OtherText)
	require.NotNil(t, rs[0].ReplySeq)

	msgs, err := s.GetMessages(chID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 2, "one question and exactly one answer message")
	require.Len(t, msgs[0].PromptResponses, 1)
	require.Equal(t, []string{"asker"}, msgs[1].Mentions)

	unread, err := s.GetUnreadMessages(asker, &chID, true, nil)
	require.NoError(t, err)
	require.Len(t, unread, 1)

	// Polls (later) allow one answer per responder.
	pID, _, err := s.SendMessage(chID, asker, "poll", nil, nil, nil)
	require.NoError(t, err)
	_, _, err = s.AnswerPrompt(domain.NewPromptAnswer{MessageID: pID, Kind: "poll", ResponderIdentityID: kaz, Choices: []string{"A"}}, reply(kaz))
	require.NoError(t, err)
	_, _, err = s.AnswerPrompt(domain.NewPromptAnswer{MessageID: pID, Kind: "poll", ResponderIdentityID: bob, Choices: []string{"B"}}, reply(bob))
	require.NoError(t, err)
	_, _, err = s.AnswerPrompt(domain.NewPromptAnswer{MessageID: pID, Kind: "poll", ResponderIdentityID: bob, Choices: []string{"A"}}, reply(bob))
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
	rs, err = s.ListPromptResponses(pID)
	require.NoError(t, err)
	require.Len(t, rs, 2)
}

func upsertIdentity(t *testing.T, s *Store, authID, username string) string {
	t.Helper()
	ident, err := s.UpsertIdentity(authID, username, username, "user", "user")
	require.NoError(t, err)
	return ident.ID
}

func TestResolvePrompt(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	kaz := upsertIdentity(t, s, "uuid-kaz", "kaz")
	flow := upsertIdentity(t, s, "uuid-flow", "flow")
	chID, err := s.CreateChannel("resolve", true, []string{asker, kaz, flow}, "channel")
	require.NoError(t, err)

	// Silent resolve: no reply message, reply_message_id stays NULL.
	q1, _, err := s.SendMessage(chID, asker, "question 1", nil, nil, nil)
	require.NoError(t, err)
	summary := "Approved in Flow"
	var wg sync.WaitGroup
	errs := make([]error, 4)
	resps := make([]domain.PromptResponse, 4)
	sents := make([]*domain.SendResult, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resps[i], sents[i], errs[i] = s.ResolvePrompt(domain.NewPromptAnswer{
				MessageID: q1, ResponderIdentityID: kaz, Choices: []string{"A"}, OtherText: &summary,
			}, nil)
		}(i)
	}
	wg.Wait()
	won := -1
	for i, err := range errs {
		if err == nil {
			require.Equal(t, -1, won, "only one resolve may win")
			won = i
		} else {
			require.ErrorIs(t, err, domain.ErrPromptAnswered)
		}
	}
	require.NotEqual(t, -1, won)
	require.Nil(t, sents[won])
	r := resps[won]
	require.Equal(t, q1, r.MessageID)
	require.Equal(t, "kaz", r.Responder)
	require.Equal(t, []string{"A"}, r.Choices)
	require.Equal(t, summary, *r.OtherText)
	require.Nil(t, r.ReplyMessageID)
	require.Nil(t, r.ReplySeq)

	msgs, err := s.GetMessages(chID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1, "silent resolve posts no message")
	require.Len(t, msgs[0].PromptResponses, 1)

	// A later answer is refused.
	_, _, err = s.AnswerPrompt(domain.NewPromptAnswer{MessageID: q1, ResponderIdentityID: kaz, Choices: []string{"B"}},
		domain.NewMessage{ChannelID: chID, IdentityID: kaz, Body: "late"})
	require.ErrorIs(t, err, domain.ErrPromptAnswered)

	// Resolve with a reply message.
	q2, _, err := s.SendMessage(chID, asker, "question 2", nil, nil, nil)
	require.NoError(t, err)
	r2, sent, err := s.ResolvePrompt(domain.NewPromptAnswer{MessageID: q2, ResponderIdentityID: kaz, Choices: []string{}},
		&domain.NewMessage{ChannelID: chID, IdentityID: flow, Body: "@asker Resolved", MentionIdentityIDs: []string{asker}})
	require.NoError(t, err)
	require.NotNil(t, sent)
	require.NotNil(t, r2.ReplyMessageID)
	require.Equal(t, sent.ID, *r2.ReplyMessageID)
	require.Equal(t, sent.Seq, *r2.ReplySeq)
	require.Equal(t, "kaz", r2.Responder)
	_, _, err = s.ResolvePrompt(domain.NewPromptAnswer{MessageID: q2, ResponderIdentityID: kaz}, nil)
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
}

func TestWithdrawPrompt(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	kaz := upsertIdentity(t, s, "uuid-kaz", "kaz")
	chID, err := s.CreateChannel("withdraw", true, []string{asker, kaz}, "channel")
	require.NoError(t, err)
	reason := "No longer needed"

	for _, kind := range []string{domain.PromptKindQuestion, domain.PromptKindChecklist} {
		qID, _, err := s.SendMessage(chID, asker, "question", nil, nil, nil)
		require.NoError(t, err)
		resp, sent, err := s.ResolvePrompt(domain.NewPromptAnswer{
			MessageID: qID, Kind: kind, ResponderIdentityID: asker, Withdrawn: true, Reason: &reason,
		}, nil)
		require.NoError(t, err)
		require.Nil(t, sent)
		require.True(t, resp.Withdrawn)
		require.Equal(t, reason, *resp.Reason)
		require.Equal(t, "asker", resp.Responder)
		require.Empty(t, resp.Choices)
		require.Nil(t, resp.OtherText)

		// An answer after the withdrawal is refused and changes nothing.
		_, _, err = s.AnswerPrompt(domain.NewPromptAnswer{MessageID: qID, Kind: kind, ResponderIdentityID: kaz, Choices: []string{"A"}},
			domain.NewMessage{ChannelID: chID, IdentityID: kaz, Body: "late"})
		require.ErrorIs(t, err, domain.ErrPromptAnswered)
		rs, err := s.ListPromptResponses(qID)
		require.NoError(t, err)
		require.Equal(t, []domain.PromptResponse{resp}, rs)
	}

	// An answered question can't be withdrawn, and an answer is not marked withdrawn.
	qID, _, err := s.SendMessage(chID, asker, "answered", nil, nil, nil)
	require.NoError(t, err)
	resp, _, err := s.AnswerPrompt(domain.NewPromptAnswer{MessageID: qID, ResponderIdentityID: kaz, Choices: []string{"A"}},
		domain.NewMessage{ChannelID: chID, IdentityID: kaz, Body: "answer"})
	require.NoError(t, err)
	require.False(t, resp.Withdrawn)
	require.Nil(t, resp.Reason)
	_, _, err = s.ResolvePrompt(domain.NewPromptAnswer{MessageID: qID, ResponderIdentityID: asker, Withdrawn: true}, nil)
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
}

func TestPromptOutcome(t *testing.T) { storetest.PromptOutcome(t, newTestStore(t)) }
