// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestCardErrors_OneRowPerRevisionCodeComponentAndPathAtMostTwenty(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	chID, err := s.CreateChannel("cards", true, []string{asker}, "channel")
	require.NoError(t, err)
	id, _, err := s.SendMessage(chID, asker, "card", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, s.EnsureCardRevision(id, `{"surfaceId":"main","messages":[]}`, nil))

	e := domain.CardError{Code: "VALIDATION_FAILED", ComponentID: "title", Path: "/components/0/text"}
	added, err := s.AddCardError(id, 1, e)
	require.NoError(t, err)
	require.True(t, added)
	added, err = s.AddCardError(id, 1, e)
	require.NoError(t, err)
	require.False(t, added, "the same error again is the same row")

	_, err = s.AddCardError(id, 1, domain.CardError{Code: "UNALLOWED_PARENT"})
	require.NoError(t, err)
	got, err := s.ListCardErrors(id, 1)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Contains(t, got, e)

	other, err := s.ListCardErrors(id, 2)
	require.NoError(t, err)
	require.Empty(t, other, "errors belong to one revision")

	for i := 0; i < 40; i++ {
		_, err := s.AddCardError(id, 1, domain.CardError{Code: "VALIDATION_FAILED", ComponentID: string(rune('a'+i%26)) + string(rune('a'+i/26))})
		require.NoError(t, err)
	}
	got, err = s.ListCardErrors(id, 1)
	require.NoError(t, err)
	require.Len(t, got, domain.MaxCardErrorsPerRevision)
}

func TestCardErrors_GoWithTheMessage(t *testing.T) {
	s := newTestStore(t)
	asker := upsertIdentity(t, s, "uuid-asker", "asker")
	chID, err := s.CreateChannel("cards", true, []string{asker}, "channel")
	require.NoError(t, err)
	id, _, err := s.SendMessage(chID, asker, "card", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, s.EnsureCardRevision(id, `{"surfaceId":"main","messages":[]}`, nil))
	_, err = s.AddCardError(id, 1, domain.CardError{Code: "VALIDATION_FAILED"})
	require.NoError(t, err)
	_, err = s.db.Exec("DELETE FROM messages WHERE id = $1", id)
	require.NoError(t, err)
	got, err := s.ListCardErrors(id, 1)
	require.NoError(t, err)
	require.Empty(t, got)
}
