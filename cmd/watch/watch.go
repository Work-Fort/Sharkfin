// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/authheader"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// Notification is one /notifications/subscribe frame as `sharkfin watch`
// understands it. Decode frames with DecodeNotification, which accepts both
// the legacy shape (numeric id, top-level seq/attachments) and the
// workfort.common.v1.Notification shape (string id, seq and attachments in
// metadata).
type Notification struct {
	ID int64 `json:"id"`
	// Seq is the per-channel message number (0 from pre-seq servers). The
	// resume cursor (--since, watch_state) stays on the global ID.
	Seq         int64  `json:"seq,omitempty"`
	Channel     string `json:"channel"`
	ChannelType string `json:"channel_type"`
	From        string `json:"from"`
	FromType    string `json:"from_type"`
	Title       string `json:"title"`
	Body        string `json:"body,omitempty"`
	Urgency     string `json:"urgency"`
	Route       string `json:"route,omitempty"`
	SentAt      string `json:"sent_at"`
	Type        string `json:"type,omitempty"`
	// UpToID is set on dismiss frames.
	UpToID int64 `json:"up_to_id,omitempty"`
	// Attachments carry metadata only; fetch with `sharkfin attachment get`.
	Attachments []media.TagInfo `json:"attachments,omitempty"`
	// A2UICardAction is the a2ui_card_action object of the reply a person's
	// card action posted (message_id, seq, revision, name, action_id, text).
	A2UICardAction map[string]any `json:"a2ui_card_action,omitempty"`
}

type watchOptions struct {
	addr                string
	token               string
	tokenFile           string
	credentialsFile     string
	apiKey              string
	clientCert          string
	clientKey           string
	caCert              string
	identityScope       string
	once                bool
	join                bool
	burst               time.Duration
	channels            []string
	urgency             string
	fromType            string
	prefix              string
	format              string
	since               int64
	stateFile           string
	noState             bool
	pingInterval        time.Duration
	pongTimeout         time.Duration
	onUpdate            string
	updateCheckInterval time.Duration
	clientVersion       string
	versionWarned       bool
	out                 io.Writer
	errOut              io.Writer
	execFn              func(argv0 string, argv []string, envv []string) error
	exePathFn           func() (string, error)
	nowFn               func() time.Time
	argsFn              func() []string
	envFn               func() []string
	reexecCooldown      time.Duration
	initialBackoff      time.Duration
	maxBackoff          time.Duration
	healthyResetAfter   time.Duration
	lastStateErrCause   string
	lastStateErrAt      time.Time
}

type watchEntry struct {
	Channel          string `json:"channel"`
	NotifyLevel      string `json:"notify_level"`
	NotifyCritical   bool   `json:"notify_critical"`
	RemainingSeconds int64  `json:"remaining_seconds"`
}

const (
	// UpdateExitCode is returned by watch when --on-update=exit triggers after a binary update (EX_TEMPFAIL).
	UpdateExitCode = 75
	reexecEnvVar   = "SHARKFIN_WATCH_REEXEC_AT"
	// reactionCursorEnvVar carries the reaction cursor over a re-exec with
	// --no-state. Unlike a flag, an older binary ignores it.
	reactionCursorEnvVar  = "SHARKFIN_WATCH_REACTION_ID"
	defaultReexecCooldown = 30 * time.Second
	defaultWatchTTL       = 30 * time.Minute
	healthyResetDuration  = 5 * time.Second
	// stateWriteErrInterval is how often a repeated state file write failure
	// is logged.
	stateWriteErrInterval = 5 * time.Minute
)

var (
	errUnauthorized    = errors.New("watch: authentication rejected by server")
	errExecUnsupported = errors.New("in-place exec is not supported on this platform")
	errReexecCooldown  = errors.New("watch: re-exec skipped due to cooldown")
)

type exitCodeError struct {
	code int
	msg  string
}

func (e *exitCodeError) Error() string { return e.msg }
func (e *exitCodeError) ExitCode() int { return e.code }

