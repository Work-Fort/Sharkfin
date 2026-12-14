// SPDX-License-Identifier: Apache-2.0

package media

import (
	"mime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeFilename(t *testing.T) {
	rlo := string(rune(0x202E))
	lri := string(rune(0x2066))
	ls := string(rune(0x2028))
	tests := []struct {
		name, in, want string
	}{
		{"plain", "photo.png", "photo.png"},
		{"unix traversal", "../../etc/passwd", "passwd"},
		{"windows path", `C:\x\y.png`, "y.png"},
		{"mixed separators", `a/b\c/d.txt`, "d.txt"},
		{"trailing slash", "dir/", "file"},
		{"dots only", "..", "file"},
		{"empty", "", "file"},
		{"spaces and dots trimmed", "  .hidden.txt. ", "hidden.txt"},
		{"crlf tab", "a\r\nb\tc.txt", "abc.txt"},
		{"nul and del", "a\x00b\x7fc.txt", "abc.txt"},
		{"c1 control", "a\u0085b.txt", "ab.txt"},
		{"bidi override", "invoice" + rlo + "gpj.exe", "invoicegpj.exe"},
		{"bidi isolate", lri + "x.png", "x.png"},
		{"line separator", "a" + ls + "b.png", "ab.png"},
		{"invalid utf8", "a\xffb.png", "ab.png"},
		{"unicode kept", "résumé 日本.pdf", "résumé 日本.pdf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeFilename(tt.in); got != tt.want {
				t.Fatalf("SanitizeFilename(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeFilenameLengthCap(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantExt string
	}{
		{"ascii long", strings.Repeat("a", 400) + ".png", ".png"},
		{"multibyte long", strings.Repeat("日", 200) + ".jpeg", ".jpeg"},
		{"no ext", strings.Repeat("é", 300), ""},
		{"huge ext dropped", "a." + strings.Repeat("x", 300), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeFilename(tt.in)
			if len(got) > 255 {
				t.Fatalf("len = %d > 255", len(got))
			}
			if !utf8.ValidString(got) {
				t.Fatalf("invalid utf8 %q", got)
			}
			if tt.wantExt != "" && !strings.HasSuffix(got, tt.wantExt) {
				t.Fatalf("extension lost: %q", got)
			}
			if len(got) < 200 {
				t.Fatalf("over-truncated to %d bytes", len(got))
			}
		})
	}
}

func TestContentDisposition(t *testing.T) {
	tests := []struct {
		name, disp, filename string
		wantDisp, wantName   string
		wantContains         string
	}{
		{"ascii attachment", "attachment", "report.pdf", "attachment", "report.pdf", `filename=report.pdf`},
		{"ascii inline quoted", "inline", "my photo.png", "inline", "my photo.png", `filename="my photo.png"`},
		{"unicode rfc5987", "attachment", "résumé.pdf", "attachment", "résumé.pdf", "filename*=utf-8''r%C3%A9sum%C3%A9.pdf"},
		{"traversal stripped", "inline", "../../x.png", "inline", "x.png", "x.png"},
		{"crlf injection", "attachment", "a\r\nSet-Cookie: x=y.txt", "attachment", "aSet-Cookie: x=y.txt", "attachment;"},
		{"quote", "attachment", `a"b.txt`, "attachment", `a"b.txt`, `filename="a\"b.txt"`},
		{"bad disp", "evil", "x.txt", "attachment", "x.txt", "attachment;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ContentDisposition(tt.disp, tt.filename)
			if strings.ContainsAny(got, "\r\n") {
				t.Fatalf("header contains CR/LF: %q", got)
			}
			if !strings.Contains(got, tt.wantContains) {
				t.Fatalf("ContentDisposition() = %q, want it to contain %q", got, tt.wantContains)
			}
			d, params, err := mime.ParseMediaType(got)
			if err != nil {
				t.Fatalf("unparseable %q: %v", got, err)
			}
			if d != tt.wantDisp || params["filename"] != tt.wantName {
				t.Fatalf("parsed (%q, %q), want (%q, %q)", d, params["filename"], tt.wantDisp, tt.wantName)
			}
		})
	}
}
