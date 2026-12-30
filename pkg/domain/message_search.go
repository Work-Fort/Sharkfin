// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// MaxSnippet is the most code points of a search result's snippet.
const MaxSnippet = 240

// snippetLead is how much text a snippet shows before the word it is about.
const snippetLead = 60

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
	// Tokens are the words to find, from SearchTokens; at least one.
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

// SearchToken is a word of a text, in simple lowercase, with its place in runes.
type SearchToken struct {
	Text       string
	Start, End int
}

// SearchTokens cuts text into the words that a search compares: the longest runs
// of letters, marks and numbers of the text in NFC, without those that are only
// marks, each rune in its simple lowercase.
func SearchTokens(text string) []string {
	var out []string
	for _, t := range searchTokens([]rune(norm.NFC.String(text))) {
		out = append(out, t.Text)
	}
	return out
}

func searchTokens(text []rune) []SearchToken {
	var out []SearchToken
	start, word := -1, false
	end := func(at int) {
		if start >= 0 && word {
			lower := make([]rune, 0, at-start)
			for _, r := range text[start:at] {
				lower = append(lower, unicode.ToLower(r))
			}
			out = append(out, SearchToken{Text: string(lower), Start: start, End: at})
		}
		start, word = -1, false
	}
	for i, r := range text {
		solid := unicode.In(r, unicode.L, unicode.N)
		if !solid && !unicode.Is(unicode.M, r) {
			end(i)
			continue
		}
		if start < 0 {
			start = i
		}
		word = word || solid
	}
	end(len(text))
	return out
}

// MatchesSearch reports whether each of tokens is a word of body. None match
// nothing.
func MatchesSearch(tokens []string, body string) bool {
	if len(tokens) == 0 {
		return false
	}
	words := SearchTokens(body)
	for _, t := range tokens {
		if !slices.Contains(words, t) {
			return false
		}
	}
	return true
}

// SearchMayMatchRedaction reports whether one of tokens is a word of what stands
// for custom media that a reader may not see. Such a message can match without
// having the word in its stored body.
func SearchMayMatchRedaction(tokens []string) bool {
	for _, word := range SearchTokens(RedactedEmojiText + " " + RedactedStickerText) {
		if slices.Contains(tokens, word) {
			return true
		}
	}
	return false
}

// SearchSnippet returns the part of body around the first of its words that is in
// tokens, as plain text: in NFC, with each run of white space as one space, and
// with "…" where text was cut off.
func SearchSnippet(tokens []string, body string) string {
	text := []rune(strings.Join(strings.Fields(norm.NFC.String(body)), " "))
	if len(text) <= MaxSnippet {
		return string(text)
	}
	var hit SearchToken
	for _, t := range searchTokens(text) {
		if slices.Contains(tokens, t.Text) {
			hit = t
			break
		}
	}
	// room is how far a snippet from start on may go.
	room := func(start int) int {
		n := MaxSnippet
		if start > 0 {
			n--
		}
		if len(text)-start > n {
			n--
		}
		return min(start+n, len(text))
	}
	start := 0
	if hit.Start > snippetLead {
		// As much as fits when the text ends soon, from the start of a word.
		start = min(hit.Start-snippetLead, len(text)-MaxSnippet+1)
		for start < hit.Start && text[start-1] != ' ' {
			start++
		}
	}
	stop := room(start)
	if stop < hit.End {
		start = hit.Start
		stop = room(start)
	}
	if stop < len(text) {
		for at := stop; at >= hit.End; at-- {
			if text[at] == ' ' {
				stop = at
				break
			}
		}
	}
	out := string(text[start:stop])
	if start > 0 {
		out = "…" + out
	}
	if stop < len(text) {
		out += "…"
	}
	return out
}

// MessageSearchSource is how a store reads the messages that may match a search.
type MessageSearchSource struct {
	// Channels are the readable channels to search, by ID.
	Channels map[int64]Channel
	// Candidates returns up to n messages beyond a place, newest first: all that
	// match, and maybe others.
	Candidates func(beyond *MessageSearchCursor, n int) ([]Message, error)
	// Load fills in what Candidates leaves out of messages.
	Load func([]Message) error
}

// maxSearchBatch is the most candidates read at once.
const maxSearchBatch = 500

// Collect reads candidates until the page is full or none are left. The index only
// preselects: Collect compares the words, and leaves out what the identity can't
// see, before it counts.
func (q *MessageSearchQuery) Collect(ctx context.Context, src MessageSearchSource) (MessageSearchPage, error) {
	var page MessageSearchPage
	if len(q.Tokens) == 0 || len(src.Channels) == 0 {
		return page, nil
	}
	redaction := SearchMayMatchRedaction(q.Tokens)
	beyond, n := q.Beyond, q.Limit+1
	for {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		candidates, err := src.Candidates(beyond, n)
		if err != nil {
			return page, err
		}
		var likely []Message
		for _, m := range candidates {
			// Redacting only takes words away, but for those of its placeholders.
			if redaction || MatchesSearch(q.Tokens, m.Body) {
				likely = append(likely, m)
			}
		}
		if len(likely) > 0 {
			if err := src.Load(likely); err != nil {
				return page, err
			}
		}
		for i := range likely {
			if !q.Matches(&likely[i]) {
				continue
			}
			if len(page.Hits) == q.Limit {
				page.More = true
				return page, nil
			}
			page.Hits = append(page.Hits, MessageSearchHit{Message: likely[i], Channel: src.Channels[likely[i].ChannelID]})
		}
		if len(candidates) < n {
			return page, nil
		}
		last := candidates[len(candidates)-1]
		beyond, n = &MessageSearchCursor{CreatedAt: last.CreatedAt, ID: last.ID}, min(max(2*n, 100), maxSearchBatch)
	}
}
