// SPDX-License-Identifier: Apache-2.0
package domain

import "time"

// MessageSearchCursor is the place of a message in the order of a search.
type MessageSearchCursor struct {
	CreatedAt time.Time
	ID        int64
}

// MessageSearchQuery selects messages, newest first.
type MessageSearchQuery struct {
	IdentityID string
	// Readable reports whether the identity may read a channel, which it is a
	// member of or not. It must not use the store.
	Readable func(ch *Channel, member bool) bool
	// Channel is the current name or the UUID of the only channel; "" is all.
	Channel string
	// From is the author's current username; "" is everyone.
	From string
	// After and Before are exclusive; zero is no bound.
	After, Before time.Time
	// Tokens are the words to find, from messagesearch.Tokens; at least one.
	Tokens []string
	// Matches reports whether a message matches as the identity gets to see it.
	Matches func(m *Message) bool
	// Beyond is the last result of the page before.
	Beyond *MessageSearchCursor
	Limit  int
}

// MessageSearchHit is a message that matches, and its channel.
type MessageSearchHit struct {
	Message Message
	Channel Channel
}

// MessageSearchPage is a page of results. More reports whether others follow.
type MessageSearchPage struct {
	Hits []MessageSearchHit
	More bool
}
