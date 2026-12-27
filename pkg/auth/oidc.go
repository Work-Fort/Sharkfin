// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	defaultOIDCRefreshInterval = 15 * time.Minute
	degradedRetryInterval      = 30 * time.Second
	pendingAuthTTL             = 10 * time.Minute
	maxOIDCResponseBytes       = 1 << 20 // 1 MiB
)

var supportedJWSAlgs = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512,
	jose.ES256, jose.ES384, jose.ES512,
	jose.PS256, jose.PS384, jose.PS512,
	jose.EdDSA,
}

const browserSignInUnavailable = "browser sign-in is not available with an explicit JWKS URL; use a bearer token"

// OIDCConfig configures generic OpenID Connect discovery, JWKS validation, and
// browser Authorization Code + PKCE sign-in.
type OIDCConfig struct {
	Issuer string
	// JWKSURL, when set, is fetched directly and discovery is never performed.
	// The issuer is still matched against each token's "iss". Browser sign-in
	// is unavailable in this mode because no authorization endpoint is known.
	JWKSURL         string
	ClientID        string
	ClientSecret    string
	Audiences       []string
	RedirectURL     string
	CACertPath      string
	CacheFile       string
	RefreshInterval time.Duration
	// Hosts are the request hosts whose browser sign-in uses this issuer.
	// Only additional issuers need them; the primary serves all other hosts.
	Hosts []string
	// Namespace keeps an additional issuer's callers apart from everyone
	// else. It is nil for the primary issuer.
	Namespace *Namespace
}

// DiscoveryDoc holds the subset of OIDC discovery metadata needed by Sharkfin.
type DiscoveryDoc struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type oidcDiskCache struct {
	Discovery DiscoveryDoc    `json:"discovery"`
	JWKS      json.RawMessage `json:"jwks"`
	FetchedAt time.Time       `json:"fetched_at"`
}

type pendingAuth struct {
	nonce        string
	codeVerifier string
	redirectURI  string
	returnTo     string
	expiresAt    time.Time
}

// OIDCProvider validates OIDC JWTs using coreos/go-oidc with a disk-cached
// JWKS KeySet (resilient to issuer outages) and serves PKCE web login/logout.
type OIDCProvider struct {
	cfg              OIDCConfig
	httpClient       *http.Client
	allowedAudiences map[string]struct{}
	verifier         *oidc.IDTokenVerifier

	mu                 sync.RWMutex
	discovery          *DiscoveryDoc
	keySet             *jose.JSONWebKeySet
	lastRefreshAttempt time.Time
	sf                 singleflight.Group

	pendingMu sync.Mutex
	pending   map[string]pendingAuth

	stopCh chan struct{}
	doneCh chan struct{}
	closed sync.Once
}

