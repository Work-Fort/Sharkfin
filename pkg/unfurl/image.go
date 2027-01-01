// SPDX-License-Identifier: Apache-2.0
package unfurl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"

	"golang.org/x/image/webp"
)

const (
	maxImageSide   = 8192
	maxImagePixels = 32_000_000
	maxIconSide    = 1024
	maxICOEntries  = 64

	typeICO = "image/x-icon"
)

var (
	errTooLarge = errors.New("unfurl: the picture is too large")
	errFormat   = errors.New("unfurl: not a picture that can be used")
)

var decodeConfig = map[string]func(io.Reader) (image.Config, error){
	"image/png":  png.DecodeConfig,
	"image/jpeg": jpeg.DecodeConfig,
	"image/gif":  gif.DecodeConfig,
	"image/webp": webp.DecodeConfig,
}

// readImage reads the type and size of a PNG, JPEG, GIF or WebP from its bytes.
// The pixels aren't decoded.
func readImage(data []byte) (*Asset, error) {
	t := http.DetectContentType(data)
	decode := decodeConfig[t]
	if decode == nil {
		return nil, errFormat
	}
	c, err := decode(bytes.NewReader(data))
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return nil, errFormat
	}
	if c.Width > maxImageSide || c.Height > maxImageSide || c.Width*c.Height > maxImagePixels {
		return nil, errTooLarge
	}
	return &Asset{Data: data, ContentType: t, Width: c.Width, Height: c.Height}, nil
}

// readIcon is readImage that also takes ICO files, and makes a PNG of an SVG.
func readIcon(data []byte) (*Asset, error) {
	if bytes.HasPrefix(data, []byte{0, 0, 1, 0}) {
		return readICO(data)
	}
	a, err := readImage(data)
	if errors.Is(err, errFormat) {
		return rasterizeSVG(data)
	}
	if err != nil {
		return nil, err
	}
	if a.Width > maxIconSide || a.Height > maxIconSide {
		return nil, errTooLarge
	}
	return a, nil
}

// readICO checks every picture in an ICO file. The size is that of the largest.
func readICO(data []byte) (*Asset, error) {
	const header, entry = 6, 16
	if len(data) < header {
		return nil, errFormat
	}
	n := int(binary.LittleEndian.Uint16(data[4:]))
	if n == 0 || n > maxICOEntries || len(data) < header+n*entry {
		return nil, errFormat
	}
	out := &Asset{Data: data, ContentType: typeICO}
	for i := range n {
		e := data[header+i*entry:]
		size, at := uint64(binary.LittleEndian.Uint32(e[8:])), uint64(binary.LittleEndian.Uint32(e[12:]))
		if at < uint64(header+n*entry) || at+size > uint64(len(data)) {
			return nil, errFormat
		}
		pic := data[at : at+size]
		var w, h int
		if bytes.HasPrefix(pic, []byte("\x89PNG\r\n\x1a\n")) {
			c, err := png.DecodeConfig(bytes.NewReader(pic))
			if err != nil {
				return nil, errFormat
			}
			w, h = c.Width, c.Height
		} else {
			// A BITMAPINFOHEADER, whose height counts the mask as well.
			if len(pic) < 40 || binary.LittleEndian.Uint32(pic) != 40 {
				return nil, errFormat
			}
			w, h = int(int32(binary.LittleEndian.Uint32(pic[4:]))), int(int32(binary.LittleEndian.Uint32(pic[8:])))/2
		}
		if w <= 0 || h <= 0 {
			return nil, errFormat
		}
		if w > maxIconSide || h > maxIconSide {
			return nil, errTooLarge
		}
		if w*h > out.Width*out.Height {
			out.Width, out.Height = w, h
		}
	}
	return out, nil
}
