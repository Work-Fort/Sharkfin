// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runRootEnv makes the test binary act as the sharkfin CLI. Paths, viper and
// the root command are process-wide, so each case needs its own process.
const runRootEnv = "TEST_RUN_SHARKFIN_ROOT"

func TestMain(m *testing.M) {
	if os.Getenv(runRootEnv) == "1" {
		Execute()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestDBSelection runs each command that opens the database through the root
// command and checks which database file it opens: --db, then SHARKFIN_DB,
// then the config file, then the default.
func TestDBSelection(t *testing.T) {
	commands := []struct {
		name    string
		args    []string
		wantErr string // the expected failure after the database was opened
	}{
		{name: "admin", args: []string{"admin", "list-roles"}},
		// The daemon opens its database before it checks this value, so the
		// bad value stops it without starting a server.
		{name: "daemon", args: []string{"daemon", "--session-ttl", "bad"}, wantErr: "invalid session-ttl"},
		{name: "backup", args: []string{"backup", "export", "--passphrase", "test", "--local", "out.age"}},
	}
	sources := []struct {
		name              string
		flag, env, config bool
		want              string
	}{
		{name: "flag only", flag: true, want: "flag.db"},
		{name: "flag over env and config", flag: true, env: true, config: true, want: "flag.db"},
		{name: "env over config", env: true, config: true, want: "env.db"},
		{name: "config over default", config: true, want: "config.db"},
		{name: "default", want: "state/sharkfin/sharkfin.db"},
	}

	for _, c := range commands {
		for _, src := range sources {
			t.Run(c.name+"/"+src.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				configDir := filepath.Join(dir, "config", "sharkfin")
				if err := os.MkdirAll(configDir, 0o755); err != nil {
					t.Fatal(err)
				}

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

				args := append([]string{}, c.args...)
				if src.flag {
					args = append(args, "--db", filepath.Join(dir, "flag.db"))
				}
				if src.env {
					env = append(env, "SHARKFIN_DB="+filepath.Join(dir, "env.db"))
				}
				if src.config {
					body := "db: " + filepath.Join(dir, "config.db") + "\n"
					if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}

				cmd := exec.Command(os.Args[0], args...)
				cmd.Dir = dir
				cmd.Env = env
				out, err := cmd.CombinedOutput()
				if c.wantErr == "" && err != nil {
					t.Fatalf("run %v: %v\n%s", args, err, out)
				}
				if c.wantErr != "" && (err == nil || !strings.Contains(string(out), c.wantErr)) {
					t.Fatalf("run %v: err = %v, want %q\n%s", args, err, c.wantErr, out)
				}

				for _, db := range []string{"flag.db", "env.db", "config.db", "state/sharkfin/sharkfin.db"} {
					_, statErr := os.Stat(filepath.Join(dir, db))
					if opened := statErr == nil; opened != (db == src.want) {
						t.Errorf("%s opened = %v, want %v", db, opened, db == src.want)
					}
				}
			})
		}
	}
}
