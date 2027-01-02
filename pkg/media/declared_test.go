// SPDX-License-Identifier: Apache-2.0

package media

import "testing"

func TestDeclaredType(t *testing.T) {
	for _, tc := range []struct{ declared, filename, want string }{
		{"image/png", "a.png", "image/png"},
		{"IMAGE/PNG; x=1", "a", "image/png"},
		{"", "a.JPG", "image/jpeg"},
		{OctetStream, "clip.mp4", "video/mp4"},
		{"text/markdown", "notes.md", "text/plain"},
		{"application/pdf", "a.pdf", "application/pdf"},
		{"", "part.stl", ModelSTL},
		{"application/octet-stream", "part.STP", ModelSTEP},
		{"no such type", "a", OctetStream},
		{"", "a", OctetStream},
		// Never a page, whatever either of them says.
		{"text/html", "a.txt", OctetStream},
		{"image/png", "a.html", OctetStream},
		{"text/plain", "a.svg", OctetStream},
		{"image/svg+xml", "a", OctetStream},
		{"text/javascript", "a", OctetStream},
		{"application/xhtml+xml", "a", OctetStream},
	} {
		if got := DeclaredType(tc.declared, tc.filename); got != tc.want {
			t.Errorf("DeclaredType(%q, %q) = %q, want %q", tc.declared, tc.filename, got, tc.want)
		}
	}
	// The web app would unpack it unchecked.
	if got := DeclaredType("model/3mf", "a.3mf"); got == Model3MF {
		t.Errorf("3MF is named as a model without a check")
	}
}
