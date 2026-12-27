// SPDX-License-Identifier: Apache-2.0
package media

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func binarySTL(header string, triangles int) []byte {
	b := make([]byte, 84+50*triangles)
	copy(b, header)
	binary.LittleEndian.PutUint32(b[80:], uint32(triangles))
	return b
}

type zipEntry struct {
	name string
	body io.Reader
}

func modelZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		require.NoError(t, err)
		_, err = io.Copy(w, e.body)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

const modelXML = `<?xml version="1.0" encoding="UTF-8"?>
<model unit="millimeter" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"><resources/><build/></model>`

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestSniffModel(t *testing.T) {
	model := func(name string) zipEntry { return zipEntry{name, strings.NewReader(modelXML)} }
	many := make([]zipEntry, 0, maxModelZipEntries+1)
	many = append(many, model("3D/3dmodel.model"))
	for i := range maxModelZipEntries {
		many = append(many, zipEntry{fmt.Sprintf("x/%d", i), strings.NewReader("")})
	}
	const facet = "solid part\n  facet normal 0 0 1\n    outer loop\n"
	good := modelZip(t, model("3D/3dmodel.model"))

	// The directory's end says there is less in it than there is.
	liar := bytes.Clone(modelZip(t, many...))
	eocd := bytes.LastIndex(liar, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint16(liar[eocd+8:], 1)
	binary.LittleEndian.PutUint16(liar[eocd+10:], 1)

	for _, tc := range []struct {
		name, filename string
		data           []byte
		want           string
	}{
		{"binary stl", "part.stl", binarySTL("made by a slicer", 2), ModelSTL},
		{"binary stl whose header says solid", "part.STL", binarySTL("solid part", 2), ModelSTL},
		{"binary stl without triangles", "part.stl", binarySTL("", 0), ""},
		{"truncated binary stl", "part.stl", binarySTL("", 3)[:200], ""},
		{"binary stl with an absurd count", "part.stl", append(bytes.Repeat([]byte{0}, 80), 0xff, 0xff, 0xff, 0xff), ""},
		{"binary stl under another name", "notes.bin", binarySTL("", 2), ""},
		{"ascii stl", "part.stl", []byte(facet), ModelSTL},
		{"ascii stl after a byte order mark", "part.stl", []byte("\ufeff\n" + facet), ModelSTL},
		{"prose that starts with solid", "part.stl", []byte("solid advice for everyone"), ""},
		{"html named stl", "part.stl", []byte("<html><script>alert(1)</script>"), ""},
		{"obj", "part.obj", []byte("# cube\nmtllib a.mtl\no Cube\nv 0 0 0\nv 1.5 -2e3 0\nv 0 1 0\nf 1 2 3\n"), ModelOBJ},
		{"obj with crlf", "part.obj", []byte("v 0 0 0\r\nv 1 0 0\r\n"), ModelOBJ},
		{"windows object file", "part.obj", []byte{0x64, 0x86, 0x02, 0, 0, 0, 0, 0}, ""},
		{"text named obj", "part.obj", []byte("very nice\nvalues\n"), ""},
		{"obj text under another name", "part.txt", []byte("v 0 0 0\nv 1 0 0\n"), ""},
		{"step", "part.step", []byte("ISO-10303-21;\nHEADER;\n"), ModelSTEP},
		{"stp", "part.stp", []byte("\ufeff\r\nISO-10303-21;"), ModelSTEP},
		{"step without its header", "part.step", []byte("HEADER;\nISO-10303-21;"), ""},
		{"3mf", "part.3mf", good, Model3MF},
		{"3mf with another case and a leading slash", "part.3mf", modelZip(t, model("/3d/3DModel.model")), Model3MF},
		{"zip without a model", "part.3mf", modelZip(t, zipEntry{"a.txt", strings.NewReader("hi")}), ""},
		{"zip whose model is not one", "part.3mf", modelZip(t, zipEntry{"3D/3dmodel.model", strings.NewReader("<html>")}), ""},
		{"3mf under a zip's name", "part.zip", good, ""},
		{"truncated 3mf", "part.3mf", good[:len(good)-30], ""},
		{"zip bomb by ratio", "part.3mf", modelZip(t, model("3D/3dmodel.model"), zipEntry{"pad", io.LimitReader(zeros{}, 32<<20)}), ""},
		{"zip bomb by entries", "part.3mf", modelZip(t, many...), ""},
		{"zip bomb by entries with a false count", "part.3mf", liar, ""},
		{"no content", "part.stl", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, SniffModel(bytes.NewReader(tc.data), int64(len(tc.data)), tc.filename))
		})
	}
}

// A model never opens in the browser by itself: the app draws it.
func TestModelsAreDownloads(t *testing.T) {
	for _, ct := range []string{ModelSTL, Model3MF, ModelOBJ, ModelSTEP} {
		require.False(t, InlineTypes[ct], ct)
	}
}

// Sizes in a zip's directory are only what it says: the total is what a reader would allocate.
func TestModelZipDeclaredSize(t *testing.T) {
	data := bytes.Clone(modelZip(t, zipEntry{"3D/3dmodel.model", strings.NewReader(modelXML)}))
	dir := bytes.LastIndex(data, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(data[dir+24:], 2<<30)
	require.Empty(t, SniffModel(bytes.NewReader(data), int64(len(data)), "part.3mf"))
}