// NewWatchCmd creates the watch subcommand for streaming or one-shot wakeup on notifications.
func NewWatchCmd() *cobra.Command {
	var opts watchOptions

	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Stream, wait for, or manage watched channel notifications",
		Long: `Subscribes to /notifications/subscribe and prints matching notifications to stdout.

By default, watch delivers notifications according to each channel's persistent
watch level (configured via 'watch add|set|remove|list') plus all DMs automatically
— no --channel flag is required. Use --channel only when you want an extra
client-side glob filter.

A person's emoji reaction to one of your messages is delivered too, if you sent
it with 'sharkfin send --watch-reactions' (change this with 'watch reactions').

In default streaming mode, watch continuously prints each matching notification
and reconnects automatically with cursor resume. With --once, watch waits for the
first matching notification, drains any burst within --burst, saves the resume
cursor, and exits 0 — ideal for waking agents from background tasks.

While running, watch polls its binary on disk (--update-check-interval) and
handles updates per --on-update (exec by default to reload in place, exit to
return code 75 after saving the cursor, or ignore), and re-execs on TLS unknown
authority errors when using system CA roots so OS trust rotations take effect.

` + jsonOutputHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.clientVersion = cmd.Root().Version
			applyEnvDefaults(&opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
			return runWatch(cmd.Context(), &opts)
		},
	}

	pflags := cmd.PersistentFlags()
	pflags.StringVar(&opts.token, "token", "", "Bearer token (OIDC JWT or sf_sess_/sfk_ token)")
	pflags.StringVar(&opts.tokenFile, "token-file", "", "Path to file containing Bearer token")
	pflags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file (defaults to workspace .sharkfin/ or XDG)")
	pflags.StringVar(&opts.apiKey, "api-key", "", "API key (sfk_/sf_sess_ keys are sent as Bearer, others as ApiKey-v1)")
	pflags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	pflags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	pflags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")

	flags := cmd.Flags()
	flags.BoolVar(&opts.once, "once", false, "Wait for first matching message + burst, update cursor, and exit")
	flags.BoolVar(&opts.join, "join", false, "Ensure membership in each literal --channel via POST /api/v1/channels/{channel}/join before watching")
	flags.DurationVar(&opts.burst, "burst", 3*time.Second, "Burst collection window after first message in --once mode")
	flags.StringSliceVar(&opts.channels, "channel", nil, "Optional client-side channel glob filter (repeatable or comma-separated)")
	flags.StringVar(&opts.urgency, "urgency", "all", "Filter by urgency: all, passive, active (includes critical), or critical")
	flags.StringVar(&opts.fromType, "from-type", "", "Filter by sender type (e.g. user, agent, bot)")
	flags.StringVar(&opts.prefix, "prefix", "", "Prefix prepended to line output")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	flags.Int64Var(&opts.since, "since", -1, "Starting message ID (>= 0 overrides state file)")
	flags.StringVar(&opts.stateFile, "state-file", "", "Path to cursor resume file (defaults under XDG_STATE_HOME)")
	flags.BoolVar(&opts.noState, "no-state", false, "Disable reading/writing cursor state file")
	flags.DurationVar(&opts.pingInterval, "ping-interval", 60*time.Second, "WebSocket ping interval query hint")
	flags.DurationVar(&opts.pongTimeout, "pong-timeout", 150*time.Second, "WebSocket pong timeout query hint")
	flags.StringVar(&opts.onUpdate, "on-update", "exec", "Action when sharkfin binary updates on disk: exec, exit (code 75), or ignore")
	flags.DurationVar(&opts.updateCheckInterval, "update-check-interval", 30*time.Second, "Interval to poll executable stat for binary updates (NFS-safe)")

	cmd.AddCommand(
		newWatchListCmd(&opts),
		newWatchSetCmd(&opts),
		newWatchAddCmd(&opts),
		newWatchRemoveCmd(&opts),
		newWatchReactionsCmd(&opts),
	)

	return cmd
}

func newWatchListCmd(opts *watchOptions) *cobra.Command {
	var (
		showAll bool
		format  string
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List watched channels and their notification levels",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
			return runWatchList(cmd.Context(), opts, showAll, format)
		},
	}
	cmd.Flags().BoolVar(&showAll, "all", false, "Include muted channels (level=none)")
	cmd.Flags().StringVar(&format, "format", "line", "Output format: line or json")
	return cmd
}

func newWatchSetCmd(opts *watchOptions) *cobra.Command {
	var critical, noCritical bool
	cmd := &cobra.Command{
		Use:   "set <channel> [all|mentions|none]",
		Short: "Set a channel's permanent notification level (all, mentions, or none) or critical alerts",
		Long: `Sets a channel's permanent notification level, turns critical alerts on or off,
or both. With --critical, everything the level lets through arrives as a
critical notification: without the delay for unread messages, and with its own
sound. A muted channel (none) stays silent. A DM is named by its channel name.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
			var flag *bool
			if critical || noCritical {
				flag = &critical
			}
			if len(args) == 2 {
				return runWatchSet(cmd.Context(), opts, args[0], args[1], 0, flag)
			}
			if flag == nil {
				return errors.New("a level, --critical or --no-critical is required")
			}
			return runWatchCritical(cmd.Context(), opts, args[0], critical)
		},
	}
	cmd.Flags().BoolVar(&critical, "critical", false, "Turn critical alerts on")
	cmd.Flags().BoolVar(&noCritical, "no-critical", false, "Turn critical alerts off")
	cmd.MarkFlagsMutuallyExclusive("critical", "no-critical")
	return cmd
}

func newWatchAddCmd(opts *watchOptions) *cobra.Command {
	var (
		level     string
		ttl       time.Duration
		permanent bool
	)
	cmd := &cobra.Command{
		Use:   "add <channel> [all|mentions]",
		Short: "Watch a channel (joins if needed), temporarily unless --permanent",
		Long: `Watches a channel, joining it if needed. The watch is temporary by default and
expires after 30m (change with --for) so forgotten watches stop adding context;
running 'watch add' again refreshes the expiry. After it expires the channel
falls back to its previous standing level of all or mentions, otherwise to
mentions, so @mentions still reach you. Use --permanent for a standing watch.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
			lvl := strings.ToLower(strings.TrimSpace(level))
			if len(args) == 2 {
				positional := strings.ToLower(strings.TrimSpace(args[1]))
				if cmd.Flags().Changed("level") && positional != lvl {
					return fmt.Errorf("conflicting levels %q and --level %q", args[1], level)
				}
				lvl = positional
			}
			if lvl == domain.NotifyNone {
				return errors.New("invalid level \"none\" for watch add (use 'watch remove' or 'watch set <channel> none')")
			}
			if permanent {
				if cmd.Flags().Changed("for") {
					return errors.New("--for and --permanent are mutually exclusive")
				}
				return runWatchSet(cmd.Context(), opts, args[0], lvl, 0, nil)
			}
			if ttl < time.Second {
				return fmt.Errorf("invalid --for %s (want at least 1s)", ttl)
			}
			return runWatchSet(cmd.Context(), opts, args[0], lvl, ttl, nil)
		},
	}
	cmd.Flags().StringVar(&level, "level", domain.NotifyAll, "Notification level: all or mentions")
	cmd.Flags().DurationVar(&ttl, "for", defaultWatchTTL, "How long to watch, such as 15m or 1h")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Keep watching until changed")
	return cmd
}

func newWatchRemoveCmd(opts *watchOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <channel>",
		Short: "Mute notifications for a channel (sets level to none)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
			return runWatchSet(cmd.Context(), opts, args[0], domain.NotifyNone, 0, nil)
		},
	}
}

