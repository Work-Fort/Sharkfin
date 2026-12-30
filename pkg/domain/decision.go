// SPDX-License-Identifier: Apache-2.0
package domain

import "errors"

// ErrInvalidDecisionCursor is returned for a cursor of another list, or none.
var ErrInvalidDecisionCursor = errors.New("invalid cursor: start again at the first page")

// Decisions are the open question and checklist cards that wait for someone, or
// that someone sent.

// DecisionScope says which open cards a DecisionQuery lists.
type DecisionScope string

const (
	// DecisionsForMe are the cards that name the identity.
	DecisionsForMe DecisionScope = "for_me"
	// DecisionsUntargeted are those that name nobody, in the channels that the
	// identity joined.
	DecisionsUntargeted DecisionScope = "untargeted"
	// DecisionsSent are those that the identity posted, whomever they are for.
	DecisionsSent DecisionScope = "sent"
)

// DecisionQuery selects one page of an identity's open cards.
type DecisionQuery struct {
	IdentityID string
	// Scope selects the cards of the page. OpenCount is that of DecisionsForMe
	// with every scope.
	Scope DecisionScope
	// After is where the page before ended; nil starts at the oldest card.
	After *DecisionCursor
	Limit int
	// Readable decides whether the identity may read ch, which it is a member of
	// or not. It runs inside the store's transaction, so it must not query the
	// store.
	Readable func(ch *Channel, member bool) bool
}

// DecisionCursor is the place of a card in the order of the list.
type DecisionCursor struct {
	// SentAt is the time as the store keeps it; only the store reads it.
	SentAt string
	ID     int64
}

// Decision is one open card with its channel.
type Decision struct {
	Message
	Channel Channel
}

// DecisionPage is one page of open cards, oldest first.
type DecisionPage struct {
	Decisions []Decision
	// OpenCount is the number of open cards that name the identity in all
	// channels it may read, whatever the page shows.
	OpenCount int
	// Next is set when more cards follow.
	Next *DecisionCursor
}

// PromptTarget is a name in the for list of a card, bound to who had it when the
// card was posted.
type PromptTarget struct {
	Username string
	// IdentityID is empty when nobody had the name.
	IdentityID string
}
