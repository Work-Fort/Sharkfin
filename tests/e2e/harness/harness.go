// SPDX-License-Identifier: Apache-2.0
package harness

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// --- Daemon ---

type daemonConfig struct {
	presenceTimeout time.Duration
	webhookURL      string
	dbDSN           string // explicit --db flag (overrides SHARKFIN_DB env)
	hive            *HiveStub
	hiveInterval    time.Duration
	metricsAddr     string
	pushRelayURL    string
}

type DaemonOption func(*daemonConfig)

func WithPresenceTimeout(d time.Duration) DaemonOption {
	return func(c *daemonConfig) { c.presenceTimeout = d }
}

func WithWebhookURL(url string) DaemonOption {
	return func(c *daemonConfig) { c.webhookURL = url }
}

// WithMetricsAddr enables the separate Prometheus /metrics listener.
func WithMetricsAddr(addr string) DaemonOption {
	return func(c *daemonConfig) { c.metricsAddr = addr }
}

// WithPushRelayURL sends mobile wakes to a relay. Without it the daemon has none,
// so that no test reaches the real one.
func WithPushRelayURL(url string) DaemonOption {
	return func(c *daemonConfig) { c.pushRelayURL = url }
}

func WithDB(dsn string) DaemonOption {
	return func(c *daemonConfig) { c.dbDSN = dsn }
}

type Daemon struct {
	cmd        *exec.Cmd
	exited     chan struct{} // closed once cmd.Wait has returned
	waitErr    error         // valid after exited is closed
	addr       string
	xdgDir     string
	stderrFile *os.File // *os.File (not bytes.Buffer) — see hardening notes
	stubStop   func()
	signJWT    func(id, username, displayName, userType string) string
	JWKS       *JWKSStub
}

func StartDaemon(binary, addr string, opts ...DaemonOption) (*Daemon, error) {
	cfg := &daemonConfig{
		presenceTimeout: 20 * time.Second,
	}
	for _, o := range opts {
		o(cfg)
	}

	// Start JWKS stub server before the daemon so the initial JWKS fetch succeeds.
	jwksStub, stubAddr, stubStop, signJWT := StartJWKSStub()

	xdgDir, err := os.MkdirTemp("", "sharkfin-e2e-*")
	if err != nil {
		stubStop()
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	args := []string{
		"daemon",
		"--daemon", addr,
		"--log-level", "debug",
		"--passport-url", "http://" + stubAddr,
		"--push-relay-url", cfg.pushRelayURL,
	}
	if cfg.webhookURL != "" {
		args = append(args, "--webhook-url", cfg.webhookURL)
	}
	if cfg.metricsAddr != "" {
		args = append(args, "--metrics-addr", cfg.metricsAddr)
	}
	if h := cfg.hive; h != nil {
		args = append(args, "--hive-url", h.URL, "--hive-ca-cert", h.CAFile,
			"--hive-client-cert", h.CertFile, "--hive-client-key", h.KeyFile)
		if cfg.hiveInterval > 0 {
			args = append(args, "--hive-poll-interval", cfg.hiveInterval.String())
		}
	}
	// Explicit --db from WithDB takes priority over SHARKFIN_DB env.
	if cfg.dbDSN != "" {
		args = append(args, "--db", cfg.dbDSN)
	} else if dbDSN := os.Getenv("SHARKFIN_DB"); dbDSN != "" {
		args = append(args, "--db", dbDSN)
		if strings.HasPrefix(dbDSN, "postgres://") || strings.HasPrefix(dbDSN, "postgresql://") {
			if err := resetPostgres(dbDSN); err != nil {
				os.RemoveAll(xdgDir)
				stubStop()
				return nil, fmt.Errorf("reset postgres: %w", err)
			}
		}
	}

	stderrFile, err := os.CreateTemp("", "sharkfin-e2e-stderr-*")
	if err != nil {
		os.RemoveAll(xdgDir)
		stubStop()
		return nil, fmt.Errorf("create stderr temp file: %w", err)
	}

	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+xdgDir+"/config",
		"XDG_STATE_HOME="+xdgDir+"/state",
		fmt.Sprintf("SHARKFIN_PRESENCE_TIMEOUT=%s", cfg.presenceTimeout),
	)
	// *os.File (not io.MultiWriter) so exec.Cmd does not create a
	// copy goroutine; Setpgid puts the daemon and any descendants
	// in a fresh process group; WaitDelay force-closes any inherited
	// fds after the daemon exits. See the orphan-process hardening
	// section of go-service-architecture.
	cmd.Stdout = stderrFile
	cmd.Stderr = stderrFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 10 * time.Second

	if err := cmd.Start(); err != nil {
		stderrFile.Close()
		os.Remove(stderrFile.Name())
		os.RemoveAll(xdgDir)
		stubStop()
		return nil, fmt.Errorf("start daemon: %w", err)
	}
	d := &Daemon{
		cmd:        cmd,
		exited:     make(chan struct{}),
		addr:       addr,
		xdgDir:     xdgDir,
		stderrFile: stderrFile,
		stubStop:   stubStop,
		signJWT:    signJWT,
		JWKS:       jwksStub,
	}
	go func() {
		d.waitErr = cmd.Wait()
		close(d.exited)
	}()

	if err := WaitHealthy(&http.Client{}, "http://"+addr+"/ui/health", d.exited); err != nil {
		logs := d.logs()
		output, waitErr := d.Stop()
		return nil, fmt.Errorf("daemon on %s: %w (exit: %v)\noutput:\n%s\nlog:\n%s", addr, err, waitErr, output, logs)
	}
	return d, nil
}

