// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
)

// DefaultAuthRateLimit is the default number of sign-in requests per minute
// allowed from one client address.
const DefaultAuthRateLimit = 120

// rateLimiter allows perMinute requests per minute and client address, in
// bursts of up to perMinute (a token bucket).
type rateLimiter struct {
	perMinute float64
	trusted   []netip.Prefix // proxies whose X-Forwarded-For is believed
	now       func() time.Time
	warnProxy sync.Once

	mu      sync.Mutex
	buckets map[netip.Addr]*bucket
	sweptAt time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// newRateLimiter returns nil, which limits nothing, when perMinute is not
// positive.
func newRateLimiter(perMinute int, trusted []netip.Prefix) *rateLimiter {
	if perMinute <= 0 {
		return nil
	}
	return &rateLimiter{perMinute: float64(perMinute), trusted: trusted, now: time.Now, buckets: map[netip.Addr]*bucket{}}
}

func (l *rateLimiter) wrap(next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wait := l.take(l.clientAddr(r)); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			http.Error(w, "too many sign-in requests, try again later", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// take uses up one request of addr, or returns how long to wait for the next.
func (l *rateLimiter) take(addr netip.Addr) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// A bucket is full again after a minute, so older ones can go.
	if now.Sub(l.sweptAt) > time.Minute {
		for a, b := range l.buckets {
			if now.Sub(b.at) > time.Minute {
				delete(l.buckets, a)
			}
		}
		l.sweptAt = now
	}
	b := l.buckets[addr]
	if b == nil {
		b = &bucket{tokens: l.perMinute, at: now}
		l.buckets[addr] = b
	}
	b.tokens = min(l.perMinute, b.tokens+now.Sub(b.at).Minutes()*l.perMinute)
	b.at = now
	if b.tokens < 1 {
		return time.Duration((1 - b.tokens) / l.perMinute * float64(time.Minute))
	}
	b.tokens--
	return 0
}

// clientAddr returns the address to count r against. X-Forwarded-For is read
// from the right, past trusted proxies only, since a client can write anything
// further left. IPv6 clients are counted per /64, the smallest network a
// single customer gets.
func (l *rateLimiter) clientAddr(r *http.Request) netip.Addr {
	var addr netip.Addr
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		addr = ap.Addr().Unmap()
	}
	forwarded := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if forwarded != "" && !l.isTrusted(addr) {
		l.warnProxy.Do(func() {
			log.Warn("sign-in limits: ignoring X-Forwarded-For from an address outside --trusted-proxies; clients behind that proxy share one limit", "from", addr)
		})
	}
	hops := strings.Split(forwarded, ",")
	for i := len(hops) - 1; i >= 0 && l.isTrusted(addr); i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		addr = hop.Unmap().WithZone("")
	}
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			addr = p.Addr()
		}
	}
	return addr
}

func (l *rateLimiter) isTrusted(addr netip.Addr) bool {
	for _, p := range l.trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ParseTrustedProxies parses a comma-separated list of addresses and CIDRs.
func ParseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if addr, err := netip.ParseAddr(part); err == nil {
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or CIDR", part)
		}
		out = append(out, p)
	}
	return out, nil
}
