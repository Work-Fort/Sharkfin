// SPDX-License-Identifier: Apache-2.0

// Package unfurl reads the title, text, picture and icon that a web page has for
// link previews. Users choose the pages, so it only connects to public addresses,
// and limits the time and the size of everything it reads.
package unfurl

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/netguard"
)

const (
	maxRedirects   = 5
	totalTimeout   = 10 * time.Second
	connectTimeout = 4 * time.Second
	maxHTMLBytes   = 512 << 10
	maxImageBytes  = 5 << 20
	maxIconBytes   = 256 << 10
	maxIconTries   = 3

	userAgent = "Mozilla/5.0 (compatible; LinkPreview/1.0)"
)

// ErrNoPreview means that the page was read, but has no title.
var ErrNoPreview = errors.New("unfurl: the page has no preview")

// Kinds of a preview card.
const (
	CardLarge   = "large"
	CardCompact = "compact"
	CardText    = "text"
)

// Page is the preview of a web page. Its texts are plain text from that page.
type Page struct {
	SiteName, Title, Description string
	ThemeColor                   string // #rrggbb or empty
	CardType                     string
	ImageAlt                     string
	Image, Icon                  *Asset // nil without one
}

// Asset is a picture. Its type and size come from its bytes.
type Asset struct {
	Data          []byte
	ContentType   string
	Width, Height int
}

// Options configures a Fetcher.
type Options struct {
	// Transport replaces the one that only connects to public addresses, for tests.
	Transport http.RoundTripper
	// Skip reports addresses that are never fetched, also not after a redirect.
	Skip func(*url.URL) bool
}

// Fetcher reads web pages. It may be used concurrently.
type Fetcher struct {
	client *http.Client
	skip   func(*url.URL) bool
}

// New returns a Fetcher.
func New(o Options) *Fetcher {
	f := &Fetcher{skip: o.Skip}
	tr := o.Transport
	if tr == nil {
		tr = newTransport(newDialer())
	}
	f.client = &http.Client{
		Transport: tr,
		Jar:       nil, // no cookies
		Timeout:   totalTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errors.New("unfurl: too many redirects")
			}
			req.Header.Del("Referer")
			return f.check(req.URL)
		},
	}
	return f
}

// Close closes idle connections.
func (f *Fetcher) Close() { f.client.CloseIdleConnections() }

func (f *Fetcher) check(u *url.URL) error {
	if err := checkURL(u); err != nil {
		return err
	}
	if signed(u) || (f.skip != nil && f.skip(u)) {
		return ErrNotAllowed
	}
	return nil
}

// dialer connects to public addresses on port 443 only. It resolves the name
// itself and connects to an address it has checked, so that the name can't lead
// elsewhere by then.
type dialer struct {
	resolve func(ctx context.Context, network, host string) ([]netip.Addr, error)
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
}

func newDialer() *dialer {
	d := &net.Dialer{
		Timeout: connectTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !netguard.Public(ap.Addr()) {
				return ErrNotAllowed
			}
			return nil
		},
	}
	return &dialer{resolve: net.DefaultResolver.LookupNetIP, dial: d.DialContext}
}

// DialContext refuses a name when any of its addresses isn't public.
func (d *dialer) DialContext(ctx context.Context, _, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, ErrNotAllowed
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = d.resolve(ctx, "ip", host); err != nil {
		return nil, fmt.Errorf("unfurl: resolve host: %w", err)
	}
	for _, a := range addrs {
		if !netguard.Public(a) {
			return nil, ErrNotAllowed
		}
	}
	err = errors.New("unfurl: the host has no address")
	for _, a := range addrs {
		var conn net.Conn
		if conn, err = d.dial(ctx, "tcp", netip.AddrPortFrom(a.Unmap(), 443).String()); err == nil {
			return conn, nil
		}
	}
	return nil, err
}

// newTransport verifies certificates against the name in the URL, not the address.
func newTransport(d *dialer) *http.Transport {
	return &http.Transport{
		Proxy:                  nil, // it would connect for us, unchecked
		DialContext:            d.DialContext,
		DisableCompression:     true, // see get, which limits what it unpacks
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    connectTimeout,
		ResponseHeaderTimeout:  totalTimeout,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           16,
		IdleConnTimeout:        5 * time.Second,
	}
}

// response is an open answer. Body is unpacked and not limited.
type response struct {
	*http.Response
	Body io.Reader
}

func (f *Fetcher) get(ctx context.Context, u *url.URL, accept string) (*response, error) {
	if err := f.check(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	res, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	out := &response{Response: res, Body: res.Body}
	if res.StatusCode != http.StatusOK {
		err = fmt.Errorf("unfurl: status %d", res.StatusCode)
	} else {
		switch strings.ToLower(res.Header.Get("Content-Encoding")) {
		case "", "identity":
		case "gzip": // some servers send it unasked
			out.Body, err = gzip.NewReader(res.Body)
		default:
			err = errors.New("unfurl: unknown content encoding")
		}
	}
	if err != nil {
		res.Body.Close()
		return nil, err
	}
	return out, nil
}

// Fetch reads the page at a URL from Extract, and its picture and icon when assets
// is set. A page without those, or with unusable ones, still has a preview. It
// returns ErrNoPreview when there is nothing to show.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string, assets bool) (p *Page, err error) {
	defer recovered(&err)
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	u, err := normalize(rawURL)
	if err != nil {
		return nil, err
	}
	res, err := f.get(ctx, u, "text/html,application/xhtml+xml")
	if err != nil {
		return nil, err
	}
	h, err := readHead(io.LimitReader(res.Body, maxHTMLBytes), res.Header.Get("Content-Type"), res.Request.URL)
	res.Response.Body.Close()
	if err != nil {
		return nil, err
	}
	if h.title == "" {
		return nil, ErrNoPreview
	}
	p = &Page{SiteName: h.siteName, Title: h.title, Description: h.description, ThemeColor: h.themeColor}
	if assets {
		var wg sync.WaitGroup
		wg.Go(func() { p.Image = f.first(ctx, h.images, maxImageBytes, readImage) })
		wg.Go(func() { p.Icon = f.first(ctx, h.icons, maxIconBytes, readIcon) })
		wg.Wait()
	}
	if p.Image != nil {
		p.ImageAlt = h.imageAlt
	}
	p.CardType = cardType(h.card, p.Image)
	return p, nil
}

// first returns the first of the pictures that can be used.
func (f *Fetcher) first(ctx context.Context, urls []*url.URL, limit int64, read func([]byte) (*Asset, error)) *Asset {
	for _, u := range urls {
		if a, err := f.asset(ctx, u, limit, read); err == nil {
			return a
		}
	}
	return nil
}

func (f *Fetcher) asset(ctx context.Context, u *url.URL, limit int64, read func([]byte) (*Asset, error)) (a *Asset, err error) {
	defer recovered(&err) // runs in its own goroutine
	res, err := f.get(ctx, u, "image/*")
	if err != nil {
		return nil, err
	}
	defer res.Response.Body.Close()
	if res.ContentLength > limit {
		return nil, errTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return read(data)
}

// recovered turns a panic of a decoder, which read untrusted data, into an error.
func recovered(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("unfurl: %v", r)
	}
}

func cardType(twitterCard string, img *Asset) string {
	switch {
	case img == nil:
		return CardText
	case twitterCard == "summary", img.Width < 300, img.Height < 150, img.Width*10 < img.Height*12:
		return CardCompact
	}
	return CardLarge
}
