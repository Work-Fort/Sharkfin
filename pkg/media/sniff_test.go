// SPDX-License-Identifier: Apache-2.0

package media

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	return img
}

func encPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, testImage()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encJPEG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encGIF(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := gif.Encode(&b, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// ftyp builds an ISO-BMFF ftyp box followed by an empty mdat box.
func ftyp(major string, compat ...string) []byte {
	var b bytes.Buffer
	size := 16 + 4*len(compat)
	_ = binary.Write(&b, binary.BigEndian, uint32(size))
	b.WriteString("ftyp")
	b.WriteString(major)
	_ = binary.Write(&b, binary.BigEndian, uint32(0))
	for _, c := range compat {
		b.WriteString(c)
	}
	b.Write([]byte{0, 0, 0, 8, 'm', 'd', 'a', 't'})
	return b.Bytes()
}

func webp() []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(26))
	b.WriteString("WEBPVP8 ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(14))
	b.Write(make([]byte, 14))
	return b.Bytes()
}

func wav() []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	b.Write([]byte{1, 0, 1, 0, 0x44, 0xac, 0, 0, 0x88, 0x58, 1, 0, 2, 0, 16, 0})
	b.WriteString("data")
	b.Write([]byte{0, 0, 0, 0})
	return b.Bytes()
}

// webm builds a minimal EBML header with DocType "webm".
func webm() []byte {
	doc := []byte{0x42, 0x82, 0x84, 'w', 'e', 'b', 'm'}
	hdr := append([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x80 | byte(len(doc))}, doc...)
	return append(hdr, 0x18, 0x53, 0x80, 0x67, 0x80) // Segment
}

func ogg() []byte {
	var b bytes.Buffer
	b.WriteString("OggS")
	b.Write([]byte{0, 2})
	b.Write(make([]byte, 20))
	b.Write([]byte{1, 30})
	b.WriteString("\x01vorbis")
	b.Write(make([]byte, 23))
	return b.Bytes()
}

func oggTheora() []byte {
	var b bytes.Buffer
	b.WriteString("OggS")
	b.Write([]byte{0, 2})
	b.Write(make([]byte, 20))
	b.Write([]byte{1, 42})
	b.WriteString("\x80theora")
	b.Write(make([]byte, 35))
	return b.Bytes()
}

func pad(b []byte, n int) []byte { return append(b, make([]byte, n)...) }

