// SPDX-License-Identifier: Apache-2.0
package media

import (
	"fmt"
	"strings"
)

// TagInfo is the attachment metadata the CLI renders in line output.
type TagInfo struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	// Removal is set when the attachment was removed from its message.
	Removal *TagRemoval `json:"removal,omitempty"`
}

// TagRemoval says when and why an attachment was removed.
type TagRemoval struct {
	RemovedAt string `json:"removed_at"`
	Reason    string `json:"reason"`
}

var tagCollapse = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ", "[", "(", "]", ")")

// HumanSize renders a byte count compactly (e.g. 240KB, 3.4MB).
func HumanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%dKB", (n+512)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1fMB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.1fGB", float64(n)/(1024*1024*1024))
	}
}

// FormatTags renders token-lean attachment tags for line output, e.g.
// "[📎 shot.png image/png 240KB att_…]". No URLs: fetch on demand with
// `sharkfin attachment get|url`.
func FormatTags(atts []TagInfo) string {
	parts := make([]string, 0, len(atts))
	for _, a := range atts {
		if a.Removal != nil {
			parts = append(parts, fmt.Sprintf("[attachment removed: %s %s]", tagCollapse.Replace(a.Filename), a.ID))
			continue
		}
		parts = append(parts, fmt.Sprintf("[📎 %s %s %s %s]",
			tagCollapse.Replace(a.Filename), a.ContentType, HumanSize(a.SizeBytes), a.ID))
	}
	return strings.Join(parts, " ")
}

// Preview is the one-line notification body used for attachment-only messages.
func Preview(filenames []string) string {
	if len(filenames) == 0 {
		return ""
	}
	return "📎 " + strings.Join(filenames, ", ")
}

// WithTags appends attachment tags to a line body. An attachment-only
// message's server-generated preview body is replaced by the tags.
func WithTags(body string, atts []TagInfo) string {
	if len(atts) == 0 {
		return body
	}
	names := make([]string, len(atts))
	for i, a := range atts {
		names[i] = a.Filename
	}
	tags := FormatTags(atts)
	if body == "" || body == Preview(names) {
		return tags
	}
	return body + " " + tags
}
