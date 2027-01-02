// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// PromptOutcome checks that an answer keeps its note, and that setting its
// outcome changes nothing else.
func PromptOutcome(t *testing.T, s domain.Store) {
	t.Helper()
	who, err := s.UpsertIdentity("uuid-outcome", "outcome-user", "Outcome", "user", "user")
	require.NoError(t, err)
	chID, err := s.CreateChannel("outcome", true, []string{who.ID}, "channel")
	require.NoError(t, err)
	question := func() int64 {
		id, _, err := s.SendMessage(chID, who.ID, "question", nil, nil, nil)
		require.NoError(t, err)
		return id
	}
	moved := domain.PromptOutcome{Verb: "approved", Detail: "Moved.", Steps: []domain.PromptStep{{Label: "Build", State: "current"}}}

	id := question()
	_, _, err = s.UpdatePromptOutcome(id, 0, moved)
	require.ErrorIs(t, err, domain.ErrPromptNotAnswered)
	before, _, err := s.ResolvePrompt(domain.NewPromptAnswer{MessageID: id, ResponderIdentityID: who.ID, Choices: []string{"A"}, Note: "why"}, nil)
	require.NoError(t, err)
	require.Equal(t, "why", before.Note)
	require.Nil(t, before.Outcome)
	_, _, err = s.UpdatePromptOutcome(id, before.ID+1, moved)
	require.ErrorIs(t, err, domain.ErrPromptResponseChanged)

	for _, c := range []struct {
		outcome domain.PromptOutcome
		changed bool
	}{{moved, true}, {moved, false}, {domain.PromptOutcome{Verb: "approved"}, true}} {
		got, changed, err := s.UpdatePromptOutcome(id, before.ID, c.outcome)
		require.NoError(t, err)
		require.Equal(t, c.changed, changed)
		rs, err := s.ListPromptResponses(id)
		require.NoError(t, err)
		require.Equal(t, []domain.PromptResponse{got}, rs)
		require.Equal(t, c.outcome, *got.Outcome)
		got.Outcome = nil
		require.Equal(t, before, got)
	}

	withdrawn := question()
	_, _, err = s.ResolvePrompt(domain.NewPromptAnswer{MessageID: withdrawn, ResponderIdentityID: who.ID, Withdrawn: true}, nil)
	require.NoError(t, err)
	_, _, err = s.UpdatePromptOutcome(withdrawn, 0, moved)
	require.ErrorIs(t, err, domain.ErrPromptNotAnswered)
}
