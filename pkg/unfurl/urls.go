// SPDX-License-Identifier: Apache-2.0
package unfurl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/idna"
)

const (
	// MaxURLs is how many links of one message get a preview.
	MaxURLs      = 3
	maxURLLength = 2048
)

// ErrNotAllowed refuses an address that must not be fetched.
var ErrNotAllowed = errors.New("unfurl: the address is not allowed")

var (
	gfm = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()
	// optedOut is a link that its author put in angle brackets.
	optedOut = regexp.MustCompile(`(?i)<https?://[^<>\s]*>`)
)

// Extract returns the links in the Markdown text body that get a preview: the
// first MaxURLs different https links, normalized, in their order. It leaves out
// code, links in angle brackets, signed links and those that skip reports.
func Extract(body string, skip func(*url.URL) bool) []string {
	if !strings.Contains(strings.ToLower(body), "https://") {
		return nil
	}
	src := optedOut.ReplaceAllFunc([]byte(body), func(m []byte) []byte {
		// Not only spaces, which make a code block at the start of a line.
		return []byte("," + strings.Repeat(" ", len(m)-1))
	})
	var out []string
	_ = ast.Walk(gfm.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var raw []byte
		switch n := n.(type) {
		case *ast.CodeSpan, *ast.Image:
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			raw = n.Destination
		case *ast.AutoLink:
			if n.AutoLinkType == ast.AutoLinkURL {
				raw = n.URL(src)
			}
		}
		if raw == nil {
			return ast.WalkContinue, nil
		}
		u, err := normalize(string(raw))
		if err != nil || signed(u) || (skip != nil && skip(u)) {
			return ast.WalkContinue, nil
		}
		if s := u.String(); !slices.Contains(out, s) {
			if out = append(out, s); len(out) == MaxURLs {
				return ast.WalkStop, nil
			}
		}
		return ast.WalkContinue, nil
	})
	return out
}

// Hash is the key of a normalized URL.
func Hash(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// normalize returns the form of raw that is fetched and shown: a lower-case ASCII
// host without the default port, and no fragment.
func normalize(raw string) (*url.URL, error) {
	if len(raw) > maxURLLength {
		return nil, ErrNotAllowed
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, ErrNotAllowed
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, err := netip.ParseAddr(host); err != nil {
		if host, err = idna.Lookup.ToASCII(host); err != nil || host == "" {
			return nil, ErrNotAllowed
		}
	} else if a.Is6() {
		host = "[" + host + "]"
	}
	u.Scheme, u.Host, u.Fragment, u.RawFragment = "https", host, "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

// checkURL allows https on its default port, without credentials.
func checkURL(u *url.URL) error {
	if !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		(u.Port() != "" && u.Port() != "443") {
		return ErrNotAllowed
	}
	return nil
}

// signed reports whether u is a private link that whoever has it can use: one to
// object storage, or to a file of another Sharkfin.
func signed(u *url.URL) bool {
	q := map[string]bool{}
	for k := range u.Query() {
		q[strings.ToLower(k)] = true
	}
	return q["x-amz-signature"] || q["x-goog-signature"] || (q["sig"] && (q["se"] || q["exp"]))
}