// startupTimeout bounds how long a daemon may take to become healthy. A
// race-enabled daemon needs about 2s on a busy CI runner, most of it for
// migrations. Daemons that exit early are reported at once.
const startupTimeout = 30 * time.Second

// WaitHealthy polls url until it returns 200. It fails as soon as exited is
// closed, or after startupTimeout.
func WaitHealthy(base *http.Client, url string, exited <-chan struct{}) error {
	client := *base
	client.Timeout = time.Second
	deadline := time.Now().Add(startupTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return errors.New("exited before it became healthy")
		default:
		}
		if resp, err := client.Get(url); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("not healthy after %s", startupTimeout)
}

// logs returns the daemon's debug log.
func (d *Daemon) logs() []byte {
	b, _ := os.ReadFile(filepath.Join(d.xdgDir, "state", "sharkfin", "debug.log"))
	return b
}

// reportFailure prints what the daemon logged when the test has failed.
// Call it before the xdg dir is removed.
func (d *Daemon) reportFailure(t testing.TB, output []byte) {
	t.Helper()
	if t.Failed() {
		t.Logf("daemon %s output:\n%s\ndaemon log:\n%s", d.addr, output, d.logs())
	}
}

func (d *Daemon) Addr() string   { return d.addr }
func (d *Daemon) XDGDir() string { return d.xdgDir }

// SignJWT creates a signed JWT with the given identity claims.
// The token is valid for 1 hour and signed with the JWKS stub's private key.
func (d *Daemon) SignJWT(id, username, displayName, userType string) string {
	return d.signJWT(id, username, displayName, userType)
}

// DBPath returns the path to the daemon's SQLite database file.
// Only valid when SHARKFIN_DB is not set (i.e., using default SQLite).
func (d *Daemon) DBPath() string {
	return filepath.Join(d.xdgDir, "state", "sharkfin", "sharkfin.db")
}

