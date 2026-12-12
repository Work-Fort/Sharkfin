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

	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type notificationMsg struct {
	ID          int64  `json:"id"`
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
}

type watchOptions struct {
	addr            string
	token           string
	tokenFile       string
	credentialsFile string
	apiKey          string
	clientCert      string
	clientKey       string
	caCert          string
	identityScope   string
	once            bool
	join            bool
	burst           time.Duration
	channels        []string
	urgency         string
	fromType        string
	prefix          string
	format          string
	since           int64
	stateFile       string
	noState         bool
	pingInterval    time.Duration
	pongTimeout     time.Duration
	clientVersion   string
	versionWarned   bool
	out             io.Writer
}

type watchEntry struct {
	Channel     string `json:"channel"`
	NotifyLevel string `json:"notify_level"`
}

var errUnauthorized = errors.New("watch: authentication rejected by server")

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

In default streaming mode, watch continuously prints each matching notification
and reconnects automatically with cursor resume. With --once, watch waits for the
first matching notification, drains any burst within --burst, saves the resume
cursor, and exits 0 — ideal for waking agents from background tasks.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.clientVersion = cmd.Root().Version
			applyEnvDefaults(&opts, cmd.OutOrStdout())
			return runWatch(cmd.Context(), &opts)
		},
	}

	pflags := cmd.PersistentFlags()
	pflags.StringVar(&opts.token, "token", "", "Bearer token (OIDC JWT or sf_sess_/sfk_ token)")
	pflags.StringVar(&opts.tokenFile, "token-file", "", "Path to file containing Bearer token")
	pflags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file (defaults to workspace .sharkfin/ or XDG)")
	pflags.StringVar(&opts.apiKey, "api-key", "", "API key for Authorization: ApiKey-v1")
	pflags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	pflags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	pflags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")

	flags := cmd.Flags()
	flags.BoolVar(&opts.once, "once", false, "Wait for first matching message + burst, update cursor, and exit")
	flags.BoolVar(&opts.join, "join", false, "Ensure membership in each literal --channel via POST /api/v1/channels/{channel}/join before watching")
	flags.DurationVar(&opts.burst, "burst", 3*time.Second, "Burst collection window after first message in --once mode")
	flags.StringSliceVar(&opts.channels, "channel", nil, "Optional client-side channel glob filter (repeatable or comma-separated)")
	flags.StringVar(&opts.urgency, "urgency", "all", "Filter by urgency: all, active, or passive")
	flags.StringVar(&opts.fromType, "from-type", "", "Filter by sender type (e.g. user, agent, bot)")
	flags.StringVar(&opts.prefix, "prefix", "", "Prefix prepended to line output")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	flags.Int64Var(&opts.since, "since", -1, "Starting message ID (>= 0 overrides state file)")
	flags.StringVar(&opts.stateFile, "state-file", "", "Path to cursor resume file (defaults under XDG_STATE_HOME)")
	flags.BoolVar(&opts.noState, "no-state", false, "Disable reading/writing cursor state file")
	flags.DurationVar(&opts.pingInterval, "ping-interval", 60*time.Second, "WebSocket ping interval query hint")
	flags.DurationVar(&opts.pongTimeout, "pong-timeout", 150*time.Second, "WebSocket pong timeout query hint")

	cmd.AddCommand(
		newWatchListCmd(&opts),
		newWatchSetCmd(&opts),
		newWatchAddCmd(&opts),
		newWatchRemoveCmd(&opts),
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
			applyEnvDefaults(opts, cmd.OutOrStdout())
			return runWatchList(cmd.Context(), opts, showAll, format)
		},
	}
	cmd.Flags().BoolVar(&showAll, "all", false, "Include muted channels (level=none)")
	cmd.Flags().StringVar(&format, "format", "line", "Output format: line or json")
	return cmd
}

func newWatchSetCmd(opts *watchOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "set <channel> <all|mentions|none>",
		Short: "Set notification level for a channel (all, mentions, or none)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout())
			return runWatchSet(cmd.Context(), opts, args[0], args[1])
		},
	}
}

