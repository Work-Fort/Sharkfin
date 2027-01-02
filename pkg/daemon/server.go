// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
	"github.com/Work-Fort/sharkfin/web"
)

// ServerConfig configures all listeners, auth providers, and policies for the daemon.
type ServerConfig struct {
	Addr string
	// Listener, when set, serves the main API instead of binding Addr.
	Listener    net.Listener
	Store       domain.Store
	PongTimeout time.Duration
	WebhookURL  string
	Bus         domain.EventBus
	Version     string
	PassportURL string
	UIDir       string
	// EmbeddedUI is the built web UI, below "dist/"; nil uses web.Dist. UIDir
	// wins over it.
	EmbeddedUI fs.FS
	OIDC       *auth.OIDCConfig
	// ExtraOIDC are further issuers, kept in their own namespaces.
	ExtraOIDC  []auth.OIDCConfig
	SessionTTL time.Duration
	PolicyFile string
	MTLS       *auth.MTLSConfig
	// MTLSHandlerOnly makes MTLSHandler available while MTLS.Addr is empty, for
	// a caller that terminates mTLS on its own listener. Start then binds none.
	MTLSHandlerOnly bool
	// MTLSListener is a plain TCP listener that, when set, serves mTLS instead
	// of binding MTLS.Addr. It has no effect while mTLS is off.
	MTLSListener              net.Listener
	AlertmanagerWebhookSecret string
	AlertmanagerChannel       string
	// SeedChannels is only read once, to create these channels and flag them
	// as default.
	SeedChannels         []string
	BootstrapSuperAdmins *auth.BootstrapSuperAdmins
	// RequirePolicy refuses to start when no policy is loaded.
	RequirePolicy bool
	// DenyWithoutPolicy starts without a policy, but then refuses everyone
	// except bootstrap and stored super admins, who can set one.
	DenyWithoutPolicy bool
	// AuthRateLimit is how many sign-in requests per minute one client address
	// may make on the main listener; 0 disables the limit.
	AuthRateLimit int
	// TrustedProxies may name the client address in X-Forwarded-For.
	TrustedProxies []netip.Prefix
	// Hive enables teams from Hive's directory; nil disables them.
	Hive *teams.Config
	// Media enables attachments; nil disables upload endpoints.
	Media *MediaConfig
	// WebhookTLS sets the client certificate (mTLS) and CA bundle for
	// outbound webhooks; nil uses plain TLS with the system roots.
	WebhookTLS *WebhookTLSConfig
	// FlowURL enables holding and releasing agents through Flow, authenticated
	// with the WebhookTLS client certificate; empty disables it.
	FlowURL string
	// holds replaces the client made from FlowURL (tests).
	holds holdClient
	// FlowWebhookSecret (whsec_...) enables the receiver of Flow's hold
	// events; empty makes it answer 404.
	FlowWebhookSecret string
	// LinkPreviews enables previews of the links in messages, for which the server
	// reads those pages; nil disables them.
	LinkPreviews *LinkPreviewConfig
	// Push enables waking mobile devices; nil disables it.
	Push *PushConfig
	// MetricsAddr enables a separate plain-HTTP listener serving only
	// GET /metrics (Prometheus); empty disables it. It is never mounted on
	// the main or mTLS listeners.
	MetricsAddr string
}

type Server struct {
	addr           string
	listener       net.Listener
	mtlsAddr       string
	mtlsListener   net.Listener
	store          domain.Store
	httpServer     *http.Server
	mtlsServer     *http.Server
	mtlsTLSConfig  *tls.Config
	policyReloader *policy.Reloader
	closers        []interface{ Close() }
	closeOnce      sync.Once
	hub            *Hub
	metrics        *Metrics
	health         *healthChecker
	metricsAddr    string
	metricsServer  *http.Server

	boundMu          sync.Mutex
	boundMTLSAddr    string
	boundMetricsAddr string
}

// NewServer creates a daemon server in legacy Passport mode (kept for existing callers/tests).
func NewServer(ctx context.Context, addr string, store domain.Store, pongTimeout time.Duration, webhookURL string, bus domain.EventBus, version string, passportURL string, uiDir string) (*Server, error) {
	return NewServerWithConfig(ctx, ServerConfig{
		Addr:        addr,
		Store:       store,
		PongTimeout: pongTimeout,
		WebhookURL:  webhookURL,
		Bus:         bus,
		Version:     version,
		PassportURL: passportURL,
		UIDir:       uiDir,
	})
}