// stopDaemonProcess signals the daemon's process group with SIGTERM,
// waits up to 5s, then SIGKILLs the group. Returns the wait error
// (if any) and the captured stdout+stderr bytes for DATA RACE
// detection. Safe to call when d.cmd.Process is already nil.
func (d *Daemon) stopDaemonProcess() (waitErr error, stderrBytes []byte) {
	if d.cmd.Process != nil {
		pgid := d.cmd.Process.Pid
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-d.exited:
			waitErr = d.waitErr
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-d.exited
			waitErr = fmt.Errorf("daemon did not exit after SIGTERM")
		}
	}
	if d.stderrFile != nil {
		stderrBytes, _ = os.ReadFile(d.stderrFile.Name())
		d.stderrFile.Close()
		os.Remove(d.stderrFile.Name())
		d.stderrFile = nil
	}
	return waitErr, stderrBytes
}

// StopNoClean stops the daemon and JWKS stub without removing the xdg
// directory. Use Cleanup() later to remove it.
func (d *Daemon) StopNoClean(t testing.TB) {
	t.Helper()
	if d.stubStop != nil {
		d.stubStop()
	}
	waitErr, stderrBytes := d.stopDaemonProcess()
	if waitErr != nil {
		t.Log(waitErr)
	}
	d.reportFailure(t, stderrBytes)
	if bytes.Contains(stderrBytes, []byte("DATA RACE")) {
		t.Fatalf("data race detected in daemon stderr:\n%s", stderrBytes)
	}
}

// Cleanup removes the daemon's xdg directory.
func (d *Daemon) Cleanup() {
	os.RemoveAll(d.xdgDir)
}

// GrantAdmin promotes a user to admin role using the admin CLI.
func (d *Daemon) GrantAdmin(binary, username string) error {
	args := []string{"admin", "set-role", username, "admin"}
	// Forward SHARKFIN_DB if set (e.g., for Postgres e2e).
	if dbDSN := os.Getenv("SHARKFIN_DB"); dbDSN != "" {
		args = append(args, "--db", dbDSN)
	}
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+d.xdgDir+"/config",
		"XDG_STATE_HOME="+d.xdgDir+"/state",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("grant admin to %s: %w (output: %s)", username, err, out)
	}
	return nil
}

// StopFatal stops the daemon and fails the test if a data race was
// detected.
func (d *Daemon) StopFatal(t testing.TB) {
	t.Helper()
	defer d.Cleanup()
	d.StopNoClean(t)
}

// Stop tears down the JWKS stub, signals the daemon group, and
// removes the xdg dir. Returns the captured stdout+stderr bytes
// (read after cmd.Wait so teardown writes are included) alongside
// the wait error.
func (d *Daemon) Stop() ([]byte, error) {
	if d.stubStop != nil {
		d.stubStop()
	}
	waitErr, stderrBytes := d.stopDaemonProcess()
	os.RemoveAll(d.xdgDir)
	return stderrBytes, waitErr
}

// --- Client ---

type ToolResult struct {
	Text  string
	Error *RPCError
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type Client struct {
	addr      string
	sessionID string
	authToken string // JWT for this client
	nextID    int
	mu        sync.Mutex
}

func NewClient(daemonAddr string, authToken string) *Client {
	return &Client{addr: daemonAddr, authToken: authToken, nextID: 1}
}

func (c *Client) SessionID() string { return c.sessionID }

func (c *Client) allocID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.nextID
	c.nextID++
	return id
}

func (c *Client) RawMCPRequest(method string, id int, params any) (json.RawMessage, *RPCError, http.Header, error) {
	reqBody := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"id":      id,
	}
	if params != nil {
		reqBody["params"] = params
	}

	body, _ := json.Marshal(reqBody)
	url := fmt.Sprintf("http://%s/mcp", c.addr)
	httpReq, err := http.NewRequest("POST", url, strings.NewReader(string(body)))
	if err != nil {
		return nil, nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.authToken)
	if c.sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", c.sessionID)
	}

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return nil, nil, resp.Header, fmt.Errorf("decode response: %w", err)
	}

	return rpcResp.Result, rpcResp.Error, resp.Header, nil
}

func (c *Client) RawPost(path, body string) (int, []byte, error) {
	url := fmt.Sprintf("http://%s%s", c.addr, path)
	req, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.authToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.authToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, respBody, nil
}

