// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

var gfmParser = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

func invalidSpan(msg string) error {
	return domain.NewCustomMediaError(domain.CustomMediaInvalidSpan, msg)
}

// validateEmojiSpans checks spans against the body as it is stored: sorted,
// apart, each a :name: in plain text. The store checks the names. Nothing is
// repaired, so that all readers bind the same text.
func validateEmojiSpans(body string, spans []domain.CustomEmojiSpan) error {
	if len(spans) == 0 {
		return nil
	}
	if len(spans) > domain.MaxCustomEmojiSpans {
		return invalidSpan("there are too many custom emojis in this message")
	}
	offsets := make([]int, 0, len(body)+1) // of each code point, in bytes
	for i := range body {
		offsets = append(offsets, i)
	}
	offsets = append(offsets, len(body))

	plain := plainTextBytes(body)
	end := 0
	for _, s := range spans {
		switch {
		case s.AssetID == "":
			return invalidSpan("a span needs an asset_id")
		case s.Start < end:
			return invalidSpan("spans must be sorted and must not overlap")
		case s.End <= s.Start || s.End >= len(offsets):
			return invalidSpan("a span is empty or ends after the body")
		}
		end = s.End
		from, to := offsets[s.Start], offsets[s.End]
		name := body[from:to]
		if len(name) < 2 || name[0] != ':' || name[len(name)-1] != ':' || !domain.ValidCustomMediaName(name[1:len(name)-1]) {
			return invalidSpan("a span must cover a name and its two colons; offsets count code points")
		}
		for i := from; i < to; i++ {
			// Markdown may read underscores in a name as emphasis.
			if !plain[i] && body[i] != '_' {
				return invalidSpan("custom emojis are not possible in code and links")
			}
		}
	}
	return nil
}

// plainTextBytes marks the bytes of a GFM body that are shown as text: not
// code, HTML, URLs or the description of an image.
func plainTextBytes(body string) []bool {
	src := []byte(body)
	plain := make([]bool, len(src))
	_ = ast.Walk(gfmParser.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.CodeSpan, *ast.Image:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			for i := n.Segment.Start; i < n.Segment.Stop; i++ {
				plain[i] = true
			}
		}
		return ast.WalkContinue, nil
	})
	return plain
}
