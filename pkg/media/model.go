// SPDX-License-Identifier: Apache-2.0

package media

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"path"
	"regexp"
	"strings"
)

// Content types of the 3D models the web app draws. None is in InlineTypes:
// a browser only ever downloads them.
const (
	ModelSTL  = "model/stl"
	Model3MF  = "model/3mf"
	ModelOBJ  = "model/obj"
	ModelSTEP = "model/step"
)

// Limits of a 3MF file, a ZIP archive that the reader's browser unpacks whole.
// A file beyond one of them is still stored, as the archive it is.
const (
	maxModelZipEntries  = 4096
	maxModelZipDirBytes = 1 << 20
	maxModelZipUnpacked = 512 << 20
	// Unpacked bytes per byte of the file, above a size any browser can take.
	// The XML of a mesh shrinks to about a tenth.
	maxModelZipRatio      = 100
	modelZipRatioFreeSize = 16 << 20
)

// SniffModel returns the content type of a 3D model (STL, 3MF, OBJ or STEP),
// or "" for a file that isn't one. The content has to match the extension: STL
// and OBJ have no signature strong enough to go by the content alone.
func SniffModel(r io.ReaderAt, size int64, filename string) string {
	head := make([]byte, min(size, SniffLen))
	if n, err := r.ReadAt(head, 0); err != nil && n < len(head) {
		return ""
	}
	text := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	switch strings.ToLower(path.Ext(filename)) {
	case ".stl":
		if isBinarySTL(head, size) || asciiSTL.Match(text) {
			return ModelSTL
		}
	case ".obj":
		if !bytes.ContainsRune(head, 0) && objVertex.Match(head) {
			return ModelOBJ
		}
	case ".step", ".stp":
		if bytes.HasPrefix(text, []byte("ISO-10303-21;")) {
			return ModelSTEP
		}
	case ".3mf":
		if is3MF(r, size) {
			return Model3MF
		}
	}
	return ""
}

var (
	asciiSTL  = regexp.MustCompile(`(?i)^solid\b[^\n]*\n\s*facet\s+normal\s`)
	objVertex = regexp.MustCompile(`(?m)^[ \t]*v([ \t]+[-+]?[0-9.]+([eE][-+]?[0-9]+)?){3,}[ \t\r]*$`)
)

// isBinarySTL reports whether the size is exactly what the triangle count
// after the 80-byte header asks for.
func isBinarySTL(head []byte, size int64) bool {
	if len(head) < 84 {
		return false
	}
	triangles := int64(binary.LittleEndian.Uint32(head[80:84]))
	return triangles > 0 && size == 84+50*triangles
}

// is3MF reports whether r is a ZIP archive within the limits that holds a 3MF
// model. Nothing is unpacked but the first bytes of the model.
func is3MF(r io.ReaderAt, size int64) bool {
	if !zipDirectoryWithinLimits(r, size) {
		return false
	}
	zr, err := zip.NewReader(r, size)
	if err != nil || len(zr.File) > maxModelZipEntries {
		return false
	}
	var model *zip.File
	var unpacked uint64
	for _, f := range zr.File {
		// Checked one by one, so that the sum can't overflow.
		if f.UncompressedSize64 > maxModelZipUnpacked {
			return false
		}
		if unpacked += f.UncompressedSize64; unpacked > maxModelZipUnpacked {
			return false
		}
		if strings.EqualFold(strings.TrimPrefix(f.Name, "/"), "3D/3dmodel.model") {
			model = f
		}
	}
	if unpacked > modelZipRatioFreeSize && unpacked/maxModelZipRatio > uint64(size) {
		return false
	}
	if model == nil {
		return false
	}
	rc, err := model.Open()
	if err != nil {
		return false
	}
	defer rc.Close()
	head, err := io.ReadAll(io.LimitReader(rc, SniffLen))
	return err == nil && bytes.Contains(head, []byte("<model"))
}

// zipDirectoryWithinLimits checks the size of the archive's directory before
// archive/zip reads all of it into memory. The directory has to end where its
// end record starts, so that no more entries than its size allows can follow
// whatever count the record gives. ZIP64 archives, which 3MF files of this
// size don't need, are refused.
func zipDirectoryWithinLimits(r io.ReaderAt, size int64) bool {
	const recordLen = 22
	tail := make([]byte, min(size, recordLen+0xffff))
	start := size - int64(len(tail))
	if n, err := r.ReadAt(tail, start); err != nil && n < len(tail) {
		return false
	}
	for i := len(tail) - recordLen; i >= 0; i-- {
		rec := tail[i:]
		if !bytes.HasPrefix(rec, []byte("PK\x05\x06")) ||
			recordLen+int(binary.LittleEndian.Uint16(rec[20:])) > len(rec) {
			continue
		}
		entries := binary.LittleEndian.Uint16(rec[10:])
		dirSize := int64(binary.LittleEndian.Uint32(rec[12:]))
		dirStart := int64(binary.LittleEndian.Uint32(rec[16:]))
		return entries <= maxModelZipEntries &&
			dirSize <= maxModelZipDirBytes &&
			dirStart+dirSize == start+int64(i)
	}
	return false
}
