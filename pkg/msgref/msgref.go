// SPDX-License-Identifier: Apache-2.0

// Package msgref finds the links to other messages, #channel#N and #channel/N, in
// the body of a message, and decides which of them can be resolved afterwards.
package msgref

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// Ref is a link as it is written: Channel is a name, an alias or a UUID, and Seq
// the number of the message in that channel.
type Ref struct {
	Channel string
	Seq     int64
}

var (
	// As in pkg/seqrewrite, but N has no leading zeros.
	refRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9_#/&-])#([A-Za-z0-9_-]{1,64})[#/]([1-9][0-9]*)\b`)

	gfm = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()
)

// Parse returns the links in body in the order in which they first occur, each
// once. Text in inline code and fenced code blocks is ignored.
func Parse(body string) []Ref {
	if !refRe.MatchString(body) {
		return nil
	}
	if strings.Contains(body, "`") || strings.Contains(body, "~~~") {
		body = blankCode(body)
	}
	var out []Ref
	seen := map[Ref]bool{}
	for _, m := range refRe.FindAllStringSubmatch(body, -1) {
		seq, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			continue // too large for a seq
		}
		if r := (Ref{Channel: m[1], Seq: seq}); !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// blankCode overwrites the text in inline code and fenced code blocks.
func blankCode(body string) string {
	src := []byte(body)
	out := slices.Clone(src)
	blank := func(s text.Segment) {
		for i := s.Start; i < s.Stop; i++ {
			out[i] = ' '
		}
	}
	_ = ast.Walk(gfm.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.CodeSpan:
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t, ok := c.(*ast.Text); ok {
					blank(t.Segment)
				}
			}
			return ast.WalkSkipChildren, nil
		case *ast.FencedCodeBlock:
			if n.Info != nil {
				blank(n.Info.Segment)
			}
			for i := range n.Lines().Len() {
				blank(n.Lines().At(i))
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return string(out)
}

// SeqsByChannel groups refs by how their channel is written.
func SeqsByChannel(refs []Ref) map[string][]int64 {
	out := map[string][]int64{}
	for _, r := range refs {
		out[r.Channel] = append(out[r.Channel], r.Seq)
	}
	return out
}

// Edit is what an edit of a body does to its links. Those that stay keep what they
// were resolved to, even when their channel's name leads elsewhere now.
type Edit struct {
	Added, Removed, Kept []Ref
}

// Diff compares the links of a body before and after an edit.
func Diff(before, after string) Edit {
	was, is := Parse(before), Parse(after)
	var e Edit
	for _, r := range is {
		if slices.Contains(was, r) {
			e.Kept = append(e.Kept, r)
		} else {
			e.Added = append(e.Added, r)
		}
	}
	for _, r := range was {
		if !slices.Contains(is, r) {
			e.Removed = append(e.Removed, r)
		}
	}
	return e
}

// Name is a name that leads to a channel now.
type Name struct {
	Name      string
	ChannelID int64
	// AliasSince is when an alias was recorded, which a rename does with the old
	// name. It is zero for the channel's current name.
	AliasSince time.Time
}

// History resolves links in messages from before links were stored. Sharkfin keeps
// no record of which names a channel had when, so only names that can't have led to
// another channel at that time count.
type History struct {
	names map[string]historyName
	uuids map[string]int64
}

type historyName struct {
	channelID int64
	// since is when the channel got the name, or zero if it is its first.
	since time.Time
}

// NewHistory takes every name and alias there is, and the channels by UUID in lower
// case.
func NewHistory(names []Name, uuids map[string]int64) *History {
	aliases := map[int64][]time.Time{}
	for _, n := range names {
		if !n.AliasSince.IsZero() {
			aliases[n.ChannelID] = append(aliases[n.ChannelID], n.AliasSince)
		}
	}
	for _, times := range aliases {
		slices.SortFunc(times, time.Time.Compare)
	}
	h := &History{names: make(map[string]historyName, len(names)), uuids: uuids}
	for _, n := range names {
		times := aliases[n.ChannelID]
		got := historyName{channelID: n.ChannelID}
		if n.AliasSince.IsZero() {
			// The channel took its name when it gave up the last one before it.
			if len(times) > 0 {
				got.since = times[len(times)-1]
			}
		} else {
			// An alias at the same time leaves open which one was first.
			same := 0
			for _, t := range times {
				switch cmp.Compare(t.UnixNano(), n.AliasSince.UnixNano()) {
				case -1:
					got.since = t
				case 0:
					same++
				}
			}
			if same > 1 {
				got.since = n.AliasSince
			}
		}
		h.names[n.Name] = got
	}
	return h
}

// Resolve returns the channel that a name or UUID led to at the given time, if that
// is beyond doubt.
func (h *History) Resolve(name string, at time.Time) (int64, bool) {
	if id, ok := h.uuids[strings.ToLower(name)]; ok {
		return id, true
	}
	n, ok := h.names[name]
	if !ok {
		// Aliases are kept in lower case, and found in any.
		n, ok = h.names[strings.ToLower(name)]
	}
	if !ok || (!n.since.IsZero() && !at.After(n.since)) {
		return 0, false
	}
	return n.channelID, true
}
