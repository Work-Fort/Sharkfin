// SPDX-License-Identifier: Apache-2.0
package unfurl

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fixtureHTML has the head of a page that was shared in chat: a large picture, a
// theme color and only an SVG icon.
const fixtureHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8">
<title>AI Game Jam</title>
<meta name="description" content="Short description">
<meta name="theme-color" content="#0c0b19">
<link rel="icon" href="/assets/cup.svg" type="image/svg+xml">
<meta property="og:site_name" content="AI Game Jam">
<meta property="og:title" content="Asmongold&#39;s $100,000 AI Game Jam">
<meta property="og:description" content="Build a game with AI.
 Win   prizes.">
<meta property="og:image" content="/assets/og.png">
<meta property="og:image:width" content="9999">
<meta property="og:image:alt" content="A golden cup">
<meta name="twitter:card" content="summary_large_image">
</head><body><meta property="og:title" content="not in the head"></body></html>`

const cupSVG = `<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">
<title>Cup</title><rect width="32" height="32" rx="6" fill="#0c0b19"/><path d="M8 6h16v8a8 8 0 0 1-16 0z" fill="#ffcc33"/></svg>`

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})))
	return b.Bytes()
}

// web is a TLS server that stands for every public host. names are the addresses
// that hosts resolve to, and dialed those that were connected to.
type web struct {
	*http.ServeMux
	srv   *httptest.Server
	names map[string]string

	mu          sync.Mutex
	dialed, sni []string
}

const publicIP = "93.184.216.34"

func newWeb(t *testing.T) *web {
	w := &web{ServeMux: http.NewServeMux(), names: map[string]string{"example.com": publicIP}}
	w.srv = httptest.NewUnstartedServer(w)
	w.srv.EnableHTTP2 = true
	w.srv.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.sni = append(w.sni, h.ServerName)
		return nil, nil
	}}
	w.srv.StartTLS()
	t.Cleanup(w.srv.Close)
	return w
}

// fetcher uses the real transport and its checks. Only name resolution and the
// connection to a checked address are replaced.
func (w *web) fetcher(t *testing.T, skip func(*url.URL) bool) *Fetcher {
	tr := newTransport(&dialer{
		resolve: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, a := range strings.Fields(w.names[host]) {
				out = append(out, netip.MustParseAddr(a))
			}
			if out == nil {
				return nil, errors.New("no such host")
			}
			return out, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			w.mu.Lock()
			w.dialed = append(w.dialed, address)
			w.mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, w.srv.Listener.Addr().String())
		},
	})
	pool := x509.NewCertPool()
	pool.AddCert(w.srv.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	f := New(Options{Transport: tr, Skip: skip})
	t.Cleanup(f.Close)
	return f
}

func (w *web) file(path, contentType string, data []byte) {
	w.HandleFunc(path, func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", contentType)
		_, _ = rw.Write(data)
	})
}

func (w *web) connected() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.dialed)
}

func TestPreviewPublicDialAndRedirects(t *testing.T) {
	t.Run("a shared page", func(t *testing.T) {
		w := newWeb(t)
		w.file("/jam", "text/html; charset=utf-8", []byte(fixtureHTML))
		w.file("/assets/og.png", "image/png", pngOf(t, 1200, 630))
		w.file("/assets/cup.svg", "image/svg+xml", []byte(cupSVG))
		var mu sync.Mutex
		var headers []http.Header
		w.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) { http.NotFound(rw, r) })
		old := w.srv.Config.Handler
		w.srv.Config.Handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			mu.Lock()
			headers = append(headers, r.Header.Clone())
			mu.Unlock()
			rw.Header().Set("Set-Cookie", "track=1")
			old.ServeHTTP(rw, r)
		})
		p, err := w.fetcher(t, nil).Fetch(t.Context(), "https://Example.com:443/jam#top", true)
		require.NoError(t, err)
		require.Equal(t, "Asmongold's $100,000 AI Game Jam", p.Title)
		require.Equal(t, "AI Game Jam", p.SiteName)
		require.Equal(t, "Build a game with AI. Win prizes.", p.Description)
		require.Equal(t, "#0c0b19", p.ThemeColor)
		require.Equal(t, CardLarge, p.CardType)
		require.Equal(t, "A golden cup", p.ImageAlt)
		require.Equal(t, [2]int{1200, 630}, [2]int{p.Image.Width, p.Image.Height})
		require.Equal(t, "image/png", p.Image.ContentType)
		require.Equal(t, "image/png", p.Icon.ContentType, "the SVG was drawn")
		require.GreaterOrEqual(t, p.Icon.Width, 48)
		for _, a := range w.connected() {
			require.Equal(t, publicIP+":443", a, "connects to the address that was checked")
		}
		require.Contains(t, w.sni, "example.com", "the certificate is for the name")
		require.Len(t, headers, 3)
		for _, h := range headers {
			require.Empty(t, h.Get("Cookie"))
			require.Empty(t, h.Get("Referer"))
			require.Empty(t, h.Get("Authorization"))
		}
	})

	t.Run("transport", func(t *testing.T) {
		tr := New(Options{}).client.Transport.(*http.Transport)
		require.Nil(t, tr.Proxy)
		require.True(t, tr.DisableCompression)
		require.Nil(t, New(Options{}).client.Jar)
		require.Equal(t, 10*time.Second, New(Options{}).client.Timeout)
		// The last check is on the address of the socket itself.
		for _, a := range []string{"127.0.0.1:443", "[::1]:443", "169.254.169.254:443"} {
			_, err := newDialer().dial(t.Context(), "tcp", a)
			require.ErrorIs(t, err, ErrNotAllowed, a)
		}
	})

	t.Run("addresses", func(t *testing.T) {
		w := newWeb(t)
		w.file("/", "text/html", []byte(fixtureHTML))
		for name, ips := range map[string]string{
			"loopback": "127.0.0.1", "loopback6": "::1", "ten": "10.0.0.5", "private12": "172.16.3.4", "private16": "192.168.1.1", "metadata": "169.254.169.254",
			"ula": "fd00::1", "link6": "fe80::1", "mapped": "::ffff:10.0.0.1", "zero": "0.0.0.0", "cgnat": "100.64.0.1",
			"one-is-private": publicIP + " 10.0.0.1",
		} {
			w.names[name+".example.com"] = ips
			_, err := w.fetcher(t, nil).Fetch(t.Context(), "https://"+name+".example.com/", true)
			require.ErrorIs(t, err, ErrNotAllowed, name)
		}
		for _, u := range []string{
			"http://example.com/", "https://example.com:8443/", "https://example.com:80/", "https://user:pw@example.com/", "https://user@example.com/",
			"ftp://example.com/", "file:///etc/passwd", "https:///x", "https://127.0.0.1/", "https://[::1]/", "https://[fd00::1]/",
			"https://169.254.169.254/latest/meta-data/", "https://[::ffff:127.0.0.1]/",
		} {
			_, err := w.fetcher(t, nil).Fetch(t.Context(), u, true)
			require.ErrorIs(t, err, ErrNotAllowed, u)
		}
		for _, u := range []string{"https://2130706433/", "https://0x7f.1/", "https://localhost/"} { // names, which no one resolves here
			_, err := w.fetcher(t, nil).Fetch(t.Context(), u, true)
			require.Error(t, err, u)
		}
		require.Empty(t, w.connected(), "nothing was connected to")
	})

	t.Run("redirects", func(t *testing.T) {
		w := newWeb(t)
		w.names["inside.example.com"] = "10.0.0.5"
		w.file("/page", "text/html", []byte(`<title>Landed</title>`))
		w.HandleFunc("/hop/{n}", func(rw http.ResponseWriter, r *http.Request) {
			to := "/page"
			if n := r.PathValue("n"); n != "1" {
				to = fmt.Sprintf("/hop/%c", n[0]-1)
			}
			http.Redirect(rw, r, to, http.StatusFound)
		})
		w.HandleFunc("/to", func(rw http.ResponseWriter, r *http.Request) {
			http.Redirect(rw, r, r.URL.Query().Get("u"), http.StatusFound)
		})
		f := w.fetcher(t, func(u *url.URL) bool { return u.Hostname() == "chat.example.com" })
		p, err := f.Fetch(t.Context(), "https://example.com/hop/5", false)
		require.NoError(t, err)
		require.Equal(t, "Landed", p.Title)
		_, err = f.Fetch(t.Context(), "https://example.com/hop/6", false)
		require.ErrorContains(t, err, "redirects")
		before := len(w.connected())
		for _, to := range []string{
			"https://inside.example.com/", "https://127.0.0.1/", "https://169.254.169.254/latest", "http://example.com/page",
			"https://example.com:8443/page", "https://u:p@example.com/page", "https://chat.example.com/s/token",
		} {
			_, err := f.Fetch(t.Context(), "https://example.com/to?u="+url.QueryEscape(to), false)
			require.ErrorIs(t, err, ErrNotAllowed, to)
		}
		for _, a := range w.connected()[before:] {
			require.Equal(t, publicIP+":443", a)
		}
	})

	t.Run("pictures at private addresses", func(t *testing.T) {
		w := newWeb(t)
		w.names["inside.example.com"] = "192.168.0.10"
		w.file("/", "text/html", []byte(`<title>Trap</title><meta property="og:image" content="https://inside.example.com/a.png">
			<meta name="twitter:image" content="https://169.254.169.254/b.png"><link rel="icon" href="https://inside.example.com/i.png">
			<link rel="icon" href="/away">`))
		w.HandleFunc("/away", func(rw http.ResponseWriter, r *http.Request) {
			http.Redirect(rw, r, "https://inside.example.com/i.png", http.StatusFound)
		})
		w.file("/favicon.ico", "text/html", []byte("not an icon"))
		p, err := w.fetcher(t, nil).Fetch(t.Context(), "https://example.com/", true)
		require.NoError(t, err)
		require.Nil(t, p.Image)
		require.Nil(t, p.Icon)
		require.Equal(t, CardText, p.CardType)
		for _, a := range w.connected() {
			require.Equal(t, publicIP+":443", a)
		}
	})

	t.Run("own and signed links", func(t *testing.T) {
		own := func(u *url.URL) bool { return u.Hostname() == "chat.example.com" }
		require.Equal(t, []string{"https://example.com/"}, Extract(`https://chat.example.com/s/abc https://chat.example.com/media/att_1?sig=x&exp=1
			https://bucket.example.com/f?X-Amz-Signature=abc https://fort.example.net/media/att_1?exp=1&sig=x https://example.com`, own))
		_, err := newWeb(t).fetcher(t, own).Fetch(t.Context(), "https://chat.example.com/s/abc", true)
		require.ErrorIs(t, err, ErrNotAllowed)
	})
}