func TestSniff(t *testing.T) {
	tests := []struct {
		name       string
		head       []byte
		declared   string
		wantType   string
		wantInline bool
	}{
		{"png", encPNG(t), "", "image/png", true},
		{"png declared wrong", encPNG(t), "application/pdf", "image/png", true},
		{"jpeg", encJPEG(t), "image/jpeg", "image/jpeg", true},
		{"gif", encGIF(t), "", "image/gif", true},
		{"webp", webp(), "", "image/webp", true},
		{"avif major", ftyp("avif", "mif1", "miaf"), "", "image/avif", true},
		{"avif compat", ftyp("mif1", "avif", "miaf"), "application/octet-stream", "image/avif", true},
		{"avis", ftyp("avis", "msf1"), "", "image/avif", true},
		{"mp4 isom", ftyp("isom", "isom", "iso2", "mp41"), "", "video/mp4", true},
		{"mp4 isom declared audio/mp4", ftyp("isom", "isom", "mp41"), "audio/mp4", "audio/mp4", true},
		{"mp4 isom declared audio/x-m4a", ftyp("isom", "mp41"), "audio/x-m4a", "audio/mp4", true},
		{"mp4 isom declared audio/aac", ftyp("isom", "mp41"), "audio/aac", "audio/mp4", true},
		{"m4a brand", ftyp("M4A ", "M4A ", "mp42", "isom"), "", "audio/mp4", true},
		{"webm", webm(), "", "video/webm", true},
		{"webm declared audio", webm(), "audio/webm; codecs=opus", "audio/webm", true},
		{"webm declared video", webm(), "video/webm", "video/webm", true},
		{"ogg vorbis", ogg(), "", "audio/ogg", true},
		{"ogg declared application/ogg", ogg(), "application/ogg", "audio/ogg", true},
		{"ogg declared video/ogg", ogg(), "video/ogg", OctetStream, false},
		{"ogg theora", oggTheora(), "", OctetStream, false},
		{"flac", pad([]byte("fLaC\x00\x00\x00\x22"), 40), "audio/x-flac", "audio/flac", true},
		{"wav", wav(), "audio/x-wav", "audio/wav", true},
		{"mp3 id3", pad(append([]byte("ID3\x04\x00\x00\x00\x00\x00\x0a"), 0xFF, 0xFB, 0x90, 0x64), 400), "", "audio/mpeg", true},
		{"mp3 frame sync", pad([]byte{0xFF, 0xFB, 0x90, 0x64}, 400), "", "audio/mpeg", true},
		{"adts aac", pad([]byte{0xFF, 0xF1, 0x50, 0x80, 0x02, 0x1F, 0xFC}, 64), "", "audio/aac", true},
		{"pdf", []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n1 0 obj\n<<>>\nendobj\n"), "application/pdf", "application/pdf", false},
		{"plain text", []byte("hello world\nthis is text\n"), "text/plain; charset=utf-8", "text/plain", false},
		{"svg", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "image/svg+xml", OctetStream, false},
		{"svg no prolog", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>`), "", OctetStream, false},
		{"html", []byte("<!DOCTYPE html><html><body><script>alert(1)</script></body></html>"), "text/html", OctetStream, false},
		{"html declared png", []byte("<html><script>alert(1)</script></html>"), "image/png", OctetStream, false},
		{"text declared png", []byte("just some text"), "image/png", "text/plain", false},
		{"xml", []byte(`<?xml version="1.0"?><root/>`), "", OctetStream, false},
		{"random bytes declared video/mp4", []byte{0x00, 0x01, 0x02, 0x03, 0xde, 0xad, 0xbe, 0xef}, "video/mp4", OctetStream, false},
		{"empty declared image/jpeg", nil, "image/jpeg", OctetStream, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, gotInline := Sniff(tt.head, tt.declared)
			if gotType != tt.wantType || gotInline != tt.wantInline {
				t.Fatalf("Sniff() = (%q, %v), want (%q, %v)", gotType, gotInline, tt.wantType, tt.wantInline)
			}
		})
	}
}

func TestSniffDeclaredNeverUpgrades(t *testing.T) {
	payloads := [][]byte{
		[]byte("<html><script>alert(1)</script></html>"),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		[]byte("plain text"),
		[]byte("%PDF-1.4\n"),
		{0x00, 0x11, 0x22},
	}
	for _, p := range payloads {
		for typ := range InlineTypes {
			if _, inline := Sniff(p, typ); inline {
				t.Errorf("declared %q upgraded %q to inline", typ, p)
			}
		}
	}
}

// ooxml builds the start of an Office Open XML package whose main part is in dir.
func ooxml(t *testing.T, dir string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", dir + "document.xml"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("<x/>"))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestSniffOfficeOpenXML keeps Word, Excel and PowerPoint files their own
// type: their names contain "xml", which must not make them active content.
func TestSniffOfficeOpenXML(t *testing.T) {
	for dir, want := range map[string]string{
		"word/": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"xl/":   "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"ppt/":  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	} {
		ct, inline := Sniff(ooxml(t, dir), "")
		if ct != want || inline {
			t.Errorf("Sniff(%s package) = %q, %v; want %q, false", dir, ct, inline, want)
		}
	}
	// Real active content is still refused.
	for _, head := range []string{`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`, "<!DOCTYPE html><html><body>x</body></html>", `<?xml version="1.0"?><root/>`} {
		if ct, _ := Sniff([]byte(head), ""); ct != OctetStream {
			t.Errorf("Sniff(%q) = %q; want %q", head, ct, OctetStream)
		}
	}
}

// zipOf builds a ZIP archive holding the named entries, in order.
func zipOf(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("x"))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestSniffAPK keeps Android packages downloadable as installable APKs.
func TestSniffAPK(t *testing.T) {
	const apk = "application/vnd.android.package-archive"
	apkBytes := zipOf(t, "AndroidManifest.xml", "classes.dex", "resources.arsc")
	plainZip := zipOf(t, "assets/data.bin", "lib/arm64-v8a/libapp.so")
	// v1 (JAR) signed APKs often lead with META-INF, which sniffs as a JAR.
	jarFirst := zipOf(t, "META-INF/MANIFEST.MF", "META-INF/CERT.RSA")

	cases := []struct {
		name     string
		head     []byte
		declared string
		want     string
	}{
		{"apk magic, declared octet-stream", apkBytes, OctetStream, apk},
		{"apk magic, no declared type", apkBytes, "", apk},
		{"apk magic, declared apk", apkBytes, apk, apk},
		{"plain zip, declared apk", plainZip, apk, apk},
		{"plain zip, declared apk with params", plainZip, apk + "; charset=binary", apk},
		{"plain zip, declared zip", plainZip, "application/zip", "application/zip"},
		{"jar-first zip, declared apk", jarFirst, apk, apk},
		{"jar-first zip, declared octet-stream", jarFirst, OctetStream, OctetStream},
		{"html, declared apk", []byte("<!DOCTYPE html><html><body>x</body></html>"), apk, OctetStream},
		{"elf, declared apk", pad([]byte("\x7fELF\x02\x01\x01"), 64), apk, OctetStream},
		{"text, declared apk", []byte("just some plain text\n"), apk, "text/plain"},
	}
	for _, tc := range cases {
		ct, inline := Sniff(tc.head, tc.declared)
		if ct != tc.want || inline {
			t.Errorf("%s: Sniff = %q, %v; want %q, false", tc.name, ct, inline, tc.want)
		}
	}
	if InlineTypes[apk] {
		t.Errorf("%s must never be an inline type", apk)
	}
}
