// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCardTextIsPlain_SharedCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/card_text_cases.json")
	require.NoError(t, err)
	var cases struct{ Plain, Markdown []string }
	require.NoError(t, json.Unmarshal(raw, &cases))
	for _, s := range cases.Plain {
		require.True(t, cardTextIsPlain(s), "%q is plain", s)
	}
	for _, s := range cases.Markdown {
		require.False(t, cardTextIsPlain(s), "%q is Markdown", s)
	}
}

func TestCleanCardText_KeepsLineBreaks(t *testing.T) {
	require.Equal(t, "a\n\nb  c", cleanCardText("  \r\na\r\n\nb  c \n"))
}
