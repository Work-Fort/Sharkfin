// SPDX-License-Identifier: Apache-2.0
package unfurl

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"strings"
	"time"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/math/fixed"
)

const (
	svgIconSide    = 64 // sharp at 16px on any screen
	maxSVGBytes    = 64 << 10
	maxSVGElements = 2000
	maxSVGDepth    = 64
	maxSVGLines    = 50_000
	maxSVGTime     = time.Second
)

var errSVG = errors.New("unfurl: not an SVG icon that can be drawn")

// rasterizeSVG draws an SVG icon as a PNG. The SVG itself is never stored: a
// browser would run its scripts and load what it refers to.
func rasterizeSVG(data []byte) (_ *Asset, err error) {
	defer recovered(&err)
	if err := checkSVG(data); err != nil {
		return nil, err
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(data), oksvg.IgnoreErrorMode)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errSVG, err)
	}
	w, h := icon.ViewBox.W, icon.ViewBox.H
	if !(w > 0 && h > 0 && w < 1e6 && h < 1e6) { // also false for NaN
		return nil, errSVG
	}
	scale := svgIconSide / math.Max(w, h)
	icon.SetTarget((svgIconSide-w*scale)/2, (svgIconSide-h*scale)/2, w*scale, h*scale)

	img := image.NewRGBA(image.Rect(0, 0, svgIconSide, svgIconSide))
	s := &limitedScanner{
		Scanner:  rasterx.NewScannerGV(svgIconSide, svgIconSide, img, img.Bounds()),
		deadline: time.Now().Add(maxSVGTime),
	}
	icon.Draw(rasterx.NewDasher(svgIconSide, svgIconSide, s), 1)
	blank := true
	for i := 3; i < len(img.Pix); i += 4 {
		blank = blank && img.Pix[i] == 0
	}
	if blank {
		return nil, errSVG
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return &Asset{Data: out.Bytes(), ContentType: "image/png", Width: svgIconSide, Height: svgIconSide}, nil
}

// checkSVG refuses what an icon doesn't need, and what makes drawing it expensive:
// entities, references to other elements and dashes can multiply the work.
func checkSVG(data []byte) error {
	if len(data) > maxSVGBytes {
		return errTooLarge
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(string, io.Reader) (io.Reader, error) { return nil, errSVG } // UTF-8 only
	depth, elements := 0, 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errSVG
		}
		switch t := t.(type) {
		case xml.Directive: // DOCTYPE, ENTITY
			return errSVG
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if elements == 0 && name != "svg" {
				return errSVG
			}
			depth++
			elements++
			if depth > maxSVGDepth || elements > maxSVGElements {
				return errSVG
			}
			switch name {
			case "script", "foreignobject", "use", "image", "iframe", "object", "embed":
				return errSVG
			}
			for _, a := range t.Attr {
				if dashed(a.Name.Local) || dashed(a.Value) || strings.HasPrefix(strings.ToLower(a.Name.Local), "on") {
					return errSVG
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData: // also of <style>
			if dashed(string(t)) {
				return errSVG
			}
		}
	}
	if elements == 0 {
		return errSVG
	}
	return nil
}

func dashed(s string) bool { return strings.Contains(strings.ToLower(s), "stroke-dash") }

// limitedScanner ends a drawing, with a panic, that takes too many lines or too
// long. It pulls in lines that go far beyond the picture, which the rasterizer
// would follow pixel by pixel.
type limitedScanner struct {
	rasterx.Scanner
	lines    int
	deadline time.Time
}

func (s *limitedScanner) Start(a fixed.Point26_6) { s.Scanner.Start(s.limit(a)) }
func (s *limitedScanner) Line(b fixed.Point26_6)  { s.Scanner.Line(s.limit(b)) }

func (s *limitedScanner) Draw() {
	s.checkTime()
	s.Scanner.Draw()
}

func (s *limitedScanner) limit(p fixed.Point26_6) fixed.Point26_6 {
	if s.lines++; s.lines > maxSVGLines {
		panic(errSVG)
	}
	if s.lines%1000 == 0 {
		s.checkTime()
	}
	const far = 8 * svgIconSide << 6
	return fixed.Point26_6{X: max(-far, min(far, p.X)), Y: max(-far, min(far, p.Y))}
}

func (s *limitedScanner) checkTime() {
	if time.Now().After(s.deadline) {
		panic(errSVG)
	}
}
