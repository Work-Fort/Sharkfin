// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCustomContentRedact(t *testing.T) {
	open := &CustomMedia{ID: "cm_a", Kind: CustomMediaEmoji, Name: "wave"}
	secret := &CustomMedia{ID: "cm_b", Kind: CustomMediaEmoji, Name: "secret-launch"}
	sees := func(m *CustomMedia) bool { return m == open }
	body := "🚀 :secret-launch: :wave: :secret-launch:!"
	c := CustomContent{EmojiSpans: []CustomEmojiSpan{
		{Start: 2, End: 17, AssetID: "cm_b", FallbackName: "secret-launch", Media: secret},
		{Start: 18, End: 24, AssetID: "cm_a", FallbackName: "wave", Media: open},
		{Start: 25, End: 40, AssetID: "cm_b", FallbackName: "secret-launch", Media: secret},
	}}
	got, rc := c.Redact(body, sees)
	require.Equal(t, "🚀 :emoji: :wave: :emoji:!", got)
	require.Equal(t, []CustomEmojiSpan{
		{Start: 2, End: 9},
		{Start: 10, End: 16, AssetID: "cm_a", FallbackName: "wave", Media: open},
		{Start: 17, End: 24},
	}, rc.EmojiSpans)
	require.Equal(t, "secret-launch", c.EmojiSpans[0].FallbackName, "the original stays")

	got, rc = CustomContent{Sticker: secret}.Redact(":secret-launch:", sees)
	require.Equal(t, ":sticker:", got)
	require.Nil(t, rc.Sticker)
	require.True(t, rc.StickerRedacted)

	got, _ = c.Redact(body, func(*CustomMedia) bool { return true })
	require.Equal(t, body, got)
}

func TestValidCustomMediaName(t *testing.T) {
	for name, want := range map[string]bool{"wave": true, "a_b-9": true, "a": false, "Wave": false, "a b": false, "": false, "é1": false, string(make([]byte, 33)): false} {
		require.Equal(t, want, ValidCustomMediaName(name), name)
	}
}
