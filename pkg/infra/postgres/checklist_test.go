// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestToggleChecklistItem(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	kaz := upsertIdentity(t, s, "uuid-kaz", "kaz")
	bob := upsertIdentity(t, s, "uuid-bob", "bob")
	chID, err := s.CreateChannel("ask", true, []string{asker, kaz, bob}, "channel")
	require.NoError(t, err)
	qID, _, err := s.SendMessage(chID, asker, "checklist", nil, nil, nil)
	require.NoError(t, err)

	items := []string{"A", "B"}
	toggle := func(who, username, item string, checked bool) (domain.ChecklistToggleResult, error) {
		return s.ToggleChecklistItem(domain.ChecklistToggle{
			MessageID: qID, ItemID: item, Checked: checked, ResponderIdentityID: who, ResponderUsername: username, ItemIDs: items,
			Build: func(state []domain.ChecklistItemState, done, total int) (domain.NewMessage, *domain.NewPromptAnswer, error) {
				var ans *domain.NewPromptAnswer
				if done == total {
					ans = &domain.NewPromptAnswer{MessageID: qID, Kind: domain.PromptKindChecklist, ResponderIdentityID: who, Choices: items}
				}
				return domain.NewMessage{ChannelID: chID, IdentityID: who, Body: "@asker tick", MentionIdentityIDs: []string{asker}}, ans, nil
			},
		})
	}

	res, err := toggle(kaz, "kaz", "A", true)
	require.NoError(t, err)
	require.True(t, res.Changed)
	require.Equal(t, 1, res.Done)
	require.Equal(t, 2, res.Total)
	require.NotZero(t, res.Sent.ID)
	require.Nil(t, res.Response)

	// Same state again: nothing stored, no message.
	res, err = toggle(kaz, "kaz", "A", true)
	require.NoError(t, err)
	require.False(t, res.Changed)
	require.Zero(t, res.Sent.ID)

	res, err = toggle(bob, "bob", "A", false)
	require.NoError(t, err)
	require.True(t, res.Changed)
	require.Equal(t, 0, res.Done)

	state, err := s.ListChecklistState(qID)
	require.NoError(t, err)
	require.Len(t, state, 1)
	require.False(t, state[0].Checked)
	require.Equal(t, "bob", state[0].CheckedBy)

	_, err = toggle(kaz, "kaz", "A", true)
	require.NoError(t, err)
	// History hydration.
	msgs, err := s.GetMessages(chID, nil, nil, 50, nil)
	require.NoError(t, err)
	for _, m := range msgs {
		if m.ID == qID {
			require.Len(t, m.ChecklistState, 1)
			require.True(t, m.ChecklistState[0].Checked)
		} else {
			require.Empty(t, m.ChecklistState)
		}
	}

	res, err = toggle(bob, "bob", "B", true)
	require.NoError(t, err)
	require.NotNil(t, res.Response)
	require.Equal(t, []string{"A", "B"}, res.Response.Choices)
	require.Equal(t, res.Sent.ID, *res.Response.ReplyMessageID)

	// Locked.
	_, err = toggle(kaz, "kaz", "A", false)
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
	m, err := s.GetMessageByID(qID)
	require.NoError(t, err)
	require.Len(t, m.PromptResponses, 1)
	require.Len(t, m.ChecklistState, 2)

	// A checklist locks once, also through ResolvePrompt.
	q2, _, err := s.SendMessage(chID, asker, "checklist 2", nil, nil, nil)
	require.NoError(t, err)
	_, _, err = s.ResolvePrompt(domain.NewPromptAnswer{MessageID: q2, Kind: domain.PromptKindChecklist, ResponderIdentityID: kaz}, nil)
	require.NoError(t, err)
	_, _, err = s.ResolvePrompt(domain.NewPromptAnswer{MessageID: q2, Kind: domain.PromptKindChecklist, ResponderIdentityID: bob}, nil)
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
}

func TestToggleChecklistItemConcurrentCompletion(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	kaz := upsertIdentity(t, s, "uuid-kaz", "kaz")
	chID, err := s.CreateChannel("ask", true, []string{asker, kaz}, "channel")
	require.NoError(t, err)
	qID, _, err := s.SendMessage(chID, asker, "checklist", nil, nil, nil)
	require.NoError(t, err)
	items := []string{"A", "B", "C", "D"}
	var wg sync.WaitGroup
	results := make([]domain.ChecklistToggleResult, len(items))
	errs := make([]error, len(items))
	for i, item := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = s.ToggleChecklistItem(domain.ChecklistToggle{
				MessageID: qID, ItemID: item, Checked: true, ResponderIdentityID: kaz, ResponderUsername: "kaz", ItemIDs: items,
				Build: func(_ []domain.ChecklistItemState, done, total int) (domain.NewMessage, *domain.NewPromptAnswer, error) {
					var ans *domain.NewPromptAnswer
					if done == total {
						ans = &domain.NewPromptAnswer{MessageID: qID, Kind: domain.PromptKindChecklist, ResponderIdentityID: kaz, Choices: items}
					}
					return domain.NewMessage{ChannelID: chID, IdentityID: kaz, Body: "tick"}, ans, nil
				},
			})
		}()
	}
	wg.Wait()
	completed := 0
	for i := range items {
		require.NoError(t, errs[i])
		if results[i].Response != nil {
			completed++
		}
	}
	require.Equal(t, 1, completed)
}
