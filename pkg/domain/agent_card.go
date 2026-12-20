// SPDX-License-Identifier: Apache-2.0
package domain

import "encoding/json"

// AgentCardKey is the metadata key holding a card an agent sent with
// `a2ui` (validated by pkg/a2uicard). It is kept apart from PromptA2UIKey
// (Sharkfin's own question and checklist cards), so a custom card can never
// pose as a question or an answer. Clients cannot set it directly.
const AgentCardKey = "a2ui_card"

// CardForKey is the metadata key holding the usernames that may act on a
// card (its --for list). Empty or absent means anyone who can post.
const CardForKey = "a2ui_card_for"

// CardReadersKey is the metadata key the server sets when a card is sent: the
// reply_to handles whose holders may read action payloads (besides the sender
// and the actor). Cards sent before payloads were kept have no such key, and
// there only the sender and the actor may read them.
const CardReadersKey = "a2ui_card_readers"

// CardWithRevision returns card (a JSON object) with "revision" set.
func CardWithRevision(card []byte, revision int) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(card, &obj) != nil || obj == nil {
		return card
	}
	obj["revision"], _ = json.Marshal(revision)
	out, err := json.Marshal(obj)
	if err != nil {
		return card
	}
	return out
}
