// SPDX-License-Identifier: Apache-2.0
package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	xwebp "golang.org/x/image/webp"

	"github.com/Work-Fort/sharkfin/pkg/media/webptest"
)

var webpLimits = WebPLimits{MaxDimension: 128, MaxFrames: 100, MaxTotalPixels: 16_000_000}

func TestProcessWebPStatic(t *testing.T) {
	src := webptest.Static(t, 64, 32)
	for name, in := range map[string][]byte{
		"plain":    src,
		"metadata": webptest.WithMetadata(src, 64, 32),
		"trailing": append(bytes.Clone(src), "SECRET-tail"...),
	} {
		t.Run(name, func(t *testing.T) {
			out, err := ProcessWebP(t.Context(), in, webpLimits)
			require.NoError(t, err)
			require.Equal(t, []int{64, 32}, []int{out.Width, out.Height})
			require.False(t, out.Animated)
			require.Nil(t, out.Still)
			require.NotContains(t, string(out.Data), "SECRET")
			img, err := xwebp.Decode(bytes.NewReader(out.Data))
			require.NoError(t, err)
			require.Equal(t, 64, img.Bounds().Dx())
			_, _, _, a := img.At(63, 0).RGBA()
			require.Zero(t, a, "transparency survives")
			require.Equal(t, len(out.Data)-8, int(binary.LittleEndian.Uint32(out.Data[4:])))
		})
	}
}

func TestProcessWebPAnimated(t *testing.T) {
	src := webptest.Animated(t, 40, 40, 3)
	src = webptest.File(webptest.Body(src), webptest.Chunk("EXIF", []byte("SECRET-gps")), webptest.Chunk("XMP ", []byte("SECRET-xmp")))
	src[20] |= 0x2c // ICC, EXIF and XMP flags of VP8X
	out, err := ProcessWebP(t.Context(), src, webpLimits)
	require.NoError(t, err)
	require.True(t, out.Animated)
	require.NotContains(t, string(out.Data), "SECRET")
	require.Zero(t, out.Data[20]&0x2c, "metadata flags are cleared")
	require.NotZero(t, out.Data[20]&0x02, "still an animation")
	require.Equal(t, 3, bytes.Count(out.Data, []byte("ANMF")))

	still, err := xwebp.Decode(bytes.NewReader(out.Still))
	require.NoError(t, err)
	require.Equal(t, 40, still.Bounds().Dx())
	require.Equal(t, color.NRGBA{R: 0, G: 100, A: 255}, color.NRGBAModel.Convert(still.At(0, 0)), "the first frame")

	again, err := ProcessWebP(t.Context(), out.Data, webpLimits)
	require.NoError(t, err)
	require.Equal(t, out.Data, again.Data)
}

// Lossy images, with and without an alpha channel, from the decoder's own tests.
func TestProcessWebPLossy(t *testing.T) {
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/image").Output()
	require.NoError(t, err)
	files, err := filepath.Glob(filepath.Join(strings.TrimSpace(string(dir)), "testdata", "*.lossy*.webp"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		in, err := os.ReadFile(f)
		require.NoError(t, err)
		want, err := xwebp.Decode(bytes.NewReader(in))
		require.NoError(t, err)
		out, err := ProcessWebP(t.Context(), in, WebPLimits{MaxDimension: 1000, MaxFrames: 1, MaxTotalPixels: 1e6})
		require.NoError(t, err, f)
		got, err := xwebp.Decode(bytes.NewReader(out.Data))
		require.NoError(t, err, f)
		require.Equal(t, want, got, f)
	}
}

// A first frame smaller than the canvas is drawn at its offset.
func TestProcessWebPStillOfPartialFrame(t *testing.T) {
	frame := webptest.Body(webptest.Static(t, 10, 10))
	head := []byte{5, 0, 0, 5, 0, 0, 9, 0, 0, 9, 0, 0, 40, 0, 0, 0}
	src := webptest.File(webptest.VP8X(0x12, 30, 30), webptest.Chunk("ANIM", make([]byte, 6)), webptest.Chunk("ANMF", append(head, frame...)))
	out, err := ProcessWebP(t.Context(), src, webpLimits)
	require.NoError(t, err)
	still, err := xwebp.Decode(bytes.NewReader(out.Still))
	require.NoError(t, err)
	require.Equal(t, 30, still.Bounds().Dx())
	_, _, _, a := still.At(0, 0).RGBA()
	require.Zero(t, a)
	r, _, _, a := still.At(10, 10).RGBA()
	require.NotZero(t, a)
	require.NotZero(t, r)
}

func TestProcessWebPRefuses(t *testing.T) {
	good := webptest.Static(t, 64, 64)
	anim := webptest.Animated(t, 8, 8, 3)
	outside := []byte{250, 0, 0, 0, 0, 0, 9, 0, 0, 9, 0, 0, 40, 0, 0, 0}
	small := webptest.Body(webptest.Static(t, 10, 10))
	corrupt := bytes.Clone(anim)
	last := bytes.LastIndex(corrupt, []byte("VP8L"))
	for i := last + 13; i < len(corrupt); i++ {
		corrupt[i] = 0xff
	}
	for name, tc := range map[string]struct {
		in     []byte
		limits WebPLimits
		want   error
	}{
		"empty":                {nil, webpLimits, ErrInvalidWebP},
		"png":                  {[]byte("\x89PNG\r\n\x1a\n0000000000000000"), webpLimits, ErrInvalidWebP},
		"truncated":            {good[:len(good)-4], webpLimits, ErrInvalidWebP},
		"no image":             {webptest.File(webptest.VP8X(0, 8, 8)), webpLimits, ErrInvalidWebP},
		"canvas is a lie":      {webptest.File(webptest.VP8X(0, 8, 8), webptest.Body(good)), webpLimits, ErrInvalidWebP},
		"animated, no frames":  {webptest.File(webptest.VP8X(2, 8, 8), webptest.Chunk("ANIM", make([]byte, 6))), webpLimits, ErrInvalidWebP},
		"frame outside canvas": {webptest.File(webptest.VP8X(0x12, 30, 30), webptest.Chunk("ANIM", make([]byte, 6)), webptest.Chunk("ANMF", append(outside, small...))), webpLimits, ErrInvalidWebP},
		"corrupt last frame":   {corrupt, webpLimits, ErrInvalidWebP},
		"too wide":             {webptest.Static(t, 129, 8), webpLimits, ErrWebPDimensions},
		"too high":             {webptest.Static(t, 8, 129), webpLimits, ErrWebPDimensions},
		"too many frames":      {webptest.Animated(t, 4, 4, 101), webpLimits, ErrWebPAnimation},
		"too many pixels":      {anim, WebPLimits{MaxDimension: 128, MaxFrames: 100, MaxTotalPixels: 8*8*3 - 1}, ErrWebPAnimation},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ProcessWebP(t.Context(), tc.in, tc.limits)
			require.ErrorIs(t, err, tc.want)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := ProcessWebP(ctx, anim, webpLimits)
	require.Error(t, err, "bounded time")
}

func FuzzProcessWebP(f *testing.F) {
	f.Add(webptest.Static(f, 8, 8))
	f.Add(webptest.Animated(f, 8, 8, 2))
	f.Fuzz(func(t *testing.T, in []byte) {
		out, err := ProcessWebP(t.Context(), in, webpLimits)
		if err == nil {
			_, err = ProcessWebP(t.Context(), out.Data, webpLimits)
			require.NoError(t, err)
		}
	})
}