// NewOIDCProvider initializes an OIDCProvider. It loads any disk-cached
// discovery+JWKS first and attempts a live refresh; if the IdP is unreachable
// on startup, it logs a warning and starts cleanly (serving cached keys or
// retrying in the background).
func NewOIDCProvider(ctx context.Context, cfg OIDCConfig) (*OIDCProvider, error) {
	if strings.TrimSpace(cfg.Issuer) == "" {
		return nil, errors.New("oidc issuer is required")
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	if cfg.RefreshInterval <= 0 {
		cfg.RefreshInterval = defaultOIDCRefreshInterval
	}

	httpClient, err := NewHTTPClient(cfg.CACertPath, 10*time.Second)
	if err != nil {
		return nil, err
	}

	audiences := make(map[string]struct{})
	if cfg.ClientID != "" {
		audiences[cfg.ClientID] = struct{}{}
	}
	for _, a := range cfg.Audiences {
		a = strings.TrimSpace(a)
		if a != "" {
			audiences[a] = struct{}{}
		}
	}

	p := &OIDCProvider{
		cfg:              cfg,
		httpClient:       httpClient,
		allowedAudiences: audiences,
		pending:          make(map[string]pendingAuth),
		stopCh:           make(chan struct{}),
		doneCh:           make(chan struct{}),
	}
	p.verifier = oidc.NewVerifier(cfg.Issuer, p, &oidc.Config{
		SkipClientIDCheck: true, // checked against allowedAudiences (multi-client support)
	})

	if err := p.loadCache(); err != nil {
		log.Warn("oidc: failed to load disk cache", "path", cfg.CacheFile, "err", err)
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = p.refresh(fetchCtx)
	cancel()
	if err != nil {
		if p.hasKeys() {
			log.Warn("oidc: issuer unreachable at startup, using cached JWKS", "issuer", cfg.Issuer, "err", err)
		} else {
			log.Warn("oidc: issuer unreachable at startup and no cached JWKS available; retrying in background", "issuer", cfg.Issuer, "err", err)
		}
	}

	go p.refreshLoop(ctx)
	return p, nil
}

// Close stops the background refresh goroutine.
func (p *OIDCProvider) Close() {
	if p == nil {
		return
	}
	p.closed.Do(func() {
		close(p.stopCh)
		<-p.doneCh
	})
}

func (p *OIDCProvider) hasKeys() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.keySet != nil && len(p.keySet.Keys) > 0
}

// VerifySignature implements oidc.KeySet against the cached JSONWebKeySet,
// triggering a singleflight refresh on unknown/missing keys when rate limit allows.
func (p *OIDCProvider) VerifySignature(ctx context.Context, rawJWT string) ([]byte, error) {
	jws, err := jose.ParseSignedCompact(rawJWT, supportedJWSAlgs)
	if err != nil {
		return nil, fmt.Errorf("parse compact jws: %w", err)
	}

	p.mu.RLock()
	set := p.keySet
	lastAttempt := p.lastRefreshAttempt
	p.mu.RUnlock()

	if set != nil && len(set.Keys) > 0 {
		if payload, ok := verifyWithJWKSet(jws, set); ok {
			return payload, nil
		}
		if time.Since(lastAttempt) >= 30*time.Second {
			if err := p.refresh(ctx); err == nil {
				p.mu.RLock()
				set = p.keySet
				p.mu.RUnlock()
				if payload, ok := verifyWithJWKSet(jws, set); ok {
					return payload, nil
				}
			}
		}
		return nil, errors.New("oidc: token signature verification failed")
	}

	if time.Since(lastAttempt) >= 10*time.Second {
		if err := p.refresh(ctx); err == nil {
			p.mu.RLock()
			set = p.keySet
			p.mu.RUnlock()
			if set != nil {
				if payload, ok := verifyWithJWKSet(jws, set); ok {
					return payload, nil
				}
			}
		}
	}
	return nil, errors.New("oidc: JWKS unavailable")
}

func verifyWithJWKSet(jws *jose.JSONWebSignature, set *jose.JSONWebKeySet) ([]byte, bool) {
	var kids []string
	for _, sig := range jws.Signatures {
		if sig.Header.KeyID != "" {
			kids = append(kids, sig.Header.KeyID)
		}
	}
	if len(kids) > 0 {
		for _, kid := range kids {
			for _, k := range set.Key(kid) {
				if payload, err := jws.Verify(k); err == nil {
					return payload, true
				}
			}
		}
		return nil, false
	}
	for _, k := range set.Keys {
		if payload, err := jws.Verify(k); err == nil {
			return payload, true
		}
	}
	return nil, false
}

func (p *OIDCProvider) refreshLoop(ctx context.Context) {
	defer close(p.doneCh)
	for {
		interval := p.cfg.RefreshInterval
		if !p.hasKeys() {
			interval = degradedRetryInterval
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-p.stopCh:
			timer.Stop()
			return
		case <-timer.C:
			rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			if err := p.refresh(rctx); err != nil {
				log.Warn("oidc: background JWKS refresh failed", "issuer", p.cfg.Issuer, "err", err)
			}
			cancel()
		}
	}
}

func (p *OIDCProvider) refresh(ctx context.Context) error {
	_, err, _ := p.sf.Do("refresh", func() (any, error) {
		p.mu.Lock()
		p.lastRefreshAttempt = time.Now()
		p.mu.Unlock()

		doc, err := p.discover(ctx)
		if err != nil {
			return nil, err
		}

		jwksReq, err := http.NewRequestWithContext(ctx, http.MethodGet, doc.JWKSURI, nil)
		if err != nil {
			return nil, fmt.Errorf("build jwks request: %w", err)
		}
		jwksResp, err := p.httpClient.Do(jwksReq)
		if err != nil {
			return nil, fmt.Errorf("fetch jwks %s: %w", doc.JWKSURI, err)
		}
		jwksBody, readErr := io.ReadAll(io.LimitReader(jwksResp.Body, maxOIDCResponseBytes))
		jwksResp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read jwks: %w", readErr)
		}
		if jwksResp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("jwks HTTP %d", jwksResp.StatusCode)
		}

		var set jose.JSONWebKeySet
		if err := json.Unmarshal(jwksBody, &set); err != nil {
			return nil, fmt.Errorf("parse jwks: %w", err)
		}

		p.mu.Lock()
		p.discovery = &doc
		p.keySet = &set
		p.mu.Unlock()

		if err := p.saveCache(doc, jwksBody); err != nil {
			log.Warn("oidc: failed to persist disk cache", "path", p.cfg.CacheFile, "err", err)
		}
		return nil, nil
	})
	return err
}

