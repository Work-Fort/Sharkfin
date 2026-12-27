// SPDX-License-Identifier: Apache-2.0
package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"

	"github.com/HugoSmits86/nativewebp"
	xwebp "golang.org/x/image/webp"
)

var (
	// ErrInvalidWebP is returned for a file that isn't a complete WebP image.
	ErrInvalidWebP = errors.New("not a valid WebP image")
	// ErrWebPDimensions is returned for an image that is too wide or too high.
	ErrWebPDimensions = errors.New("the image is too large")
	// ErrWebPAnimation is returned for an animation with too many frames or pixels.
	ErrWebPAnimation = errors.New("the animation is too large")
)

// WebPLimits bound what ProcessWebP decodes. MaxTotalPixels is over all
// frames, each counted as the whole canvas.
type WebPLimits struct {
	MaxDimension   int
	MaxFrames      int
	MaxTotalPixels int64
}

// WebP is a checked image. Data has only the chunks that make the picture.
// Still is the first frame of an animation, nil for other images.
type WebP struct {
	Data, Still   []byte
	Width, Height int
	Animated      bool
}

const (
	webpFlagAnimated = 0x02
	webpFlagAlpha    = 0x10
	webpFrameHeader  = 16
)

type webpChunk struct {
	id   string
	data []byte
}

func webpChunks(b []byte) ([]webpChunk, error) {
	var out []webpChunk
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, fmt.Errorf("%w: cut off", ErrInvalidWebP)
		}
		n := int64(binary.LittleEndian.Uint32(b[4:]))
		if n > int64(len(b)-8) {
			return nil, fmt.Errorf("%w: cut off", ErrInvalidWebP)
		}
		out = append(out, webpChunk{string(b[:4]), b[8 : 8+n]})
		b = b[min(int64(len(b)), 8+n+n%2):]
	}
	return out, nil
}

func appendWebPChunk(b []byte, id string, data []byte) []byte {
	b = binary.LittleEndian.AppendUint32(append(b, id...), uint32(len(data)))
	b = append(b, data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

func webpFile(chunks []byte) []byte {
	b := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(chunks)+4))
	return append(append(b, "WEBP"...), chunks...)
}

func uint24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

func webpHeader(flags byte, w, h int) []byte {
	w, h = w-1, h-1
	return []byte{flags, 0, 0, 0, byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)}
}

// webpFrame is one image: a VP8L chunk, or a VP8 chunk that may have an ALPH.
type webpFrame struct {
	x, y, w, h  int
	header      []byte // of its ANMF chunk
	alpha, data []byte
	id          string
	hasAlpha    bool
}

func newWebPFrame(chunks []webpChunk) (webpFrame, error) {
	var f webpFrame
	for _, c := range chunks {
		switch c.id {
		case "ALPH":
			if f.alpha != nil || f.data != nil || len(c.data) == 0 {
				return f, fmt.Errorf("%w: misplaced alpha", ErrInvalidWebP)
			}
			f.alpha = c.data
		case "VP8 ", "VP8L":
			if f.data != nil {
				return f, fmt.Errorf("%w: more than one image", ErrInvalidWebP)
			}
			f.id, f.data = c.id, c.data
		}
	}
	switch d := f.data; {
	case f.id == "VP8 " && len(d) >= 10 && d[0]&1 == 0 && bytes.Equal(d[3:6], []byte{0x9d, 0x01, 0x2a}):
		f.w = int(binary.LittleEndian.Uint16(d[6:])) & 0x3fff
		f.h = int(binary.LittleEndian.Uint16(d[8:])) & 0x3fff
		f.hasAlpha = f.alpha != nil
	case f.id == "VP8L" && len(d) >= 5 && d[0] == 0x2f && f.alpha == nil:
		bits := binary.LittleEndian.Uint32(d[1:])
		f.w, f.h = int(bits&0x3fff)+1, int(bits>>14&0x3fff)+1
		f.hasAlpha = bits>>28&1 == 1
	default:
		return f, fmt.Errorf("%w: no image data", ErrInvalidWebP)
	}
	if f.w == 0 || f.h == 0 {
		return f, fmt.Errorf("%w: empty image", ErrInvalidWebP)
	}
	return f, nil
}

func (f webpFrame) chunks() []byte {
	var b []byte
	if f.alpha != nil {
		b = appendWebPChunk(b, "ALPH", f.alpha)
	}
	return appendWebPChunk(b, f.id, f.data)
}

// file is the frame as an image of its own.
func (f webpFrame) file() []byte {
	if f.alpha == nil {
		return webpFile(f.chunks())
	}
	return webpFile(append(appendWebPChunk(nil, "VP8X", webpHeader(webpFlagAlpha, f.w, f.h)), f.chunks()...))
}

func (f webpFrame) decode() (img image.Image, err error) {
	defer func() { // the decoder reads untrusted data
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", ErrInvalidWebP, r)
		}
	}()
	img, err = xwebp.Decode(bytes.NewReader(f.file()))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidWebP, err)
	}
	if img.Bounds().Dx() != f.w || img.Bounds().Dy() != f.h {
		return nil, fmt.Errorf("%w: wrong image size", ErrInvalidWebP)
	}
	return img, nil
}

