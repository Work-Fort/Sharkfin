// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/infra"
)

// runLogged runs the CLI in its own process and returns its stderr and the
// content of its log file ("" and false when there is no file).
func runLogged(t *testing.T, extraEnv []string, args ...string) (stderr, logFile string, hasFile bool, runErr error) {
	t.Helper()
	dir := t.TempDir()
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "SHARKFIN_") && !strings.HasPrefix(kv, "XDG_") {
			env = append(env, kv)
		}
	}
	env = append(env, runRootEnv+"=1",
		"HOME="+dir,
		"XDG_CONFIG_HOME="+filepath.Join(dir, "config"),
		"XDG_STATE_HOME="+filepath.Join(dir, "state"))

	var buf bytes.Buffer
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(env, extraEnv...)
	cmd.Stderr = &buf
	runErr = cmd.Run()

	raw, err := os.ReadFile(filepath.Join(dir, "state", "sharkfin", "debug.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return buf.String(), string(raw), err == nil, runErr
}

// hasWarnLine reports whether out has the JSON warning about the deprecated flag.
func hasWarnLine(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		var entry struct{ Level, Msg string }
		if json.Unmarshal([]byte(line), &entry) == nil &&
			entry.Level == "warn" && entry.Msg == "deprecated flag is set and ignored" {
			return true
		}
	}
	return false
}

// daemonWarnArgs starts the daemon command so that it logs a warning (the
// deprecated flag) and then stops at the bad rate limit, before it serves.
var daemonWarnArgs = []string{
	"daemon", "--passport-url", "http://127.0.0.1:1", "--tts-model-dir", "unused", "--auth-rate-limit", "bad",
}

func TestDaemonLogOutput(t *testing.T) {
	cases := []struct {
		name                 string
		args, env            []string
		wantStderr, wantFile bool
	}{
		{name: "default", wantStderr: true, wantFile: true},
		{name: "both", args: []string{"--log-output", "both"}, wantStderr: true, wantFile: true},
		{name: "stderr", args: []string{"--log-output", "stderr"}, wantStderr: true},
		{name: "file", args: []string{"--log-output", "file"}, wantFile: true},
		{name: "env", env: []string{"SHARKFIN_LOG_OUTPUT=stderr"}, wantStderr: true},
		{name: "flag over env", args: []string{"--log-output", "file"}, env: []string{"SHARKFIN_LOG_OUTPUT=stderr"}, wantFile: true},
		{name: "disabled level", args: []string{"--log-level", "disabled"}},
		{name: "level above warn", args: []string{"--log-level", "error", "--log-output", "stderr"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			args := append(append([]string{}, daemonWarnArgs...), c.args...)
			stderr, logFile, hasFile, err := runLogged(t, c.env, args...)
			if err == nil || !strings.Contains(stderr, "invalid auth-rate-limit") {
				t.Fatalf("run %v: err = %v, want the rate limit error\n%s", args, err, stderr)
			}
			if got := hasWarnLine(stderr); got != c.wantStderr {
				t.Errorf("warning on stderr = %v, want %v\n%s", got, c.wantStderr, stderr)
			}
			if got := hasWarnLine(logFile); got != c.wantFile {
				t.Errorf("warning in log file = %v, want %v\n%s", got, c.wantFile, logFile)
			}
			if hasFile != c.wantFile {
				t.Errorf("log file exists = %v, want %v", hasFile, c.wantFile)
			}
		})
	}
}

func TestDaemonLogOutputInvalid(t *testing.T) {
	stderr, _, _, err := runLogged(t, nil, append(append([]string{}, daemonWarnArgs...), "--log-output", "syslog")...)
	if err == nil || !strings.Contains(stderr, `invalid log-output "syslog"`) {
		t.Fatalf("err = %v, want an invalid log-output error\n%s", err, stderr)
	}
}

// A successful CLI command that logs a warning keeps its stderr empty, also
// when the environment asks for the daemon's log on stderr.
func TestCLILogsOnlyToFile(t *testing.T) {
	for name, extra := range map[string][]string{
		"default":       nil,
		"env stderr":    {"SHARKFIN_LOG_OUTPUT=stderr"},
		"env not valid": {"SHARKFIN_LOG_OUTPUT=syslog"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := filepath.Join(t.TempDir(), "test.db")
			store, err := infra.Open(db)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.UpsertIdentity("old-id", "alice", "Alice", "user", "user"); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}

			stderr, logFile, _, err := runLogged(t, append([]string{"SHARKFIN_DB=" + db}, extra...),
				"admin", "identity", "rebind", "alice", "new-id")
			if err != nil {
				t.Fatalf("rebind: %v\n%s", err, stderr)
			}
			if stderr != "" {
				t.Errorf("stderr = %q, want nothing", stderr)
			}
			if !strings.Contains(logFile, "admin: identity rebound") {
				t.Errorf("log file misses the warning:\n%s", logFile)
			}
		})
	}
}