// discover returns the provider metadata: the explicit JWKS URL when one is
// configured, otherwise the issuer's discovery document.
func (p *OIDCProvider) discover(ctx context.Context) (DiscoveryDoc, error) {
	if p.cfg.JWKSURL != "" {
		return DiscoveryDoc{Issuer: p.cfg.Issuer, JWKSURI: p.cfg.JWKSURL}, nil
	}

	prov, err := oidc.NewProvider(oidc.ClientContext(ctx, p.httpClient), p.cfg.Issuer)
	if err != nil {
		return DiscoveryDoc{}, fmt.Errorf("oidc discovery %s: %w", p.cfg.Issuer, err)
	}
	var doc DiscoveryDoc
	if err := prov.Claims(&doc); err != nil {
		return DiscoveryDoc{}, fmt.Errorf("decode discovery claims: %w", err)
	}
	if doc.JWKSURI == "" {
		return DiscoveryDoc{}, errors.New("discovery document missing jwks_uri")
	}
	ep := prov.Endpoint()
	if doc.AuthorizationEndpoint == "" {
		doc.AuthorizationEndpoint = ep.AuthURL
	}
	if doc.TokenEndpoint == "" {
		doc.TokenEndpoint = ep.TokenURL
	}
	if doc.Issuer == "" {
		doc.Issuer = p.cfg.Issuer
	}
	return doc, nil
}

