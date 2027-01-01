// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/config"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/push"
	"github.com/Work-Fort/sharkfin/pkg/localseed"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// NewDaemonCmd creates the daemon subcommand.
func NewDaemonCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Start the sharkfind daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			addr := viper.GetString("daemon")

			store, err := infra.Open(config.DatabaseDSN(cmd.Flags()))
			if err != nil {
				return fmt.Errorf("open database: %w", err)
			}
			defer store.Close()

			timeoutStr := viper.GetString("presence-timeout")
			pongTimeout, err := time.ParseDuration(timeoutStr)
			if err != nil {
				return fmt.Errorf("invalid presence-timeout %q: %w", timeoutStr, err)
			}

			sessionTTLStr := viper.GetString("session-ttl")
			sessionTTL, err := time.ParseDuration(sessionTTLStr)
			if err != nil {
				return fmt.Errorf("invalid session-ttl %q: %w", sessionTTLStr, err)
			}

			passportURL := viper.GetString("passport-url")
			oidcIssuer := viper.GetString("oidc-issuer")
			oidcJWKSURL := viper.GetString("oidc-jwks-url")
			oidcAudiences := viper.GetString("oidc-audiences")
			localMode := viper.GetBool("local-mode")
			if localMode {
				// A policy file would replace the policy the seed stores.
				if viper.GetString("policy-file") != "" {
					return fmt.Errorf("--local-mode cannot be combined with --policy-file")
				}
				seedFile := viper.GetString("seed-file")
				if seedFile == "" {
					seedFile = localseed.DefaultPath
				}
				if err := localseed.Apply(store, seedFile); err != nil {
					return fmt.Errorf("local mode: %w", err)
				}
				// Flags win; the seeded values survive removal of the seed volume.
				for _, fallback := range []struct {
					value *string
					key   string
				}{
					{&oidcIssuer, domain.SettingLocalOIDCIssuer},
					{&oidcJWKSURL, domain.SettingLocalOIDCJWKSURL},
					{&oidcAudiences, domain.SettingLocalOIDCAudience},
				} {
					if *fallback.value == "" {
						// A missing setting leaves the value empty, which is rejected below.
						*fallback.value, _ = store.GetSetting(fallback.key)
					}
				}
				if oidcIssuer == "" || oidcJWKSURL == "" || oidcAudiences == "" {
					return fmt.Errorf("local mode requires an OIDC issuer, JWKS URL and audience (from flags or the seed)")
				}
			} else if viper.GetString("seed-file") != "" {
				return fmt.Errorf("--seed-file requires --local-mode")
			}
			mtlsAddr := viper.GetString("mtls-addr")
			mtlsClientCA := viper.GetString("mtls-client-ca")

			if oidcIssuer == "" && passportURL == "" && (mtlsAddr == "" || mtlsClientCA == "") {
				return fmt.Errorf("at least one auth provider must be configured (--oidc-issuer, --passport-url, or --mtls-addr + --mtls-client-ca)")
			}

			var oidcCfg *auth.OIDCConfig
			if oidcIssuer != "" {
				secret := viper.GetString("oidc-client-secret")
				if secret == "" {
					if secretFile := viper.GetString("oidc-client-secret-file"); secretFile != "" {
						raw, err := os.ReadFile(secretFile)
						if err != nil {
							return fmt.Errorf("read oidc-client-secret-file: %w", err)
						}
						secret = strings.TrimSpace(string(raw))
					}
				}
				cacheFile := viper.GetString("jwks-cache-file")
				if cacheFile == "" {
					cacheFile = filepath.Join(config.GlobalPaths.StateDir, "oidc-cache.json")
				}
				var audiences []string
				if oidcAudiences != "" {
					for _, part := range strings.Split(oidcAudiences, ",") {
						if p := strings.TrimSpace(part); p != "" {
							audiences = append(audiences, p)
						}
					}
				}
				oidcCfg = &auth.OIDCConfig{
					Issuer:       oidcIssuer,
					JWKSURL:      oidcJWKSURL,
					ClientID:     viper.GetString("oidc-client-id"),
					ClientSecret: secret,
					Audiences:    audiences,
					RedirectURL:  viper.GetString("oidc-redirect-url"),
					CACertPath:   viper.GetString("oidc-ca-cert"),
					CacheFile:    cacheFile,
				}
			}

			var extraOIDC []auth.OIDCConfig
			if issuersFile := viper.GetString("oidc-issuers-file"); issuersFile != "" {
				if oidcCfg == nil {
					return fmt.Errorf("--oidc-issuers-file requires --oidc-issuer")
				}
				extraOIDC, err = auth.LoadIssuersFile(issuersFile, config.GlobalPaths.StateDir)
				if err != nil {
					return fmt.Errorf("--oidc-issuers-file: %w", err)
				}
			}

			var mtlsCfg *auth.MTLSConfig
			if mtlsAddr != "" {
				mtlsCfg = &auth.MTLSConfig{
					Addr:         mtlsAddr,
					CertFile:     viper.GetString("mtls-cert"),
					KeyFile:      viper.GetString("mtls-key"),
					ClientCAFile: mtlsClientCA,
					SANSuffix:    viper.GetString("mtls-san-suffix"),
				}
			}

			amSecret := viper.GetString("alertmanager-webhook-secret")
			if amSecret == "" {
				if secretFile := viper.GetString("alertmanager-webhook-secret-file"); secretFile != "" {
					raw, err := os.ReadFile(secretFile)
					if err != nil {
						return fmt.Errorf("read alertmanager-webhook-secret-file: %w", err)
					}
					amSecret = strings.TrimSpace(string(raw))
				}
			}
			flowWebhookSecret := ""
			if secretFile := viper.GetString("flow-webhook-secret-file"); secretFile != "" {
				raw, err := os.ReadFile(secretFile)
				if err != nil {
					return fmt.Errorf("read flow-webhook-secret-file: %w", err)
				}
				if flowWebhookSecret = strings.TrimSpace(string(raw)); flowWebhookSecret == "" {
					return fmt.Errorf("flow-webhook-secret-file is empty")
				}
			}
			var seedChannels []string
			if rawSeed := viper.GetString("seed-channels"); rawSeed != "" {
				for _, part := range strings.Split(rawSeed, ",") {
					if ch := strings.TrimSpace(part); ch != "" {
						seedChannels = append(seedChannels, ch)
					}
				}
			}
			warnDeprecatedFlags(viper.GetViper())
			bootSuper := auth.ParseBootstrapSuperAdmins(viper.GetString("bootstrap-super-admin"))
			if oidcCfg != nil && bootSuper.HasBareUsernames() {
				log.Warn("bootstrap-super-admin contains bare usernames alongside OIDC; prefer immutable IdP sub UUIDs")
			}
			mediaCfg, err := buildMediaConfig(viper.GetViper(), config.GlobalPaths.StateDir)
			if err != nil {
				return err
			}
			var hiveCfg *teams.Config
			if hiveURL := viper.GetString("hive-url"); hiveURL != "" {
				hiveCfg = &teams.Config{
					URL:      hiveURL,
					CAFile:   viper.GetString("hive-ca-cert"),
					CertFile: viper.GetString("hive-client-cert"),
					KeyFile:  viper.GetString("hive-client-key"),
				}
				if v := viper.GetString("hive-poll-interval"); v != "" {
					every, err := time.ParseDuration(v)
					if err != nil || every <= 0 {
						return fmt.Errorf("invalid hive-poll-interval %q", v)
					}
					hiveCfg.PollInterval = every
				}
			}
			webhookTLS := &pkgdaemon.WebhookTLSConfig{
				CertFile: viper.GetString("webhook-client-cert"),
				KeyFile:  viper.GetString("webhook-client-key"),
				CAFile:   viper.GetString("webhook-ca-cert"),
			}
			if err := webhookTLS.Validate(); err != nil {
				return fmt.Errorf("--webhook-client-cert/--webhook-client-key: %w", err)
			}
			authRateLimit, err := strconv.Atoi(viper.GetString("auth-rate-limit"))
			if err != nil || authRateLimit < 0 {
				return fmt.Errorf("invalid auth-rate-limit %q: want requests per minute, or 0 for no limit", viper.GetString("auth-rate-limit"))
			}
			trustedProxies, err := pkgdaemon.ParseTrustedProxies(viper.GetString("trusted-proxies"))
			if err != nil {
				return fmt.Errorf("--trusted-proxies: %w", err)
			}
			unifiedPush := push.NewUnifiedPush()
			pushCfg := &pkgdaemon.PushConfig{UnifiedPush: unifiedPush, Endpoints: unifiedPush}
			if relayURL := strings.TrimSpace(viper.GetString("push-relay-url")); relayURL != "" {
				relay, err := push.NewRelay(relayURL, store.PushSenderKey)
				if err != nil {
					return fmt.Errorf("--push-relay-url: %w", err)
				}
				pushCfg.Relay, pushCfg.RelayOrigin = relay, relay.Origin()
			}
			var previewsCfg *pkgdaemon.LinkPreviewConfig
			if viper.GetBool("link-previews") {
				previewsCfg = &pkgdaemon.LinkPreviewConfig{OwnURLs: []string{viper.GetString("oidc-redirect-url")}}
			}
			bus := domain.NewEventBus()
			srv, err := pkgdaemon.NewServerWithConfig(cmd.Context(), pkgdaemon.ServerConfig{
				Addr:                      addr,
				Store:                     store,
				PongTimeout:               pongTimeout,
				WebhookURL:                viper.GetString("webhook-url"),
				Bus:                       bus,
				Version:                   version,
				PassportURL:               passportURL,
				UIDir:                     viper.GetString("ui-dir"),
				OIDC:                      oidcCfg,
				ExtraOIDC:                 extraOIDC,
				SessionTTL:                sessionTTL,
				PolicyFile:                viper.GetString("policy-file"),
				MTLS:                      mtlsCfg,
				AlertmanagerWebhookSecret: amSecret,
				AlertmanagerChannel:       viper.GetString("alertmanager-channel"),
				SeedChannels:              seedChannels,
				BootstrapSuperAdmins:      bootSuper,
				RequirePolicy:             localMode,
				DenyWithoutPolicy:         viper.GetBool("require-policy"),
				AuthRateLimit:             authRateLimit,
				TrustedProxies:            trustedProxies,
				Media:                     mediaCfg,
				Hive:                      hiveCfg,
				WebhookTLS:                webhookTLS,
				FlowURL:                   viper.GetString("flow-url"),
				FlowWebhookSecret:         flowWebhookSecret,
				LinkPreviews:              previewsCfg,
				Push:                      pushCfg,
				MetricsAddr:               viper.GetString("metrics-addr"),
			})
			if err != nil {
				return fmt.Errorf("create server: %w", err)
			}

			// Handle SIGHUP for immediate policy reload without restarting.
			hupCh := make(chan os.Signal, 1)
			signal.Notify(hupCh, syscall.SIGHUP)
			defer signal.Stop(hupCh)
			go func() {
				for range hupCh {
					if rel := srv.PolicyReloader(); rel != nil {
						if rel.Path() != "" {
							if err := rel.Reload(); err != nil {
								log.Warn("SIGHUP policy reload failed", "err", err)
							} else {
								log.Info("SIGHUP policy reloaded")
							}
						} else if rev, err := store.GetLatestPolicyRevision(); err != nil {
							log.Warn("SIGHUP DB policy load failed", "err", err)
						} else if rev != nil {
							pol, pErr := policy.Parse([]byte(rev.PolicyJSON))
							if pErr != nil {
								log.Warn("SIGHUP DB policy parse failed", "version", rev.Version, "err", pErr)
							} else {
								rel.SetPolicy(pol, []byte(rev.PolicyJSON))
								log.Info("SIGHUP DB policy reloaded", "version", rev.Version)
							}
						}
					}
				}
			}()

			// Handle shutdown signals
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

			errCh := make(chan error, 1)
			go func() {
				if err := srv.Start(); err != nil && err != http.ErrServerClosed {
					errCh <- err
				}
			}()

			select {
			case sig := <-sigCh:
				fmt.Fprintf(os.Stderr, "\nReceived %s, shutting down...\n", sig)
			case err := <-errCh:
				return err
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(ctx)
		},
	}

	flags := []struct {
		name string
		def  string
		desc string
	}{
		{"webhook-url", "", "URL to POST webhook notifications to on mentions and DMs"},
		{"passport-url", "", "Legacy Passport identity provider URL (optional if OIDC or mTLS is set)"},
		{"ui-dir", "", "Directory containing built web UI assets (optional)"},
		{"tts-model-dir", "", "Deprecated: ignored (browser-local TTS was removed); kept so existing deployments still start"},
		{"oidc-issuer", "", "OIDC issuer URL for discovery and JWT validation"},
		{"oidc-jwks-url", "", "Fetch JWKS from this URL without OIDC discovery (tokens must still match --oidc-issuer)"},
		{"seed-file", "", "Local-mode seed to import on first start (default /seed/seed.json)"},
		{"oidc-client-id", "", "OIDC client ID for web sign-in"},
		{"oidc-client-secret", "", "OIDC client secret (prefer --oidc-client-secret-file)"},
		{"oidc-client-secret-file", "", "Path to file containing OIDC client secret"},
		{"oidc-audiences", "", "Comma-separated list of additional allowed OIDC token audiences"},
		{"oidc-redirect-url", "", "Explicit OIDC callback URL (defaults to request host + /auth/callback)"},
		{"oidc-ca-cert", "", "Path to PEM CA bundle for OIDC provider HTTPS calls"},
		{"oidc-issuers-file", "", "Path to HuJSON file listing additional OIDC issuers, such as one for outside testers"},
		{"jwks-cache-file", "", "Path to disk-cached OIDC discovery and JWKS JSON"},
		{"session-ttl", "720h", "Persistent session token lifetime (e.g. 720h for 30 days)"},
		{"policy-file", "", "Path to HuJSON policy file for groups and channel ACLs"},
		{"auth-rate-limit", strconv.Itoa(pkgdaemon.DefaultAuthRateLimit), "Sign-in requests per minute allowed from one client address; 0 for no limit"},
		{"trusted-proxies", "", "Comma-separated addresses or CIDRs of proxies whose X-Forwarded-For names the client"},
		{"hive-url", "", "Hive base URL (https) to read teams from; teams are off when empty"},
		{"hive-ca-cert", "", "Path to PEM CA bundle for Hive (defaults to the system roots)"},
		{"hive-client-cert", "", "Client certificate PEM path for Hive (required with --hive-url)"},
		{"hive-client-key", "", "Client private key PEM path for Hive (required with --hive-url)"},
		{"hive-poll-interval", "30s", "How often to ask Hive for team changes"},
		{"webhook-client-cert", "", "Client certificate PEM path for outbound webhooks (mTLS; reloaded when it changes)"},
		{"webhook-client-key", "", "Client private key PEM path for outbound webhooks (required with --webhook-client-cert)"},
		{"webhook-ca-cert", "", "Path to PEM CA bundle for outbound webhooks (defaults to the system roots)"},
		{"flow-url", "", "Flow base URL (https) for holding and releasing agents, called with --webhook-client-cert; off when empty"},
		{"flow-webhook-secret-file", "", "Path to file containing the whsec_ secret that signs Flow's hold events (POST /api/v1/webhooks/flow); off when empty"},
		{"push-relay-url", "https://push.workfort.app", "Origin (https) of the push relay that wakes mobile devices; empty turns it off"},
		{"log-output", LogOutputBoth, "Where the daemon writes its log: stderr, file ($XDG_STATE_HOME/sharkfin/debug.log) or both"},
		{"metrics-addr", "", "Listen address for a separate plain-HTTP Prometheus /metrics listener (e.g. 127.0.0.1:9464); off when empty"},
		{"mtls-addr", "", "Listen address for dedicated agent mTLS listener (e.g. :16443)"},
		{"mtls-cert", "", "Server TLS certificate PEM path for the mTLS listener"},
		{"mtls-key", "", "Server TLS private key PEM path for the mTLS listener"},
		{"mtls-client-ca", "", "Client CA PEM path used to verify agent certificates"},
		{"mtls-san-suffix", "", "Expected DNS SAN suffix on agent certificates (e.g. .agents.example.com)"},
		{"alertmanager-webhook-secret", "", "Shared bearer secret for POST /api/v1/webhooks/alertmanager"},
		{"alertmanager-webhook-secret-file", "", "Path to file containing the Alertmanager webhook secret"},
		{"alertmanager-channel", "alerts", "Target channel name for Alertmanager webhook notifications"},
		{"seed-channels", "", "Deprecated: read once, at the first start with default channels in the database, to create these channels and flag them as default; then ignored"},
		{"bootstrap-super-admin", "", "Comma-separated IdP sub UUIDs, sub:<id>, mtls:<name>, or usernames guaranteed super_admin"},
	}
	flags = append(flags, mediaFlags...)

	// Not bound to viper: other commands have their own --db (see config.DatabaseDSN).
	cmd.Flags().String("db", "", "Database DSN (postgres://... or path to SQLite file)")
	for _, f := range flags {
		cmd.Flags().String(f.name, f.def, f.desc)
		_ = viper.BindPFlag(f.name, cmd.Flags().Lookup(f.name))
	}

	cmd.Flags().Bool("local-mode", false, "Local WorkFort mode: import the seed on first start and refuse to run without a policy")
	_ = viper.BindPFlag("local-mode", cmd.Flags().Lookup("local-mode"))

	cmd.Flags().Bool("link-previews", true, "Show previews of links in messages, for which the server reads those pages; turn it off on a server without internet access")
	_ = viper.BindPFlag("link-previews", cmd.Flags().Lookup("link-previews"))
	cmd.Flags().Bool("require-policy", false, "Without an active policy, refuse everyone except bootstrap and super admins (default: everything is open)")
	_ = viper.BindPFlag("require-policy", cmd.Flags().Lookup("require-policy"))

	return cmd
}
