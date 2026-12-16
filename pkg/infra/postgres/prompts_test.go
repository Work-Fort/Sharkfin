// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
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
