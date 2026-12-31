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
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"

	xdraw "golang.org/x/image/draw"
	xwebp "golang.org/x/image/webp"
)

// Limits of an avatar upload, and the size it is stored at.
const (
	AvatarMaxBytes     = 10 << 20
	AvatarMaxDimension = 8192
	AvatarMaxPixels    = 25_000_000
	AvatarSize         = 512
)

var (
	ErrAvatarFormat     = errors.New("the avatar must be a PNG, JPEG, WebP or GIF image")
	ErrAvatarDimensions = fmt.Errorf("the avatar is larger than %d pixels on a side or %d megapixels", AvatarMaxDimension, AvatarMaxPixels/1_000_000)
)

// ProcessAvatar decodes a raster image and encodes its pixels again, so that
// nothing else of the file is left: no metadata, no location, no trailing data.
// It scales large images down to AvatarSize, turns photos upright, and keeps
// only the first frame of a GIF.
func ProcessAvatar(ctx context.Context, file []byte) (data []byte, contentType string, err error) {
	defer func() { // the decoders read untrusted data
		if r := recover(); r != nil {
			data, contentType, err = nil, "", fmt.Errorf("%w: %v", ErrAvatarFormat, r)
		}
	}()
	var config func([]byte) (image.Config, error)
	var decode func([]byte) (image.Image, error)
	orientation := 1
	// The content decides, never the name or the declared type.
	switch http.DetectContentType(file) {
	case "image/png":
		config = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case "image/jpeg":
		config = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
		orientation = jpegOrientation(file)
	case "image/gif":
		config = func(b []byte) (image.Config, error) { return gif.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return gif.Decode(bytes.NewReader(b)) }
	case "image/webp":
		config = func(b []byte) (image.Config, error) { return xwebp.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return xwebp.Decode(bytes.NewReader(b)) }
	default:
		return nil, "", ErrAvatarFormat
	}
	c, err := config(file)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrAvatarFormat, err)
	}
	if c.Width <= 0 || c.Height <= 0 {
		return nil, "", ErrAvatarFormat
	}
	if c.Width > AvatarMaxDimension || c.Height > AvatarMaxDimension || c.Width*c.Height > AvatarMaxPixels {
		return nil, "", ErrAvatarDimensions
	}
	src, err := decode(file)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrAvatarFormat, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if longest := max(w, h); longest > AvatarSize {
		w, h = max(1, w*AvatarSize/longest), max(1, h*AvatarSize/longest)
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(out, out.Bounds(), src, b, xdraw.Src, nil)
	}
	out = upright(out, orientation)

	var enc bytes.Buffer
	if out.Opaque() {
		err, contentType = jpeg.Encode(&enc, out, &jpeg.Options{Quality: 90}), "image/jpeg"
	} else {
		err, contentType = png.Encode(&enc, out), "image/png"
	}
	if err != nil {
		return nil, "", fmt.Errorf("encode avatar: %w", err)
	}
	return enc.Bytes(), contentType, nil
}

// upright undoes an EXIF orientation (1 to 8).
func upright(src *image.NRGBA, orientation int) *image.NRGBA {
	if orientation < 2 || orientation > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if orientation >= 5 {
		dst = image.NewNRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.SetNRGBA(dx, dy, src.NRGBAAt(x, y))
		}
	}
	return dst
}

// jpegOrientation returns the EXIF orientation of a JPEG file, or 1.
func jpegOrientation(b []byte) int {
	for i := 2; i+4 <= len(b) && b[i] == 0xff && b[i+1] != 0xda; {
		size := int(binary.BigEndian.Uint16(b[i+2:]))
		if size < 2 || i+2+size > len(b) {
			return 1
		}
		if seg := b[i+4 : i+2+size]; b[i+1] == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 1
}

func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if b[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int64(order.Uint32(b[4:]))
	if at+2 > int64(len(b)) {
		return 1
	}
	n := int64(order.Uint16(b[at:]))
	for i := range n {
		e := at + 2 + 12*i
		if e+12 > int64(len(b)) {
			return 1
		}
		if order.Uint16(b[e:]) == 0x0112 {
			return int(order.Uint16(b[e+8:]))
		}
	}
	return 1
}