func newWatchAddCmd(opts *watchOptions) *cobra.Command {
	var level string
	cmd := &cobra.Command{
		Use:   "add <channel>",
		Short: "Watch a channel (joins if needed) at the specified level",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout())
			lvl := strings.ToLower(strings.TrimSpace(level))
			if lvl == domain.NotifyNone {
				return errors.New("invalid --level \"none\" for watch add (use 'watch remove' or 'watch set <channel> none')")
			}
			if err := runWatchSet(cmd.Context(), opts, args[0], lvl); err != nil {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&level, "level", domain.NotifyAll, "Notification level: all or mentions")
	return cmd
}

func newWatchRemoveCmd(opts *watchOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <channel>",
		Short: "Mute notifications for a channel (sets level to none)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			applyEnvDefaults(opts, cmd.OutOrStdout())
			return runWatchSet(cmd.Context(), opts, args[0], domain.NotifyNone)
		},
	}
}

func applyEnvDefaults(opts *watchOptions, defaultOut io.Writer) {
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
}

func validateAuthOptions(opts *watchOptions) error {
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}
	if opts.token == "" && opts.tokenFile != "" {
		raw, err := os.ReadFile(opts.tokenFile)
		if err != nil {
			return fmt.Errorf("read --token-file: %w", err)
		}
		opts.token = strings.TrimSpace(string(raw))
		if opts.identityScope == "" {
			opts.identityScope = "file:" + opts.tokenFile
		}
	}
	if opts.token == "" && opts.apiKey == "" && opts.clientCert == "" {
		tok, resolvedPath, err := config.ResolveCredentials(config.CredentialsOptions{
			CredentialsFile: opts.credentialsFile,
			Identity:        viper.GetString("identity"),
		})
		if err != nil {
			return err
		}
		opts.token = tok
		if opts.identityScope == "" && resolvedPath != "" {
			opts.identityScope = "cred:" + resolvedPath
		}
	}
	if opts.identityScope == "" {
		switch {
		case opts.clientCert != "":
			opts.identityScope = "cert:" + opts.clientCert
		case opts.token != "":
			sum := sha256.Sum256([]byte(opts.token))
			opts.identityScope = "tok:" + hex.EncodeToString(sum[:8])
		case opts.apiKey != "":
			sum := sha256.Sum256([]byte(opts.apiKey))
			opts.identityScope = "key:" + hex.EncodeToString(sum[:8])
		}
	}
	return nil
}

func validateOptions(opts *watchOptions) error {
	switch opts.urgency {
	case "all", "active", "passive":
	default:
		return fmt.Errorf("invalid --urgency %q (want all, active, or passive)", opts.urgency)
	}
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	for _, pat := range opts.channels {
		if _, err := path.Match(pat, "probe"); err != nil {
			return fmt.Errorf("invalid --channel glob %q: %w", pat, err)
		}
	}
	return validateAuthOptions(opts)
}

func buildAuthHeader(opts *watchOptions) http.Header {
	hdr := make(http.Header)
	if opts.token != "" {
		hdr.Set("Authorization", "Bearer "+opts.token)
	} else if opts.apiKey != "" {
		hdr.Set("Authorization", "ApiKey-v1 "+opts.apiKey)
	}
	return hdr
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
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if tlsCfg != nil {
		transport.TLSClientConfig = tlsCfg
	}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	return client, useTLS, buildAuthHeader(opts), nil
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
		fmt.Fprintf(tw, "#%s\t%s\n", w.Channel, w.NotifyLevel)
	}
	return tw.Flush()
}

func runWatchSet(ctx context.Context, opts *watchOptions, channelName, level string) error {
	ch := strings.TrimPrefix(strings.TrimSpace(channelName), "#")
	if ch == "" {
		return errors.New("channel name is required")
	}
	lvl := strings.ToLower(strings.TrimSpace(level))
	if !domain.ValidNotifyLevel(lvl) {
		return fmt.Errorf("invalid notify level %q (want all, mentions, or none)", level)
	}
	if err := validateAuthOptions(opts); err != nil {
		return err
	}
	apiPath := "/api/v1/channels/" + url.PathEscape(ch) + "/notify"
	if _, err := doWatchAPIRequest(ctx, opts, http.MethodPut, apiPath, "", map[string]string{"level": lvl}); err != nil {
		return err
	}
	if lvl == domain.NotifyNone {
		fmt.Fprintf(opts.out, "Muted #%s notifications (level=none)\n", ch)
	} else {
		fmt.Fprintf(opts.out, "Updated #%s notification level to %s\n", ch, lvl)
	}
	return nil
}