func applyEnvDefaults(opts *watchOptions, defaultOut, defaultErr io.Writer) {
	opts.addr = firstNonEmpty(opts.addr, viper.GetString("daemon"))
	opts.token = firstNonEmpty(opts.token, os.Getenv("SHARKFIN_TOKEN"))
	opts.tokenFile = firstNonEmpty(opts.tokenFile, os.Getenv("SHARKFIN_TOKEN_FILE"))
	opts.apiKey = firstNonEmpty(opts.apiKey, os.Getenv("SHARKFIN_API_KEY"))
	opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
	opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
	opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
	opts.stateFile = firstNonEmpty(opts.stateFile, os.Getenv("SHARKFIN_WATCH_STATE_FILE"))
	if opts.out == nil {
		if defaultOut != nil {
			opts.out = defaultOut
		} else {
			opts.out = os.Stdout
		}
	}
	if opts.errOut == nil {
		if defaultErr != nil {
			opts.errOut = defaultErr
		} else {
			opts.errOut = os.Stderr
		}
	}
}

func (o *watchOptions) errWriter() io.Writer {
	if o.errOut != nil {
		return o.errOut
	}
	return os.Stderr
}

func (o *watchOptions) effectiveOnUpdate() string {
	if o.onUpdate == "" {
		return "ignore"
	}
	return o.onUpdate
}

func (o *watchOptions) effectiveUpdateCheckInterval() time.Duration {
	if o.updateCheckInterval > 0 {
		return o.updateCheckInterval
	}
	return 30 * time.Second
}

func (o *watchOptions) now() time.Time {
	if o.nowFn != nil {
		return o.nowFn()
	}
	return time.Now()
}

func (o *watchOptions) exec(argv0 string, argv, envv []string) error {
	if o.execFn != nil {
		return o.execFn(argv0, argv, envv)
	}
	return platformExec(argv0, argv, envv)
}

func (o *watchOptions) exePath() (string, error) {
	if o.exePathFn != nil {
		return o.exePathFn()
	}
	return os.Executable()
}

func (o *watchOptions) args() []string {
	if o.argsFn != nil {
		return o.argsFn()
	}
	return os.Args
}

func (o *watchOptions) env() []string {
	if o.envFn != nil {
		return o.envFn()
	}
	return os.Environ()
}

func (o *watchOptions) cooldown() time.Duration {
	if o.reexecCooldown > 0 {
		return o.reexecCooldown
	}
	return defaultReexecCooldown
}

func (o *watchOptions) initBackoff() time.Duration {
	if o.initialBackoff > 0 {
		return o.initialBackoff
	}
	return time.Second
}

func (o *watchOptions) capBackoff() time.Duration {
	if o.maxBackoff > 0 {
		return o.maxBackoff
	}
	return 30 * time.Second
}

func (o *watchOptions) healthyAfter() time.Duration {
	if o.healthyResetAfter > 0 {
		return o.healthyResetAfter
	}
	return healthyResetDuration
}

func resolveWatchToken(opts *watchOptions) (token string, scope string, err error) {
	if opts.token != "" {
		sum := sha256.Sum256([]byte(opts.token))
		return opts.token, "tok:" + hex.EncodeToString(sum[:8]), nil
	}
	if opts.tokenFile != "" {
		raw, err := os.ReadFile(opts.tokenFile)
		if err != nil {
			return "", "", fmt.Errorf("read --token-file: %w", err)
		}
		tok := strings.TrimSpace(string(raw))
		if tok != "" {
			return tok, "file:" + opts.tokenFile, nil
		}
	}
	if opts.apiKey != "" {
		sum := sha256.Sum256([]byte(opts.apiKey))
		return "", "key:" + hex.EncodeToString(sum[:8]), nil
	}
	if opts.clientCert != "" {
		return "", "cert:" + opts.clientCert, nil
	}
	tok, resolvedPath, err := config.ResolveCredentials(config.CredentialsOptions{
		CredentialsFile: opts.credentialsFile,
		Identity:        viper.GetString("identity"),
	})
	if err != nil {
		return "", "", err
	}
	if resolvedPath != "" {
		scope = "cred:" + resolvedPath
	} else if tok != "" {
		sum := sha256.Sum256([]byte(tok))
		scope = "tok:" + hex.EncodeToString(sum[:8])
	}
	return tok, scope, nil
}

func validateAuthOptions(opts *watchOptions) error {
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}
	_, scope, err := resolveWatchToken(opts)
	if err != nil {
		return err
	}
	if opts.identityScope == "" {
		opts.identityScope = scope
	}
	return nil
}

func validateOptions(opts *watchOptions) error {
	switch opts.urgency {
	case "all", domain.UrgencyPassive, domain.UrgencyActive, domain.UrgencyCritical:
	default:
		return fmt.Errorf("invalid --urgency %q (want all, passive, active, or critical)", opts.urgency)
	}
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	switch opts.onUpdate {
	case "", "exec", "exit", "ignore":
	default:
		return fmt.Errorf("invalid --on-update %q (want exec, exit, or ignore)", opts.onUpdate)
	}
	for _, pat := range opts.channels {
		if _, err := path.Match(pat, "probe"); err != nil {
			return fmt.Errorf("invalid --channel glob %q: %w", pat, err)
		}
	}
	return validateAuthOptions(opts)
}

func buildAuthHeader(opts *watchOptions) (http.Header, error) {
	tok, _, err := resolveWatchToken(opts)
	if err != nil {
		return nil, err
	}
	hdr := make(http.Header)
	if tok != "" {
		hdr.Set("Authorization", "Bearer "+tok)
	} else if opts.apiKey != "" {
		hdr.Set("Authorization", authheader.ForAPIKey(opts.apiKey))
	}
	return hdr, nil
}

