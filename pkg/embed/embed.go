// SPDX-License-Identifier: Apache-2.0

// Package embed runs Sharkfin inside another Go program. It binds no port, reads
// no flags or environment variables and never ends the process. Several modules
// can run in one process, each with its own database.
package embed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/push"
	"github.com/Work-Fort/sharkfin/pkg/localseed"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

const (
	moduleName   = "sharkfin"
	modulePrefix = "/sharkfin"

	// DefaultPongTimeout applies when Config.PongTimeout is zero.
	DefaultPongTimeout = 20 * time.Second
)

// Config configures one module. DatabaseDSN and a way to sign in (OIDC,
// PassportURL or MTLS) are required.
type Config struct {
	// DatabaseDSN is a postgres:// URL or the path of an SQLite file. The
	// database, or the schema in search_path, must belong to this module alone.
	// Its role needs no rights beyond that.
	DatabaseDSN string
	// DataDir holds attachments and cached OIDC keys. Without it, keys are not
	// cached on disk, and attachments are off unless Media has a store.
	DataDir string
	// Stateless keeps this module from writing to the host's disk. It needs a
	// postgres:// DatabaseDSN and takes neither DataDir nor OIDC.CacheFile: sign-in
	// keys stay in memory, also those of OIDCIssuersFile, and are fetched again at
	// each start. It implies DirectOnly for Media.
	Stateless bool
	// FortID names the Fort in this module's log lines.
	FortID string
	// PublicURL is where browsers reach Handler, with the path it is mounted at.
	// It is the default for the OIDC redirect URL and for public share links.
	PublicURL string
	Version   string

	OIDC *auth.OIDCConfig
	// OIDCIssuersFile lists additional issuers. It needs OIDC or LocalMode.
	OIDCIssuersFile string
	PassportURL     string
	// MTLS enables MTLSHandler. The module never listens, so Addr and the files
	// may stay empty: the program's own TLS listener must then verify client
	// certificates, against a CA that only signs for this Fort.
	MTLS *auth.MTLSConfig

	PolicyFile string
	// RequirePolicy refuses to start when no policy is loaded.
	RequirePolicy bool
	// DenyWithoutPolicy refuses everyone but super admins until there is a policy.
	DenyWithoutPolicy    bool
	BootstrapSuperAdmins *auth.BootstrapSuperAdmins
	// SeedChannels is read once, to create these channels as default ones.
	SeedChannels []string
	// LocalMode imports SeedFile (default localseed.DefaultPath) at the first
	// start, and implies RequirePolicy.
	LocalMode      bool
	SeedFile       string
	TrustedProxies []netip.Prefix
	// AuthRateLimit is how many sign-in requests per minute one client address
	// may make: 0 means daemon.DefaultAuthRateLimit, less than 0 no limit.
	AuthRateLimit int

	Hive              *teams.Config
	FlowURL           string
	FlowWebhookSecret string
	WebhookTLS        *daemon.WebhookTLSConfig
	// Media defaults to files in DataDir. Without a Store or Database, it uses those
	// too. Set DirectOnly where files must not pass through this program.
	Media *daemon.MediaConfig
	// UploadQuota limits what this Fort's uploads may store. It needs a Media with
	// DirectOnly, and takes the place of its Quota.
	UploadQuota media.UploadQuota
	// DisableLinkPreviews keeps Sharkfin from reading the pages that messages link
	// to. Otherwise it connects to any public address, on port 443.
	DisableLinkPreviews bool
	// LinkPreviewTransport replaces the one that only connects to public addresses.
	// It is for tests: previews then go wherever it lets them.
	LinkPreviewTransport http.RoundTripper
	// Push wakes mobile devices; nil turns it off. With a RelayOrigin but no
	// Relay, the relay is set up with this module's own sender key.
	Push                      *daemon.PushConfig
	AlertmanagerWebhookSecret string
	AlertmanagerChannel       string

	// UIDir is a directory with the built web UI.
	UIDir string
	// EmbeddedUI holds the built web UI below "dist/", like web.Dist. Without
	// it and UIDir, web.Dist is used, which is empty unless the program is
	// built with the "ui" tag.
	EmbeddedUI fs.FS

	PongTimeout time.Duration // default DefaultPongTimeout
	SessionTTL  time.Duration // default auth.DefaultSessionTTL
	// Logger gets the module's start and stop messages; nil uses slog.Default.
	// Everything else is logged through the default logger of
	// github.com/charmbracelet/log, which this package never changes.
	Logger *slog.Logger
}

