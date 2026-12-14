// SPDX-License-Identifier: Apache-2.0
package postgres

import "testing"

func TestGetMessagesPageCap(t *testing.T) {
	s := newTestStore(t)
	u, err := s.UpsertIdentity("uuid-limit", "limit-user", "Limit", "user", "user")
	if err != nil {
		t.Fatal(err)
	}
	ch, err := s.CreateChannel("limits", true, []string{u.ID}, "channel")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 205; i++ {
		if _, _, err := s.SendMessage(ch, u.ID, "m", nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for limit, want := range map[int]int{0: 50, 101: 101, 200: 200, 201: 200, 1000: 200} {
		msgs, err := s.GetMessages(ch, nil, nil, limit, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != want {
			t.Errorf("limit %d: got %d messages, want %d", limit, len(msgs), want)
		}
	}
}
