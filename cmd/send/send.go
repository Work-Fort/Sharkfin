// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/sendermeta"
	"github.com/Work-Fort/sharkfin/pkg/config"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type sendOptions struct {
	addr            string
	credentialsFile string
	clientCert      string
	clientKey       string
	caCert          string
	threadID        int64
	attach          []string
	format          string
	clientVersion   string
	senderMetadata  string
	replyTo         []string
	a2ui            string
	forUsers        []string
	watchReactions  bool
	stdin           io.Reader
	out             io.Writer
	errOut          io.Writer
}

// replyToFlagUsage documents --reply-to on send and ask.
const replyToFlagUsage = "Who replies should mention instead of you: a user, mention group or project handle (repeatable, max 10). Default for an agent holding a claimed handle in a channel: that handle; pass your own username to opt out"

// NewSendCmd creates the send subcommand for posting messages to a channel via REST.
func NewSendCmd() *cobra.Command {
	var opts sendOptions

	cmd := &cobra.Command{
		Use:   "send <channel> [message...]",
		Short: "Send a message to a Sharkfin channel",
		Long: `Posts a message to a Sharkfin channel or DM using POST /api/v1/channels/{channel}/messages.

The target channel is always positional (there are no -c or -m flags). Omit
[message...] or pass '-' to read the body from stdin — prefer a single-quoted
heredoc so shell backticks and quotes pass through cleanly.

With --attach the body is an optional caption, and text piped or redirected
into stdin is used the same way. Without a caption argument, the files are sent
on their own if stdin is a terminal, /dev/null, empty, or an open pipe that
stays silent for 2 seconds; pass '-' to wait for slower input. Inside a
'while read' loop, add </dev/null so the loop's input is not sent as the caption.

Channels and DMs are flat in the web UI (there is no thread view). Reference
or reply to earlier messages inline as @author #<channel>#<seq> in plain prose,
and never wrap #channel, #<channel>#<seq>, @mention, or https:// URLs in inline
backticks (or they will not render as clickable links). For simple
acknowledgments, prefer 'sharkfin react <message-id> 👍'.

Run 'sharkfin skills show sharkfin-agent-quickstart' for full conventions.

Credentials are read from --credentials-file, .sharkfin/identities/<identity>,
SHARKFIN_CREDENTIALS_FILE, SHARKFIN_TOKEN_FILE, or $XDG_CONFIG_HOME/sharkfin/credentials
(mode 0600), or via mTLS client certificates (--client-cert / --client-key).
Keys are never passed as command-line arguments.` + a2uiHelp,
		Example: `  sharkfin send general "Hello team"
  sharkfin send general "Build log and screenshot" --attach build.log --attach shot.png
  sharkfin send general --attach shot.png <<'EOF'
@alice #general#42 Screenshot of the fixed page.
EOF
  sharkfin send general <<'EOF'
@alice #general#42 Fixed the build.
EOF`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.addr = viper.GetString("daemon")
			opts.clientVersion = cmd.Root().Version
			opts.clientCert = firstNonEmpty(opts.clientCert, os.Getenv("SHARKFIN_CLIENT_CERT"))
			opts.clientKey = firstNonEmpty(opts.clientKey, os.Getenv("SHARKFIN_CLIENT_KEY"))
			opts.caCert = firstNonEmpty(opts.caCert, os.Getenv("SHARKFIN_CA_CERT"))
			if opts.stdin == nil {
				opts.stdin = cmd.InOrStdin()
			}
			if opts.out == nil {
				opts.out = cmd.OutOrStdout()
			}
			if opts.errOut == nil {
				opts.errOut = cmd.ErrOrStderr()
			}
			channel := strings.TrimSpace(args[0])
			if channel == "" {
				return errors.New("channel is required")
			}

			var body string
			var err error
			switch {
			case opts.a2ui != "" && len(args) == 1:
				return errors.New("--a2ui needs the plain text as an argument")
			case len(args) == 1 && len(opts.attach) > 0:
				body, err = readCaption(opts.stdin, captionWait, cmd.ErrOrStderr())
			case len(args) == 1 || (len(args) == 2 && args[1] == "-"):
				body, err = readBody(opts.stdin)
			default:
				body = strings.Join(args[1:], " ")
			}
			if err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" && len(opts.attach) == 0 {
				return errors.New("message body is empty")
			}

			return runSend(cmd.Context(), &opts, channel, body)
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.credentialsFile, "credentials-file", "", "Path to credentials file containing Bearer key/token (defaults to $XDG_CONFIG_HOME/sharkfin/credentials)")
	flags.StringVar(&opts.clientCert, "client-cert", "", "Client TLS certificate PEM path for mTLS")
	flags.StringVar(&opts.clientKey, "client-key", "", "Client TLS private key PEM path for mTLS")
	flags.StringVar(&opts.caCert, "ca-cert", "", "CA certificate PEM path for server verification")
	flags.Int64Var(&opts.threadID, "thread", 0, "Legacy parent message ID metadata (channels are flat in UI; reference inline with #<channel>#<seq>)")
	_ = flags.MarkHidden("thread")
	flags.StringVar(&opts.format, "format", "line", "Output format: line or json")
	flags.StringArrayVar(&opts.attach, "attach", nil, "Attach a file (repeatable, max 10). The caption (argument or stdin) is optional when attaching.")
	flags.StringVar(&opts.senderMetadata, sendermeta.FlagName, "", sendermeta.FlagUsage)
	flags.StringArrayVar(&opts.replyTo, "reply-to", nil, replyToFlagUsage)
	flags.StringVar(&opts.a2ui, "a2ui", "", a2uiFlagUsage)
	flags.StringArrayVar(&opts.forUsers, "for", nil, "With --a2ui: usernames that may act on the card (repeatable); others see it but cannot act. Default: anyone who can post")
	flags.BoolVar(&opts.watchReactions, "watch-reactions", false, "Wake your 'sharkfin watch' when a person reacts to this message with an emoji")

	return cmd
}

