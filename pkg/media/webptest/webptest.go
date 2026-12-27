// SPDX-License-Identifier: Apache-2.0

// Package webptest makes WebP files for tests.
package webptest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"testing"

	"github.com/HugoSmits86/nativewebp"
	"github.com/stretchr/testify/require"
)

// Image is a picture whose left half is c and whose right half is transparent.
func Image(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range (w + 1) / 2 {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Static is a WebP file of one image.
func Static(t testing.TB, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, nativewebp.Encode(&b, Image(w, h, color.NRGBA{R: 200, A: 255}), nil))
	return b.Bytes()
}

// Animated is a WebP file of n full frames.
func Animated(t testing.TB, w, h, n int) []byte {
	t.Helper()
	ani := &nativewebp.Animation{}
	for i := range n {
		ani.Images = append(ani.Images, Image(w, h, color.NRGBA{R: uint8(i), G: 100, A: 255}))
		ani.Durations = append(ani.Durations, 40)
		ani.Disposals = append(ani.Disposals, 0)
	}
	var b bytes.Buffer
	require.NoError(t, nativewebp.EncodeAll(&b, ani, nil))
	return b.Bytes()
}

// Chunk is one RIFF chunk.
func Chunk(id string, data []byte) []byte {
	b := append([]byte(id), binary.LittleEndian.AppendUint32(nil, uint32(len(data)))...)
	b = append(b, data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// File is a WebP file of chunks.
func File(chunks ...[]byte) []byte {
	body := append([]byte("WEBP"), bytes.Join(chunks, nil)...)
	return append(append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...), body...)
}

// Body returns the chunks of a WebP file.
func Body(file []byte) []byte { return file[12:] }

// VP8X is an extended header with flags for a w×h canvas.
func VP8X(flags byte, w, h int) []byte {
	w, h = w-1, h-1
	return Chunk("VP8X", []byte{flags, 0, 0, 0, byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)})
}

// WithMetadata adds ICCP, EXIF, XMP and an unknown chunk to a static file.
func WithMetadata(file []byte, w, h int) []byte {
	return File(VP8X(0x3c, w, h), Chunk("ICCP", []byte("SECRET-icc")), Body(file),
		Chunk("EXIF", []byte("SECRET-gps")), Chunk("XMP ", []byte("SECRET-xmp")), Chunk("JUNK", []byte("SECRET-junk")))
}

// Pad grows a file to exactly size bytes with an unknown chunk.
func Pad(file []byte, size int) []byte {
	pad := size - len(file) - 8
	out := File(Body(file), append(append([]byte("JUNK"), binary.LittleEndian.AppendUint32(nil, uint32(pad))...), make([]byte, pad)...))
	return out[:size]
}