func buildTLSConfig(opts *watchOptions) (*tls.Config, bool, error) {
	if opts.clientCert == "" && opts.caCert == "" {
		return nil, false, nil
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	useTLS := false
	if opts.clientCert != "" {
		cert, err := tls.LoadX509KeyPair(opts.clientCert, opts.clientKey)
		if err != nil {
			return nil, false, fmt.Errorf("load client cert/key: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
		useTLS = true
	}
	if opts.caCert != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		caPEM, err := os.ReadFile(opts.caCert)
		if err != nil {
			return nil, false, fmt.Errorf("read ca cert: %w", err)
		}
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, false, fmt.Errorf("no valid CA certs in %s", opts.caCert)
		}
		tlsCfg.RootCAs = pool
		useTLS = true
	}
	return tlsCfg, useTLS, nil
}

func buildDialer(opts *watchOptions) (*websocket.Dialer, bool, error) {
	dialer := *websocket.DefaultDialer
	tlsCfg, useTLS, err := buildTLSConfig(opts)
	if err != nil {
		return nil, false, err
	}
	if tlsCfg != nil {
		dialer.TLSClientConfig = tlsCfg
	}
	return &dialer, useTLS, nil
}

func newWatchHTTPClient(opts *watchOptions) (*http.Client, bool, http.Header, error) {
	tlsCfg, useTLS, err := buildTLSConfig(opts)
	if err != nil {
		return nil, false, nil, err
	}
	hdr, err := buildAuthHeader(opts)
	if err != nil {
		return nil, false, nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if tlsCfg != nil {
		transport.TLSClientConfig = tlsCfg
	}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	return client, useTLS, hdr, nil
}

func buildAPIURL(addr string, useTLS bool, apiPath, rawQuery string) (string, error) {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return "", errors.New("daemon address is empty")
	}
	if !strings.Contains(raw, "://") {
		scheme := "http"
		if useTLS {
			scheme = "https"
		}
		raw = scheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse daemon address %q: %w", addr, err)
	}
	switch u.Scheme {
	case "http", "https":
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	default:
		return "", fmt.Errorf("unsupported daemon URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + apiPath
	u.RawQuery = rawQuery
	return u.String(), nil
}

func doWatchAPIRequest(ctx context.Context, opts *watchOptions, method, apiPath, rawQuery string, body any) ([]byte, error) {
	client, useTLS, hdr, err := newWatchHTTPClient(opts)
	if err != nil {
		return nil, err
	}
	targetURL, err := buildAPIURL(opts.addr, useTLS, apiPath, rawQuery)
	if err != nil {
		return nil, err
	}
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vals := range hdr {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if msg == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("%s %s (%s): %s", method, apiPath, resp.Status, msg)
	}
	return respBody, nil
}

func runWatchList(ctx context.Context, opts *watchOptions, showAll bool, format string) error {
	switch format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", format)
	}
	if err := validateAuthOptions(opts); err != nil {
		return err
	}
	rawQuery := ""
	if showAll {
		rawQuery = "all=true"
	}
	raw, err := doWatchAPIRequest(ctx, opts, http.MethodGet, "/api/v1/watches", rawQuery, nil)
	if err != nil {
		return err
	}
	if format == "json" {
		fmt.Fprintln(opts.out, strings.TrimSpace(string(raw)))
		return nil
	}
	var watches []watchEntry
	if err := json.Unmarshal(raw, &watches); err != nil {
		return fmt.Errorf("decode watches response: %w", err)
	}
	if len(watches) == 0 {
		fmt.Fprintln(opts.out, "No channels watched (DMs are always delivered).")
		return nil
	}
	tw := tabwriter.NewWriter(opts.out, 0, 2, 2, ' ', 0)
	for _, w := range watches {
		level := w.NotifyLevel
		if w.NotifyCritical {
			level += ", critical"
		}
		if w.RemainingSeconds > 0 {
			fmt.Fprintf(tw, "#%s\t%s\t(%s left)\n", w.Channel, level, formatTTL(time.Duration(w.RemainingSeconds)*time.Second))
			continue
		}
		fmt.Fprintf(tw, "#%s\t%s\n", w.Channel, level)
	}
	return tw.Flush()
}

// formatTTL renders a lifetime to the nearest minute (rounding up), or in
// seconds when under a minute.
func formatTTL(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int64(d/time.Second))
	}
	minutes := int64((d + time.Minute - 1) / time.Minute)
	switch {
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes%60 == 0:
		return fmt.Sprintf("%dh", minutes/60)
	default:
		return fmt.Sprintf("%dh%dm", minutes/60, minutes%60)
	}
}

type notifyReply struct {
	NotifyLevel    string `json:"notify_level"`
	NotifyCritical *bool  `json:"notify_critical"` // nil from servers without critical alerts
	ExpiresAt      string `json:"expires_at"`
}

// putNotify changes a channel's notification settings.
func putNotify(ctx context.Context, opts *watchOptions, ch string, body map[string]any) (notifyReply, error) {
	var res notifyReply
	if ch == "" {
		return res, errors.New("channel name is required")
	}
	if err := validateAuthOptions(opts); err != nil {
		return res, err
	}
	raw, err := doWatchAPIRequest(ctx, opts, http.MethodPut, "/api/v1/channels/"+url.PathEscape(ch)+"/notify", "", body)
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, fmt.Errorf("decode notify response: %w", err)
	}
	return res, nil
}

func cleanChannelName(name string) string {
	return strings.TrimPrefix(strings.TrimSpace(name), "#")
}

// runWatchCritical turns critical alerts on or off, keeping the level.
func runWatchCritical(ctx context.Context, opts *watchOptions, channelName string, critical bool) error {
	ch := cleanChannelName(channelName)
	res, err := putNotify(ctx, opts, ch, map[string]any{"notify_critical": critical})
	if err != nil {
		return err
	}
	printCritical(opts, ch, critical, res)
	return nil
}