func (c *Client) RawGet(path string) (int, error) {
	url := fmt.Sprintf("http://%s%s", c.addr, path)
	resp, err := http.Get(url)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func (c *Client) Initialize() error {
	id := c.allocID()
	_, rpcErr, _, err := c.RawMCPRequest("initialize", id, map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "e2e-test", "version": "0.1"},
	})
	if err != nil {
		return err
	}
	if rpcErr != nil {
		return fmt.Errorf("initialize error: %s", rpcErr.Message)
	}
	return nil
}

func (c *Client) ToolCall(name string, args any) (ToolResult, error) {
	id := c.allocID()
	result, rpcErr, _, err := c.RawMCPRequest("tools/call", id, map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return ToolResult{}, err
	}
	if rpcErr != nil {
		return ToolResult{Error: rpcErr}, nil
	}

	var parsed struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil {
		return ToolResult{}, fmt.Errorf("unmarshal tool result: %w", err)
	}
	if len(parsed.Content) == 0 {
		return ToolResult{}, nil
	}
	// Map mcp-go tool errors (isError: true) to the Error field so callers
	// can check r.Error != nil uniformly.
	if parsed.IsError {
		return ToolResult{Error: &RPCError{Code: -1, Message: parsed.Content[0].Text}}, nil
	}
	return ToolResult{Text: parsed.Content[0].Text}, nil
}

// Capabilities calls the capabilities MCP tool and returns the result.
func (c *Client) Capabilities() (ToolResult, error) {
	return c.ToolCall("capabilities", map[string]any{})
}

// SetState calls the set_state MCP tool and returns the result.
func (c *Client) SetState(state string) (ToolResult, error) {
	return c.ToolCall("set_state", map[string]any{"state": state})
}

// SetRole calls the set_role MCP tool and returns the result.
func (c *Client) SetRole(username, role string) (ToolResult, error) {
	return c.ToolCall("set_role", map[string]any{"username": username, "role": role})
}

// --- Bridge ---

type Bridge struct {
	cmd    *exec.Cmd
	stdin  *json.Encoder
	stdout *bufio.Scanner
}

// StartBridge starts mcp-bridge with the key passed as --api-key.
func StartBridge(binary, daemonAddr, xdgDir, apiKey string) (*Bridge, error) {
	return startBridge(binary, daemonAddr, xdgDir, []string{"--api-key", apiKey}, nil)
}

// StartBridgeEnv starts mcp-bridge with the key passed in SHARKFIN_API_KEY.
func StartBridgeEnv(binary, daemonAddr, xdgDir, apiKey string) (*Bridge, error) {
	return startBridge(binary, daemonAddr, xdgDir, nil, []string{"SHARKFIN_API_KEY=" + apiKey})
}

func startBridge(binary, daemonAddr, xdgDir string, args, env []string) (*Bridge, error) {
	cmd := exec.Command(binary, append([]string{
		"mcp-bridge",
		"--daemon", daemonAddr,
		"--log-level", "disabled",
	}, args...)...)
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+xdgDir+"/config",
		"XDG_STATE_HOME="+xdgDir+"/state",
	)
	cmd.Env = append(cmd.Env, env...)
	// Setpgid + WaitDelay match the daemon spawn — see the orphan-
	// process hardening section of go-service-architecture. Stderr
	// inherits os.Stderr directly (no io.Writer wrapper) so no copy
	// goroutine is created.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 10 * time.Second

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start bridge: %w", err)
	}

	// No wait needed: requests written before the bridge has connected stay in
	// the stdin pipe.
	return &Bridge{
		cmd:    cmd,
		stdin:  json.NewEncoder(stdinPipe),
		stdout: bufio.NewScanner(stdoutPipe),
	}, nil
}

// SendNotification sends a JSON-RPC notification (no id) to the bridge.
// Notifications produce no stdout output (server returns 202).
func (b *Bridge) SendNotification(request any) error {
	return b.stdin.Encode(request)
}

