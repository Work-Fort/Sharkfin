// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/lestrrat-go/jwx/v2/jwt"
)

type localDaemon struct {
	base string
	addr string
	cmd  *exec.Cmd
	log  *bytes.Buffer
	done chan error
}

func startLocalDaemon(t *testing.T, dir, db string, args ...string) *localDaemon {
	t.Helper()
	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d := &localDaemon{addr: addr, base: "http://" + addr, log: &bytes.Buffer{}, done: make(chan error, 1)}
	d.cmd = exec.Command(sharkfinBin, append([]string{"daemon", "--daemon", addr, "--db", db, "--local-mode"}, args...)...)
	d.cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "cfg"),
		"XDG_STATE_HOME="+filepath.Join(dir, "state"),
	)
	d.cmd.Stdout, d.cmd.Stderr = d.log, d.log
	d.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	d.cmd.WaitDelay = 5 * time.Second
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { d.done <- d.cmd.Wait() }()
	t.Cleanup(d.stop)
	return d
}

func (d *localDaemon) stop() {
	_ = syscall.Kill(-d.cmd.Process.Pid, syscall.SIGKILL)
	select {
	case err := <-d.done:
		d.done <- err
	case <-time.After(10 * time.Second):
	}
}

func (d *localDaemon) waitHealthy(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-d.done:
			t.Fatalf("daemon exited: %v\n%s", err, d.log)
		default:
		}
		if resp, err := http.Get(d.base + "/ui/health"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("daemon did not become healthy")
}

