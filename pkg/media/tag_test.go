// SPDX-License-Identifier: Apache-2.0
package media

import "testing"

func TestWithTags(t *testing.T) {
	atts := []TagInfo{
		{ID: "att_1", Filename: "shot [1].png", ContentType: "image/png", SizeBytes: 240 * 1024},
		{ID: "att_2", Filename: "clip.mp4", ContentType: "video/mp4", SizeBytes: 3_500_000},
	}
	tags := "[📎 shot (1).png image/png 240KB att_1] [📎 clip.mp4 video/mp4 3.3MB att_2]"
	cases := map[string]string{
		"":                         tags,
		"📎 shot [1].png, clip.mp4": tags,
		"look":                     "look " + tags,
	}
	for body, want := range cases {
		if got := WithTags(body, atts); got != want {
			t.Errorf("WithTags(%q) = %q, want %q", body, got, want)
		}
	}
	if got := WithTags("plain", nil); got != "plain" {
		t.Errorf("no attachments: %q", got)
	}
	for n, want := range map[int64]string{512: "512B", 2048: "2KB", 5 << 30: "5.0GB"} {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}