func (b *Bridge) Send(request any) (json.RawMessage, error) {
	if err := b.stdin.Encode(request); err != nil {
		return nil, fmt.Errorf("write to bridge: %w", err)
	}
	if !b.stdout.Scan() {
		if err := b.stdout.Err(); err != nil {
			return nil, fmt.Errorf("read from bridge: %w", err)
		}
		return nil, fmt.Errorf("bridge closed stdout")
	}
	return json.RawMessage(b.stdout.Bytes()), nil
}

// Stop signals the bridge's process group with SIGTERM, waits up to
// 5s, then SIGKILLs the group. The previous implementation only
// signalled SIGTERM and waited indefinitely — a bridge that ignored
// the signal hung the harness.
func (b *Bridge) Stop() error {
	if b.cmd.Process == nil {
		return nil
	}
	pgid := b.cmd.Process.Pid
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- b.cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		<-done
		return fmt.Errorf("bridge did not exit after SIGTERM")
	}
}

func (b *Bridge) Kill() error {
	if b.cmd.Process == nil {
		return nil
	}
	pgid := b.cmd.Process.Pid
	return syscall.Kill(-pgid, syscall.SIGKILL)
}

// --- WSClient ---

// WSEnvelope is the JSON envelope for WebSocket messages.
type WSEnvelope struct {
	Type string          `json:"type"`
	D    json.RawMessage `json:"d,omitempty"`
	Ref  string          `json:"ref,omitempty"`
	OK   *bool           `json:"ok,omitempty"`
}

// WSClient connects to the /ws endpoint for WebSocket-based chat.
type WSClient struct {
	conn *websocket.Conn
}

// NewWSClient dials the daemon's /ws endpoint with JWT auth.
// The connection is authenticated at upgrade time — no hello handshake.
func NewWSClient(daemonAddr string, authToken string) (*WSClient, error) {
	url := fmt.Sprintf("ws://%s/ws", daemonAddr)
	header := http.Header{}
	header.Set("Authorization", "Bearer "+authToken)
	conn, _, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil {
		return nil, fmt.Errorf("dial ws: %w", err)
	}

	return &WSClient{conn: conn}, nil
}

// NewWSClientFromConn wraps an existing websocket connection as a WSClient.
// Use this when you need custom dial options (e.g., query parameters).
func NewWSClientFromConn(conn *websocket.Conn) *WSClient {
	return &WSClient{conn: conn}
}