// requireStartupFailure waits for the daemon to exit non-zero.
func (d *localDaemon) requireStartupFailure(t *testing.T, want string) {
	t.Helper()
	select {
	case err := <-d.done:
		d.done <- err
		if err == nil || !strings.Contains(d.log.String(), want) {
			t.Fatalf("exit = %v, want failure mentioning %q\n%s", err, want, d.log)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("daemon kept running, want failure mentioning %q", want)
	}
}

func (d *localDaemon) request(t *testing.T, token, method, path, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, d.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// localSeed is a seed with the human "localuser" and the admin service "flow".
func localSeed(t *testing.T, issuer, jwksURL, flowKey string) []byte {
	t.Helper()
	seed, err := json.Marshal(map[string]any{
		"schema":  "workfort.local-seed/v1",
		"service": "sharkfin",
		"oidc":    map[string]any{"issuer": issuer, "jwks_url": jwksURL, "audience": "workfort-local", "client_id": "x"},
		"human":   map[string]any{"sub": "human-sub", "username": "localuser", "display_name": "Local User", "role": "super_admin"},
		"identities": []map[string]any{
			{"username": "flow", "type": "service", "display_name": "Flow", "role": "admin", "keys": []string{flowKey}},
		},
		"worker_policy": map[string]any{"principal_prefix": "local-worker-", "role": "local-worker"},
		"peers":         map[string]any{},
		"config":        map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return seed
}

func TestE2E_LocalMode(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()
	db := harness.AltDB(t)

	rawKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := jwk.FromRaw(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = priv.Set(jwk.KeyIDKey, "local")
	_ = priv.Set(jwk.AlgorithmKey, jwa.RS256)
	pub, err := jwk.PublicKeyOf(priv)
	if err != nil {
		t.Fatal(err)
	}
	set := jwk.NewSet()
	_ = set.AddKey(pub)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(set)
	}))
	t.Cleanup(jwks.Close)

	// Nothing listens on the issuer: the daemon must never try discovery.
	const issuer = "http://127.0.0.1:1"
	tok, err := jwt.NewBuilder().Subject("human-sub").Issuer(issuer).Audience([]string{"workfort-local"}).
		Expiration(time.Now().Add(time.Hour)).Claim("preferred_username", "localuser").Build()
	if err != nil {
		t.Fatal(err)
	}
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256, priv))
	if err != nil {
		t.Fatal(err)
	}
	human := string(signed)

	flowKey := "sfk_" + strings.Repeat("ab", 32)
	seed := localSeed(t, issuer, jwks.URL, flowKey)
	seedPath := filepath.Join(dir, "seed.json")

	// Never start without a policy, and never import an exposed seed.
	startLocalDaemon(t, dir, db, "--seed-file", seedPath).requireStartupFailure(t, "no seed")
	if err := os.WriteFile(seedPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0o440, 0o404} {
		if err := os.Chmod(seedPath, mode); err != nil {
			t.Fatal(err)
		}
		startLocalDaemon(t, dir, db, "--seed-file", seedPath).requireStartupFailure(t, "readable by group or others")
	}
	if err := os.Chmod(seedPath, 0o400); err != nil {
		t.Fatal(err)
	}

	d := startLocalDaemon(t, dir, db, "--seed-file", seedPath)
	d.waitHealthy(t)

	code, raw := d.request(t, human, http.MethodGet, "/api/v1/auth/session", "")
	if code != http.StatusOK || !strings.Contains(string(raw), `"role":"super_admin"`) {
		t.Fatalf("human session: %d %s", code, raw)
	}

	// The seeded human lands in #general on first load: no join step.
	code, raw = d.request(t, human, http.MethodGet, "/api/v1/channels", "")
	if code != http.StatusOK {
		t.Fatalf("human channels: %d %s", code, raw)
	}
	var chans []struct {
		Name   string `json:"name"`
		Member bool   `json:"member"`
	}
	if err := json.Unmarshal(raw, &chans); err != nil {
		t.Fatal(err)
	}
	inGeneral := false
	for _, ch := range chans {
		inGeneral = inGeneral || (ch.Name == "general" && ch.Member)
	}
	if !inGeneral {
		t.Fatalf("seeded human is not a member of #general: %s", raw)
	}

	const worker = "local-worker-wi-1"
	code, raw = d.request(t, flowKey, http.MethodPost, "/api/v1/api-keys",
		`{"name":"`+worker+`","principal":"`+worker+`","scopes":["agent-build"]}`)
	if code != http.StatusCreated {
		t.Fatalf("mint worker key: %d %s", code, raw)
	}
	var minted struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &minted); err != nil {
		t.Fatal(err)
	}

	code, raw = d.request(t, minted.Key, http.MethodPost, "/api/v1/channels/general/messages", `{"body":"worker online"}`)
	if code != http.StatusCreated {
		t.Fatalf("worker post: %d %s", code, raw)
	}
	code, raw = d.request(t, minted.Key, http.MethodGet, "/api/v1/admin/policy", "")
	if code != http.StatusForbidden {
		t.Fatalf("worker must not read policy: %d %s", code, raw)
	}

	for _, step := range []struct {
		name, token, channel string
		want                 int
	}{
		{"flow creates a channel", flowKey, "new-project", http.StatusCreated},
		{"flow creates it again", flowKey, "new-project", http.StatusConflict},
		{"worker creates a channel", minted.Key, "worker-project", http.StatusForbidden},
	} {
		code, raw = d.request(t, step.token, http.MethodPost, "/api/v1/channels", `{"name":"`+step.channel+`","public":true}`)
		if code != step.want {
			t.Fatalf("%s: %d %s, want %d", step.name, code, raw, step.want)
		}
	}

	ws, err := harness.NewWSClient(d.addr, minted.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	env, err := ws.Req("dm_open", map[string]any{"username": "localuser"}, "open")
	if err != nil || env.OK == nil || !*env.OK {
		t.Fatalf("worker dm_open: %v %+v", err, env)
	}
	var dm struct {
		Channel string `json:"channel"`
	}
	if err := json.Unmarshal(env.D, &dm); err != nil {
		t.Fatal(err)
	}
	code, raw = d.request(t, minted.Key, http.MethodPost, "/api/v1/channels/"+dm.Channel+"/messages", `{"body":"dm"}`)
	if code != http.StatusCreated {
		t.Fatalf("worker dm send: %d %s", code, raw)
	}
	code, raw = d.request(t, flowKey, http.MethodGet, "/api/v1/channels/"+dm.Channel+"/messages", "")
	if code != http.StatusForbidden {
		t.Fatalf("non-member read of a DM: %d %s", code, raw)
	}

	code, raw = d.request(t, flowKey, http.MethodDelete, "/api/v1/api-keys/"+minted.ID, "")
	if code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", code, raw)
	}
	if code, _ = d.request(t, minted.Key, http.MethodGet, "/api/v1/auth/session", ""); code != http.StatusUnauthorized {
		t.Fatalf("revoked key status = %d", code)
	}

	// Flow retries a work item with a new key for the same worker.
	code, raw = d.request(t, flowKey, http.MethodPost, "/api/v1/api-keys",
		`{"name":"`+worker+`","principal":"`+worker+`","scopes":["agent-build"]}`)
	if code != http.StatusCreated {
		t.Fatalf("mint second worker key: %d %s", code, raw)
	}

	// Restart after the seed volume is gone.
	d.stop()
	if err := os.Remove(seedPath); err != nil {
		t.Fatal(err)
	}
	d = startLocalDaemon(t, dir, db, "--seed-file", seedPath)
	d.waitHealthy(t)
	for name, token := range map[string]string{"flow": flowKey, "human": human} {
		if code, raw := d.request(t, token, http.MethodGet, "/api/v1/auth/session", ""); code != http.StatusOK {
			t.Fatalf("%s after restart: %d %s", name, code, raw)
		}
	}
}
