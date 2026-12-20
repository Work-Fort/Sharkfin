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

// CardUpdatedAtKey is the metadata key the server sets when a card is
// updated: the time (RFC 3339, UTC) of the latest revision. Cards never
// updated have none. Clients cannot set it.
const CardUpdatedAtKey = "a2ui_card_updated_at"

// CardClosedKey is the metadata key the server sets (true) when the agent
// closed the card with deleteSurface: it shows its plain text and refuses
// actions. Clients cannot set it.
const CardClosedKey = "a2ui_card_closed"

// EventCardUpdated is the WebSocket event sent when an agent updates a card.
// It goes only to clients that may read the channel; it is not published on
// the bus, notifies nobody and changes neither the message text nor its
// unread state.
const EventCardUpdated = "card.updated"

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