// Module is a running Sharkfin.
type Module struct {
	store  domain.Store
	server *daemon.Server
	cancel context.CancelFunc
	log    *slog.Logger

	// detach keeps the end of Start's ctx from stopping the background work. It
	// returns false when that has begun; stopped is closed once it is done.
	detach  func() bool
	stopped chan struct{}

	closeOnce sync.Once
	closeErr  error
}

// Start opens the database, migrates it and starts Sharkfin without listening.
//
// ctx owns the background work: when it ends, that work stops, and so do open
// WebSockets and event streams. The handlers still answer, so that the program
// can finish its requests, but policy files and sign-in keys are no longer
// refreshed. Call Close soon after, as only Close releases the database.
func Start(ctx context.Context, cfg Config) (_ *Module, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("sharkfin: %w", err)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("module", moduleName)
	if cfg.FortID != "" {
		logger = logger.With("fort_id", cfg.FortID)
	}

	store, err := infra.Open(cfg.DatabaseDSN)
	if err != nil {
		return nil, fmt.Errorf("sharkfin: open database: %w", err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer func() {
		if err != nil {
			cancel()
			err = errors.Join(fmt.Errorf("sharkfin: %w", err), store.Close())
		}
	}()

	serverCfg, err := cfg.serverConfig(store)
	if err != nil {
		return nil, err
	}
	server, err := daemon.NewServerWithConfig(runCtx, serverCfg)
	if err != nil {
		return nil, fmt.Errorf("create server: %w", err)
	}
	if ctx.Err() != nil { // during the start
		_ = server.Shutdown(context.WithoutCancel(ctx))
		return nil, context.Cause(ctx)
	}
	m := &Module{store: store, server: server, cancel: cancel, log: logger, stopped: make(chan struct{})}
	m.detach = context.AfterFunc(ctx, func() {
		defer close(m.stopped)
		server.StopBackground()
		logger.Info("sharkfin background work stopped", "cause", context.Cause(ctx))
	})
	logger.Info("sharkfin started", "version", cfg.Version)
	return m, nil
}

// Name returns "sharkfin".
func (m *Module) Name() string { return moduleName }

// Prefix returns the path to mount the handlers at. They expect requests without
// it, so the program must strip it.
func (m *Module) Prefix() string { return modulePrefix }

// Handler returns the API, WebSocket, MCP and UI handler.
func (m *Module) Handler() http.Handler { return m.server.Handler() }

// MTLSHandler returns the API for agents that sign in with a client certificate,
// or nil without Config.MTLS.
func (m *Module) MTLSHandler() http.Handler { return m.server.MTLSHandler() }

// MetricsHandler returns this module's own Prometheus metrics. It has no access
// control.
func (m *Module) MetricsHandler() http.Handler { return m.server.MetricsHandler() }

// Store returns the module's database. Close closes it.
func (m *Module) Store() domain.Store { return m.store }

// Server returns the server behind the handlers.
func (m *Module) Server() *daemon.Server { return m.server }

// Close ends open WebSockets and event streams, stops the background work and
// closes the database, also after Start's ctx has ended. Stop sending requests to the handlers first. Later calls
// return what the first one did.
func (m *Module) Close(ctx context.Context) error {
	m.closeOnce.Do(func() {
		if !m.detach() {
			<-m.stopped
		}
		// Shutdown leaves the store open when ctx ends first.
		m.closeErr = errors.Join(m.server.Shutdown(ctx), m.store.Close())
		m.cancel()
		m.log.Info("sharkfin stopped")
	})
	return m.closeErr
}

func (cfg *Config) validate() error {
	if strings.TrimSpace(cfg.DatabaseDSN) == "" {
		return errors.New("DatabaseDSN is required")
	}
	if cfg.Stateless {
		switch {
		case !infra.IsPostgres(cfg.DatabaseDSN):
			return errors.New("Stateless needs a postgres:// DatabaseDSN")
		case cfg.DataDir != "":
			return errors.New("Stateless cannot be combined with DataDir")
		case cfg.OIDC != nil && cfg.OIDC.CacheFile != "":
			return errors.New("Stateless cannot be combined with OIDC.CacheFile")
		}
	}
	if cfg.OIDC == nil && !cfg.LocalMode && cfg.OIDCIssuersFile != "" {
		return errors.New("OIDCIssuersFile requires OIDC")
	}
	if cfg.LocalMode && cfg.PolicyFile != "" {
		return errors.New("LocalMode cannot be combined with PolicyFile") // it would replace the seeded policy
	}
	if !cfg.LocalMode && cfg.SeedFile != "" {
		return errors.New("SeedFile requires LocalMode")
	}
	if cfg.PublicURL != "" {
		u, err := url.Parse(cfg.PublicURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("PublicURL must be an http(s) address (got %q)", cfg.PublicURL)
		}
	}
	return nil
}

// serverConfig seeds the store in local mode and fills in the defaults. It never
// changes what the pointers in cfg point to.
func (cfg *Config) serverConfig(store domain.Store) (daemon.ServerConfig, error) {
	var none daemon.ServerConfig
	oidc, err := cfg.oidcConfig(store)
	if err != nil {
		return none, err
	}
	var extraOIDC []auth.OIDCConfig
	if cfg.OIDCIssuersFile != "" {
		extraOIDC, err = auth.LoadIssuersFile(cfg.OIDCIssuersFile, cfg.DataDir)
		if err != nil {
			return none, fmt.Errorf("OIDCIssuersFile: %w", err)
		}
		if cfg.DataDir == "" {
			// The default names would be in the working directory.
			for i := range extraOIDC {
				if cfg.Stateless || !filepath.IsAbs(extraOIDC[i].CacheFile) {
					extraOIDC[i].CacheFile = ""
				}
			}
		}
	}
	mediaCfg, err := cfg.mediaConfig()
	if err != nil {
		return none, err
	}
	pushCfg, err := cfg.pushConfig(store)
	if err != nil {
		return none, err
	}
	ui, err := cfg.embeddedUI()
	if err != nil {
		return none, err
	}
	pongTimeout := cfg.PongTimeout
	if pongTimeout <= 0 {
		pongTimeout = DefaultPongTimeout
	}
	sessionTTL := cfg.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = auth.DefaultSessionTTL
	}
	authRateLimit := cfg.AuthRateLimit
	switch {
	case authRateLimit == 0:
		authRateLimit = daemon.DefaultAuthRateLimit
	case authRateLimit < 0:
		authRateLimit = 0
	}
	return daemon.ServerConfig{
		Store:                     store,
		PongTimeout:               pongTimeout,
		Bus:                       domain.NewEventBus(),
		Version:                   cfg.Version,
		PassportURL:               cfg.PassportURL,
		UIDir:                     cfg.UIDir,
		EmbeddedUI:                ui,
		OIDC:                      oidc,
		ExtraOIDC:                 extraOIDC,
		SessionTTL:                sessionTTL,
		PolicyFile:                cfg.PolicyFile,
		MTLS:                      cfg.MTLS,
		MTLSHandlerOnly:           cfg.MTLS != nil,
		AlertmanagerWebhookSecret: cfg.AlertmanagerWebhookSecret,
		AlertmanagerChannel:       cfg.AlertmanagerChannel,
		SeedChannels:              cfg.SeedChannels,
		BootstrapSuperAdmins:      cfg.BootstrapSuperAdmins,
		RequirePolicy:             cfg.RequirePolicy || cfg.LocalMode,
		DenyWithoutPolicy:         cfg.DenyWithoutPolicy,
		AuthRateLimit:             authRateLimit,
		TrustedProxies:            cfg.TrustedProxies,
		Hive:                      cfg.Hive,
		Media:                     mediaCfg,
		LinkPreviews:              cfg.linkPreviewConfig(),
		WebhookTLS:                cfg.WebhookTLS,
		FlowURL:                   cfg.FlowURL,
		FlowWebhookSecret:         cfg.FlowWebhookSecret,
		Push:                      pushCfg,
	}, nil
}

// oidcConfig returns nil when OIDC is off.
func (cfg *Config) oidcConfig(store domain.Store) (*auth.OIDCConfig, error) {
	var oidc auth.OIDCConfig
	if cfg.OIDC != nil {
		oidc = *cfg.OIDC
	}
	if cfg.LocalMode {
		seedFile := cfg.SeedFile
		if seedFile == "" {
			seedFile = localseed.DefaultPath
		}
		if err := localseed.Apply(store, seedFile); err != nil {
			return nil, fmt.Errorf("local mode: %w", err)
		}
		// The seeded values fill in what the program leaves open. One that is
		// missing stays empty, and is refused below.
		if oidc.Issuer == "" {
			oidc.Issuer, _ = store.GetSetting(domain.SettingLocalOIDCIssuer)
		}
		if oidc.JWKSURL == "" {
			oidc.JWKSURL, _ = store.GetSetting(domain.SettingLocalOIDCJWKSURL)
		}
		if len(oidc.Audiences) == 0 {
			if audience, _ := store.GetSetting(domain.SettingLocalOIDCAudience); audience != "" {
				oidc.Audiences = []string{audience}
			}
		}
		if oidc.Issuer == "" || oidc.JWKSURL == "" || len(oidc.Audiences) == 0 {
			return nil, errors.New("local mode requires an OIDC issuer, JWKS URL and audience (from OIDC or the seed)")
		}
	}
	if oidc.Issuer == "" {
		if cfg.OIDC != nil {
			return nil, errors.New("OIDC has no issuer")
		}
		return nil, nil
	}
	if oidc.CacheFile == "" && cfg.DataDir != "" {
		oidc.CacheFile = filepath.Join(cfg.DataDir, "oidc-cache.json")
	}
	if oidc.RedirectURL == "" && oidc.ClientID != "" && cfg.PublicURL != "" {
		oidc.RedirectURL = strings.TrimRight(cfg.PublicURL, "/") + "/auth/callback"
	}
	return &oidc, nil
}

// mediaConfig returns nil when attachments are off.
func (cfg *Config) mediaConfig() (*daemon.MediaConfig, error) {
	var out daemon.MediaConfig
	if cfg.Media != nil {
		out = *cfg.Media
	}
	if cfg.UploadQuota != nil {
		out.Quota = cfg.UploadQuota
	}
	out.DirectOnly = out.DirectOnly || cfg.Stateless
	if out.Store == nil && !out.Database {
		if cfg.DataDir == "" {
			if cfg.Media != nil {
				return nil, errors.New("Media needs a Store or DataDir")
			}
			return nil, nil
		}
		files, err := media.NewFSStore(filepath.Join(cfg.DataDir, "media"))
		if err != nil {
			return nil, fmt.Errorf("init media dir: %w", err)
		}
		out.Store = files
	}
	if out.PublicShareURL == "" {
		out.PublicShareURL = strings.TrimRight(cfg.PublicURL, "/")
	}
	return &out, nil
}

// linkPreviewConfig returns nil when previews are off.
func (cfg *Config) linkPreviewConfig() *daemon.LinkPreviewConfig {
	if cfg.DisableLinkPreviews {
		return nil
	}
	return &daemon.LinkPreviewConfig{Transport: cfg.LinkPreviewTransport, OwnURLs: []string{cfg.PublicURL}}
}

// pushConfig returns nil when push is off.
func (cfg *Config) pushConfig(store domain.Store) (*daemon.PushConfig, error) {
	if cfg.Push == nil {
		return nil, nil
	}
	out := *cfg.Push
	if out.Relay == nil && out.RelayOrigin != "" {
		relay, err := push.NewRelay(out.RelayOrigin, store.PushSenderKey)
		if err != nil {
			return nil, fmt.Errorf("Push.RelayOrigin: %w", err)
		}
		out.Relay, out.RelayOrigin = relay, relay.Origin()
	}
	return &out, nil
}

// embeddedUI returns nil for an empty EmbeddedUI, such as the web.Dist of a
// build without the "ui" tag.
func (cfg *Config) embeddedUI() (fs.FS, error) {
	if cfg.EmbeddedUI == nil {
		return nil, nil
	}
	entries, err := fs.ReadDir(cfg.EmbeddedUI, ".")
	if err != nil {
		return nil, fmt.Errorf("read EmbeddedUI: %w", err)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	if _, err := fs.Stat(cfg.EmbeddedUI, "dist/index.html"); err != nil {
		return nil, fmt.Errorf("EmbeddedUI has no web UI: %w", err)
	}
	return cfg.EmbeddedUI, nil
}