// withSize changes the size in the header of a PNG.
func withSize(data []byte, w, h uint32) []byte {
	out := bytes.Clone(data)
	binary.BigEndian.PutUint32(out[16:], w)
	binary.BigEndian.PutUint32(out[20:], h)
	binary.BigEndian.PutUint32(out[29:], crc32.ChecksumIEEE(out[12:29]))
	return out
}

// icoOf packs pictures in an ICO file. A nil one becomes a bitmap of 32 by 32.
func icoOf(pics ...[]byte) []byte {
	out := binary.LittleEndian.AppendUint16([]byte{0, 0, 1, 0}, uint16(len(pics)))
	at := 6 + 16*len(pics)
	var body []byte
	for _, p := range pics {
		if p == nil {
			p = make([]byte, 40+32*32*4+32*4)
			binary.LittleEndian.PutUint32(p, 40)
			binary.LittleEndian.PutUint32(p[4:], 32)
			binary.LittleEndian.PutUint32(p[8:], 64)
		}
		out = append(out, 0, 0, 0, 0, 1, 0, 32, 0)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(p)))
		out = binary.LittleEndian.AppendUint32(out, uint32(at+len(body)))
		body = append(body, p...)
	}
	return append(out, body...)
}

// A lossless WebP of 2 by 3 pixels: only its header is read.
var webpFile = append([]byte("RIFF\x1a\x00\x00\x00WEBPVP8L\x0d\x00\x00\x00\x2f"), 1, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)