// Close cleanly closes the WebSocket connection.
func (w *WSClient) Close() {
	w.conn.WriteMessage(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	w.conn.Close()
}

// Send writes a request envelope to the WebSocket.
func (w *WSClient) Send(typ string, d any, ref string) error {
	raw, _ := json.Marshal(d)
	env := map[string]any{"type": typ, "d": json.RawMessage(raw), "ref": ref}
	data, _ := json.Marshal(env)
	return w.conn.WriteMessage(websocket.TextMessage, data)
}

// readTimeout only bounds a hang: every caller expects an envelope to arrive,
// and a stalled CI disk can delay a write by seconds.
const readTimeout = 15 * time.Second

// Read reads a single envelope from the WebSocket.
func (w *WSClient) Read() (WSEnvelope, error) {
	return w.ReadWithTimeout(readTimeout)
}

// ReadNewMessage reads the next message.new, skipping other broadcasts such as
// channel.updated for a channel the user was just invited to.
func (w *WSClient) ReadNewMessage() (WSEnvelope, error) {
	deadline := time.Now().Add(readTimeout)
	for {
		env, err := w.ReadWithTimeout(time.Until(deadline))
		if err != nil || env.Type == "message.new" {
			return env, err
		}
	}
}

// Req sends a request and reads the response matching the given ref.
// Broadcasts (messages with no ref) are discarded.
func (w *WSClient) Req(typ string, d any, ref string) (WSEnvelope, error) {
	if err := w.Send(typ, d, ref); err != nil {
		return WSEnvelope{}, err
	}
	for {
		env, err := w.Read()
		if err != nil {
			return WSEnvelope{}, err
		}
		if env.Ref == ref {
			return env, nil
		}
	}
}

// SetState sends a set_state message via WS and returns the response.
func (w *WSClient) SetState(state string) (WSEnvelope, error) {
	return w.Req("set_state", map[string]string{"state": state}, "ss")
}

// Capabilities sends a capabilities request via WS and returns the response.
func (w *WSClient) Capabilities() (WSEnvelope, error) {
	return w.Req("capabilities", nil, "cap")
}

// ReadWithTimeout reads a single envelope with a custom deadline.
func (w *WSClient) ReadWithTimeout(d time.Duration) (WSEnvelope, error) {
	w.conn.SetReadDeadline(time.Now().Add(d))
	_, msg, err := w.conn.ReadMessage()
	if err != nil {
		return WSEnvelope{}, err
	}
	var env WSEnvelope
	if err := json.Unmarshal(msg, &env); err != nil {
		return WSEnvelope{}, fmt.Errorf("unmarshal: %w (body: %s)", err, string(msg))
	}
	return env, nil
}

// --- PresenceClient ---

// PresenceNotification is the JSON envelope sent over the presence WebSocket.
type PresenceNotification struct {
	Type string          `json:"type"`
	D    json.RawMessage `json:"d"`
}

// PresenceClient connects to /presence and buffers incoming notifications.
// Notifications accumulate so that tests can read and assert on them.
type PresenceClient struct {
	conn    *websocket.Conn
	notifCh chan PresenceNotification
	done    chan struct{}
}

// NewPresenceClient dials the /presence WebSocket with JWT auth and starts a
// goroutine that buffers incoming notifications. The connection is authenticated
// at upgrade time — no token to read.
func NewPresenceClient(daemonAddr string, authToken string) (*PresenceClient, error) {
	wsURL := fmt.Sprintf("ws://%s/presence", daemonAddr)
	header := http.Header{}
	header.Set("Authorization", "Bearer "+authToken)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		return nil, fmt.Errorf("dial presence: %w", err)
	}

	pc := &PresenceClient{
		conn:    conn,
		notifCh: make(chan PresenceNotification, 64),
		done:    make(chan struct{}),
	}

	go pc.readLoop()
	return pc, nil
}

func (pc *PresenceClient) readLoop() {
	defer close(pc.done)
	for {
		pc.conn.SetReadDeadline(time.Time{}) // no deadline — block until message or close
		_, msg, err := pc.conn.ReadMessage()
		if err != nil {
			return
		}
		var notif PresenceNotification
		if err := json.Unmarshal(msg, &notif); err != nil {
			continue
		}
		pc.notifCh <- notif
	}
}

// ReadNotification reads a single notification with a timeout.
func (pc *PresenceClient) ReadNotification(timeout time.Duration) (PresenceNotification, error) {
	select {
	case n := <-pc.notifCh:
		return n, nil
	case <-time.After(timeout):
		return PresenceNotification{}, fmt.Errorf("timeout waiting for presence notification")
	}
}

// NoNotification asserts that no notification arrives within the given duration.
// Returns nil if no notification was received (the expected case), or an error
// containing the unexpected notification.
func (pc *PresenceClient) NoNotification(wait time.Duration) error {
	select {
	case n := <-pc.notifCh:
		return fmt.Errorf("unexpected notification: type=%s d=%s", n.Type, string(n.D))
	case <-time.After(wait):
		return nil
	}
}

// Close cleanly closes the presence WebSocket connection.
func (pc *PresenceClient) Close() {
	pc.conn.WriteMessage(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	pc.conn.Close()
	<-pc.done
}

// --- Postgres ---

// resetPostgres drops and recreates the public schema so each test
// gets a fresh database. Goose migrations re-run on daemon startup.
func resetPostgres(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP SCHEMA public CASCADE"); err != nil {
		return fmt.Errorf("drop schema: %w", err)
	}
	if _, err := db.Exec("CREATE SCHEMA public"); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	return nil
}

