// SPDX-License-Identifier: Apache-2.0
package domain

// Forward references of a message are the later messages that link to it with
// #channel#N. The store resolves a link when it stores the text, and keeps the
// channel and the number, not the name.

// MessageReferenceQuery selects one page of the references of a message.
type MessageReferenceQuery struct {
	TargetChannelID int64
	TargetSeq       int64
	IdentityID      string
	// NewestFirst reverses the order, which is by when the messages were sent and
	// then by ID.
	NewestFirst bool
	// After is where the page before, of the same order, ended; nil starts at the
	// first message of the order.
	After *MessagePosition
	Limit int
	// Readable decides whether the identity may read ch, which it is a member of
	// or not. It runs inside the store's transaction, so it must not query the
	// store.
	Readable func(ch *Channel, member bool) bool
}

// MessagePosition is the place of a message in the order of all messages.
type MessagePosition struct {
	// SentAt is the time as the store compares it; only the store reads it.
	SentAt string
	ID     int64
}

// MessageReference is one message that links to the target, with its own channel.
type MessageReference struct {
	Message
	Channel Channel
}

// MessageReferencePage is one page of references, in the order of the query.
type MessageReferencePage struct {
	References []MessageReference
	// Next is set when more messages that the identity may read follow.
	Next *MessagePosition
}

// StoredReference is a resolved link as a backup keeps it.
type StoredReference struct {
	SourceMessageID   int64
	TargetChannelUUID string
	TargetSeq         int64
}