func printCritical(opts *watchOptions, ch string, critical bool, res notifyReply) {
	switch {
	case res.NotifyCritical == nil:
		fmt.Fprintf(opts.errWriter(), "warning: server does not support critical alerts; the setting of #%s is unchanged\n", ch)
	case !critical:
		fmt.Fprintf(opts.out, "Critical alerts off for #%s\n", ch)
	case res.NotifyLevel == domain.NotifyNone:
		fmt.Fprintf(opts.out, "Critical alerts on for #%s, but it is muted: nothing is delivered until its level changes\n", ch)
	default:
		fmt.Fprintf(opts.out, "Critical alerts on for #%s\n", ch)
	}
}

// runWatchSet sets a channel's notify level; a zero ttl makes it permanent. A
// nil critical leaves critical alerts as they are.
func runWatchSet(ctx context.Context, opts *watchOptions, channelName, level string, ttl time.Duration, critical *bool) error {
	ch := cleanChannelName(channelName)
	lvl := strings.ToLower(strings.TrimSpace(level))
	if !domain.ValidNotifyLevel(lvl) {
		return fmt.Errorf("invalid notify level %q (want all, mentions, or none)", level)
	}
	body := map[string]any{"level": lvl}
	if ttl > 0 {
		body["duration"] = ttl.String()
	} else {
		body["permanent"] = true
	}
	if critical != nil {
		body["notify_critical"] = *critical
	}
	res, err := putNotify(ctx, opts, ch, body)
	if err != nil {
		return err
	}
	if critical != nil {
		defer printCritical(opts, ch, *critical, res)
	}
	if ttl > 0 {
		// Servers that predate temporary watches ignore the duration.
		if res.ExpiresAt == "" {
			fmt.Fprintf(opts.errWriter(), "warning: server does not support temporary watches; #%s is watched permanently\n", ch)
		} else {
			fmt.Fprintf(opts.out, "Watching #%s at %s for %s (expires %s)\n", ch, lvl, formatTTL(ttl), res.ExpiresAt)
			return nil
		}
	}
	if lvl == domain.NotifyNone {
		fmt.Fprintf(opts.out, "Muted #%s notifications (level=none)\n", ch)
	} else {
		fmt.Fprintf(opts.out, "Updated #%s notification level to %s\n", ch, lvl)
	}
	return nil
}

