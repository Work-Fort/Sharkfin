// SPDX-License-Identifier: Apache-2.0
package unfurl

import (
	"fmt"
	"io"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// Longest texts of a preview, in characters.
const (
	maxSiteName    = 100
	maxTitle       = 300
	maxDescription = 1000
	maxAlt         = 500
)

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// head is what the <head> of a page says about its preview.
type head struct {
	siteName, title, description, imageAlt, themeColor, card string
	images, icons                                            []*url.URL // in the order to try
}

type iconLink struct {
	url  *url.URL
	rank int
}

// readHead reads a page up to the end of its <head>. base is its address.
func readHead(r io.Reader, contentType string, base *url.URL) (*head, error) {
	if t, _, err := mime.ParseMediaType(contentType); err != nil || (t != "text/html" && t != "application/xhtml+xml") {
		return nil, ErrNoPreview
	}
	r, err := charset.NewReader(r, contentType)
	if err != nil {
		return nil, fmt.Errorf("unfurl: read page: %w", err)
	}
	meta := map[string]string{} // the first of each
	var title string
	var icons []iconLink
	z := html.NewTokenizer(r)
scan:
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); err != io.EOF {
				return nil, fmt.Errorf("unfurl: read page: %w", err)
			}
			break scan
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "head" {
				break scan
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			attr := map[string]string{}
			for _, a := range t.Attr {
				attr[a.Key] = a.Val
			}
			switch t.Data {
			case "body":
				break scan
			case "title":
				if title == "" && t.Type == html.StartTagToken && z.Next() == html.TextToken {
					title = z.Token().Data
				}
			case "meta":
				for _, key := range []string{strings.ToLower(attr["property"]), strings.ToLower(attr["name"])} {
					if key != "" && meta[key] == "" {
						meta[key] = strings.TrimSpace(attr["content"])
					}
				}
			case "link":
				if i, ok := readIconLink(attr, base); ok {
					icons = append(icons, i)
				}
			}
		}
	}

	first := func(limit int, values ...string) string {
		for _, v := range values {
			if v = clean(v, limit); v != "" {
				return v
			}
		}
		return ""
	}
	h := &head{
		siteName:    first(maxSiteName, meta["og:site_name"]),
		title:       first(maxTitle, meta["og:title"], meta["twitter:title"], title),
		description: first(maxDescription, meta["og:description"], meta["twitter:description"], meta["description"]),
		imageAlt:    first(maxAlt, meta["og:image:alt"], meta["twitter:image:alt"]),
		card:        strings.ToLower(meta["twitter:card"]),
	}
	if c := meta["theme-color"]; hexColor.MatchString(c) {
		h.themeColor = c
	}
	for _, raw := range []string{meta["og:image"], meta["og:image:secure_url"], meta["twitter:image"], meta["twitter:image:src"]} {
		if u := resolve(base, raw); u != nil && !slices.ContainsFunc(h.images, func(o *url.URL) bool { return o.String() == u.String() }) {
			h.images = append(h.images, u)
		}
	}
	h.images = h.images[:min(len(h.images), 2)]

	slices.SortStableFunc(icons, func(a, b iconLink) int { return a.rank - b.rank })
	for _, i := range icons[:min(len(icons), maxIconTries-1)] {
		h.icons = append(h.icons, i.url)
	}
	h.icons = append(h.icons, base.ResolveReference(&url.URL{Path: "/favicon.ico"}))
	return h, nil
}

// readIconLink reads a <link> to an icon. The best has the lowest rank: a raster
// image that is sharp at 16px on any screen, and an SVG only when there is no
// raster image.
func readIconLink(attr map[string]string, base *url.URL) (iconLink, bool) {
	rel := strings.Fields(strings.ToLower(attr["rel"]))
	touch := slices.Contains(rel, "apple-touch-icon")
	if !touch && !slices.Contains(rel, "icon") {
		return iconLink{}, false
	}
	u := resolve(base, attr["href"])
	if u == nil {
		return iconLink{}, false
	}
	size, _, _ := strings.Cut(strings.ToLower(attr["sizes"]), "x")
	n, _ := strconv.Atoi(size)
	switch {
	case strings.Contains(strings.ToLower(attr["type"]), "svg") || strings.HasSuffix(strings.ToLower(u.Path), ".svg"):
		return iconLink{u, 4}, true
	case n >= 48:
		return iconLink{u, 0}, true
	case touch:
		return iconLink{u, 1}, true
	case n == 0:
		return iconLink{u, 2}, true
	}
	return iconLink{u, 3}, true
}

// resolve returns the address of a picture of the page at base, or nil when it may
// not be fetched.
func resolve(base *url.URL, ref string) *url.URL {
	ref = strings.TrimSpace(ref)
	if ref == "" || len(ref) > maxURLLength {
		return nil
	}
	u, err := base.Parse(ref)
	if err != nil || checkURL(u) != nil {
		return nil
	}
	u.Fragment, u.RawFragment = "", ""
	return u
}

// clean makes one line of plain text of s, with at most limit characters and
// without those that are invisible or change the direction of the text.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), r == unicode.ReplacementChar, r == 0xFEFF,
			r == 0x061C, r == 0x200E, r == 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}