func TestPreviewRasterLimits(t *testing.T) {
	pic := image.NewRGBA(image.Rect(0, 0, 320, 200))
	var jpg, gifData bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, pic, nil))
	require.NoError(t, gif.Encode(&gifData, pic, nil))

	t.Run("types and sizes", func(t *testing.T) {
		for _, c := range []struct {
			data        []byte
			contentType string
			w, h        int
		}{
			{pngOf(t, 1200, 630), "image/png", 1200, 630},
			{jpg.Bytes(), "image/jpeg", 320, 200},
			{gifData.Bytes(), "image/gif", 320, 200},
			{webpFile, "image/webp", 2, 3},
		} {
			a, err := readImage(c.data)
			require.NoError(t, err, c.contentType)
			require.Equal(t, Asset{c.data, c.contentType, c.w, c.h}, *a)
		}
		for _, data := range [][]byte{icoOf(nil), icoOf(pngOf(t, 16, 16), nil)} {
			a, err := readIcon(data)
			require.NoError(t, err)
			require.Equal(t, Asset{data, "image/x-icon", 32, 32}, *a)
		}
		a, err := readIcon(icoOf(nil, pngOf(t, 256, 128)))
		require.NoError(t, err)
		require.Equal(t, [2]int{256, 128}, [2]int{a.Width, a.Height})
	})

	t.Run("refused pictures", func(t *testing.T) {
		small := pngOf(t, 1, 1)
		_, err := readImage(withSize(small, 8192, 3906))
		require.NoError(t, err)
		for _, size := range [][2]uint32{{8193, 1}, {1, 8193}, {8192, 3907}, {8192, 8192}, {1 << 31, 1 << 31}} {
			_, err := readImage(withSize(small, size[0], size[1]))
			require.Error(t, err, size)
		}
		for name, data := range map[string][]byte{
			"svg": []byte(cupSVG), "html": []byte("<html>"), "empty": nil, "cut off": small[:20], "ico": icoOf(nil), "bmp": []byte("BM123456789012345678901234567890"),
		} {
			_, err := readImage(data)
			require.ErrorIs(t, err, errFormat, name)
		}
		for name, data := range map[string][]byte{
			"ico without pictures":    {0, 0, 1, 0, 0, 0},
			"ico beyond the end":      icoOf(nil)[:100],
			"ico with too many":       {0, 0, 1, 0, 255, 255},
			"ico with a huge picture": icoOf(withSize(small, 5000, 5000)),
			"ico with an svg":         icoOf([]byte(cupSVG)),
			"large icon":              pngOf(t, 1025, 10),
			"text":                    []byte("hello"),
		} {
			_, err := readIcon(data)
			require.Error(t, err, name)
		}
	})

	t.Run("downloads", func(t *testing.T) {
		w := newWeb(t)
		var bomb bytes.Buffer
		gz := gzip.NewWriter(&bomb)
		_, _ = gz.Write(pngOf(t, 10, 10))
		_, _ = gz.Write(make([]byte, 50<<20))
		require.NoError(t, gz.Close())
		w.HandleFunc("/bomb.png", func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Encoding", "gzip")
			_, _ = rw.Write(bomb.Bytes())
		})
		w.HandleFunc("/chunked.png", func(rw http.ResponseWriter, _ *http.Request) { // no Content-Length
			_, _ = rw.Write(pngOf(t, 10, 10))
			for range 6 {
				rw.(http.Flusher).Flush()
				_, _ = rw.Write(make([]byte, 1<<20))
			}
		})
		w.file("/lie.png", "image/png", []byte(cupSVG))
		w.file("/ok.png", "text/plain", pngOf(t, 640, 480))
		w.file("/icon.png", "image/png", append(pngOf(t, 32, 32), make([]byte, maxIconBytes)...))
		page := func(img string) string {
			return `<title>T</title><meta property="og:image" content="` + img + `"><link rel="icon" href="/icon.png">`
		}
		var html string
		w.HandleFunc("/page", func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Type", "text/html")
			_, _ = rw.Write([]byte(html))
		})
		f := w.fetcher(t, nil)
		for _, img := range []string{"/bomb.png", "/chunked.png", "/lie.png", "/missing.png"} {
			html = page(img)
			p, err := f.Fetch(t.Context(), "https://example.com/page", true)
			require.NoError(t, err, img)
			require.Nil(t, p.Image, img)
			require.Nil(t, p.Icon, "the icon is too large")
			require.Equal(t, CardText, p.CardType)
		}
		html = page("/ok.png")
		p, err := f.Fetch(t.Context(), "https://example.com/page", true)
		require.NoError(t, err)
		require.Equal(t, "image/png", p.Image.ContentType, "from the bytes, not the header")
		require.Equal(t, CardLarge, p.CardType)
		p, err = f.Fetch(t.Context(), "https://example.com/page", false)
		require.NoError(t, err)
		require.Nil(t, p.Image)
	})

	t.Run("page", func(t *testing.T) {
		w := newWeb(t)
		var bomb bytes.Buffer
		gz := gzip.NewWriter(&bomb)
		_, _ = gz.Write([]byte("<!-- "))
		_, _ = gz.Write(make([]byte, 20<<20))
		_, _ = gz.Write([]byte(" --><title>Too late</title>"))
		require.NoError(t, gz.Close())
		w.HandleFunc("/bomb", func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Content-Type", "text/html")
			rw.Header().Set("Content-Encoding", "gzip")
			_, _ = rw.Write(bomb.Bytes())
		})
		w.file("/late", "text/html", []byte(strings.Repeat(" ", maxHTMLBytes)+"<title>Too late</title>"))
		w.file("/body", "text/html", []byte("<head></head><title>In the body</title>"))
		w.file("/blank", "text/html", []byte("<title> \n </title><meta name=description content=x>"))
		w.file("/json", "application/json", []byte("<title>JSON</title>"))
		for _, path := range []string{"bomb", "late", "body", "blank", "json"} {
			_, err := w.fetcher(t, nil).Fetch(t.Context(), "https://example.com/"+path, true)
			require.ErrorIs(t, err, ErrNoPreview, path)
		}
		_, err := w.fetcher(t, nil).Fetch(t.Context(), "https://example.com/gone", true)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNoPreview)

		base, _ := url.Parse("https://example.com/a/b")
		for in, want := range map[string]string{
			"#0c0b19": "#0c0b19", "#ABCDEF": "#ABCDEF", "#fff": "", "red": "", "#0c0b19;x:url(//evil)": "", "#12345g": "", "#0c0b1900": "",
		} {
			h, err := readHead(strings.NewReader(`<title>T</title><meta name="theme-color" content="`+in+`">`), "text/html", base)
			require.NoError(t, err)
			require.Equal(t, want, h.themeColor, in)
		}
		h, err := readHead(strings.NewReader("<title>a\u202eb\x00\n c</title>"), "text/html; charset=utf-8", base)
		require.NoError(t, err)
		require.Equal(t, "ab c", h.title)
	})

	t.Run("cards", func(t *testing.T) {
		for _, c := range []struct {
			card string
			w, h int
			want string
		}{
			{"", 0, 0, CardText}, {"summary_large_image", 1200, 630, CardLarge}, {"", 300, 150, CardLarge}, {"summary", 1200, 630, CardCompact},
			{"", 299, 150, CardCompact}, {"", 300, 149, CardCompact}, {"", 600, 500, CardLarge}, {"", 599, 500, CardCompact},
		} {
			var img *Asset
			if c.w > 0 {
				img = &Asset{Width: c.w, Height: c.h}
			}
			require.Equal(t, c.want, cardType(c.card, img), "%+v", c)
		}
	})

	t.Run("svg icons", func(t *testing.T) {
		a, err := readIcon([]byte(cupSVG))
		require.NoError(t, err)
		require.Equal(t, "image/png", a.ContentType)
		img, err := png.Decode(bytes.NewReader(a.Data))
		require.NoError(t, err)
		require.Equal(t, image.Rect(0, 0, 64, 64), img.Bounds())
		require.Equal(t, [2]int{64, 64}, [2]int{a.Width, a.Height})
		require.Equal(t, color.NRGBA{0xff, 0xcc, 0x33, 0xff}, color.NRGBAModel.Convert(img.At(32, 20)), "the cup")

		svg := func(inner string) string {
			return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">` + inner + `</svg>`
		}
		box := `<rect width="32" height="32" fill="#fff"/>`
		for name, data := range map[string]string{
			"doctype":        `<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]>` + svg(box+`<text>&x;</text>`),
			"entities":       `<!DOCTYPE svg [<!ENTITY a "aaaa"><!ENTITY b "&a;&a;&a;">]>` + svg(box),
			"unknown entity": svg(box + `<text>&x;</text>`),
			"script":         svg(box + `<script>alert(1)</script>`),
			"event handler":  svg(`<rect width="32" height="32" onload="alert(1)"/>`),
			"foreign object": svg(box + `<foreignObject><b/></foreignObject>`),
			"image":          svg(box + `<image href="https://example.com/a.png"/>`),
			"use":            svg(box + `<use href="#a"/>`),
			"oversized":      svg(box + `<!--` + strings.Repeat("x", maxSVGBytes) + `-->`),
			"many elements":  svg(strings.Repeat("<g/>", maxSVGElements+1)),
			"deep":           svg(strings.Repeat("<g>", 100) + box + strings.Repeat("</g>", 100)),
			"not closed":     `<svg viewBox="0 0 1 1"><rect`,
			"not svg":        `<html><svg/></html>`,
			"no size":        `<svg xmlns="http://www.w3.org/2000/svg">` + box + `</svg>`,
			"endless size":   `<svg viewBox="0 0 1e300 1e300">` + box + `</svg>`,
			"nothing drawn":  svg(""),
			"dashes":         svg(`<path d="M0 0H1e9" stroke="#000" stroke-dasharray="0.0001"/>`),
		} {
			start := time.Now()
			a, err := readIcon([]byte(data))
			require.Error(t, err, name)
			require.Nil(t, a, name)
			require.Less(t, time.Since(start), 5*time.Second, name)
		}
		// Coordinates far away must not take long, whatever comes of them.
		start := time.Now()
		_, _ = readIcon([]byte(svg(strings.Repeat(`<path d="M-1e9 -1e9L1e9 1e9L-1e9 1e9z" stroke="#000" stroke-width="1e8"/>`, 300))))
		require.Less(t, time.Since(start), 5*time.Second)

		// A page whose icon can't be drawn keeps its card.
		w := newWeb(t)
		w.file("/", "text/html", []byte(fixtureHTML))
		w.file("/assets/og.png", "image/png", pngOf(t, 1200, 630))
		w.file("/assets/cup.svg", "image/svg+xml", []byte(svg(`<script/>`)))
		p, err := w.fetcher(t, nil).Fetch(t.Context(), "https://example.com/", true)
		require.NoError(t, err)
		require.Nil(t, p.Icon)
		require.Equal(t, CardLarge, p.CardType)
	})

	t.Run("icon order", func(t *testing.T) {
		base, _ := url.Parse("https://example.com/a/b")
		h, err := readHead(strings.NewReader(`<link rel="icon" href="v.svg"><link rel="icon" sizes="16x16" href="16.png">
			<link rel="shortcut icon" href="any.ico"><link rel="icon" sizes="96x96" href="/96.png"><link rel="stylesheet" href="x.css">`), "text/html", base)
		require.NoError(t, err)
		var got []string
		for _, u := range h.icons {
			got = append(got, u.Path)
		}
		require.Equal(t, []string{"/96.png", "/a/any.ico", "/favicon.ico"}, got)
	})

	t.Run("links of a message", func(t *testing.T) {
		for body, want := range map[string][]string{
			"see https://a.example/x.":                                                {"https://a.example/x"},
			"[text](https://a.example/x) and https://a.example/x#part":                {"https://a.example/x"},
			"[x](HTTPS://A.example)":                                                  {"https://a.example/"},
			"https://a.example https://b.example https://c.example https://d.example": {"https://a.example/", "https://b.example/", "https://c.example/"},
			"`https://a.example`":                                                     nil,
			"```\nhttps://a.example\n```":                                             nil,
			"    https://a.example":                                                   nil,
			"<https://a.example>":                                                     nil,
			"[x](<https://a.example>) <https://b.example/?q=1>":                       nil,
			"http://a.example ftp://a.example a.example www.a.example":                nil,
			"https://u:p@a.example/ https://a.example:8443/":                          nil,
			"![pic](https://a.example/p.png)":                                         nil,
			"<https://a.example> but https://b.example":                               {"https://b.example/"},
			"[x](https://bücher.example/)":                                            {"https://xn--bcher-kva.example/"},
		} {
			require.Equal(t, want, Extract(body, nil), body)
		}
		require.Equal(t, Hash("https://a.example/"), Hash("https://a.example/"))
		require.Len(t, Hash("x"), 64)
	})
}