// NewServerWithConfig initializes the HTTP server (and optional mTLS listener),
// OIDC/Passport validators, persistent sessions, and hot-reloaded policy engine.
func NewServerWithConfig(ctx context.Context, cfg ServerConfig) (*Server, error) {
	if err := cfg.WebhookTLS.Validate(); err != nil {
		return nil, err
	}
	flow := cfg.holds
	if flow == nil && cfg.FlowURL != "" {
		client, err := newFlowClient(cfg.FlowURL, cfg.WebhookTLS)
		if err != nil {
			return nil, err
		}
		flow = client
	}
	if cfg.WebhookURL != "" {
		cfg.Store.SetSetting("webhook_url", cfg.WebhookURL)
	}

	var closers []interface{ Close() }
	cleanupOnErr := func() {
		for _, c := range closers {
			c.Close()
		}
	}

	var jwtValidator auth.Validator
	var apiKeyValidator auth.Validator
	var oidcProvider *auth.OIDCIssuers

	if len(cfg.ExtraOIDC) > 0 && (cfg.OIDC == nil || cfg.OIDC.Issuer == "") {
		return nil, errors.New("additional OIDC issuers need a primary OIDC issuer")
	}
	if cfg.OIDC != nil && cfg.OIDC.Issuer != "" {
		p, err := auth.NewOIDCIssuers(ctx, *cfg.OIDC, cfg.ExtraOIDC...)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("init OIDC provider: %w", err)
		}
		oidcProvider = p
		jwtValidator = p
		closers = append(closers, p)
	} else if cfg.PassportURL != "" {
		jwtV, akV, c, err := auth.NewPassportValidators(ctx, cfg.PassportURL)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("init Passport validators: %w", err)
		}
		jwtValidator = jwtV
		apiKeyValidator = akV
		if c != nil {
			closers = append(closers, c)
		}
	} else if cfg.MTLS == nil || (cfg.MTLS.Addr == "" && !cfg.MTLSHandlerOnly) {
		cleanupOnErr()
		return nil, errors.New("at least one authentication provider (OIDC, Passport, or mTLS) must be configured")
	}

	var polReloader *policy.Reloader
	outside := auth.OutsidePrefixes(cfg.ExtraOIDC)
	if cfg.PolicyFile != "" {
		rel, err := policy.NewReloader(ctx, cfg.PolicyFile, 0, outside...)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("init policy reloader: %w", err)
		}
		polReloader = rel
		closers = append(closers, rel)
	} else {
		polReloader = policy.NewDynamicReloader(nil, nil, outside...)
		if rev, err := cfg.Store.GetLatestPolicyRevision(); err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("load DB policy revision: %w", err)
		} else if rev != nil {
			pol, err := policy.Parse([]byte(rev.PolicyJSON))
			if err != nil {
				cleanupOnErr()
				return nil, fmt.Errorf("parse DB policy revision %d: %w", rev.Version, err)
			}
			polReloader.SetPolicy(pol, []byte(rev.PolicyJSON))
		}
	}

	switch v, err := cfg.Store.GetSetting(domain.SettingPolicyUnified); {
	case err != nil && !errors.Is(err, domain.ErrSettingNotFound):
		cleanupOnErr()
		return nil, fmt.Errorf("read setting %s: %w", domain.SettingPolicyUnified, err)
	case v == "true":
		// Never fall back to the database roles: they no longer say who may do what.
		if pol := polReloader.Current(); pol == nil || len(pol.Rules) == 0 {
			cleanupOnErr()
			return nil, policy.ErrNoRules
		}
		polReloader.SetUnified(true)
	}

	if cfg.RequirePolicy && polReloader.Current() == nil {
		cleanupOnErr()
		return nil, errors.New("no policy is loaded: refusing to start without one")
	}
	if cfg.DenyWithoutPolicy {
		polReloader.Require()
		if polReloader.Current().DeniesAll() {
			log.Warn("policy: none is active and --require-policy is set: refusing everyone except bootstrap and super admins until one is saved")
		}
	}

	var teamDir *teams.Directory
	if cfg.Hive != nil {
		dir, err := teams.New(cfg.Store, *cfg.Hive)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("init Hive teams: %w", err)
		}
		teamDir = dir
		polReloader.SetTeams(dir)
	}

	closers = append(closers, newWatchSweeper(cfg.Store, watchSweepInterval))
	closers = append(closers, newChannelWakeSweeper(cfg.Store, channelWakePruneInterval))

	external := auth.NewExternalSubjects(cfg.ExtraOIDC)
	// Accounts from before the flag existed, or whose issuer has a new prefix.
	if n, err := cfg.Store.MarkExternalIdentities(external.HasConfigured); err != nil {
		cleanupOnErr()
		return nil, err
	} else if n > 0 {
		log.Info("auth: marked existing accounts of additional OIDC issuers as external", "count", n)
	}
	sessions := auth.NewSessionManager(cfg.Store, cfg.SessionTTL)
	sessions.SetExternalSubjects(external)

	metrics := newMetrics(cfg.Version)
	hub := NewHub(cfg.Bus)
	hub.SetPolicy(polReloader)
	polReloader.OnChange(hub.DecisionsChangedForAll)
	hub.SetDirectory(cfg.Store)
	hub.SetTeams(teamDir)
	awayPolicy, err := cfg.Store.GetAutoAwayPolicy()
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	hub.SetAutoAwayPolicy(awayPolicy)
	closers = append(closers, newProfileSweeper(hub, cfg.Store))
	hub.SetMetrics(metrics)
	health := newHealthChecker(cfg.Store, hub, metrics, cfg.Version, cfg.Bus != nil)
	if teamDir != nil {
		health.setHive(teamDir)
	}
	metrics.registry.MustRegister(newScrapeCollector(health, hub, health.dbPing))
	presenceHandler := NewPresenceHandler(cfg.PongTimeout)
	presenceHandler.SetStore(cfg.Store)
	presenceHandler.SetHub(hub)
	presenceHandler.SetReservedNames(polReloader, cfg.BootstrapSuperAdmins)

	if cfg.Bus != nil {
		webhooks, err := newWebhookSubscriber(cfg.Bus, cfg.Store, cfg.WebhookTLS, polReloader, metrics, external)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("init webhook TLS: %w", err)
		}
		closers = append(closers, webhooks)
		closers = append(closers, NewPresenceNotifier(cfg.Bus, presenceHandler, cfg.Store))
		if cfg.Push != nil {
			closers = append(closers, newPushNotifier(cfg.Bus, cfg.Store, polReloader, cfg.Push, metrics, defaultPushTiming))
		}
	}

	wsHandler := NewWSHandler(cfg.Store, hub, presenceHandler, cfg.PongTimeout, cfg.Version)
	wsHandler.SetPolicy(polReloader)
	wsHandler.SetTeams(teamDir)
	wsHandler.SetBootstrapSuperAdmins(cfg.BootstrapSuperAdmins)
	wsHandler.agentControl = flow != nil

	sharkfinMCP := NewSharkfinMCP(cfg.Store, hub, presenceHandler, cfg.Version)
	sharkfinMCP.SetPolicy(polReloader)
	sharkfinMCP.SetTeams(teamDir)
	sharkfinMCP.SetBootstrapSuperAdmins(cfg.BootstrapSuperAdmins)
	mcpTransport := mcpserver.NewStreamableHTTPServer(sharkfinMCP.Server(),
		mcpserver.WithStateful(true),
	)

	var mediaSvc *MediaService
	if cfg.Media != nil {
		m, err := NewMediaService(cfg.Store, *cfg.Media)
		if err != nil {
			cleanupOnErr()
			return nil, fmt.Errorf("init media: %w", err)
		}
		mediaSvc = m
		closers = append(closers, newMediaSweeper(mediaSvc, mediaSweepInterval))
		hub.SetMedia(mediaSvc)
		wsHandler.SetMedia(mediaSvc)
		sharkfinMCP.SetMedia(mediaSvc)
	}

	if cfg.LinkPreviews != nil {
		previews := newLinkPreviewer(ctx, cfg.Store, hub, mediaSvc, *cfg.LinkPreviews)
		closers = append(closers, previews)
		hub.setLinkPreviews(previews)
	} else if err := settlePendingLinkPreviews(cfg.Store); err != nil {
		cleanupOnErr()
		return nil, err
	}

	closers = append(closers, newMessageIndexer(cfg.Store, messageIndexInterval))

	rest := NewRESTHandler(cfg.Store, hub, cfg.Bus)
	rest.SetMedia(mediaSvc)
	rest.SetPolicy(polReloader)
	rest.SetTeams(teamDir)
	rest.SetSessions(sessions)
	rest.SetBootstrapSuperAdmins(cfg.BootstrapSuperAdmins)
	rest.SetPresence(presenceHandler)
	rest.flow = flow
	rest.SetPush(cfg.Push)
	rest.issuers = oidcProvider
	rest.actors = actorIssuer{external: external}
	if oidcProvider != nil {
		rest.actors.issuer = strings.TrimRight(cfg.OIDC.Issuer, "/")
	}
	hub.SetChannelWakes(rest.channelWakesFor)
	// Ends open wake event streams on shutdown, before the HTTP servers wait
	// for active requests.
	closers = append(closers, rest.wake)

	registerAPIRoutes := func(mux *http.ServeMux, mw func(http.Handler) http.Handler, limit *rateLimiter) {
		mcpStreaming := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Time{})
			_ = rc.SetWriteDeadline(time.Time{})
			mcpTransport.ServeHTTP(w, r)
		})
		mux.Handle("/mcp", mw(mcpStreaming))
		mux.Handle("GET /presence", mw(refuseWithoutPolicy(cfg.Store, polReloader, cfg.BootstrapSuperAdmins, presenceHandler)))
		mux.Handle("GET /ws", mw(wsHandler))
		mux.Handle("GET /notifications/subscribe", mw(http.HandlerFunc(wsHandler.handleNotificationSubscribe)))

		mux.Handle("POST /api/v1/auth/session", limit.wrap(mw(http.HandlerFunc(rest.handleCreateSession))))
		mux.Handle("GET /api/v1/auth/session", limit.wrap(mw(http.HandlerFunc(rest.handleGetSession))))
		mux.Handle("DELETE /api/v1/auth/session", limit.wrap(mw(http.HandlerFunc(rest.handleDeleteSession))))
		mux.Handle("POST /api/v1/auth/register", mw(http.HandlerFunc(rest.handleRegisterIdentity)))
		mux.Handle("GET /api/v1/channels", mw(http.HandlerFunc(rest.handleListChannels)))
		mux.Handle("POST /api/v1/channels", mw(http.HandlerFunc(rest.handleCreateChannel)))
		mux.Handle("GET /api/v1/channels/{channel}", mw(http.HandlerFunc(rest.handleGetChannel)))
		mux.Handle("PATCH /api/v1/channels/{channel}", mw(http.HandlerFunc(rest.handleUpdateChannel)))
		mux.Handle("POST /api/v1/provisioning/channels/preview", mw(http.HandlerFunc(rest.handlePreviewProvisioning)))
		mux.Handle("POST /api/v1/provisioning/channels", mw(http.HandlerFunc(rest.handleProvisionChannel)))
		mux.Handle("POST /api/v1/provisioning/channels/{channel_uuid}/conditional-archive", mw(http.HandlerFunc(rest.handleConditionalArchive)))
		mux.Handle("GET /api/v1/channel-aliases", mw(http.HandlerFunc(rest.handleListChannelAliases)))
		mux.Handle("POST /api/v1/channels/{channel}/aliases", mw(http.HandlerFunc(rest.handleAddChannelAlias)))
		mux.Handle("DELETE /api/v1/channel-aliases/{alias}", mw(http.HandlerFunc(rest.handleRemoveChannelAlias)))
		mux.Handle("POST /api/v1/channels/{channel}/archive", mw(http.HandlerFunc(rest.handleArchiveChannel)))
		mux.Handle("POST /api/v1/channels/{channel}/unarchive", mw(http.HandlerFunc(rest.handleUnarchiveChannel)))
		mux.Handle("GET /api/v1/usage/activity", mw(http.HandlerFunc(rest.handleUsageActivity)))
		mux.Handle("GET /api/v1/stats/messages", mw(http.HandlerFunc(rest.handleMessageStats)))
		mux.Handle("GET /api/v1/watches", mw(http.HandlerFunc(rest.handleListWatches)))
		mux.Handle("POST /api/v1/channels/{channel}/join", mw(http.HandlerFunc(rest.handleJoinChannel)))
		mux.Handle("PUT /api/v1/channels/{channel}/notify", mw(http.HandlerFunc(rest.handleSetChannelNotify)))
		mux.Handle("PUT /api/v1/channels/{channel}/star", mw(http.HandlerFunc(rest.handleSetChannelStar)))
		mux.Handle("POST /api/v1/channels/{channel}/messages", mw(http.HandlerFunc(rest.handleSendMessage)))
		mux.Handle("GET /api/v1/channels/{channel}/messages", mw(http.HandlerFunc(rest.handleListMessages)))
		mux.Handle("GET /api/v1/channels/{channel}/messages/{seq}", mw(http.HandlerFunc(rest.handleGetMessageBySeq)))
		mux.Handle("GET /api/v1/channels/{channel}/messages/{seq}/references", mw(http.HandlerFunc(rest.handleListMessageReferences)))
		mux.Handle("GET /api/v1/channels/{channel}/messages/{seq}/reactions", mw(http.HandlerFunc(rest.handleListReactions)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/reactions", mw(http.HandlerFunc(rest.handlePostReaction)))
		mux.Handle("PUT /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}", mw(http.HandlerFunc(rest.handleAddReaction)))
		mux.Handle("DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}", mw(http.HandlerFunc(rest.handleRemoveReaction)))
		mux.Handle("POST /api/v1/channels/{channel}/ask", mw(http.HandlerFunc(rest.handleAsk)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-respond", mw(http.HandlerFunc(rest.handleAnswer)))
		mux.Handle("POST /api/v1/messages/{id}/a2ui-respond", mw(http.HandlerFunc(rest.handleAnswer)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-resolve", mw(http.HandlerFunc(rest.handleResolvePrompt)))
		mux.Handle("POST /api/v1/messages/{id}/a2ui-resolve", mw(http.HandlerFunc(rest.handleResolvePrompt)))
		mux.Handle("POST /api/v1/messages/{id}/a2ui-outcome", privateNoStore(mw(http.HandlerFunc(rest.handleUpdatePromptOutcome))))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-checklist", mw(http.HandlerFunc(rest.handleChecklistToggle)))
		mux.Handle("POST /api/v1/messages/{id}/a2ui-checklist", mw(http.HandlerFunc(rest.handleChecklistToggle)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/card-actions", mw(http.HandlerFunc(rest.handleCardAction)))
		mux.Handle("POST /api/v1/messages/{id}/card-actions", mw(http.HandlerFunc(rest.handleCardAction)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/card-updates", mw(http.HandlerFunc(rest.handleCardUpdate)))
		mux.Handle("POST /api/v1/messages/{id}/card-updates", mw(http.HandlerFunc(rest.handleCardUpdate)))
		mux.Handle("GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}", mw(http.HandlerFunc(rest.handleCardRevision)))
		mux.Handle("GET /api/v1/messages/{id}/card-revisions/{revision}", mw(http.HandlerFunc(rest.handleCardRevision)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/card-errors", mw(http.HandlerFunc(rest.handleCardErrorReport)))
		mux.Handle("GET /api/v1/channels/{channel}/messages/{seq}/card-errors", mw(http.HandlerFunc(rest.handleCardErrors)))
		mux.Handle("POST /api/v1/messages/{id}/card-errors", mw(http.HandlerFunc(rest.handleCardErrorReport)))
		mux.Handle("GET /api/v1/messages/{id}/card-errors", mw(http.HandlerFunc(rest.handleCardErrors)))
		mux.Handle("POST /api/v1/channels/{channel}/messages/{seq}/card-function-calls", mw(http.HandlerFunc(rest.handleCardFunctionCall)))
		mux.Handle("POST /api/v1/messages/{id}/card-function-calls", mw(http.HandlerFunc(rest.handleCardFunctionCall)))
		mux.Handle("POST /api/v1/card-function-calls/{call_id}/respond", mw(http.HandlerFunc(rest.handleCardFunctionRespond)))
		mux.Handle("GET /api/v1/a2ui/capabilities", mw(http.HandlerFunc(rest.handleA2UICapabilities)))
		mux.Handle("GET /api/v1/card-actions/{id}", mw(http.HandlerFunc(rest.handleCardActionGet)))
		mux.Handle("PUT /api/v1/channels/{channel}/messages/{seq}/reactions/custom/{custom_emoji_id}", mw(http.HandlerFunc(rest.handleAddReaction)))
		mux.Handle("DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/custom/{custom_emoji_id}", mw(http.HandlerFunc(rest.handleRemoveReaction)))
		mux.Handle("PUT /api/v1/messages/{id}/reactions/custom/{custom_emoji_id}", mw(http.HandlerFunc(rest.handleAddReaction)))
		mux.Handle("DELETE /api/v1/messages/{id}/reactions/custom/{custom_emoji_id}", mw(http.HandlerFunc(rest.handleRemoveReaction)))
		mux.Handle("POST /api/v1/messages/reactions/batch", privateNoStore(mw(http.HandlerFunc(rest.handleBatchListReactions))))
		mux.Handle("GET /api/v1/messages/{id}/reactions", mw(http.HandlerFunc(rest.handleListReactions)))
		mux.Handle("POST /api/v1/messages/{id}/reactions", mw(http.HandlerFunc(rest.handlePostReaction)))
		mux.Handle("PUT /api/v1/messages/{id}/reactions/{emoji}", mw(http.HandlerFunc(rest.handleAddReaction)))
		mux.Handle("DELETE /api/v1/messages/{id}/reactions/{emoji}", mw(http.HandlerFunc(rest.handleRemoveReaction)))
		mux.Handle("DELETE /api/v1/messages/{id}/link-previews", mw(http.HandlerFunc(rest.handleRemoveLinkPreviews)))
		mux.Handle("GET /api/v1/messages/{id}/link-previews/{index}/{asset}", mw(http.HandlerFunc(rest.handleGetLinkPreviewAsset)))
		mux.Handle("GET /api/v1/me/wake-channels", mw(http.HandlerFunc(rest.handleListWakeChannels)))
		mux.Handle("PUT /api/v1/me/wake-channels/{channel}", mw(http.HandlerFunc(rest.handleSetWakeChannel)))
		mux.Handle("DELETE /api/v1/me/wake-channels/{channel}", mw(http.HandlerFunc(rest.handleRemoveWakeChannel)))
		mux.Handle("GET /api/v1/channels/{channel}/wake-agents", mw(http.HandlerFunc(rest.handleListWakeAgents)))
		mux.Handle("PUT /api/v1/channels/{channel}/wake-agents/{username}", mw(http.HandlerFunc(rest.handleSetWakeAgent)))
		mux.Handle("DELETE /api/v1/channels/{channel}/wake-agents/{username}", mw(http.HandlerFunc(rest.handleRemoveWakeAgent)))
		mux.Handle("GET /api/v1/channels/{channel}/live-designs", mw(http.HandlerFunc(rest.handleListLiveDesigns)))
		mux.Handle("POST /api/v1/live-designs", mw(http.HandlerFunc(rest.handleStartLiveDesign)))
		mux.Handle("GET /api/v1/live-designs/{id}", mw(http.HandlerFunc(rest.handleGetLiveDesign)))
		mux.Handle("PATCH /api/v1/live-designs/{id}", mw(http.HandlerFunc(rest.handlePublishLiveDesign)))
		mux.Handle("POST /api/v1/live-designs/{id}/end", mw(http.HandlerFunc(rest.handleEndLiveDesign)))
		mux.Handle("POST /api/v1/live-designs/{id}/errors", mw(http.HandlerFunc(rest.handleReportLiveDesignError)))
		mux.Handle("POST /api/v1/live-designs/access-check", privateNoStore(mw(http.HandlerFunc(rest.handleCheckLiveDesignAccess))))
		mux.Handle("POST /api/v1/live-designs/owner-check", privateNoStore(mw(http.HandlerFunc(rest.handleCheckLiveDesignOwnerSession))))
		mux.Handle("GET /api/v1/channels/{channel}/read-cursors", mw(http.HandlerFunc(rest.handleGetReadCursors)))
		mux.Handle("POST /api/v1/channels/{channel}/read", mw(http.HandlerFunc(rest.handleMarkRead)))
		mux.Handle("POST /api/v1/webhooks", mw(http.HandlerFunc(rest.handleRegisterWebhook)))
		mux.Handle("GET /api/v1/webhooks", mw(http.HandlerFunc(rest.handleListWebhooks)))
		mux.Handle("PATCH /api/v1/webhooks/{id}", mw(http.HandlerFunc(rest.handleUpdateWebhook)))
		mux.Handle("DELETE /api/v1/webhooks/{id}", mw(http.HandlerFunc(rest.handleDeleteWebhook)))
		mux.Handle("GET /api/v1/admin/settings", mw(http.HandlerFunc(rest.handleAdminGetSettings)))
		mux.Handle("GET /api/v1/admin/seq-map", mw(http.HandlerFunc(rest.handleAdminSeqMap)))
		mux.Handle("POST /api/v1/admin/rewrite-refs", mw(http.HandlerFunc(rest.handleAdminRewriteRefs)))
		mux.Handle("PUT /api/v1/admin/settings", mw(http.HandlerFunc(rest.handleAdminSetSetting)))
		mux.Handle("GET /api/v1/admin/roles", mw(http.HandlerFunc(rest.handleAdminListRoles)))
		mux.Handle("GET /api/v1/admin/identities", mw(http.HandlerFunc(rest.handleAdminListIdentities)))
		mux.Handle("PUT /api/v1/admin/identities/{username}/role", mw(http.HandlerFunc(rest.handleAdminSetUserRole)))
		mux.Handle("PUT /api/v1/admin/identities/{username}/type", mw(http.HandlerFunc(rest.handleAdminSetUserType)))
		mux.Handle("POST /api/v1/admin/identities/{username}/deactivate", mw(http.HandlerFunc(rest.handleAdminDeactivateIdentity)))
		mux.Handle("POST /api/v1/admin/identities/{username}/reactivate", mw(http.HandlerFunc(rest.handleAdminReactivateIdentity)))
		mux.Handle("POST /api/v1/admin/external-identities/deactivate", mw(http.HandlerFunc(rest.handleAdminDeactivateExternalIdentity)))
		mux.Handle("DELETE /api/v1/admin/identities/{username}/sessions", mw(http.HandlerFunc(rest.handleAdminRevokeUserSessions)))
		mux.Handle("GET /api/v1/admin/policy", mw(http.HandlerFunc(rest.handleAdminGetPolicy)))
		mux.Handle("POST /api/v1/admin/policy/validate", mw(http.HandlerFunc(rest.handleAdminValidatePolicy)))
		mux.Handle("PUT /api/v1/admin/policy", mw(http.HandlerFunc(rest.handleAdminSetPolicy)))
		mux.Handle("POST /api/v1/admin/policy/import", mw(http.HandlerFunc(rest.handleAdminImportPolicy)))
		mux.Handle("GET /api/v1/admin/policy/revisions", mw(http.HandlerFunc(rest.handleAdminListPolicyRevisions)))
		mux.Handle("GET /api/v1/admin/policy/activation", mw(http.HandlerFunc(rest.handleGetPolicyActivation)))
		mux.Handle("POST /api/v1/admin/policy/activation", mw(http.HandlerFunc(rest.handleActivatePolicy)))
		mux.Handle("DELETE /api/v1/admin/policy/activation", mw(http.HandlerFunc(rest.handleDeactivatePolicy)))
		mux.Handle("GET /api/v1/policy/setup-grants/rules", mw(http.HandlerFunc(rest.handleListSetupRules)))
		mux.Handle("POST /api/v1/policy/setup-grants/rules/enable", mw(http.HandlerFunc(rest.handleEnableSetupRules)))
		mux.Handle("POST /api/v1/policy/setup-grants/rules/disable", mw(http.HandlerFunc(rest.handleDisableSetupRules)))
		mux.Handle("GET /api/v1/policy/setup-grants/grants", mw(http.HandlerFunc(rest.handleListSetupGrants)))
		mux.Handle("POST /api/v1/policy/setup-grants/grants/revoke", mw(http.HandlerFunc(rest.handleRevokeSetupGrant)))
		mux.Handle("POST /api/v1/policy/setup-grants/grants/bulk-revoke", mw(http.HandlerFunc(rest.handleBulkRevokeSetupGrants)))
		mux.Handle("GET /api/v1/policy/shared", mw(http.HandlerFunc(rest.handleSharedGetPolicy)))
		mux.Handle("PUT /api/v1/policy/shared", mw(http.HandlerFunc(rest.handleSharedReplacePolicy)))
		mux.Handle("POST /api/v1/policy/shared/validate", mw(http.HandlerFunc(rest.handleSharedValidatePolicy)))
		mux.Handle("POST /api/v1/policy/shared/eval", mw(http.HandlerFunc(rest.handleSharedEvalPolicy)))
		mux.Handle("GET /api/v1/policy/shared/capabilities", mw(http.HandlerFunc(rest.handleSharedCapabilities)))
		mux.Handle("GET /api/v1/policy/shared/revisions", mw(http.HandlerFunc(rest.handleSharedListRevisions)))
		mux.Handle("GET /api/v1/policy/shared/revisions/{revision}", mw(http.HandlerFunc(rest.handleSharedGetRevision)))
		mux.Handle("POST /api/v1/policy/shared/rollback", mw(http.HandlerFunc(rest.handleSharedRollbackPolicy)))
		mux.Handle("POST /api/v1/api-keys", mw(http.HandlerFunc(rest.handleCreateAPIKey)))
		mux.Handle("GET /api/v1/api-keys", mw(http.HandlerFunc(rest.handleListAPIKeys)))
		mux.Handle("DELETE /api/v1/api-keys/{id}", mw(http.HandlerFunc(rest.handleRevokeAPIKey)))
		mux.Handle("GET /api/v1/wake/events", mw(http.HandlerFunc(rest.handleWakeEvents)))
		mux.Handle("POST /api/v1/wake/check-target", withCacheControl("no-store", mw(http.HandlerFunc(rest.handleCheckWakeTarget))))
		mux.Handle("GET /api/v1/presence", mw(http.HandlerFunc(rest.handleListPresence)))
		mux.Handle("GET /api/v1/presence/{target}", mw(http.HandlerFunc(rest.handleGetPresence)))
		mux.Handle("GET /api/v1/me/sidebar-order", mw(http.HandlerFunc(rest.handleGetSidebarOrder)))
		mux.Handle("PUT /api/v1/me/sidebar-order/{parent_channel_id}", mw(http.HandlerFunc(rest.handleSetSidebarOrder)))
		mux.Handle("PUT /api/v1/me/state", mw(http.HandlerFunc(rest.handleSetMyState)))
		mux.Handle("PUT /api/v1/me/avatar", noStore(mw(http.HandlerFunc(rest.handlePutMyAvatar))))
		mux.Handle("DELETE /api/v1/me/avatar", noStore(mw(http.HandlerFunc(rest.handleDeleteMyAvatar))))
		mux.Handle("GET /api/v1/avatars/{avatar_ref}", mw(http.HandlerFunc(rest.handleGetAvatar)))
		mux.Handle("GET /api/v1/me/status", noStore(mw(http.HandlerFunc(rest.handleGetMyStatus))))
		mux.Handle("PUT /api/v1/me/status", noStore(mw(http.HandlerFunc(rest.handleSetMyStatus))))
		mux.Handle("DELETE /api/v1/me/status", noStore(mw(http.HandlerFunc(rest.handleDeleteMyStatus))))
		mux.Handle("GET /api/v1/auto-away-policy", noStore(mw(http.HandlerFunc(rest.handleGetAutoAwayPolicy))))
		mux.Handle("PUT /api/v1/auto-away-policy", noStore(mw(http.HandlerFunc(rest.handleSetAutoAwayPolicy))))
		mux.Handle("GET /api/v1/me/auto-away", noStore(mw(http.HandlerFunc(rest.handleGetMyAutoAway))))
		mux.Handle("PUT /api/v1/me/auto-away", noStore(mw(http.HandlerFunc(rest.handleSetMyAutoAway))))
		mux.Handle("GET /api/v1/me/preferences", noStore(mw(http.HandlerFunc(rest.handleGetMyPreferences))))
		mux.Handle("PATCH /api/v1/me/preferences", noStore(mw(http.HandlerFunc(rest.handleUpdateMyPreferences))))
		mux.Handle("GET /api/v1/me/metadata", mw(http.HandlerFunc(rest.handleGetMyMetadata)))
		mux.Handle("PUT /api/v1/me/metadata", mw(http.HandlerFunc(rest.handlePutMyMetadata)))
		mux.Handle("PATCH /api/v1/me/metadata", mw(http.HandlerFunc(rest.handlePatchMyMetadata)))
		mux.Handle("GET /api/v1/messages/search", mw(http.HandlerFunc(rest.handleSearchMessages)))
		mux.Handle("GET /api/v1/me/decisions", mw(http.HandlerFunc(rest.handleListMyDecisions)))
		mux.Handle("GET /api/v1/me/notification-preferences", mw(http.HandlerFunc(rest.handleGetMyNotificationPreferences)))
		mux.Handle("GET /api/v1/me/reaction-wakes", mw(http.HandlerFunc(rest.handleGetMyReactionWakes)))
		mux.Handle("PUT /api/v1/me/reaction-wakes", mw(http.HandlerFunc(rest.handlePutMyReactionWakes)))
		mux.Handle("PUT /api/v1/me/notification-preferences", mw(http.HandlerFunc(rest.handlePutMyNotificationPreferences)))
		mux.Handle("GET /api/v1/me/notifications", noStore(mw(http.HandlerFunc(rest.handleGetMyNotifications))))
		mux.Handle("GET /api/v1/push/sender-info", noStore(mw(http.HandlerFunc(rest.handleGetPushSenderInfo))))
		mux.Handle("GET /api/v1/me/push-registrations", noStore(mw(http.HandlerFunc(rest.handleListPushRegistrations))))
		mux.Handle("POST /api/v1/me/push-registrations", noStore(mw(http.HandlerFunc(rest.handleRegisterPush))))
		mux.Handle("DELETE /api/v1/me/push-registrations/{registration_id}", noStore(mw(http.HandlerFunc(rest.handleDeletePushRegistration))))
		mux.Handle("GET /api/v1/handles", mw(http.HandlerFunc(rest.handleListHandles)))
		mux.Handle("GET /api/v1/handles/{slug}", mw(http.HandlerFunc(rest.handleGetHandle)))
		mux.Handle("DELETE /api/v1/handles/{slug}", mw(http.HandlerFunc(rest.handleDeleteHandle)))
		mux.Handle("POST /api/v1/handles/{slug}/claim", mw(http.HandlerFunc(rest.handleClaimHandle)))
		mux.Handle("POST /api/v1/handles/{slug}/release", mw(http.HandlerFunc(rest.handleReleaseHandle)))
		mux.Handle("GET /api/v1/custom-media", mw(http.HandlerFunc(rest.handleListCustomMedia)))
		mux.Handle("POST /api/v1/custom-media", mw(http.HandlerFunc(rest.handleUploadCustomMedia)))
		mux.Handle("PATCH /api/v1/custom-media/{id}", mw(http.HandlerFunc(rest.handleUpdateCustomMedia)))
		mux.Handle("DELETE /api/v1/custom-media/{id}", mw(http.HandlerFunc(rest.handleRetireCustomMedia)))
		mux.Handle("GET /api/v1/custom-media/{id}/content", mw(http.HandlerFunc(rest.handleCustomMediaContent)))
		mux.Handle("GET /api/v1/custom-media/{id}/still", mw(http.HandlerFunc(rest.handleCustomMediaStill)))
		mux.Handle("GET /api/v1/admin/custom-media/audit", mw(http.HandlerFunc(rest.handleCustomMediaAudit)))
		mux.Handle("GET /api/v1/admin/custom-media/limits", mw(http.HandlerFunc(rest.handleGetCustomMediaLimits)))
		mux.Handle("PUT /api/v1/admin/custom-media/limits", mw(http.HandlerFunc(rest.handlePutCustomMediaLimits)))
		mux.Handle("GET /v1/storage/usage", mw(http.HandlerFunc(rest.handleStorageUsage)))
		mux.Handle("GET /api/v1/storage/attachments", mw(http.HandlerFunc(rest.handleListAttachmentStorage)))
		mux.Handle("POST /api/v1/storage/attachments/prune/preview", mw(http.HandlerFunc(rest.handlePreviewAttachmentPrune)))
		mux.Handle("POST /api/v1/storage/attachments/prune", mw(http.HandlerFunc(rest.handleExecuteAttachmentPrune)))
		mux.Handle("GET /api/v1/admin/storage/retention", mw(http.HandlerFunc(rest.handleGetAttachmentRetention)))
		mux.Handle("PUT /api/v1/admin/storage/retention", mw(http.HandlerFunc(rest.handlePutAttachmentRetention)))
		mux.Handle("GET /api/v1/media/config", mw(http.HandlerFunc(rest.handleMediaConfig)))
		mux.Handle("GET /api/v1/media/share-config", mw(http.HandlerFunc(rest.handleShareConfig)))
		mux.Handle("POST /api/v1/channels/{channel}/attachments", mw(http.HandlerFunc(rest.handleUploadAttachment)))
		mux.Handle("POST /api/v1/channels/{channel}/attachments/direct-uploads", mw(http.HandlerFunc(rest.handleInitDirectUpload)))
		mux.Handle("POST /api/v1/channels/{channel}/attachments/direct-uploads/{upload_id}/commit", mw(http.HandlerFunc(rest.handleCommitDirectUpload)))
		mux.Handle("DELETE /api/v1/channels/{channel}/attachments/{id}", mw(http.HandlerFunc(rest.handleDeletePendingAttachment)))
		mux.Handle("PUT /api/v1/channels/{channel}/attachments/{id}/poster", mw(http.HandlerFunc(rest.handlePutAttachmentPoster)))
		mux.Handle("POST /api/v1/attachments/urls", mw(http.HandlerFunc(rest.handleAttachmentURLs)))
		mux.Handle("GET /api/v1/attachments/{id}", mw(http.HandlerFunc(rest.handleGetAttachment)))
		mux.Handle("POST /api/v1/attachments/{id}/check-access", privateNoStore(mw(http.HandlerFunc(rest.handleCheckAttachmentAccess))))
		mux.Handle("GET /api/v1/attachments/{id}/share", mw(http.HandlerFunc(rest.handleGetAttachmentShare)))
		mux.Handle("POST /api/v1/attachments/{id}/share", mw(http.HandlerFunc(rest.handleCreateAttachmentShare)))
		mux.Handle("DELETE /api/v1/attachments/{id}/share", mw(http.HandlerFunc(rest.handleRevokeAttachmentShare)))
		// Public: whoever has the link may fetch the file.
		mux.HandleFunc("GET /s/{token}", rest.handlePublicShare)
		if mediaSvc != nil {
			// Authorized by the URL signature, not a session: <img>/<video>
			// requests carry no Authorization header.
			mux.HandleFunc("GET /media/{id}", mediaSvc.handleServe)
			mux.HandleFunc("GET /media/{id}/poster", mediaSvc.handleServePoster)
			mux.HandleFunc("GET /media/{id}/html-preview", mediaSvc.handleHTMLPreview)
			mux.HandleFunc("GET /media/{id}/html-preview-scripts", mediaSvc.handleHTMLPreviewScripts)
		}
	}

	primaryMW := auth.NewMiddleware(auth.MiddlewareOptions{
		JWTValidator: jwtValidator,
		APIKeyVal:    apiKeyValidator,
		Sessions:     sessions,
	})

	var amChannel string
	if cfg.AlertmanagerWebhookSecret != "" {
		amChannel = strings.TrimSpace(cfg.AlertmanagerChannel)
		if amChannel == "" {
			amChannel = "alerts"
		}
	}
	seedInitialChannels(cfg.Store, polReloader, amChannel)
	// After seeding, so that channels it creates can be flagged too.
	if err := migrateDefaultChannels(cfg.Store, cfg.SeedChannels); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("migrate default channels: %w", err)
	}

	authLimit := newRateLimiter(cfg.AuthRateLimit, cfg.TrustedProxies)
	primaryMux := http.NewServeMux()
	var embeddedUI fs.FS = web.Dist
	if cfg.EmbeddedUI != nil {
		embeddedUI = cfg.EmbeddedUI
	}
	registerUIRoutes(primaryMux, cfg.UIDir, embeddedUI, cfg.Version)
	primaryMux.Handle("GET /v1/health", health)
	if oidcProvider != nil {
		primaryMux.Handle("GET /auth/login", authLimit.wrap(http.HandlerFunc(oidcProvider.HandleLogin)))
		primaryMux.Handle("GET /auth/callback", authLimit.wrap(oidcProvider.HandleCallback(cfg.Store, sessions, polReloader, cfg.BootstrapSuperAdmins)))
		primaryMux.HandleFunc("GET /auth/logout", oidcProvider.HandleLogout(sessions))
		primaryMux.HandleFunc("POST /auth/logout", oidcProvider.HandleLogout(sessions))
		primaryMux.HandleFunc("GET /auth/logout/callback", oidcProvider.HandleLogoutCallback)
	}
	if cfg.AlertmanagerWebhookSecret != "" {
		primaryMux.Handle("POST /api/v1/webhooks/alertmanager",
			newAlertmanagerWebhookHandler(cfg.Store, hub, cfg.AlertmanagerWebhookSecret, amChannel))
	}
	registerAPIRoutes(primaryMux, primaryMW, authLimit)
	// Not on the mTLS listener: only people hold and release, and only agents connect there.
	primaryMux.Handle("GET /api/v1/agent-holds", primaryMW(http.HandlerFunc(rest.handleGetAgentHold)))
	primaryMux.Handle("POST /api/v1/agent-holds", primaryMW(http.HandlerFunc(rest.handleCreateAgentHold)))
	primaryMux.Handle("POST /api/v1/agent-holds/{id}/release", primaryMW(http.HandlerFunc(rest.handleReleaseAgentHold)))
	flowWebhook := http.NotFoundHandler()
	if cfg.FlowWebhookSecret != "" {
		receiver, err := newFlowWebhookHandler(cfg.FlowWebhookSecret, cfg.Store, hub)
		if err != nil {
			cleanupOnErr()
			return nil, err
		}
		flowWebhook = receiver
	}
	primaryMux.Handle("POST /api/v1/webhooks/flow", flowWebhook)

	srv := &Server{
		addr:           cfg.Addr,
		listener:       cfg.Listener,
		store:          cfg.Store,
		policyReloader: polReloader,
		closers:        closers,
		hub:            hub,
		metrics:        metrics,
		health:         health,
		metricsAddr:    strings.TrimSpace(cfg.MetricsAddr),
		httpServer: &http.Server{
			Addr:              cfg.Addr,
			Handler:           versionHeaderMiddleware(cfg.Version, primaryMux),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
	}

	if cfg.MTLS != nil && (cfg.MTLS.Addr != "" || cfg.MTLSHandlerOnly) {
		if cfg.MTLS.Addr != "" {
			mtlsRel, err := auth.NewMTLSReloader(*cfg.MTLS)
			if err != nil {
				cleanupOnErr()
				return nil, fmt.Errorf("init mTLS listener: %w", err)
			}
			srv.mtlsTLSConfig = mtlsRel.TLSConfig()
		}
		mtlsMW := auth.NewMiddleware(auth.MiddlewareOptions{
			MTLSOnly:      true,
			MTLSSANSuffix: cfg.MTLS.SANSuffix,
		})
		mtlsMux := http.NewServeMux()
		registerUIRoutes(mtlsMux, "", nil, cfg.Version) // health check only on agent mTLS listener
		mtlsMux.Handle("GET /v1/health", health)
		registerAPIRoutes(mtlsMux, mtlsMW, nil) // certificates already limit who can connect
		mtlsMux.Handle("POST /api/v1/webhooks/flow", flowWebhook)

		srv.mtlsAddr = cfg.MTLS.Addr
		srv.mtlsListener = cfg.MTLSListener
		srv.mtlsServer = &http.Server{
			Addr:              cfg.MTLS.Addr,
			Handler:           versionHeaderMiddleware(cfg.Version, mtlsMux),
			TLSConfig:         srv.mtlsTLSConfig,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	if srv.metricsAddr != "" {
		metricsMux := http.NewServeMux()
		metricsMux.Handle("GET /metrics", metrics.handler())
		srv.metricsServer = &http.Server{
			Addr:              srv.metricsAddr,
			Handler:           metricsMux,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}
	srv.closers = append(srv.closers, hub)

	if teamDir != nil {
		handles, groups := newTeamHandles(rest.handles()), newTeamGroups(rest.handles())
		membership := teamDir.Membership()
		teamDir.Start(func() {
			handles.run()
			groups.run()
			if now := teamDir.Membership(); now != membership {
				membership = now
				hub.DecisionsChangedForAll()
			}
		})
		srv.closers = append(srv.closers, teamDir)
	}
	return srv, nil
}

func (s *Server) Store() domain.Store              { return s.store }
func (s *Server) PolicyReloader() *policy.Reloader { return s.policyReloader }

// Handler returns the main API and UI, for serving without Start.
func (s *Server) Handler() http.Handler { return s.httpServer.Handler }

// MTLSHandler returns the API for agents that sign in with a client
// certificate, or nil when mTLS is off. It trusts every certificate chain that
// the TLS listener in front of it verified.
func (s *Server) MTLSHandler() http.Handler {
	if s.mtlsServer == nil {
		return nil
	}
	return s.mtlsServer.Handler
}

// MetricsHandler returns this server's Prometheus metrics, also while
// MetricsAddr is empty. It has no access control of its own.
func (s *Server) MetricsHandler() http.Handler { return s.metrics.handler() }

// MTLSAddr returns the bound mTLS listener address once Start has bound it.
func (s *Server) MTLSAddr() string {
	s.boundMu.Lock()
	defer s.boundMu.Unlock()
	return s.boundMTLSAddr
}

// MetricsAddr returns the bound /metrics listener address once Start has
// bound it, or "" when metrics are disabled.
func (s *Server) MetricsAddr() string {
	s.boundMu.Lock()
	defer s.boundMu.Unlock()
	return s.boundMetricsAddr
}

// listenOr returns ln if the caller supplied one, and otherwise binds addr.
func listenOr(ln net.Listener, addr string) (net.Listener, error) {
	if ln != nil {
		return ln, nil
	}
	return net.Listen("tcp4", addr)
}

func (s *Server) Start() error {
	ln, err := listenOr(s.listener, s.addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	fmt.Fprintf(os.Stderr, "sharkfind listening on %s\n", ln.Addr())

	var mtlsLn, metricsLn net.Listener
	if s.mtlsTLSConfig != nil { // nil as well when there is only a handler
		mtlsRawLn, err := listenOr(s.mtlsListener, s.mtlsAddr)
		if err != nil {
			ln.Close()
			return fmt.Errorf("listen mtls: %w", err)
		}
		bound := mtlsRawLn.Addr().String()
		s.boundMu.Lock()
		s.boundMTLSAddr = bound
		s.boundMu.Unlock()
		mtlsLn = tls.NewListener(mtlsRawLn, s.mtlsTLSConfig)
		fmt.Fprintf(os.Stderr, "sharkfind mTLS listening on %s\n", bound)
	}
	if s.metricsServer != nil {
		metricsLn, err = net.Listen("tcp", s.metricsAddr)
		if err != nil {
			ln.Close()
			if mtlsLn != nil {
				mtlsLn.Close()
			}
			return fmt.Errorf("listen metrics: %w", err)
		}
		bound := metricsLn.Addr().String()
		s.boundMu.Lock()
		s.boundMetricsAddr = bound
		s.boundMu.Unlock()
		fmt.Fprintf(os.Stderr, "sharkfind metrics listening on %s\n", bound)
	}

	errCh := make(chan error, 3)
	go func() { errCh <- s.httpServer.Serve(ln) }()
	if mtlsLn != nil {
		go func() { errCh <- s.mtlsServer.Serve(mtlsLn) }()
	}
	if metricsLn != nil {
		go func() { errCh <- s.metricsServer.Serve(metricsLn) }()
	}
	return <-errCh
}

// StopBackground ends the background work and the open WebSockets and event
// streams, and waits for the work to finish. The handlers and the store stay
// usable until Shutdown. It may be called again.
func (s *Server) StopBackground() {
	s.closeAll()
	s.hub.live.cutAll("server shut down")
}

// closeAll runs the closers once. Other callers wait for that.
func (s *Server) closeAll() {
	s.closeOnce.Do(func() {
		for _, c := range s.closers {
			c.Close()
		}
	})
}

// Shutdown stops the server and closes its store. It works without Start and may
// be called again.
func (s *Server) Shutdown(ctx context.Context) error {
	log.Info("shutting down sharkfind")
	s.closeAll()
	if s.mtlsServer != nil {
		_ = s.mtlsServer.Shutdown(ctx)
	}
	if s.metricsServer != nil {
		_ = s.metricsServer.Shutdown(ctx)
	}
	err := s.httpServer.Shutdown(ctx)
	// The HTTP servers don't end WebSockets. In a process that goes on, they
	// would stay open until their next ping.
	s.hub.live.cutAll("server shut down")
	if err != nil {
		return err
	}
	return s.store.Close()
}

func versionHeaderMiddleware(version string, next http.Handler) http.Handler {
	v := strings.TrimSpace(version)
	if v == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if w.Header().Get("X-Sharkfin-Version") == "" {
			w.Header().Set("X-Sharkfin-Version", v)
		}
		next.ServeHTTP(w, r)
	})
}
