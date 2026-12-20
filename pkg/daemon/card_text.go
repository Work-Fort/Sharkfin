// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"regexp"
	"strings"
)

// The app draws a button's label and the text of a message as Markdown, so a
// label of "[Approve](https://x)" shows only "Approve" while its text posts a
// link. A text counts as plain only when it has nothing Markdown could turn
// into something else. The web app (web/src/lib/card-action.ts) applies the
// same rule; both are tested with pkg/daemon/testdata/card_text_cases.json.
const cardMarkdownChars = "\\`*_~[]()<>#|@:&"

var (
	cardLineMarker = regexp.MustCompile(`^(?:[-+=]+|\d+[.)])(?:\s|$)`)
	cardWWW        = regexp.MustCompile(`(?i)www\.`)
)

// cardTextIsPlain reports whether s shows exactly as written when drawn as
// Markdown.
func cardTextIsPlain(s string) bool {
	if s == "" || strings.ContainsAny(s, cardMarkdownChars) || strings.ContainsAny(s, "\n\r\t") {
		return false
	}
	if s != strings.TrimLeft(s, " ") {
		return false
	}
	return !cardLineMarker.MatchString(s) && !cardWWW.MatchString(s)
}

// cleanCardText is the text as posted: line breaks kept (as \n), only the
// ends trimmed.
func cleanCardText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}
