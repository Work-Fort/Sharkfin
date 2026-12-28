// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Namespace holds the prefixes that keep an additional issuer's callers from
// taking an internal subject or group. Usernames need none: Identity.External
// keeps them from giving any right, and CheckSignIn refuses those in use.
type Namespace struct {
	PrincipalPrefix string // before the subject, e.g. "tester:"
	UsernamePrefix  string // before the username, e.g. "ext-"; may be empty
	GroupPrefix     string // before each group, e.g. "tester:"
}

// Prefixes used when an additional issuer sets none.
var (
	DefaultPrincipalPrefix = policy.DefaultOutsidePrefixes.Subject
	DefaultUsernamePrefix  = policy.DefaultOutsidePrefixes.Username
	DefaultGroupPrefix     = policy.DefaultOutsidePrefixes.Group
)

var usernamePrefixRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// apply moves id into the namespace. The issuer's word on type is ignored.
func (n *Namespace) apply(id Identity) Identity {
	id.ID = n.PrincipalPrefix + id.ID
	id.Username = n.UsernamePrefix + id.Username
	id.Type = TypeUser
	id.External = true
	var groups []string
	for _, g := range id.Groups {
		if g != "" {
			groups = append(groups, n.GroupPrefix+g)
		}
	}
	id.Groups = groups
	return id
}

func (n *Namespace) validate() error {
	// The colon keeps a prefix from completing an internal name, such as
	// "super_" and a group called "admin".
	if len(n.PrincipalPrefix) < 2 || !strings.HasSuffix(n.PrincipalPrefix, ":") {
		return fmt.Errorf("principal prefix %q must be a name ending in \":\"", n.PrincipalPrefix)
	}
	if len(n.GroupPrefix) < 2 || !strings.HasSuffix(n.GroupPrefix, ":") {
		return fmt.Errorf("group prefix %q must be a name ending in \":\"", n.GroupPrefix)
	}
	if domain.IsReservedAuthID(n.PrincipalPrefix) {
		return fmt.Errorf("principal prefix %q is reserved", n.PrincipalPrefix)
	}
	if n.UsernamePrefix != "" && !usernamePrefixRe.MatchString(n.UsernamePrefix) {
		return fmt.Errorf("username prefix %q must consist of letters, digits, \"-\" and \"_\"", n.UsernamePrefix)
	}
	return nil
}

// OutsidePrefixes returns the prefixes of the additional issuers, for policy
// checks.
func OutsidePrefixes(extra []OIDCConfig) []policy.OutsidePrefixes {
	var out []policy.OutsidePrefixes
	for _, cfg := range extra {
		if n := cfg.Namespace; n != nil {
			out = append(out, policy.OutsidePrefixes{Subject: n.PrincipalPrefix, Username: n.UsernamePrefix, Group: n.GroupPrefix})
		}
	}
	return out
}

// OIDCIssuers signs callers in through a primary OIDC issuer and any number of
// additional ones, each in its own namespace.
type OIDCIssuers struct {
	all []*OIDCProvider // the primary issuer comes first
}

// NewOIDCIssuers checks that the issuers can't be mistaken for one another and
// starts a provider for each.
func NewOIDCIssuers(ctx context.Context, primary OIDCConfig, extra ...OIDCConfig) (*OIDCIssuers, error) {
	configs := append([]OIDCConfig{primary}, extra...)
	if err := checkIssuers(configs); err != nil {
		return nil, err
	}
	s := &OIDCIssuers{}
	for _, cfg := range configs {
		p, err := NewOIDCProvider(ctx, cfg)
		if err != nil {
			s.Close()
			return nil, err
		}
		s.all = append(s.all, p)
	}
	return s, nil
}

func checkIssuers(configs []OIDCConfig) error {
	issuers, caches, hosts := map[string]bool{}, map[string]bool{}, map[string]bool{}
	if u, err := url.Parse(configs[0].RedirectURL); err == nil && u.Host != "" {
		hosts[normalizeHost(u.Host)] = true
	}
	for i, cfg := range configs {
		issuer := strings.TrimRight(cfg.Issuer, "/")
		if issuers[issuer] {
			return fmt.Errorf("oidc issuer %q is configured twice", issuer)
		}
		issuers[issuer] = true
		// A shared cache would make one issuer's keys valid for another.
		if cfg.CacheFile != "" && caches[cfg.CacheFile] {
			return fmt.Errorf("oidc issuer %q shares its JWKS cache file with another issuer", issuer)
		}
		caches[cfg.CacheFile] = true
		if i == 0 {
			continue
		}

		if cfg.Namespace == nil {
			return fmt.Errorf("additional oidc issuer %q has no namespace", issuer)
		}
		if err := cfg.Namespace.validate(); err != nil {
			return fmt.Errorf("oidc issuer %q: %w", issuer, err)
		}
		for _, other := range configs[1:i] {
			a, b := cfg.Namespace.PrincipalPrefix, other.Namespace.PrincipalPrefix
			if strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
				return fmt.Errorf("oidc issuers %q and %q have overlapping principal prefixes", other.Issuer, issuer)
			}
		}
		if cfg.ClientID == "" && len(cfg.Audiences) == 0 {
			return fmt.Errorf("oidc issuer %q needs a client ID or audiences", issuer)
		}
		if cfg.ClientID != "" && len(cfg.Hosts) == 0 {
			return fmt.Errorf("oidc issuer %q has a client ID but no hosts to offer browser sign-in on", issuer)
		}
		for _, h := range cfg.Hosts {
			host := normalizeHost(h)
			if host == "" || strings.ContainsAny(h, "/ ") {
				return fmt.Errorf("oidc issuer %q: invalid host %q", issuer, h)
			}
			if hosts[host] {
				return fmt.Errorf("oidc issuer %q: host %q already belongs to another issuer", issuer, h)
			}
			hosts[host] = true
		}
	}
	return nil
}

