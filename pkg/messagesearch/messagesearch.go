// SPDX-License-Identifier: Apache-2.0

// Package messagesearch decides which messages a search finds and what it shows
// of them. The stores' indexes only preselect.
package messagesearch

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// MaxSnippet is the most code points of a search result's snippet.
const MaxSnippet = 240

// snippetLead is how much text a snippet shows before the word it is about.
const snippetLead = 60

// token is a word of a text, in simple lowercase, with its place in runes.
type token struct {
	Text       string
	Start, End int
}

// Tokens cuts text into the words that a search compares: the longest runs
// of letters, marks and numbers of the text in NFC, without those that are only
// marks, each rune in its simple lowercase.
func Tokens(text string) []string {
	var out []string
	for _, t := range words([]rune(norm.NFC.String(text))) {
		out = append(out, t.Text)
	}
	return out
}

func words(text []rune) []token {
	var out []token
	start, word := -1, false
	end := func(at int) {
		if start >= 0 && word {
			lower := make([]rune, 0, at-start)
			for _, r := range text[start:at] {
				lower = append(lower, unicode.ToLower(r))
			}
			out = append(out, token{Text: string(lower), Start: start, End: at})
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

// Matches reports whether each of tokens is a word of body. None match
// nothing.
func Matches(tokens []string, body string) bool {
	if len(tokens) == 0 {
		return false
	}
	found := Tokens(body)
	for _, t := range tokens {
		if !slices.Contains(found, t) {
			return false
		}
	}
	return true
}

// MayMatchRedaction reports whether one of tokens is a word of what stands
// for custom media that a reader may not see. Such a message can match without
// having the word in its stored body.
func MayMatchRedaction(tokens []string) bool {
	for _, word := range Tokens(domain.RedactedEmojiText + " " + domain.RedactedStickerText) {
		if slices.Contains(tokens, word) {
			return true
		}
	}
	return false
}

// Snippet returns the part of body around the first of its words that is in
// tokens, as plain text: in NFC, with each run of white space as one space, and
// with "…" where text was cut off.
func Snippet(tokens []string, body string) string {
	text := []rune(strings.Join(strings.Fields(norm.NFC.String(body)), " "))
	if len(text) <= MaxSnippet {
		return string(text)
	}
	var hit token
	for _, t := range words(text) {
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

// Source is how a store reads the messages that may match a search.
type Source struct {
	// Channels are the readable channels to search, by ID.
	Channels map[int64]domain.Channel
	// Candidates returns up to n messages beyond a place, newest first: all that
	// match, and maybe others.
	Candidates func(beyond *domain.MessageSearchCursor, n int) ([]domain.Message, error)
	// Load fills in what Candidates leaves out of messages.
	Load func([]domain.Message) error
}

// maxSearchBatch is the most candidates read at once.
const maxSearchBatch = 500

// Collect reads candidates until the page is full or none are left. The index only
// preselects: Collect compares the words, and leaves out what the identity can't
// see, before it counts.
func Collect(ctx context.Context, q domain.MessageSearchQuery, src Source) (domain.MessageSearchPage, error) {
	var page domain.MessageSearchPage
	if len(q.Tokens) == 0 || len(src.Channels) == 0 {
		return page, nil
	}
	redaction := MayMatchRedaction(q.Tokens)
	beyond, n := q.Beyond, q.Limit+1
	for {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		candidates, err := src.Candidates(beyond, n)
		if err != nil {
			return page, err
		}
		var likely []domain.Message
		for _, m := range candidates {
			// Redacting only takes words away, but for those of its placeholders.
			if redaction || Matches(q.Tokens, m.Body) {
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
			page.Hits = append(page.Hits, domain.MessageSearchHit{Message: likely[i], Channel: src.Channels[likely[i].ChannelID]})
		}
		if len(candidates) < n {
			return page, nil
		}
		last := candidates[len(candidates)-1]
		beyond, n = &domain.MessageSearchCursor{CreatedAt: last.CreatedAt, ID: last.ID}, min(max(2*n, 100), maxSearchBatch)
	}
}