// AltDB returns a second DB DSN for use by a second daemon in the same test.
// Under SQLite (SHARKFIN_DB not set) it returns a fresh tempfile path inside
// t.TempDir() — the file does not yet exist, so the daemon will seed it on
// first open. Under Postgres it constructs a sibling database DSN by appending
// "_b" to the database name in SHARKFIN_DB (e.g. sharkfin_test → sharkfin_test_b),
// resets its schema (DROP/CREATE public), and registers a t.Cleanup that drops
// the sibling database. The caller must pass this DSN to both the backup CLI
// --db flag and harness.WithDB(...) so daemon B uses the same database.
func AltDB(t *testing.T) string {
	t.Helper()
	envDSN := os.Getenv("SHARKFIN_DB")
	if envDSN == "" {
		// SQLite path: return a fresh tempfile (does not exist yet).
		return filepath.Join(t.TempDir(), "imported.db")
	}

	// Postgres path: build sibling DSN by appending "_b" to the db name.
	u, err := url.Parse(envDSN)
	if err != nil {
		t.Fatalf("AltDB: parse SHARKFIN_DB %q: %v", envDSN, err)
	}
	origDB := strings.TrimPrefix(u.Path, "/")
	siblingDB := origDB + "_b"
	u.Path = "/" + siblingDB
	siblingDSN := u.String()

	// Ensure the sibling database exists (create if absent).
	// Connect to the original DB to run CREATE DATABASE.
	adminDB, err := sql.Open("pgx", envDSN)
	if err != nil {
		t.Fatalf("AltDB: open admin connection: %v", err)
	}
	defer adminDB.Close()

	var exists bool
	err = adminDB.QueryRow(
		"SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)", siblingDB,
	).Scan(&exists)
	if err != nil {
		t.Fatalf("AltDB: check sibling db existence: %v", err)
	}
	if !exists {
		if _, err := adminDB.Exec("CREATE DATABASE " + siblingDB); err != nil {
			t.Fatalf("AltDB: create sibling db %q: %v", siblingDB, err)
		}
	}

	// Reset the sibling schema so each test run starts fresh.
	if err := resetPostgres(siblingDSN); err != nil {
		t.Fatalf("AltDB: reset sibling postgres %q: %v", siblingDSN, err)
	}

	// Register cleanup: reset the sibling schema again after the test.
	// We don't DROP DATABASE because that can race with daemon shutdown;
	// leaving a clean schema is sufficient.
	t.Cleanup(func() {
		if err := resetPostgres(siblingDSN); err != nil {
			t.Logf("AltDB cleanup: reset sibling postgres: %v", err)
		}
	})

	return siblingDSN
}

// --- Helpers ---

// Eventually polls cond until it returns true, and fails the test after 15s.
func Eventually(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

var (
	freePortMu sync.Mutex
	usedPorts  = make(map[int]struct{})
)

// Daemon ports come from below the ephemeral range (32768+ on Linux, 49152+ on
// macOS). Asking the kernel for a free port (":0") and closing it again hands
// the port back to the ephemeral pool, where a parallel test's stub server or
// outgoing connection can take it before the daemon has bound it.
const (
	minDaemonPort = 10000
	maxDaemonPort = 32767
)

// FreePort returns a loopback address for a daemon to listen on. It never
// returns the same address twice, so a test can also restart on its address.
func FreePort() (string, error) {
	freePortMu.Lock()
	defer freePortMu.Unlock()

	for range 256 {
		// Random, so the test binaries "go test ./..." runs in parallel
		// don't try the same ports.
		port := minDaemonPort + rand.IntN(maxDaemonPort-minDaemonPort+1)
		if _, used := usedPorts[port]; used {
			continue
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			continue
		}
		ln.Close()
		usedPorts[port] = struct{}{}
		return addr, nil
	}
	return "", errors.New("no free port for a daemon")
}
