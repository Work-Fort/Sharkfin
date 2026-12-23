// SPDX-License-Identifier: Apache-2.0
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

const (
	EnvPrefix         = "SHARKFIN"
	ConfigFileName    = "config"
	ConfigType        = "yaml"
	DefaultDaemonAddr = "127.0.0.1:16000"
)

// Paths holds all XDG-compliant directory paths.
type Paths struct {
	ConfigDir string
	StateDir  string
}

var GlobalPaths *Paths

func init() {
	GlobalPaths = GetPaths()
}

// GetPaths returns XDG-compliant directory paths.
func GetPaths() *Paths {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to get home directory: %v\n", err)
			os.Exit(1)
		}
		configHome = filepath.Join(home, ".config")
	}

	stateHome := os.Getenv("XDG_STATE_HOME")
	if stateHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to get home directory: %v\n", err)
			os.Exit(1)
		}
		stateHome = filepath.Join(home, ".local", "state")
	}

	return &Paths{
		ConfigDir: filepath.Join(configHome, "sharkfin"),
		StateDir:  filepath.Join(stateHome, "sharkfin"),
	}
}

// InitDirs creates all necessary directories.
func InitDirs() error {
	dirs := []string{
		GlobalPaths.ConfigDir,
		GlobalPaths.StateDir,
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}
	return nil
}

// InitViper sets up viper defaults and config file search paths.
func InitViper() {
	viper.SetDefault("daemon", DefaultDaemonAddr)
	viper.SetDefault("identity", "")
	viper.SetDefault("log-level", "debug")
	viper.SetDefault("presence-timeout", "20s")
	viper.SetDefault("webhook-url", "")
	viper.SetDefault("oidc-issuer", "")
	viper.SetDefault("oidc-client-id", "")
	viper.SetDefault("oidc-client-secret", "")
	viper.SetDefault("oidc-client-secret-file", "")
	viper.SetDefault("oidc-audiences", "")
	viper.SetDefault("oidc-redirect-url", "")
	viper.SetDefault("oidc-ca-cert", "")
	viper.SetDefault("oidc-issuers-file", "")
	viper.SetDefault("jwks-cache-file", "")
	viper.SetDefault("session-ttl", "720h")
	viper.SetDefault("policy-file", "")
	viper.SetDefault("metrics-addr", "")
	viper.SetDefault("mtls-addr", "")
	viper.SetDefault("mtls-cert", "")
	viper.SetDefault("mtls-key", "")
	viper.SetDefault("mtls-client-ca", "")
	viper.SetDefault("mtls-san-suffix", "")
	viper.SetDefault("agent.username", "")
	viper.SetDefault("agent.exec", "")
	viper.SetDefault("backup.s3-bucket", "")
	viper.SetDefault("backup.s3-region", "")
	viper.SetDefault("backup.s3-endpoint", "")
	viper.SetDefault("backup.s3-access-key", "")
	viper.SetDefault("backup.s3-secret-key", "")

	viper.SetConfigName(ConfigFileName)
	viper.SetConfigType(ConfigType)
	viper.AddConfigPath(GetPaths().ConfigDir)

	viper.SetEnvPrefix(EnvPrefix)
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()
}

// FindWorkspaceConfigDir walks upward from startDir (defaulting to the current
// working directory) looking for a ".sharkfin" directory. It returns the path
// to the first matching ".sharkfin" directory or "" if none exists.
func FindWorkspaceConfigDir(startDir string) string {
	dir := strings.TrimSpace(startDir)
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return ""
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	dir = abs
	for {
		cand := filepath.Join(dir, ".sharkfin")
		if info, statErr := os.Stat(cand); statErr == nil && info.IsDir() {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// ConfigSearchDirs returns the ordered config/credentials directories to inspect:
// first the nearest ancestor ".sharkfin" directory (if found), followed by the
// user's XDG config directory ($XDG_CONFIG_HOME/sharkfin).
func ConfigSearchDirs(startDir string) []string {
	var dirs []string
	if ws := FindWorkspaceConfigDir(startDir); ws != "" {
		dirs = append(dirs, ws)
	}
	xdg := GetPaths().ConfigDir
	if xdg != "" && (len(dirs) == 0 || dirs[0] != xdg) {
		dirs = append(dirs, xdg)
	}
	return dirs
}

// LoadConfig reads the global config file if present and merges any workspace
// .sharkfin/config.yaml found by walking upward from the working directory.
func LoadConfig() error {
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return fmt.Errorf("failed to read config: %w", err)
		}
	}
	if wsDir := FindWorkspaceConfigDir(""); wsDir != "" {
		wsCfg := filepath.Join(wsDir, "config.yaml")
		if info, err := os.Stat(wsCfg); err == nil && !info.IsDir() {
			used := viper.ConfigFileUsed()
			if used == "" || filepath.Clean(used) != filepath.Clean(wsCfg) {
				wsViper := viper.New()
				wsViper.SetConfigFile(wsCfg)
				if err := wsViper.ReadInConfig(); err != nil {
					return fmt.Errorf("failed to read workspace config %s: %w", wsCfg, err)
				}
				if err := viper.MergeConfigMap(wsViper.AllSettings()); err != nil {
					return fmt.Errorf("failed to merge workspace config %s: %w", wsCfg, err)
				}
			}
		}
	}
	return nil
}

// DatabaseDSN returns the database a command should open: its own --db flag,
// then SHARKFIN_DB, then "db" in the config file, then the default SQLite file.
//
// Do not bind --db to viper. Several commands have the flag, and viper keeps
// one binding per key, so the command bound last would hide the others' flags.
func DatabaseDSN(flags *pflag.FlagSet) string {
	dsn := viper.GetString("db")
	if f := flags.Lookup("db"); f != nil && f.Changed {
		dsn = f.Value.String()
	}
	if dsn == "" {
		dsn = filepath.Join(GlobalPaths.StateDir, "sharkfin.db")
	}
	return dsn
}

// AddIssuersFileFlag adds --oidc-issuers-file to a command that checks policies.
func AddIssuersFileFlag(flags *pflag.FlagSet) {
	flags.String("oidc-issuers-file", "", "The daemon's file of additional OIDC issuers, for the prefixes of outside users")
}

// IssuersFile returns the additional OIDC issuers file, looked up like
// DatabaseDSN (and not bound to viper for the same reason), or "".
func IssuersFile(flags *pflag.FlagSet) string {
	if f := flags.Lookup("oidc-issuers-file"); f != nil && f.Changed {
		return f.Value.String()
	}
	return viper.GetString("oidc-issuers-file")
}

// BindFlags binds cobra flags to viper.
func BindFlags(flags *pflag.FlagSet) error {
	flagsToBind := []string{"daemon", "identity", "log-level"}
	for _, name := range flagsToBind {
		if flags.Lookup(name) == nil {
			continue
		}
		if err := viper.BindPFlag(name, flags.Lookup(name)); err != nil {
			return fmt.Errorf("bind flag %s: %w", name, err)
		}
	}
	return nil
}
