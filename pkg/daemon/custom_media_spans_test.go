// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestValidateEmojiSpansPlainText(t *testing.T) {
	for body, ok := range map[string]bool{
		":wave:":                          true,
		"🚀é :wave: x":                     true,
		"# hi :wave:":                     true,
		"- a\n- :wave:":                   true,
		"> :wave:":                        true,
		"**bold :wave:**":                 true,
		"~~:wave:~~":                      true,
		"[:wave:](https://example.com/)":  true,
		"| a |\n|---|\n| :wave: |":        true,
		"line\n:wave:\nline":              true,
		"`:wave:`":                        false,
		"``a :wave: b``":                  false,
		"```\n:wave:\n```":                false,
		"~~~ :wave:\nx\n~~~":              false,
		"    :wave:":                      false,
		"- a\n\n      :wave:":             false,
		"[a](https://example.com/:wave:)": false,
		"[a](/x \":wave:\")":              false,
		"[a]: https://example.com/:wave:": false,
		"<https://example.com/:wave:>":    false,
		"https://example.com/:wave:x":     false,
		"![:wave:](https://example.com/)": false,
		"<b title=\":wave:\">x</b>":       false,
		"<div>\n:wave:\n</div>":           false,
	} {
		start := utf8.RuneCountInString(body[:strings.Index(body, ":wave:")])
		err := validateEmojiSpans(body, []domain.CustomEmojiSpan{{Start: start, End: start + 6, AssetID: "cm_a"}})
		if ok {
			require.NoError(t, err, "%q", body)
			continue
		}
		var ce *domain.CustomMediaError
		require.ErrorAs(t, err, &ce, "%q", body)
		require.Equal(t, domain.CustomMediaInvalidSpan, ce.Code, "%q", body)
	}
	require.NoError(t, validateEmojiSpans(":_a_:", []domain.CustomEmojiSpan{{End: 5, AssetID: "cm_a"}}), "underscores are emphasis marks here")
	require.Error(t, validateEmojiSpans(":wave:", []domain.CustomEmojiSpan{{End: 6}}), "no asset")
}
