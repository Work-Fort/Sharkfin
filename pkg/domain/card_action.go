// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"time"
)

// CardActionKey is the metadata key of the reply a person's action on an
// agent's card posts: {"message_id","seq","revision","action_id","name"}. It
// marks the text as written by the card's agent, not typed by the person.
// The payload the person sent is never in metadata.
const CardActionKey = "a2ui_card_action"

// Limits of cards and what is done on them.
const (
	// MaxCardRevisions is how many revisions one card may have. A
	// deleteSurface update is always accepted so an agent can close its card.
	MaxCardRevisions = 200
	// MaxCardActionPayloadBytes bounds an action's context plus data model.
	MaxCardActionPayloadBytes = 64 * 1024
	// MaxCardActionTextBytes bounds the text an action posts.
	MaxCardActionTextBytes = 2000
	// MaxCardClickIDLen bounds a click ID.
	MaxCardClickIDLen = 64
)

var (
	// ErrCardNotFound: the message carries no card.
	ErrCardNotFound = errors.New("message has no card")
	// ErrCardRevisionNotFound: no such revision of the card.
	ErrCardRevisionNotFound = errors.New("card revision not found")
	// ErrCardRevisionStale: the revision acted on is not the latest.
	ErrCardRevisionStale = errors.New("card has been updated: act on the latest revision")
	// ErrCardClosed: the agent closed the card with deleteSurface.
	ErrCardClosed = errors.New("card is closed")
	// ErrCardRevisionLimit: the card has MaxCardRevisions revisions.
	ErrCardRevisionLimit = errors.New("card has reached its limit of revisions")
	// ErrCardActionNotFound: no such action, or it may not be read.
	ErrCardActionNotFound = errors.New("card action not found")
)

// NewCard is the card of a message being sent: revision 1, and who may read
// the payloads of actions on it.
type NewCard struct {
	// Card is the validated card JSON (what metadata a2ui_card holds).
	Card string
	// ReaderIDs are the identities that may read action payloads besides the
	// sender and the actor: the holders of the card's reply_to handles now.
	ReaderIDs []string
}

// CardRevision is one stored revision of a card.
type CardRevision struct {
	MessageID int64
	Revision  int
	Card      string
	Closed    bool
	CreatedAt time.Time
}

// CardAction is what a person did on a card. Payload is private (see
// docs/a2ui-card-actions.md): it is only read through GetCardAction.
type CardAction struct {
	ID                int64
	MessageID         int64
	Revision          int
	ActorID           string
	ClickID           string
	Name              string
	SourceComponentID string
	Payload           string
	ReplyMessageID    int64
	ReplySeq          int64
	CreatedAt         time.Time
}

// CardActionInput is an action to store with RecordCardAction.
type CardActionInput struct {
	MessageID         int64
	Revision          int
	ActorID           string
	ClickID           string
	Name              string
	SourceComponentID string
	Payload           string
	// Build returns the reply to post. It runs inside the store's
	// transaction, only for a click that is stored; actionID is the new action.
	Build func(actionID int64) (NewMessage, error)
}

// CardActionResult is a stored action. Repeat is set when the same click had
// been stored before: nothing new was stored or posted.
type CardActionResult struct {
	Action CardAction
	Repeat bool
	Reply  NewMessage
	Sent   SendResult
}

// StaleCardError carries the latest revision with ErrCardRevisionStale.
type StaleCardError struct {
	Latest CardRevision
}

func (e *StaleCardError) Error() string { return ErrCardRevisionStale.Error() }
func (e *StaleCardError) Unwrap() error { return ErrCardRevisionStale }

// MaxCardErrorsPerRevision bounds the errors kept for one revision of a card.
const MaxCardErrorsPerRevision = 20

// CardError is an error a viewer's app reported for a card as the agent sent
// it. It holds no name, count, time or text: the code (from the spec's list),
// and the component ID and JSON pointer path when they exist in the revision.
type CardError struct {
	Code        string
	ComponentID string
	Path        string
}
