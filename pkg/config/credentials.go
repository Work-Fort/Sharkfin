// SPDX-License-Identifier: Apache-2.0
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultCredentialsPath returns the XDG default credentials file path
// ($XDG_CONFIG_HOME/sharkfin/credentials).
func DefaultCredentialsPath() string {
	return filepath.Join(GetPaths().ConfigDir, "credentials")
}

// LoadCredentialsFile loads an API key / bearer token from explicitPath,
// SHARKFIN_CREDENTIALS_FILE, SHARKFIN_TOKEN_FILE, or the default XDG path.
// If falling back to the default XDG path and it does not exist, ("", "", nil)
// is returned; explicit or env-configured missing files return an error.
func LoadCredentialsFile(explicitPath string) (token string, resolvedPath string, err error) {
	path := strings.TrimSpace(explicitPath)
	required := true
	if path == "" {
		if envCreds := strings.TrimSpace(os.Getenv("SHARKFIN_CREDENTIALS_FILE")); envCreds != "" {
			path = envCreds
		} else if envTokFile := strings.TrimSpace(os.Getenv("SHARKFIN_TOKEN_FILE")); envTokFile != "" {
			path = envTokFile
		} else {
			path = DefaultCredentialsPath()
			required = false
		}
	}

	info, statErr := os.Stat(path)
	if statErr != nil {
		if !required && os.IsNotExist(statErr) {
			return "", "", nil
		}
		return "", path, fmt.Errorf("stat credentials file %s: %w", path, statErr)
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