func (p *OIDCProvider) loadCache() error {
	if p.cfg.CacheFile == "" {
		return nil
	}
	data, err := os.ReadFile(p.cfg.CacheFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var cached oidcDiskCache
	if err := json.Unmarshal(data, &cached); err != nil {
		return err
	}
	if len(cached.JWKS) == 0 {
		return nil
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(cached.JWKS, &set); err != nil {
		return err
	}

	// Another issuer's keys must never verify this issuer's tokens.
	if strings.TrimRight(cached.Discovery.Issuer, "/") != p.cfg.Issuer {
		return nil
	}

	// With an explicit JWKS URL, only trust keys cached for that same
	// URL, and never reuse endpoints from an earlier discovery.
	if p.cfg.JWKSURL != "" {
		if cached.Discovery.JWKSURI != p.cfg.JWKSURL {
			return nil
		}
		cached.Discovery = DiscoveryDoc{Issuer: p.cfg.Issuer, JWKSURI: p.cfg.JWKSURL}
	}

	p.mu.Lock()
	p.discovery = &cached.Discovery
	p.keySet = &set
	p.mu.Unlock()
	return nil
}

func (p *OIDCProvider) saveCache(doc DiscoveryDoc, jwksBody []byte) error {
	if p.cfg.CacheFile == "" {
		return nil
	}
	dir := filepath.Dir(p.cfg.CacheFile)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	payload, err := json.Marshal(oidcDiskCache{
		Discovery: doc,
		JWKS:      json.RawMessage(jwksBody),
		FetchedAt: time.Now().UTC(),
	})
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".oidc-cache-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, p.cfg.CacheFile)
}

// Validate implements auth.Validator for OIDC JWTs.
func (p *OIDCProvider) Validate(ctx context.Context, rawJWT string) (Identity, error) {
	id, _, err := p.validateToken(ctx, rawJWT)
	return id, err
}

func (p *OIDCProvider) validateToken(ctx context.Context, rawJWT string) (Identity, string, error) {
	tok, err := p.verifier.Verify(ctx, rawJWT)
	if err != nil {
		return Identity{}, "", err
	}
	if tok.Subject == "" {
		return Identity{}, "", errors.New("oidc token missing sub claim")
	}

	if len(p.allowedAudiences) > 0 {
		matched := false
		for _, aud := range tok.Audience {
			if _, ok := p.allowedAudiences[aud]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return Identity{}, "", errors.New("oidc token audience not allowed")
		}
	}

	var claims struct {
		PreferredUsername string   `json:"preferred_username"`
		Username          string   `json:"username"`
		Email             string   `json:"email"`
		Name              string   `json:"name"`
		DisplayName       string   `json:"display_name"`
		Type              string   `json:"type"`
		Groups            []string `json:"groups"`
	}
	if err := tok.Claims(&claims); err != nil {
		return Identity{}, "", fmt.Errorf("decode oidc claims: %w", err)
	}

	id := Identity{
		ID:         tok.Subject,
		Username:   firstNonEmpty(claims.PreferredUsername, claims.Username, claims.Email, tok.Subject),
		Name:       claims.Name,
		Type:       normalizeIdentityType(claims.Type),
		Groups:     claims.Groups,
		AuthMethod: "oidc",
		Issuer:     p.cfg.Issuer,
		Person:     isUserClaim(claims.Type),

		OIDCIssuer:  tok.Issuer,
		OIDCSubject: tok.Subject,
	}
	if p.cfg.Namespace != nil {
		id = p.cfg.Namespace.apply(id)
	}
	id.DisplayName = firstNonEmpty(claims.DisplayName, claims.Name, id.Username)
	return id, tok.Nonce, nil
}

func isUserClaim(raw string) bool {
	return strings.EqualFold(strings.TrimSpace(raw), TypeUser)
}

// normalizeIdentityType maps a type asserted by a sign-in provider to
// TypeUser, TypeAgent, or TypeService. Anything unknown is a user.
func normalizeIdentityType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TypeAgent:
		return TypeAgent
	case TypeService, "bot":
		return TypeService
	default:
		return TypeUser
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (p *OIDCProvider) oauth2Config(disc *DiscoveryDoc, redirectURI string) *oauth2.Config {
	authStyle := oauth2.AuthStyleInParams
	if p.cfg.ClientSecret != "" {
		authStyle = oauth2.AuthStyleInHeader
	}
	return &oauth2.Config{
		ClientID:     p.cfg.ClientID,
		ClientSecret: p.cfg.ClientSecret,
		RedirectURL:  redirectURI,
		Endpoint: oauth2.Endpoint{
			AuthURL:   disc.AuthorizationEndpoint,
			TokenURL:  disc.TokenEndpoint,
			AuthStyle: authStyle,
		},
		Scopes: []string{oidc.ScopeOpenID, "profile", "email", "groups"},
	}
}

// HandleLogin initiates an OIDC Authorization Code + PKCE flow.
func (p *OIDCProvider) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if p.cfg.JWKSURL != "" {
		http.Error(w, browserSignInUnavailable, http.StatusServiceUnavailable)
		return
	}
	if p.cfg.ClientID == "" {
		http.Error(w, "OIDC client not configured", http.StatusServiceUnavailable)
		return
	}

	disc := p.ensureDiscovery(r.Context())
	if disc == nil || disc.AuthorizationEndpoint == "" {
		http.Error(w, "OIDC provider unreachable", http.StatusServiceUnavailable)
		return
	}

	state, err := randomURLToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nonce, err := randomURLToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	verifier := oauth2.GenerateVerifier()
	redirectURI := p.effectiveRedirectURL(r)
	returnTo := sanitizeReturnTo(r.URL.Query().Get("return_to"))

	now := time.Now()
	p.pendingMu.Lock()
	for k, v := range p.pending {
		if now.After(v.expiresAt) {
			delete(p.pending, k)
		}
	}
	p.pending[state] = pendingAuth{
		nonce:        nonce,
		codeVerifier: verifier,
		redirectURI:  redirectURI,
		returnTo:     returnTo,
		expiresAt:    now.Add(pendingAuthTTL),
	}
	p.pendingMu.Unlock()

	authURL := p.oauth2Config(disc, redirectURI).AuthCodeURL(
		state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(verifier),
	)
	http.Redirect(w, r, authURL, http.StatusFound)
}

// isPending reports whether this provider started the sign-in with state.
func (p *OIDCProvider) isPending(state string) bool {
	p.pendingMu.Lock()
	defer p.pendingMu.Unlock()
	_, ok := p.pending[state]
	return ok
}

// HandleCallback finishes the OIDC Authorization Code exchange, creates a
// Sharkfin session, sets the HttpOnly session cookie, and redirects.
func (p *OIDCProvider) HandleCallback(store domain.Store, sessions *SessionManager, pol *policy.Reloader, bootstrap ...*BootstrapSuperAdmins) http.HandlerFunc {
	var boot *BootstrapSuperAdmins
	if len(bootstrap) > 0 {
		boot = bootstrap[0]
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if p.cfg.JWKSURL != "" {
			http.Error(w, browserSignInUnavailable, http.StatusServiceUnavailable)
			return
		}
		if errCode := r.URL.Query().Get("error"); errCode != "" {
			log.Warn("oidc callback error", "error", errCode)
			http.Error(w, "authentication failed", http.StatusUnauthorized)
			return
		}
		state := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")
		if state == "" || code == "" {
			http.Error(w, "missing code or state", http.StatusBadRequest)
			return
		}

		p.pendingMu.Lock()
		pa, ok := p.pending[state]
		if ok {
			delete(p.pending, state)
		}
		p.pendingMu.Unlock()
		if !ok || time.Now().After(pa.expiresAt) {
			http.Error(w, "invalid or expired auth state", http.StatusBadRequest)
			return
		}

		disc := p.ensureDiscovery(r.Context())
		if disc == nil || disc.TokenEndpoint == "" {
			http.Error(w, "OIDC provider unreachable", http.StatusServiceUnavailable)
			return
		}

		oauthTok, err := p.oauth2Config(disc, pa.redirectURI).Exchange(
			oidc.ClientContext(r.Context(), p.httpClient),
			code,
			oauth2.VerifierOption(pa.codeVerifier),
		)
		if err != nil {
			log.Warn("oidc token exchange rejected", "err", err)
			http.Error(w, "token exchange rejected", http.StatusUnauthorized)
			return
		}

		rawIDToken, ok := oauthTok.Extra("id_token").(string)
		if !ok || rawIDToken == "" {
			http.Error(w, "missing id_token in response", http.StatusUnauthorized)
			return
		}

		ident, nonce, err := p.validateToken(r.Context(), rawIDToken)
		if err != nil {
			log.Warn("oidc id_token validation failed", "err", err)
			http.Error(w, "invalid id_token", http.StatusUnauthorized)
			return
		}
		if subtle.ConstantTimeCompare([]byte(nonce), []byte(pa.nonce)) != 1 {
			http.Error(w, "oidc nonce mismatch", http.StatusUnauthorized)
			return
		}

		// Someone signed in in a browser. Only a type that says otherwise counts against that.
		ident.Person = ident.Person || ident.Type == TypeUser

		// Everything below trusts the username, so refuse a clash first.
		if err := CheckSignIn(store, ident); err != nil {
			http.Error(w, domain.ErrIdentityConflict.Error(), http.StatusConflict)
			return
		}

		isBootstrapSuper := boot.Matches(ident.ID, ident.Username)
		activePol := pol.Current()
		if activePol != nil && !isBootstrapSuper && !activePol.HasAnyAccess(ident.Principal()) && !IsStoredSuperAdmin(store, ident.ID, ident.Username) {
			http.Error(w, "forbidden by policy", http.StatusForbidden)
			return
		}

		role := domain.RoleForIdentityType(ident.Type)
		if isBootstrapSuper {
			role = domain.RoleSuperAdmin
		} else if activePol != nil {
			role = activePol.ResolvedRole(ident.Principal(), ident.Type)
		}
		if existing, lookupErr := store.GetIdentityByUsername(ident.Username); lookupErr == nil && existing.IsDeactivated() {
			http.Error(w, "account deactivated", http.StatusForbidden)
			return
		}
		localIdent, err := UpsertCaller(store, ident, role)
		if errors.Is(err, domain.ErrIdentityConflict) {
			http.Error(w, domain.ErrIdentityConflict.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "identity provisioning failed", http.StatusInternalServerError)
			return
		}
		if localIdent.IsDeactivated() {
			http.Error(w, "account deactivated", http.StatusForbidden)
			return
		}
		if isBootstrapSuper && localIdent.Role != domain.RoleSuperAdmin {
			if err := store.SetUserRole(localIdent.Username, domain.RoleSuperAdmin); err != nil {
				log.Warn("oidc: promote bootstrap super_admin failed", "user", localIdent.Username, "err", err)
			} else {
				localIdent.Role = domain.RoleSuperAdmin
			}
		} else if activePol != nil && localIdent.Role != domain.RoleSuperAdmin && localIdent.Role != role {
			if err := store.SetUserRole(localIdent.Username, role); err != nil {
				log.Warn("oidc: sync policy role failed", "user", localIdent.Username, "role", role, "err", err)
			} else {
				localIdent.Role = role
			}
		}

		var effectiveGroups []string
		if activePol != nil {
			effectiveGroups = activePol.EffectiveGroups(ident.ID, ident.Username, ident.Groups)
		} else {
			effectiveGroups = append([]string(nil), ident.Groups...)
		}
		if localIdent.Role == domain.RoleSuperAdmin {
			hasSuper := false
			for _, g := range effectiveGroups {
				if g == domain.RoleSuperAdmin {
					hasSuper = true
					break
				}
			}
			if !hasSuper {
				effectiveGroups = append(effectiveGroups, domain.RoleSuperAdmin)
			}
		}

		rawSess, _, err := sessions.CreateFor(ident, localIdent.ID, effectiveGroups)
		if err != nil {
			http.Error(w, "create session failed", http.StatusInternalServerError)
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     SessionCookieName,
			Value:    rawSess,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   isHTTPS(r),
			MaxAge:   int(sessions.TTL().Seconds()),
		})
		http.Redirect(w, r, pa.returnTo, http.StatusFound)
	}
}