func runSend(ctx context.Context, opts *sendOptions, channel, body string) error {
	switch opts.format {
	case "line", "json":
	default:
		return fmt.Errorf("invalid --format %q (want line or json)", opts.format)
	}
	if (opts.clientCert != "") != (opts.clientKey != "") {
		return errors.New("--client-cert and --client-key must be set together")
	}
	replyTo, err := domain.NormalizeReplyTo(opts.replyTo)
	if err != nil {
		return fmt.Errorf("--reply-to: %w", err)
	}
	senderMeta, err := sendermeta.Resolve(opts.senderMetadata, opts.errOut)
	if err != nil {
		return err
	}

	card, err := loadA2UI(opts, body)
	if err != nil {
		return err
	}
	if len(opts.forUsers) > 0 && card == nil {
		return errors.New("--for needs --a2ui: it limits who may act on a card")
	}

	token, err := resolveToken(opts)
	if err != nil {
		return err
	}

	httpClient, useTLS, err := buildHTTPClient(opts)
	if err != nil {
		return err
	}

	endpoint, err := buildSendURL(opts.addr, useTLS, channel)
	if err != nil {
		return err
	}

	var attachmentIDs []string
	if len(opts.attach) > 0 {
		ids, err := uploadAttachments(ctx, opts, useTLS, token, channel)
		if err != nil {
			return err
		}
		attachmentIDs = ids
	}

	payload := map[string]any{"body": body}
	if opts.threadID > 0 {
		payload["thread_id"] = opts.threadID
	}
	if len(attachmentIDs) > 0 {
		payload["attachment_ids"] = attachmentIDs
	}
	metadata := map[string]any{}
	if senderMeta != nil {
		metadata[domain.SenderMetadataKey] = senderMeta
	}
	if opts.watchReactions {
		metadata[domain.WatchReactionsKey] = true
	}
	if len(metadata) > 0 {
		payload["metadata"] = metadata
	}
	if len(replyTo) > 0 {
		payload["reply_to"] = replyTo
	}
	if card != nil {
		payload["a2ui"] = card
		if len(opts.forUsers) > 0 {
			payload["for"] = opts.forUsers
		}
	}
	reqBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("post message: %w", err)
	}
	defer resp.Body.Close()
	config.WarnIfServerNewer(opts.clientVersion, resp.Header.Get("X-Sharkfin-Version"), os.Stderr)

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("send failed (%s): %s", resp.Status, strings.TrimSpace(string(respBody)))
	}

	var parsed struct {
		ID      int64  `json:"id"`
		Seq     int64  `json:"seq,omitempty"`
		Channel string `json:"channel"`

		UnreadableMentions []string `json:"unreadable_mentions,omitempty"`
	}
	_ = json.Unmarshal(respBody, &parsed)
	if parsed.Channel == "" {
		parsed.Channel = channel
	}
	if names := parsed.UnreadableMentions; len(names) > 0 {
		verb := "wasn't"
		if len(names) > 1 {
			verb = "weren't"
		}
		fmt.Fprintf(opts.errOut, "warning: @%s can't read #%s and %s notified\n", strings.Join(names, ", @"), parsed.Channel, verb)
	}

	if opts.format == "json" {
		b, _ := json.Marshal(parsed)
		fmt.Fprintln(opts.out, string(b))
		return nil
	}
	if parsed.Seq > 0 {
		fmt.Fprintf(opts.out, "sent #%s#%d (id=%d)\n", parsed.Channel, parsed.Seq, parsed.ID)
		return nil
	}
	fmt.Fprintf(opts.out, "sent id=%d channel=%s\n", parsed.ID, parsed.Channel)
	return nil
}

// resolveToken returns the Bearer key, or "" when mTLS is used.
func resolveToken(opts *sendOptions) (string, error) {
	var token string
	if opts.clientCert == "" {
		tok, _, err := config.ResolveCredentials(config.CredentialsOptions{
			CredentialsFile: opts.credentialsFile,
			Identity:        viper.GetString("identity"),
		})
		if err != nil {
			return "", err
		}
		if tok == "" {
			tok = strings.TrimSpace(os.Getenv("SHARKFIN_TOKEN"))
		}
		token = tok
		if token == "" {
			return "", fmt.Errorf("no credentials found; provide --credentials-file, .sharkfin/identities/<identity>, %s, or mTLS --client-cert/--client-key",
				config.DefaultCredentialsPath())
		}
	}

	return token, nil
}

func buildHTTPClient(opts *sendOptions) (*http.Client, bool, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	useTLS := false
	if opts.clientCert != "" || opts.caCert != "" {
		tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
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
		transport.TLSClientConfig = tlsCfg
	}
	return &http.Client{Transport: transport, Timeout: 15 * time.Second}, useTLS, nil
}

func buildSendURL(addr string, useTLS bool, channel string) (string, error) {
	return buildAPIURL(addr, useTLS, "/api/v1/channels/"+url.PathEscape(channel)+"/messages")
}

func buildAPIURL(addr string, useTLS bool, path string) (string, error) {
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
	u.Path = strings.TrimRight(u.Path, "/") + path
	return u.String(), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
