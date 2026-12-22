// SPDX-License-Identifier: Apache-2.0
package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/internal/authheader"
	"github.com/Work-Fort/sharkfin/cmd/internal/sendermeta"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// NewMCPBridgeCmd creates the mcp-bridge subcommand.
func NewMCPBridgeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp-bridge",
		Short: "MCP stdio to HTTP bridge",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			addr := viper.GetString("daemon")

			apiKey := viper.GetString("api-key")
			certFile := viper.GetString("client-cert")
			keyFile := viper.GetString("client-key")
			caFile := viper.GetString("ca-cert")

			if apiKey == "" && (certFile == "" || keyFile == "") {
				return fmt.Errorf("either --api-key or --client-cert + --client-key is required")
			}

			httpClient := &http.Client{}
			dialer := websocket.DefaultDialer
			useTLS := false

			if certFile != "" || keyFile != "" || caFile != "" {
				tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
				if certFile != "" || keyFile != "" {
					cert, err := tls.LoadX509KeyPair(certFile, keyFile)
					if err != nil {
						return fmt.Errorf("load client cert/key: %w", err)
					}
					tlsCfg.Certificates = []tls.Certificate{cert}
					useTLS = true
				}
				if caFile != "" {
					pool, err := x509.SystemCertPool()
					if err != nil || pool == nil {
						pool = x509.NewCertPool()
					}
					caPEM, err := os.ReadFile(caFile)
					if err != nil {
						return fmt.Errorf("read ca cert: %w", err)
					}
					if !pool.AppendCertsFromPEM(caPEM) {
						return fmt.Errorf("no valid CA certs in %s", caFile)
					}
					tlsCfg.RootCAs = pool
					useTLS = true
				}
				tr := http.DefaultTransport.(*http.Transport).Clone()
				tr.TLSClientConfig = tlsCfg
				httpClient.Transport = tr

				d := *websocket.DefaultDialer
				d.TLSClientConfig = tlsCfg
				dialer = &d
			}

			mcpURL, wsURL := bridgeURLs(addr, useTLS)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			go func() {
				<-sigCh
				cancel()
			}()

			b := &bridge{
				client: httpClient,
				dialer: dialer,
				mcpURL: mcpURL,
				wsURL:  wsURL,
				apiKey: apiKey,
			}

			if err := b.startPresence(ctx); err != nil {
				return fmt.Errorf("start presence: %w", err)
			}

			return b.processStdin()
		},
	}

	cmd.Flags().String("api-key", "", "API key for bridge authentication")
	_ = viper.BindPFlag("api-key", cmd.Flags().Lookup("api-key"))
	cmd.Flags().String("client-cert", "", "Client TLS certificate PEM path for mTLS authentication")
	_ = viper.BindPFlag("client-cert", cmd.Flags().Lookup("client-cert"))
	cmd.Flags().String("client-key", "", "Client TLS private key PEM path for mTLS authentication")
	_ = viper.BindPFlag("client-key", cmd.Flags().Lookup("client-key"))
	cmd.Flags().String("ca-cert", "", "CA certificate PEM path to verify daemon TLS certificate")
	_ = viper.BindPFlag("ca-cert", cmd.Flags().Lookup("ca-cert"))

	return cmd
}

func bridgeURLs(addr string, useTLS bool) (mcpURL, wsURL string) {
	httpScheme, wsScheme := "http://", "ws://"
	if useTLS {
		httpScheme, wsScheme = "https://", "wss://"
	}
	host := addr
	switch {
	case strings.HasPrefix(addr, "https://"):
		httpScheme, wsScheme = "https://", "wss://"
		host = strings.TrimPrefix(addr, "https://")
	case strings.HasPrefix(addr, "http://"):
		httpScheme, wsScheme = "http://", "ws://"
		host = strings.TrimPrefix(addr, "http://")
	}
	host = strings.TrimRight(host, "/")
	return httpScheme + host + "/mcp", wsScheme + host + "/presence"
}