// normalizeHost lowercases a request host and drops its port.
func normalizeHost(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// Close stops every provider.
func (s *OIDCIssuers) Close() {
	for _, p := range s.all {
		p.Close()
	}
}

// Validate implements Validator. The token's own "iss" only selects the
// provider, which then verifies the signature and the issuer.
func (s *OIDCIssuers) Validate(ctx context.Context, rawJWT string) (Identity, error) {
	if p := s.byIssuer(unverifiedIssuer(rawJWT)); p != nil {
		return p.Validate(ctx, rawJWT)
	}
	return s.all[0].Validate(ctx, rawJWT)
}

func unverifiedIssuer(rawJWT string) string {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Issuer string `json:"iss"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Issuer
}

func (s *OIDCIssuers) byIssuer(issuer string) *OIDCProvider {
	for _, p := range s.all {
		if p.cfg.Issuer == issuer {
			return p
		}
	}
	return nil
}

// SignInID returns the Identity.ID that subject gets when it signs in at issuer
// now. ok is false unless issuer is exactly, also in its trailing slash, one of
// the issuers trusted at the moment.
func (s *OIDCIssuers) SignInID(issuer, subject string) (id string, ok bool) {
	if s == nil || issuer == "" || subject == "" {
		return "", false
	}
	p := s.byIssuer(issuer)
	if p == nil {
		return "", false
	}
	if p.cfg.Namespace != nil {
		return p.cfg.Namespace.PrincipalPrefix + subject, true
	}
	return subject, true
}

var (
	// ErrIssuerNotConfigured refuses an issuer that isn't exactly one of those
	// trusted at the moment.
	ErrIssuerNotConfigured = errors.New("not a configured additional OIDC issuer")
	// ErrPrimaryIssuer refuses the primary issuer.
	ErrPrimaryIssuer = errors.New("the primary OIDC issuer is not an additional one")
)

// ExternalSignInID is SignInID for the additional issuers only.
func (s *OIDCIssuers) ExternalSignInID(issuer, subject string) (string, error) {
	id, ok := s.SignInID(issuer, subject)
	switch {
	case !ok:
		return "", ErrIssuerNotConfigured
	case s.all[0].cfg.Issuer == issuer:
		return "", ErrPrimaryIssuer
	}
	return id, nil
}

// byHost returns the issuer whose browser sign-in the request's host offers.
func (s *OIDCIssuers) byHost(r *http.Request) *OIDCProvider {
	host := normalizeHost(r.Host)
	for _, p := range s.all[1:] {
		for _, h := range p.cfg.Hosts {
			if normalizeHost(h) == host {
				return p
			}
		}
	}
	return s.all[0]
}

// HandleLogin starts browser sign-in with the issuer for the request's host.
func (s *OIDCIssuers) HandleLogin(w http.ResponseWriter, r *http.Request) {
	s.byHost(r).HandleLogin(w, r)
}

// HandleCallback finishes a sign-in with the issuer that started it.
func (s *OIDCIssuers) HandleCallback(store domain.Store, sessions *SessionManager, pol *policy.Reloader, boot *BootstrapSuperAdmins) http.HandlerFunc {
	handlers := make(map[*OIDCProvider]http.HandlerFunc, len(s.all))
	for _, p := range s.all {
		handlers[p] = p.HandleCallback(store, sessions, pol, boot)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		for _, p := range s.all {
			if p.isPending(state) {
				handlers[p](w, r)
				return
			}
		}
		handlers[s.byHost(r)](w, r)
	}
}

// HandleLogout revokes the caller's session and logs out of the issuer that
// signed it in. Without a session that names one, the host decides.
func (s *OIDCIssuers) HandleLogout(sessions *SessionManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.byHost(r)
		if tok := extractSessionTokenFromRequest(r); tok != "" {
			if from := s.byIssuer(sessions.issuerOf(tok)); from != nil {
				p = from
			}
		}
		p.HandleLogout(sessions)(w, r)
	}
}

// HandleLogoutCallback completes RP-initiated logout.
func (s *OIDCIssuers) HandleLogoutCallback(w http.ResponseWriter, r *http.Request) {
	s.all[0].HandleLogoutCallback(w, r)
}

var _ Validator = (*OIDCIssuers)(nil)