// ProcessWebP checks a WebP file by decoding every frame, and returns it
// without metadata. It stops when ctx ends.
func ProcessWebP(ctx context.Context, file []byte, limits WebPLimits) (*WebP, error) {
	if len(file) < 12 || string(file[:4]) != "RIFF" || string(file[8:12]) != "WEBP" {
		return nil, ErrInvalidWebP
	}
	size := int64(binary.LittleEndian.Uint32(file[4:]))
	if size < 4 || size > int64(len(file)-8) {
		return nil, fmt.Errorf("%w: cut off", ErrInvalidWebP)
	}
	chunks, err := webpChunks(file[12 : 8+size])
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, ErrInvalidWebP
	}
	var frames []webpFrame
	var anim []byte
	out := &WebP{}
	if head := chunks[0]; head.id == "VP8X" {
		if len(head.data) < 10 {
			return nil, ErrInvalidWebP
		}
		out.Width, out.Height = uint24(head.data[4:])+1, uint24(head.data[7:])+1
		out.Animated = head.data[0]&webpFlagAnimated != 0
	}
	if out.Animated {
		if err := checkWebPSize(out.Width, out.Height, limits); err != nil {
			return nil, err
		}
		for _, c := range chunks[1:] {
			switch c.id {
			case "ANIM":
				if anim != nil || len(c.data) < 6 {
					return nil, fmt.Errorf("%w: bad animation header", ErrInvalidWebP)
				}
				anim = c.data[:6]
			case "ANMF":
				if len(frames) == limits.MaxFrames || int64(len(frames)+1)*int64(out.Width)*int64(out.Height) > limits.MaxTotalPixels {
					return nil, ErrWebPAnimation
				}
				if anim == nil || len(c.data) < webpFrameHeader {
					return nil, fmt.Errorf("%w: bad frame", ErrInvalidWebP)
				}
				sub, err := webpChunks(c.data[webpFrameHeader:])
				if err != nil {
					return nil, err
				}
				f, err := newWebPFrame(sub)
				if err != nil {
					return nil, err
				}
				f.header = c.data[:webpFrameHeader]
				f.x, f.y = 2*uint24(f.header), 2*uint24(f.header[3:])
				if f.w != uint24(f.header[6:])+1 || f.h != uint24(f.header[9:])+1 || f.x+f.w > out.Width || f.y+f.h > out.Height {
					return nil, fmt.Errorf("%w: a frame doesn't fit", ErrInvalidWebP)
				}
				frames = append(frames, f)
			}
		}
		if len(frames) == 0 {
			return nil, fmt.Errorf("%w: no frames", ErrInvalidWebP)
		}
	} else {
		f, err := newWebPFrame(chunks)
		if err != nil {
			return nil, err
		}
		if out.Width != 0 && (out.Width != f.w || out.Height != f.h) {
			return nil, fmt.Errorf("%w: wrong image size", ErrInvalidWebP)
		}
		out.Width, out.Height = f.w, f.h
		if err := checkWebPSize(f.w, f.h, limits); err != nil {
			return nil, err
		}
		if int64(f.w)*int64(f.h) > limits.MaxTotalPixels {
			return nil, ErrWebPDimensions
		}
		frames = []webpFrame{f}
	}

	var first image.Image
	alpha := byte(0)
	for i, f := range frames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, err := f.decode()
		if err != nil {
			return nil, err
		}
		if i == 0 {
			first = img
		}
		if f.hasAlpha || f.w != out.Width || f.h != out.Height {
			alpha = webpFlagAlpha
		}
	}
	if !out.Animated {
		out.Data = frames[0].file()
		return out, nil
	}
	b := appendWebPChunk(nil, "VP8X", webpHeader(webpFlagAnimated|alpha, out.Width, out.Height))
	b = appendWebPChunk(b, "ANIM", anim)
	for _, f := range frames {
		header := bytes.Clone(f.header)
		header[15] &= 0x03 // the other bits are reserved
		b = appendWebPChunk(b, "ANMF", append(header, f.chunks()...))
	}
	out.Data = webpFile(b)
	out.Still, err = webpStill(frames[0], first, out.Width, out.Height)
	return out, err
}

func checkWebPSize(w, h int, limits WebPLimits) error {
	if w > limits.MaxDimension || h > limits.MaxDimension {
		return ErrWebPDimensions
	}
	return nil
}

// webpStill is the first frame on its canvas.
func webpStill(f webpFrame, img image.Image, w, h int) ([]byte, error) {
	if f.w == w && f.h == h {
		return f.file(), nil
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(canvas, image.Rect(f.x, f.y, f.x+f.w, f.y+f.h), img, img.Bounds().Min, draw.Src)
	var b bytes.Buffer
	if err := nativewebp.Encode(&b, canvas, nil); err != nil {
		return nil, fmt.Errorf("encode still: %w", err)
	}
	return b.Bytes(), nil
}