type bridge struct {
	client        *http.Client
	dialer        *websocket.Dialer
	mcpURL        string
	wsURL         string
	sessionID     string
	apiKey        string
	notifications chan json.RawMessage
	// stdin, stdout and stderr default to the process's own streams.
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

func (b *bridge) in() io.Reader {
	if b.stdin != nil {
		return b.stdin
	}
	return os.Stdin
}

func (b *bridge) out() io.Writer {
	if b.stdout != nil {
		return b.stdout
	}
	return os.Stdout
}

func (b *bridge) errOut() io.Writer {
	if b.stderr != nil {
		return b.stderr
	}
	return os.Stderr
}

func (b *bridge) applyAuthHeader(h http.Header) {
	if b.apiKey != "" {
		h.Set("Authorization", authheader.ForAPIKey(b.apiKey))
	}
}

func (b *bridge) startPresence(ctx context.Context) error {
	header := http.Header{}
	b.applyAuthHeader(header)
	dialer := b.dialer
	if dialer == nil {
		dialer = websocket.DefaultDialer
	}
	conn, _, err := dialer.Dial(b.wsURL, header)
	if err != nil {
		return fmt.Errorf("dial presence: %w", err)
	}

	// Close WebSocket when context is cancelled
	go func() {
		<-ctx.Done()
		conn.WriteMessage(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		conn.Close()
	}()

	b.notifications = make(chan json.RawMessage, 64)

	// Read loop: processes server pings and feeds notifications into the channel
	go func() {
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				close(b.notifications)
				return
			}
			if json.Valid(msg) {
				select {
				case b.notifications <- json.RawMessage(msg):
				default: // buffer full, drop
				}
			}
		}
	}()

	return nil
}

// readResponseBody reads the HTTP response body, handling JSON, SSE, and 202.
// Returns nil for 202 (notification accepted, no body).
// For SSE, returns each data: line as a separate message.
// For JSON, returns the body as a single-element slice.
func readResponseBody(resp *http.Response) ([][]byte, error) {
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusAccepted {
		return nil, nil
	}

	ct := resp.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "text/event-stream") {
		var messages [][]byte
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				messages = append(messages, []byte(strings.TrimPrefix(line, "data: ")))
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read SSE: %w", err)
		}
		return messages, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	return [][]byte{body}, nil
}

func (b *bridge) processStdin() error {
	scanner := bufio.NewScanner(b.in())
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if b.interceptWaitForMessages(line) {
			continue
		}
		line = b.withSenderMetadata(line)

		req, err := http.NewRequest("POST", b.mcpURL, strings.NewReader(line))
		if err != nil {
			return fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		b.applyAuthHeader(req.Header)
		if b.sessionID != "" {
			req.Header.Set("Mcp-Session-Id", b.sessionID)
		}

		resp, err := b.client.Do(req)
		if err != nil {
			return fmt.Errorf("forward request: %w", err)
		}

		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			b.sessionID = sid
		}

		messages, err := readResponseBody(resp)
		if err != nil {
			return fmt.Errorf("read response: %w", err)
		}

		for _, msg := range messages {
			b.out().Write(bytes.TrimRight(msg, "\n"))
			b.out().Write([]byte("\n"))
		}
	}
	return scanner.Err()
}

func (b *bridge) interceptWaitForMessages(line string) bool {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		ID      json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		return false
	}
	if req.Method != "tools/call" {
		return false
	}

	var params struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return false
	}
	if params.Name != "wait_for_messages" {
		return false
	}

	timeout := 30.0
	if v, ok := params.Arguments["timeout"]; ok {
		if t, ok := v.(float64); ok && t > 0 {
			timeout = t
		}
	}

	// Check for existing unreads first.
	text, err := b.callUnreadMessages()
	if err != nil {
		b.respondToolError(req.ID, fmt.Sprintf("failed to fetch unreads: %v", err))
		return true
	}

	// If there are already unread messages, return immediately.
	if text != "null" && text != "[]" {
		b.respondToolResult(req.ID, text)
		return true
	}

	// Block until notification arrives or timeout.
	timer := time.NewTimer(time.Duration(timeout * float64(time.Second)))
	defer timer.Stop()

	select {
	case _, ok := <-b.notifications:
		if !ok {
			b.respondToolError(req.ID, "presence connection closed")
			return true
		}
		// Got a notification — fetch unreads again.
		text, err := b.callUnreadMessages()
		if err != nil {
			b.respondToolError(req.ID, fmt.Sprintf("failed to fetch unreads: %v", err))
			return true
		}
		b.respondToolResult(req.ID, text)
	case <-timer.C:
		b.respondToolResult(req.ID, `{"status":"timeout","messages":[]}`)
	}

	return true
}

