// SPDX-License-Identifier: Apache-2.0

package media

import (
	"path"
	"strings"
)

// DirectSniffBytes is how much of a directly uploaded picture is read to check
// what it is.
const DirectSniffBytes = 4096

// rasterTypes are the pictures whose type a direct upload can prove.
var rasterTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// IsRaster reports whether contentType is a picture that a direct upload is
// checked for, and may then be shown inline.
func IsRaster(contentType string) bool { return rasterTypes[contentType] }

// extensionTypes are for files whose type the client doesn't know.
var extensionTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".ogg": "audio/ogg",
	".wav": "audio/wav", ".flac": "audio/flac", ".m4a": "audio/mp4",
	".txt": "text/plain", ".md": "text/plain", ".markdown": "text/plain", ".log": "text/plain", ".csv": "text/csv",
	".json": "application/json", ".pdf": "application/pdf", ".zip": "application/zip", ".apk": apkType,
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
}

// directModels are the models a direct upload may be named as. A 3MF file is
// not: the web app unpacks it whole, which is only safe after SniffModel.
var directModels = map[string]string{".stl": ModelSTL, ".obj": ModelOBJ, ".step": ModelSTEP, ".stp": ModelSTEP}

// activeText are the text types that a browser runs or draws as a page.
var activeText = map[string]bool{"text/html": true, "text/xml": true, "text/javascript": true, "text/ecmascript": true, "text/css": true}

// DeclaredType returns the type of a file that nobody has read, from what the
// client says and the name. It is an allowlisted type or OctetStream. A type
// with IsRaster is only a claim to check against the content.
func DeclaredType(declared, filename string) string {
	ext := strings.ToLower(path.Ext(filename))
	switch ext {
	case ".html", ".htm", ".xhtml", ".svg", ".xml", ".js", ".mjs":
		return OctetStream
	}
	if model := directModels[ext]; model != "" {
		return model
	}
	decl := normalize(declared)
	if decl == "" || decl == OctetStream {
		decl = extensionTypes[ext]
	}
	switch {
	case InlineTypes[decl], downloadTypes[decl]:
		return decl
	case strings.HasPrefix(decl, "text/") && !activeText[decl]:
		return "text/plain"
	}
	return OctetStream
}
