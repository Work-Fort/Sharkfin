// SPDX-License-Identifier: Apache-2.0

package media

import (
	"mime"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxFilenameBytes = 255

// maxExtBytes bounds how much of a (possibly hostile) extension is preserved
// when truncating.
const maxExtBytes = 32

// SanitizeFilename reduces an uploaded filename to a safe display name: base
// name only, no control/bidi/line-separator characters, no leading or
// trailing spaces or dots, at most 255 bytes (extension preserved where
// possible). An empty result becomes "file".
func SanitizeFilename(name string) string {
	name = strings.ToValidUTF8(name, "")
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if isUnsafeRune(r) {
			return -1
		}
		return r
	}, name)
	name = trimName(name)

	if len(name) > maxFilenameBytes {
		ext := path.Ext(name)
		if len(ext) > maxExtBytes || len(ext) == len(name) {
			ext = ""
		}
		base := truncateUTF8(strings.TrimSuffix(name, ext), maxFilenameBytes-len(ext))
		name = trimName(base) + ext
		name = trimName(name)
	}
	if name == "" {
		return "file"
	}
	return name
}

func isUnsafeRune(r rune) bool {
	switch {
	case unicode.IsControl(r): // C0, DEL, C1 (includes \t \r \n)
		return true
	case r == 0x2028, r == 0x2029: // line/paragraph separators
		return true
	case r >= 0x202A && r <= 0x202E: // bidi embeddings/overrides
		return true
	case r >= 0x2066 && r <= 0x2069: // bidi isolates
		return true
	case r == 0x200E, r == 0x200F, r == 0x061C: // LRM, RLM, ALM
		return true
	case r == 0xFEFF, r == utf8.RuneError:
		return true
	}
	return false
}

func trimName(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
}

// truncateUTF8 cuts s to at most n bytes without splitting a rune.
func truncateUTF8(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ContentDisposition builds a Content-Disposition header value. disp must be
// "inline" or "attachment" (anything else becomes "attachment"). Non-ASCII
// filenames are encoded per RFC 2231/5987 (filename*=utf-8”...).
func ContentDisposition(disp, filename string) string {
	if disp != "inline" {
		disp = "attachment"
	}
	filename = SanitizeFilename(filename)
	if v := mime.FormatMediaType(disp, map[string]string{"filename": filename}); v != "" {
		return v
	}
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, filename)
	if v := mime.FormatMediaType(disp, map[string]string{"filename": ascii}); v != "" {
		return v
	}
	return disp
}