func buildWatchURL(addr string, useTLS bool, cur watchCursor, pingInterval, pongTimeout time.Duration) (string, error) {
	raw := strings.TrimSpace(addr)
	if raw == "" {
		return "", errors.New("daemon address is empty")
	}
	if !strings.Contains(raw, "://") {
		scheme := "ws"
		if useTLS {
			scheme = "wss"
		}
		raw = scheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse daemon address %q: %w", addr, err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported daemon URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/notifications/subscribe"
	q := u.Query()
	q.Set("full_body", "true")
	q.Set("include_reactions", "1")
	if cur.hasMessage && cur.messageID >= 0 {
		q.Set("since", strconv.FormatInt(cur.messageID, 10))
	}
	if cur.hasReaction {
		q.Set("since_reaction_id", strconv.FormatInt(cur.reactionID, 10))
	}
	if pingInterval > 0 {
		q.Set("ping_interval", pingInterval.String())
	}
	if pongTimeout > 0 {
		q.Set("pong_timeout", pongTimeout.String())
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func defaultStateFilePath(opts *watchOptions) string {
	chans := append([]string(nil), opts.channels...)
	sort.Strings(chans)
	key := fmt.Sprintf("%s|%s|%s|%s|%s", opts.addr, opts.identityScope, strings.Join(chans, ","), opts.urgency, opts.fromType)
	sum := sha256.Sum256([]byte(key))
	name := "watch-" + hex.EncodeToString(sum[:8]) + ".cursor"
	return filepath.Join(config.GlobalPaths.StateDir, name)
}

// watchCursor is where a watch resumes. Messages and reactions are numbered
// separately.
type watchCursor struct {
	messageID   int64
	hasMessage  bool
	reactionID  int64
	hasReaction bool
}

const reactionCursorPrefix = "last_reaction_id="

// loadCursor reads a state file: the message ID on a line of its own, and
// last_reaction_id=<id>. Either may be missing.
func loadCursor(path string) (watchCursor, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return watchCursor{}, nil
	}
	if err != nil {
		return watchCursor{}, err
	}
	var cur watchCursor
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		num, isReaction := strings.CutPrefix(line, reactionCursorPrefix)
		id, err := strconv.ParseInt(num, 10, 64)
		if err != nil || id < 0 {
			return watchCursor{}, fmt.Errorf("invalid cursor %q in %s", line, path)
		}
		if isReaction {
			cur.reactionID, cur.hasReaction = id, true
		} else {
			cur.messageID, cur.hasMessage = id, true
		}
	}
	return cur, nil
}

func saveCursor(filePath string, cur watchCursor) error {
	var content string
	if cur.hasMessage {
		content = strconv.FormatInt(cur.messageID, 10) + "\n"
	}
	if cur.hasReaction {
		content += reactionCursorPrefix + strconv.FormatInt(cur.reactionID, 10) + "\n"
	}
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".watch-cursor-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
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
	return os.Rename(tmpPath, filePath)
}

func matchesNotification(n Notification, opts *watchOptions) bool {
	atLeast := opts.urgency == domain.UrgencyActive && n.Urgency == domain.UrgencyCritical
	if opts.urgency != "all" && n.Urgency != opts.urgency && !atLeast {
		return false
	}
	if opts.fromType != "" && n.FromType != opts.fromType {
		return false
	}
	if len(opts.channels) > 0 {
		matched := false
		for _, pat := range opts.channels {
			if ok, err := path.Match(pat, n.Channel); err == nil && ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

var lineCollapse = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func formatNotification(n Notification, raw []byte, opts *watchOptions) string {
	if opts.format == "json" {
		return strings.TrimSpace(string(raw))
	}
	target := "#" + n.Channel
	if n.ChannelType == "dm" {
		target = "dm:" + n.Channel
	}
	fromType := n.FromType
	if fromType == "" {
		fromType = "user"
	}
	body := media.WithTags(lineCollapse.Replace(n.Body), n.Attachments)
	prefix := ""
	if opts.prefix != "" {
		prefix = opts.prefix + " "
	}
	if n.Seq > 0 {
		// [#channel#seq] or [dm:channel#seq]: a copyable message reference.
		return fmt.Sprintf("%s[%s#%d] %s (%s): %s", prefix, target, n.Seq, n.From, fromType, body)
	}
	idPrefix := ""
	if n.ID > 0 {
		idPrefix = fmt.Sprintf("[id=%d] ", n.ID)
	}
	return fmt.Sprintf("%s%s%s %s (%s): %s", prefix, idPrefix, target, n.From, fromType, body)
}

type binaryIdentity struct {
	path    string
	dev     uint64
	ino     uint64
	hasIno  bool
	size    int64
	modTime time.Time
}

func resolveCleanExePath(exePathFn func() (string, error)) (string, error) {
	if exePathFn == nil {
		return "", errors.New("executable path resolver unavailable")
	}
	p, err := exePathFn()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(p, " (deleted)"), nil
}

func captureBinaryIdentity(exePath string) (*binaryIdentity, error) {
	if exePath == "" {
		return nil, errors.New("executable path is empty")
	}
	info, err := os.Stat(exePath)
	if err != nil {
		return nil, err
	}
	if !platformIsExecutable(info) {
		return nil, fmt.Errorf("executable %q is not a non-empty executable file", exePath)
	}
	dev, ino, hasIno := platformFileIdentity(info)
	return &binaryIdentity{
		path:    exePath,
		dev:     dev,
		ino:     ino,
		hasIno:  hasIno,
		size:    info.Size(),
		modTime: info.ModTime(),
	}, nil
}

func (b *binaryIdentity) changed() bool {
	if b == nil || b.path == "" {
		return false
	}
	info, err := os.Stat(b.path)
	if err != nil || !platformIsExecutable(info) {
		return false
	}
	dev, ino, hasIno := platformFileIdentity(info)
	modified := false
	if b.hasIno && hasIno {
		modified = dev != b.dev || ino != b.ino || info.Size() != b.size || !info.ModTime().Equal(b.modTime)
	} else {
		modified = info.Size() != b.size || !info.ModTime().Equal(b.modTime)
	}
	if !modified {
		return false
	}
	f, err := os.Open(b.path)
	if err != nil {
		return false
	}
	var hdr [4]byte
	_, readErr := io.ReadFull(f, hdr[:])
	_ = f.Close()
	return readErr == nil
}

func buildReexecArgs(origArgs []string, lastID int64, hasSince bool, noState bool) []string {
	argv := append([]string(nil), origArgs...)
	if !hasSince {
		return argv
	}
	idStr := strconv.FormatInt(lastID, 10)
	replaced := false
	for i := 1; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			break
		}
		if arg == "--since" {
			if i+1 < len(argv) {
				argv[i+1] = idStr
				replaced = true
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--since=") {
			argv[i] = "--since=" + idStr
			replaced = true
		}
	}
	if !replaced && noState {
		argv = append(argv, "--since", idStr)
	}
	return argv
}

func envReactionCursor(env []string) (int64, bool) {
	for _, entry := range env {
		if val, ok := strings.CutPrefix(entry, reactionCursorEnvVar+"="); ok {
			id, err := strconv.ParseInt(val, 10, 64)
			return id, err == nil && id >= 0
		}
	}
	return 0, false
}

func withReexecEnv(env []string, now time.Time) []string {
	return withEnv(env, reexecEnvVar, strconv.FormatInt(now.Unix(), 10))
}

// withEnv returns env with name set to value.
func withEnv(env []string, name, value string) []string {
	prefix := name + "="
	val := prefix + value
	out := make([]string, 0, len(env)+1)
	found := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			if !found {
				out = append(out, val)
				found = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !found {
		out = append(out, val)
	}
	return out
}

func withinReexecCooldown(env []string, now time.Time, cooldown time.Duration) bool {
	if cooldown <= 0 {
		return false
	}
	prefix := reexecEnvVar + "="
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			continue
		}
		secs, err := strconv.ParseInt(strings.TrimPrefix(entry, prefix), 10, 64)
		if err != nil {
			return false
		}
		prev := time.Unix(secs, 0)
		diff := now.Sub(prev)
		return diff >= 0 && diff < cooldown
	}
	return false
}

func isTLSAuthorityError(err error) bool {
	var ua x509.UnknownAuthorityError
	return errors.As(err, &ua)
}

func persistCursorIfEnabled(opts *watchOptions, statePath string, cur watchCursor) {
	if opts.noState || statePath == "" || (!cur.hasMessage && !cur.hasReaction) {
		return
	}
	if err := saveCursor(statePath, cur); err != nil {
		logStateWriteError(opts, statePath, err)
	}
}

// logStateWriteError reports a failed cursor save on stderr. It does not end
// the watch, because the messages are still delivered. The same cause is
// logged once per stateWriteErrInterval, since every message saves the cursor.
func logStateWriteError(opts *watchOptions, statePath string, err error) {
	// Compare the OS error: the full text names a random temporary file.
	cause := err.Error()
	var errno syscall.Errno
	if errors.As(err, &errno) {
		cause = errno.Error()
	}
	now := opts.now()
	if cause == opts.lastStateErrCause && now.Sub(opts.lastStateErrAt) < stateWriteErrInterval {
		return
	}
	opts.lastStateErrCause, opts.lastStateErrAt = cause, now
	fmt.Fprintf(opts.errWriter(), "sharkfin watch: cannot save resume cursor to %s: %v; messages may repeat after a restart\n", statePath, err)
}

func attemptReexec(opts *watchOptions, exePath string, cur watchCursor, statePath string, reason string) error {
	persistCursorIfEnabled(opts, statePath, cur)
	if exePath == "" {
		return errors.New("executable path is empty")
	}
	now := opts.now()
	origEnv := opts.env()
	if withinReexecCooldown(origEnv, now, opts.cooldown()) {
		fmt.Fprintf(opts.errWriter(), "sharkfin watch: %s; re-exec suppressed during %s cooldown\n", reason, opts.cooldown())
		return errReexecCooldown
	}
	argv := buildReexecArgs(opts.args(), cur.messageID, cur.hasMessage, opts.noState)
	envv := withReexecEnv(origEnv, now)
	if opts.noState && cur.hasReaction {
		envv = withEnv(envv, reactionCursorEnvVar, strconv.FormatInt(cur.reactionID, 10))
	}
	fmt.Fprintf(opts.errWriter(), "sharkfin watch: %s; reloading %s\n", reason, exePath)
	return opts.exec(exePath, argv, envv)
}

func handleBinaryUpdate(opts *watchOptions, binID *binaryIdentity, exePath string, cur watchCursor, statePath string) (bool, error) {
	mode := opts.effectiveOnUpdate()
	switch mode {
	case "ignore":
		return false, nil
	case "exit":
		persistCursorIfEnabled(opts, statePath, cur)
		fmt.Fprintf(opts.errWriter(), "sharkfin watch: binary updated on disk; exiting with code %d\n", UpdateExitCode)
		return true, &exitCodeError{
			code: UpdateExitCode,
			msg:  "sharkfin binary updated on disk; restart watch",
		}
	case "exec":
		targetPath := exePath
		if binID != nil && binID.path != "" {
			targetPath = binID.path
		}
		err := attemptReexec(opts, targetPath, cur, statePath, "binary updated on disk")
		if err == nil {
			return true, nil
		}
		if errors.Is(err, errExecUnsupported) {
			fmt.Fprintf(opts.errWriter(), "sharkfin watch: in-place exec unsupported; exiting with code %d\n", UpdateExitCode)
			return true, &exitCodeError{
				code: UpdateExitCode,
				msg:  "sharkfin binary updated on disk; restart watch",
			}
		}
		if !errors.Is(err, errReexecCooldown) {
			fmt.Fprintf(opts.errWriter(), "sharkfin watch: re-exec failed: %v\n", err)
		}
		return false, nil
	default:
		return false, nil
	}
}

type streamResult struct {
	done           bool
	connected      bool
	receivedMsg    bool
	connectedFor   time.Duration
	updateDetected bool
	err            error
}

func runWatch(ctx context.Context, opts *watchOptions) error {
	if err := validateOptions(opts); err != nil {
		return err
	}

	if opts.join {
		if err := joinWatchChannels(ctx, opts); err != nil {
			return err
		}
	}

	statePath := opts.stateFile
	if !opts.noState && statePath == "" {
		statePath = defaultStateFilePath(opts)
	}

	var cur watchCursor
	if !opts.noState {
		if saved, err := loadCursor(statePath); err == nil {
			cur = saved
		}
	} else if id, ok := envReactionCursor(opts.env()); ok {
		cur.reactionID, cur.hasReaction = id, true
	}
	if opts.since >= 0 {
		cur.messageID, cur.hasMessage = opts.since, true
	}

	exePath, _ := resolveCleanExePath(opts.exePath)
	var binID *binaryIdentity
	if opts.effectiveOnUpdate() != "ignore" && exePath != "" {
		binID, _ = captureBinaryIdentity(exePath)
	}

	sigCtx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	backoff := opts.initBackoff()
	maxBackoff := opts.capBackoff()
	var (
		lastErrStr   string
		sameErrCount int
	)

	logRetryError := func(err error, wait time.Duration) {
		if err == nil {
			return
		}
		errStr := err.Error()
		if errStr != lastErrStr {
			lastErrStr = errStr
			sameErrCount = 0
		}
		sameErrCount++
		if sameErrCount == 1 || sameErrCount%5 == 0 {
			fmt.Fprintf(opts.errWriter(), "sharkfin watch: %s; retrying in %s\n", errStr, wait)
		}
	}

	sleepBackoff := func() bool {
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-sigCtx.Done():
			return false
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
		return true
	}

	for {
		if sigCtx.Err() != nil {
			return nil
		}

		if binID != nil && binID.changed() {
			handled, err := handleBinaryUpdate(opts, binID, exePath, cur, statePath)
			if handled {
				return err
			}
		}

		dialer, useTLS, err := buildDialer(opts)
		if err != nil {
			logRetryError(err, backoff)
			if !sleepBackoff() {
				return nil
			}
			continue
		}
		hdr, err := buildAuthHeader(opts)
		if err != nil {
			logRetryError(err, backoff)
			if !sleepBackoff() {
				return nil
			}
			continue
		}

		wsURL, err := buildWatchURL(opts.addr, useTLS, cur, opts.pingInterval, opts.pongTimeout)
		if err != nil {
			return err
		}

		res := consumeStream(sigCtx, dialer, wsURL, hdr, opts, statePath, &cur, binID)
		if res.updateDetected {
			handled, err := handleBinaryUpdate(opts, binID, exePath, cur, statePath)
			if handled {
				return err
			}
		}
		if res.done || sigCtx.Err() != nil {
			return nil
		}
		if errors.Is(res.err, errUnauthorized) {
			return res.err
		}

		if opts.caCert == "" && isTLSAuthorityError(res.err) && exePath != "" {
			if err := attemptReexec(opts, exePath, cur, statePath, "TLS unknown authority error (reloading system CA trust store)"); err == nil {
				return nil
			}
		}

		if res.connected && (res.receivedMsg || res.connectedFor >= opts.healthyAfter()) {
			backoff = opts.initBackoff()
			lastErrStr = ""
			sameErrCount = 0
		}

		logRetryError(res.err, backoff)
		if !sleepBackoff() {
			return nil
		}
	}
}

func joinWatchChannels(ctx context.Context, opts *watchOptions) error {
	for _, rawCh := range opts.channels {
		ch := strings.TrimSpace(rawCh)
		if ch == "" || strings.ContainsAny(ch, "*?[") {
			continue
		}
		apiPath := "/api/v1/channels/" + url.PathEscape(ch) + "/join"
		if _, err := doWatchAPIRequest(ctx, opts, http.MethodPost, apiPath, "", nil); err != nil {
			return fmt.Errorf("join channel %q: %w", ch, err)
		}
	}
	return nil
}

func consumeStream(
	ctx context.Context,
	dialer *websocket.Dialer,
	wsURL string,
	hdr http.Header,
	opts *watchOptions,
	statePath string,
	cur *watchCursor,
	binID *binaryIdentity,
) streamResult {
	conn, resp, err := dialer.DialContext(ctx, wsURL, hdr)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return streamResult{err: fmt.Errorf("%w (HTTP %d)", errUnauthorized, resp.StatusCode)}
			}
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				loc := resp.Header.Get("Location")
				return streamResult{err: fmt.Errorf("dial %s: HTTP %d redirect to %q (%w)", wsURL, resp.StatusCode, loc, err)}
			}
			return streamResult{err: fmt.Errorf("dial %s: HTTP %d (%w)", wsURL, resp.StatusCode, err)}
		}
		return streamResult{err: err}
	}
	connectedAt := opts.now()
	res := streamResult{connected: true}
	closeClean := func() {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(2*time.Second))
	}
	if resp != nil && !opts.versionWarned {
		if config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), opts.errWriter()) {
			opts.versionWarned = true
			if binID != nil && binID.changed() {
				closeClean()
				_ = conn.Close()
				res.updateDetected = true
				res.connectedFor = opts.now().Sub(connectedAt)
				return res
			}
		}
	}
	defer conn.Close()

	if opts.pongTimeout > 0 {
		_ = conn.SetReadDeadline(time.Now().Add(opts.pongTimeout))
		conn.SetPingHandler(func(appData string) error {
			_ = conn.SetReadDeadline(time.Now().Add(opts.pongTimeout))
			return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(5*time.Second))
		})
	}

	type rawMsg struct {
		data []byte
		err  error
	}
	msgCh := make(chan rawMsg, 32)
	go func() {
		defer close(msgCh)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				msgCh <- rawMsg{err: err}
				return
			}
			if opts.pongTimeout > 0 {
				_ = conn.SetReadDeadline(time.Now().Add(opts.pongTimeout))
			}
			msgCh <- rawMsg{data: raw}
		}
	}()

	var burstTimer *time.Timer
	var burstC <-chan time.Time
	defer func() {
		if burstTimer != nil {
			burstTimer.Stop()
		}
	}()

	var updateTicker *time.Ticker
	var updateC <-chan time.Time
	if binID != nil && opts.effectiveOnUpdate() != "ignore" {
		updateTicker = time.NewTicker(opts.effectiveUpdateCheckInterval())
		updateC = updateTicker.C
		defer updateTicker.Stop()
	}

	for {
		select {
		case <-ctx.Done():
			closeClean()
			res.done = true
			res.connectedFor = opts.now().Sub(connectedAt)
			return res

		case <-burstC:
			closeClean()
			res.done = true
			res.connectedFor = opts.now().Sub(connectedAt)
			return res

		case <-updateC:
			if burstTimer == nil && binID.changed() {
				closeClean()
				res.updateDetected = true
				res.connectedFor = opts.now().Sub(connectedAt)
				return res
			}

		case item, ok := <-msgCh:
			res.connectedFor = opts.now().Sub(connectedAt)
			if !ok {
				if burstTimer != nil {
					res.done = true
					return res
				}
				res.err = errors.New("connection closed")
				return res
			}
			if item.err != nil {
				if burstTimer != nil {
					res.done = true
					return res
				}
				res.err = item.err
				return res
			}

			if id, ok := decodeReactionCursor(item.data); ok {
				cur.reactionID, cur.hasReaction = id, true
				persistCursorIfEnabled(opts, statePath, *cur)
				continue
			}
			var line string
			if r, ok := decodeReaction(item.data); ok {
				res.receivedMsg = true
				if !cur.hasReaction || r.ReactionID > cur.reactionID {
					cur.reactionID, cur.hasReaction = r.ReactionID, true
					persistCursorIfEnabled(opts, statePath, *cur)
				}
				if !r.matches(opts) {
					continue
				}
				line = r.format(opts)
			} else {
				n, err := DecodeNotification(item.data)
				if err != nil || n.Type != "" || n.Channel == "" {
					continue
				}
				res.receivedMsg = true
				if n.ID > cur.messageID {
					cur.messageID, cur.hasMessage = n.ID, true
					persistCursorIfEnabled(opts, statePath, *cur)
				}
				if !matchesNotification(n, opts) {
					continue
				}
				line = formatNotification(n, item.data, opts)
			}

			fmt.Fprintln(opts.out, line)

			if opts.once && burstTimer == nil {
				if opts.burst <= 0 {
					closeClean()
					res.done = true
					return res
				}
				burstTimer = time.NewTimer(opts.burst)
				burstC = burstTimer.C
			}
		}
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