func buildWatchURL(addr string, useTLS bool, sinceID int64, hasSince bool, pingInterval, pongTimeout time.Duration) (string, error) {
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
	if hasSince && sinceID >= 0 {
		q.Set("since", strconv.FormatInt(sinceID, 10))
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

func loadCursor(path string) (int64, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return 0, false, nil
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 0 {
		return 0, false, fmt.Errorf("invalid cursor %q in %s", s, path)
	}
	return id, true, nil
}

func saveCursor(filePath string, id int64) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".watch-cursor-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(strconv.FormatInt(id, 10) + "\n"); err != nil {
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

func matchesNotification(n notificationMsg, opts *watchOptions) bool {
	if opts.urgency != "all" && n.Urgency != opts.urgency {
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

func formatNotification(n notificationMsg, raw []byte, opts *watchOptions) string {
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
	body := lineCollapse.Replace(n.Body)
	prefix := ""
	if opts.prefix != "" {
		prefix = opts.prefix + " "
	}
	idPrefix := ""
	if n.ID > 0 {
		idPrefix = fmt.Sprintf("[id=%d] ", n.ID)
	}
	return fmt.Sprintf("%s%s%s %s (%s): %s", prefix, idPrefix, target, n.From, fromType, body)
}

func runWatch(ctx context.Context, opts *watchOptions) error {
	if err := validateOptions(opts); err != nil {
		return err
	}

	dialer, useTLS, err := buildDialer(opts)
	if err != nil {
		return err
	}
	hdr := buildAuthHeader(opts)

	if opts.join {
		if err := joinWatchChannels(ctx, opts); err != nil {
			return err
		}
	}

	statePath := opts.stateFile
	if !opts.noState && statePath == "" {
		statePath = defaultStateFilePath(opts)
	}

	var lastID int64
	hasSince := false
	if opts.since >= 0 {
		lastID = opts.since
		hasSince = true
	} else if !opts.noState {
		if saved, ok, err := loadCursor(statePath); err == nil && ok {
			lastID = saved
			hasSince = true
		}
	}

	sigCtx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	backoff := time.Second
	const maxBackoff = 30 * time.Second

	for {
		if sigCtx.Err() != nil {
			return nil
		}

		wsURL, err := buildWatchURL(opts.addr, useTLS, lastID, hasSince, opts.pingInterval, opts.pongTimeout)
		if err != nil {
			return err
		}

		done, err := consumeStream(sigCtx, dialer, wsURL, hdr, opts, statePath, &lastID, &hasSince)
		if done || sigCtx.Err() != nil {
			return nil
		}
		if errors.Is(err, errUnauthorized) {
			return err
		}

		timer := time.NewTimer(backoff)
		select {
		case <-sigCtx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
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
	lastID *int64,
	hasSince *bool,
) (bool, error) {
	conn, resp, err := dialer.DialContext(ctx, wsURL, hdr)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return false, fmt.Errorf("%w (HTTP %d)", errUnauthorized, resp.StatusCode)
			}
		}
		return false, err
	}
	if resp != nil && !opts.versionWarned {
		if config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr) {
			opts.versionWarned = true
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

	closeClean := func() {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(2*time.Second))
	}

	for {
		select {
		case <-ctx.Done():
			closeClean()
			return true, nil

		case <-burstC:
			closeClean()
			return true, nil

		case item, ok := <-msgCh:
			if !ok {
				if burstTimer != nil {
					return true, nil
				}
				return false, errors.New("connection closed")
			}
			if item.err != nil {
				if burstTimer != nil {
					return true, nil
				}
				return false, item.err
			}

			var n notificationMsg
			if err := json.Unmarshal(item.data, &n); err != nil {
				continue
			}
			if n.Type != "" || n.Channel == "" {
				continue
			}

			if n.ID > *lastID {
				*lastID = n.ID
				*hasSince = true
				if !opts.noState && statePath != "" {
					_ = saveCursor(statePath, n.ID)
				}
			}

			if !matchesNotification(n, opts) {
				continue
			}

			fmt.Fprintln(opts.out, formatNotification(n, item.data, opts))

			if opts.once && burstTimer == nil {
				if opts.burst <= 0 {
					closeClean()
					return true, nil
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
