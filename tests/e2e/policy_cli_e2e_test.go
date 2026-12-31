// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestE2E_PolicyCLI edits a running daemon's policy as an admin.
func TestE2E_PolicyCLI(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()
	db := harness.AltDB(t)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"keys":[]}`))
	}))
	t.Cleanup(jwks.Close)
	flowKey := "sfk_" + strings.Repeat("ef", 32)
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o400); err != nil {
			t.Fatal(err)
		}
		return path
	}
	d := startLocalDaemon(t, dir, db, "--seed-file", write("seed.json", string(localSeed(t, "http://127.0.0.1:1", jwks.URL, flowKey))))
	d.waitHealthy(t)
	key := write("flow.key", flowKey)
	run := func(wantOK bool, want string, args ...string) {
		t.Helper()
		out, err := exec.Command(sharkfinBin, append(args, "--daemon", d.addr, "--credentials-file", key)...).CombinedOutput()
		if (err == nil) != wantOK || !strings.Contains(string(out), want) {
			t.Fatalf("sharkfin %s: err=%v, want ok=%t and %q in:\n%s", strings.Join(args, " "), err, wantOK, want, out)
		}
	}
	run(true, `"channels"`, "policy", "show")
	run(true, "Saved revision 2", "policy", "group", "add-member", "devs", "bob")
	run(true, "Saved revision 3", "policy", "rule", "add", "--principal", "group:devs", "--capability", "sharkfin:channel:read", "--scope", "channel=general")
	run(true, "channels/general/read", "policy", "rule", "list")
	run(true, "Saved revision 4", "policy", "rule", "add", "--principal", "group:agent-operations", "--capability", "sharkfin:channel:write", "--scope", "channel=trellis-*")
	run(true, "channels/trellis-*/write", "policy", "rule", "list")
	run(false, "only super_admin", "policy", "rule", "add", "--id", "x", "--principal", "bob", "--capability", "sharkfin:policy:admin")
	run(false, "only super_admin can modify groups.super_admin", "policy", "group", "add-member", "super_admin", "bob")
	run(true, "Saved revision 5", "policy", "group", "add-member", "admin", "bob")
	run(true, "Saved revision 6", "policy", "rollback", "4")
	run(true, "Compared 2 identities under revision 6", "policy", "activation", "preview")
	run(false, "", "policy", "activation", "activate", "--base-revision", "6", "--report-sha256", "x")

	code, raw := d.request(t, flowKey, http.MethodGet, "/ui/health", "")
	if code != http.StatusOK || !strings.Contains(string(raw), `"workfort.policy.v1":"/api/v1/policy/shared"`) {
		t.Fatalf("health: %d %s", code, raw)
	}
}