// callUnreadMessages calls the unread_messages tool via HTTP and returns the text content.
func (b *bridge) callUnreadMessages() (string, error) {
	rpcReq := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name": "unread_messages",
		},
	}
	body, err := json.Marshal(rpcReq)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequest("POST", b.mcpURL, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	b.applyAuthHeader(httpReq.Header)
	if b.sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", b.sessionID)
	}

	resp, err := b.client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("forward request: %w", err)
	}
	messages, err := readResponseBody(resp)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	if len(messages) == 0 {
		return "", fmt.Errorf("no response body")
	}

	// Use the last message (the actual response, skipping any intermediate notifications).
	respBody := messages[len(messages)-1]

	// Parse the JSON-RPC response to extract the text content.
	var rpcResp struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}

	if len(rpcResp.Result.Content) > 0 {
		return rpcResp.Result.Content[0].Text, nil
	}
	return "[]", nil
}

func (b *bridge) respondToolResult(id json.RawMessage, text string) {
	resp := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]interface{}{
			"content": []map[string]string{
				{"type": "text", "text": text},
			},
		},
	}
	data, _ := json.Marshal(resp)
	b.out().Write(data)
	b.out().Write([]byte("\n"))
}

func (b *bridge) respondToolError(id json.RawMessage, msg string) {
	resp := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]interface{}{
			"isError": true,
			"content": []map[string]string{
				{"type": "text", "text": msg},
			},
		},
	}
	data, _ := json.Marshal(resp)
	b.out().Write(data)
	b.out().Write([]byte("\n"))
}

// withSenderMetadata adds the sender metadata from the environment (read
// fresh for every line, so a worker that switches models is reflected on its
// next call) to the tool calls that post a message.
func (b *bridge) withSenderMetadata(line string) string {
	if !strings.Contains(line, `"tools/call"`) {
		return line
	}
	m, _ := sendermeta.Resolve("", b.errOut()) // env and file only fail open
	return injectSenderMetadata(line, m)
}

// injectSenderMetadata returns line, a JSON-RPC request, with m added to a
// send_message call's metadata or to the sender_metadata of an ask,
// a2ui_respond or a2ui_checklist_toggle call. Anything else, including calls that already carry sender metadata, metadata that is
// not a JSON object string, batches and notifications, is returned unchanged.
func injectSenderMetadata(line string, m domain.IdentityMetadata) string {
	if len(m) == 0 {
		return line
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		return line
	}
	var method string
	if err := json.Unmarshal(req["method"], &method); err != nil || method != "tools/call" {
		return line
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(req["params"], &params); err != nil || params == nil {
		return line
	}
	var name string
	if err := json.Unmarshal(params["name"], &name); err != nil {
		return line
	}
	var args map[string]json.RawMessage
	if raw, ok := params["arguments"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return line
		}
	}
	if args == nil {
		args = map[string]json.RawMessage{}
	}

	metaJSON := json.RawMessage(m.JSON())
	switch name {
	case "send_message":
		obj := map[string]json.RawMessage{}
		if raw, ok := args["metadata"]; ok {
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return line // not a JSON string
			}
			if strings.TrimSpace(s) != "" {
				if err := json.Unmarshal([]byte(s), &obj); err != nil || obj == nil {
					return line // not a JSON object
				}
			}
		}
		if _, ok := obj[domain.SenderMetadataKey]; ok {
			return line
		}
		obj[domain.SenderMetadataKey] = metaJSON
		enc, err := json.Marshal(obj)
		if err != nil {
			return line
		}
		if args["metadata"], err = json.Marshal(string(enc)); err != nil {
			return line
		}
	case "ask", "a2ui_respond", "a2ui_checklist_toggle":
		if raw, ok := args[domain.SenderMetadataKey]; ok {
			var s string
			if err := json.Unmarshal(raw, &s); err != nil || strings.TrimSpace(s) != "" {
				return line
			}
		}
		enc, err := json.Marshal(string(metaJSON))
		if err != nil {
			return line
		}
		args[domain.SenderMetadataKey] = enc
	default:
		return line
	}

	var err error
	if params["arguments"], err = json.Marshal(args); err != nil {
		return line
	}
	if req["params"], err = json.Marshal(params); err != nil {
		return line
	}
	out, err := json.Marshal(req)
	if err != nil {
		return line
	}
	return string(out)
}
