// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"encoding/binary"
	"mime"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// SniffLen is the number of leading bytes callers should pass to Sniff.
const SniffLen = 3072

// OctetStream is the fallback content type for anything we refuse to label.
const OctetStream = "application/octet-stream"

// InlineTypes are the content types that may be served with
// Content-Disposition: inline. Everything else is forced to download.
var InlineTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"image/avif": true,
	"video/mp4":  true,
	"video/webm": true,
	"audio/mpeg": true,
	"audio/ogg":  true,
	"audio/wav":  true,
	"audio/webm": true,
	"audio/aac":  true,
	"audio/mp4":  true,
	"audio/flac": true,
}

// downloadTypes are well-known, non-active formats whose detected type we
// keep for attachment downloads. Anything detected outside InlineTypes and
// this set is stored as application/octet-stream.
var downloadTypes = map[string]bool{
	"text/plain":                    true,
	"text/csv":                      true,
	"application/pdf":               true,
	"application/zip":               true,
	"application/gzip":              true,
	"application/x-tar":             true,
	"application/x-7z-compressed":   true,
	"application/x-bzip2":           true,
	"application/x-xz":              true,
	"application/zstd":              true,
	"application/vnd.rar":           true,
	"application/x-rar-compressed":  true,
	"application/json":              true,
	"application/msword":            true,
	"application/vnd.ms-excel":      true,
	"application/vnd.ms-powerpoint": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   true,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         true,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": true,
	"application/vnd.oasis.opendocument.text":                                   true,
	"application/vnd.oasis.opendocument.spreadsheet":                            true,
	"application/vnd.oasis.opendocument.presentation":                           true,
	"application/epub+zip": true,
	apkType:                true,
	"image/bmp":            true,
	"image/tiff":           true,
	"image/heic":           true,
	"image/heif":           true,
	"image/jxl":            true,
	"video/quicktime":      true,
	"video/x-matroska":     true,
	"audio/midi":           true,
}

// apkType is the Android package type. Android DownloadManager/WebView only
// saves a download as an installable .apk when it is served with this type;
// it is always a download, never inline.
const apkType = "application/vnd.android.package-archive"

// aliases normalizes alternate spellings of inline types.
var aliases = map[string]string{
	"audio/x-wav":        "audio/wav",
	"audio/wave":         "audio/wav",
	"audio/vnd.wave":     "audio/wav",
	"audio/x-flac":       "audio/flac",
	"application/ogg":    "audio/ogg",
	"audio/x-aac":        "audio/aac",
	"audio/x-m4a":        "audio/mp4",
	"audio/mp3":          "audio/mpeg",
	"audio/x-mpeg":       "audio/mpeg",
	"image/jpg":          "image/jpeg",
	"image/pjpeg":        "image/jpeg",
	"application/x-gzip": "application/gzip",
}

// Sniff inspects the first bytes of an upload (pass at least SniffLen bytes,
// or the whole file if shorter) together with the client's declared
// Content-Type. It returns the content type to store and whether the file may
// be served inline.
//
// Magic bytes decide the container. The declared type is consulted only to
// pick between siblings of a container that the bytes already confirmed
// (webm audio vs video, mp4 audio vs video, ogg video rejection); it can never
// promote a file to an inline type on its own.
func Sniff(head []byte, declared string) (contentType string, inline bool) {
	decl := normalize(declared)

	// AVIF first: inspect ftyp brands ourselves so detection does not depend
	// on the library's brand table.
	if isAVIF(head) {
		return "image/avif", true
	}

	if len(head) == 0 {
		return OctetStream, false
	}
	detected := normalize(mimetype.Detect(head).String())

	switch detected {
	case "video/webm", "audio/webm":
		if strings.HasPrefix(decl, "audio/") {
			return "audio/webm", true
		}
		return "video/webm", true
	case "video/mp4", "audio/mp4":
		if detected == "audio/mp4" || isAudioMP4(decl) {
			return "audio/mp4", true
		}
		return "video/mp4", true
	case "application/zip", "application/java-archive":
		// APKs are ZIPs whose Android entries may sit past the sniffed head
		// (or behind a v1 JAR signature's META-INF), so the declared type
		// picks the APK sibling once the bytes confirmed a ZIP container.
		if decl == apkType {
			return apkType, false
		}
	case "audio/ogg", "video/ogg":
		if detected == "video/ogg" || strings.HasPrefix(decl, "video/") {
			return OctetStream, false
		}
		return "audio/ogg", true
	}

	if InlineTypes[detected] {
		return detected, true
	}
	// Only allowlisted types keep their name. Everything else, active content
	// (HTML, XML, SVG, scripts) included, is an opaque download. Matching
	// active types by name first would also catch the Office Open XML types,
	// whose names contain "xml".
	if downloadTypes[detected] {
		return detected, false
	}
	return OctetStream, false
}

// normalize lowercases, strips parameters and resolves aliases.
func normalize(ct string) string {
	ct = strings.TrimSpace(ct)
	if ct == "" {
		return ""
	}
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		ct = mt
	} else if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.ToLower(strings.TrimSpace(ct))
	if a, ok := aliases[ct]; ok {
		return a
	}
	return ct
}

func isAudioMP4(decl string) bool {
	switch decl {
	case "audio/mp4", "audio/m4a", "audio/aac", "audio/mp4a-latm":
		return true
	}
	return false
}

// isAVIF parses the leading ISO-BMFF ftyp box and reports whether its major
// or compatible brands include "avif" or "avis".
func isAVIF(b []byte) bool {
	if len(b) < 16 || !bytes.Equal(b[4:8], []byte("ftyp")) {
		return false
	}
	size := int(binary.BigEndian.Uint32(b[0:4]))
	if size < 16 || size > len(b) {
		size = len(b)
	}
	isBrand := func(x []byte) bool {
		return bytes.Equal(x, []byte("avif")) || bytes.Equal(x, []byte("avis"))
	}
	if isBrand(b[8:12]) {
		return true
	}
	// b[12:16] is minor_version; compatible brands follow.
	for off := 16; off+4 <= size; off += 4 {
		if isBrand(b[off : off+4]) {
			return true
		}
	}
	return false
}