// HandleLogout revokes any active Sharkfin session, clears the session cookie,
// and redirects to the OIDC end_session_endpoint (or /auth/logout/callback).
func (p *OIDCProvider) HandleLogout(sessions *SessionManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tok := extractSessionTokenFromRequest(r); tok != "" {
			_ = sessions.Revoke(tok)
		}
		clearSessionCookie(w, r)

		p.mu.RLock()
		disc := p.discovery
		p.mu.RUnlock()

		if disc != nil && disc.EndSessionEndpoint != "" && r.URL.Query().Get("local") != "1" {
			if endURL, err := url.Parse(disc.EndSessionEndpoint); err == nil {
				q := endURL.Query()
				if p.cfg.ClientID != "" {
					q.Set("client_id", p.cfg.ClientID)
				}
				q.Set("post_logout_redirect_uri", p.effectiveLogoutRedirectURL(r))
				endURL.RawQuery = q.Encode()
				http.Redirect(w, r, endURL.String(), http.StatusFound)
				return
			}
		}
		http.Redirect(w, r, "/auth/logout/callback", http.StatusFound)
	}
}

// HandleLogoutCallback completes RP-initiated logout.
func (p *OIDCProvider) HandleLogoutCallback(w http.ResponseWriter, r *http.Request) {
	clearSessionCookie(w, r)
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"logged_out"}`))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><html><body><p>Signed out. <a href="/auth/login">Sign in again</a></p></body></html>`))
}

func (p *OIDCProvider) ensureDiscovery(ctx context.Context) *DiscoveryDoc {
	p.mu.RLock()
	disc := p.discovery
	p.mu.RUnlock()
	if disc != nil && disc.AuthorizationEndpoint != "" {
		return disc
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = p.refresh(rctx)
	cancel()
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.discovery
}

func (p *OIDCProvider) effectiveRedirectURL(r *http.Request) string {
	if p.cfg.RedirectURL != "" {
		return p.cfg.RedirectURL
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/auth/callback", scheme, r.Host)
}

func (p *OIDCProvider) effectiveLogoutRedirectURL(r *http.Request) string {
	if p.cfg.RedirectURL != "" {
		if u, err := url.Parse(p.cfg.RedirectURL); err == nil {
			u.Path = "/auth/logout/callback"
			u.RawQuery = ""
			return u.String()
		}
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/auth/logout/callback", scheme, r.Host)
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
		MaxAge:   -1,
	})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func sanitizeReturnTo(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") {
		return "/ui/"
	}
	return raw
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
