// SPDX-License-Identifier: Apache-2.0
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

// CredentialsOptions configures workspace/XDG credential discovery.
type CredentialsOptions struct {
	CredentialsFile string
	Identity        string
	StartDir        string
}

// DefaultCredentialsPath returns the XDG default credentials file path
// ($XDG_CONFIG_HOME/sharkfin/credentials).
func DefaultCredentialsPath() string {
	return filepath.Join(GetPaths().ConfigDir, "credentials")
}

// LoadCredentialsFile resolves credentials using optional explicitPath.
func LoadCredentialsFile(explicitPath string) (token string, resolvedPath string, err error) {
	return ResolveCredentials(CredentialsOptions{CredentialsFile: explicitPath})
}

// ResolveCredentials discovers and reads an agent/user credential token without
// exposing secret contents in errors or warnings.
//
// Resolution order:
//  1. Explicit --credentials-file, SHARKFIN_CREDENTIALS_FILE, or SHARKFIN_TOKEN_FILE
//  2. Directory search walking upward from CWD for .sharkfin/, then $XDG_CONFIG_HOME/sharkfin/:
//     - <dir>/identities/<identity> chosen via --identity > SHARKFIN_IDENTITY > <dir>/config.yaml 'identity:' > sole file in identities/
//     - legacy <dir>/credentials single-file fallback
func ResolveCredentials(opts CredentialsOptions) (token string, resolvedPath string, err error) {
	explicit := strings.TrimSpace(opts.CredentialsFile)
	if explicit == "" {
		if envCreds := strings.TrimSpace(os.Getenv("SHARKFIN_CREDENTIALS_FILE")); envCreds != "" {
			explicit = envCreds
		} else if envTokFile := strings.TrimSpace(os.Getenv("SHARKFIN_TOKEN_FILE")); envTokFile != "" {
			explicit = envTokFile
		}
	}
	if explicit != "" {
		return readCredentialFileRequired(explicit)
	}

	dirs := ConfigSearchDirs(opts.StartDir)
	explicitID := strings.TrimSpace(opts.Identity)
	if explicitID == "" {
		explicitID = strings.TrimSpace(os.Getenv("SHARKFIN_IDENTITY"))
	}
	if err := validateIdentityName(explicitID); err != nil {
		return "", "", err
	}

	if explicitID != "" {
		var available []string
		for _, dir := range dirs {
			cand := filepath.Join(dir, "identities", explicitID)
			if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() {
				return readCredentialFileRequired(cand)
			}
			names, _ := listIdentityNames(filepath.Join(dir, "identities"))
			available = append(available, names...)
		}
		if len(available) > 0 {
			return "", "", fmt.Errorf("identity %q credentials not found (available: %s)", explicitID, strings.Join(dedupeSorted(available), ", "))
		}
		return "", "", fmt.Errorf("identity %q credentials not found", explicitID)
	}

	for _, dir := range dirs {
		idDir := filepath.Join(dir, "identities")
		cfgID, err := readIdentityFromConfigYAML(filepath.Join(dir, "config.yaml"))
		if err != nil {
			return "", "", err
		}
		if cfgID != "" {
			if err := validateIdentityName(cfgID); err != nil {
				return "", "", err
			}
			cand := filepath.Join(idDir, cfgID)
			if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() {
				return readCredentialFileRequired(cand)
			}
			names, _ := listIdentityNames(idDir)
			if len(names) > 0 {
				return "", "", fmt.Errorf("configured identity %q not found in %s (available: %s)", cfgID, idDir, strings.Join(names, ", "))
			}
			return "", "", fmt.Errorf("configured identity %q not found in %s", cfgID, idDir)
		}

		names, dirExists := listIdentityNames(idDir)
		if dirExists {
			if len(names) == 1 {
				return readCredentialFileRequired(filepath.Join(idDir, names[0]))
			}
			if len(names) > 1 {
				return "", "", fmt.Errorf("multiple identities found in %s (%s); set --identity, SHARKFIN_IDENTITY, or 'identity:' in %s",
					idDir, strings.Join(names, ", "), filepath.Join(dir, "config.yaml"))
			}
		}

		legacyPath := filepath.Join(dir, "credentials")
		if info, statErr := os.Stat(legacyPath); statErr == nil && !info.IsDir() {
			return readCredentialFileRequired(legacyPath)
		}
	}

	return "", "", nil
}

func validateIdentityName(name string) error {
	if name == "" {
		return nil
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid identity name %q", name)
	}
	return nil
}

func readIdentityFromConfigYAML(cfgPath string) (string, error) {
	info, err := os.Stat(cfgPath)
	if err != nil || info.IsDir() {
		return "", nil
	}
	v := viper.New()
	v.SetConfigFile(cfgPath)
	if err := v.ReadInConfig(); err != nil {
		return "", fmt.Errorf("read config %s: %w", cfgPath, err)
	}
	return strings.TrimSpace(v.GetString("identity")), nil
}

func listIdentityNames(idDir string) ([]string, bool) {
	entries, err := os.ReadDir(idDir)
	if err != nil {
		return nil, false
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, true
}

func dedupeSorted(vals []string) []string {
	seen := make(map[string]bool, len(vals))
	var out []string
	for _, v := range vals {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func readCredentialFileRequired(path string) (string, string, error) {
	info, statErr := os.Stat(path)
	if statErr != nil {
		return "", path, fmt.Errorf("stat credentials file %s: %w", path, statErr)
	}
	if info.IsDir() {
		return "", path, fmt.Errorf("credentials path %s is a directory", path)
	}
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		fmt.Fprintf(os.Stderr, "sharkfin: warning: credentials file %s has permissive mode %04o; recommend chmod 600\n", path, perm)
	}

	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		return "", path, fmt.Errorf("read credentials file %s: %w", path, readErr)
	}

	tok := parseCredentialsContent(string(raw))
	if tok == "" {
		return "", path, fmt.Errorf("credentials file %s is empty", path)
	}
	return tok, path, nil
}

func parseCredentialsContent(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, prefix := range []string{"SHARKFIN_TOKEN=", "token="} {
			if strings.HasPrefix(trimmed, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
			}
		}
		return trimmed
	}
	return ""
}
