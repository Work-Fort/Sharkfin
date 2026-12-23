// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type issuerEntry struct {
	Issuer           string   `json:"issuer"`
	JWKSURL          string   `json:"jwks_url"`
	ClientID         string   `json:"client_id"`
	ClientSecretFile string   `json:"client_secret_file"`
	Audiences        []string `json:"audiences"`
	RedirectURL      string   `json:"redirect_url"`
	CACert           string   `json:"ca_cert"`
	JWKSCacheFile    string   `json:"jwks_cache_file"`
	Hosts            []string `json:"hosts"`
	PrincipalPrefix  string   `json:"principal_prefix"`
	UsernamePrefix   string   `json:"username_prefix"`
	GroupPrefix      string   `json:"group_prefix"`
}

func (e issuerEntry) namespace() *Namespace {
	return &Namespace{
		PrincipalPrefix: firstNonEmpty(e.PrincipalPrefix, DefaultPrincipalPrefix),
		UsernamePrefix:  firstNonEmpty(e.UsernamePrefix, DefaultUsernamePrefix),
		GroupPrefix:     firstNonEmpty(e.GroupPrefix, DefaultGroupPrefix),
	}
}

func readIssuers(path string) ([]issuerEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var file struct {
		Issuers []issuerEntry `json:"issuers"`
	}
	dec := json.NewDecoder(bytes.NewReader(std))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(file.Issuers) == 0 {
		return nil, fmt.Errorf("%s: no issuers listed", path)
	}
	return file.Issuers, nil
}

// LoadOutsidePrefixes reads only the prefixes from an issuers file, so a policy
// can be checked where the client secrets are not at hand. It returns none for
// an empty path.
func LoadOutsidePrefixes(path string) ([]policy.OutsidePrefixes, error) {
	if path == "" {
		return nil, nil
	}
	entries, err := readIssuers(path)
	if err != nil {
		return nil, err
	}
	configs := make([]OIDCConfig, 0, len(entries))
	for _, e := range entries {
		ns := e.namespace()
		if err := ns.validate(); err != nil {
			return nil, fmt.Errorf("%s: oidc issuer %q: %w", path, e.Issuer, err)
		}
		configs = append(configs, OIDCConfig{Namespace: ns})
	}
	return OutsidePrefixes(configs), nil
}

// LoadIssuersFile reads additional issuers from a HuJSON file of the form
// {"issuers": [...]}. Each caches its keys in its own file under stateDir
// unless it names one.
func LoadIssuersFile(path, stateDir string) ([]OIDCConfig, error) {
	entries, err := readIssuers(path)
	if err != nil {
		return nil, err
	}

	configs := make([]OIDCConfig, 0, len(entries))
	for _, e := range entries {
		cfg := OIDCConfig{
			Issuer:      strings.TrimRight(e.Issuer, "/"),
			JWKSURL:     e.JWKSURL,
			ClientID:    e.ClientID,
			Audiences:   e.Audiences,
			RedirectURL: e.RedirectURL,
			CACertPath:  e.CACert,
			CacheFile:   e.JWKSCacheFile,
			Hosts:       e.Hosts,
			Namespace:   e.namespace(),
		}
		if e.ClientSecretFile != "" {
			secret, err := os.ReadFile(e.ClientSecretFile)
			if err != nil {
				return nil, fmt.Errorf("%s: client secret of %q: %w", path, cfg.Issuer, err)
			}
			cfg.ClientSecret = strings.TrimSpace(string(secret))
		}
		if cfg.CacheFile == "" {
			sum := sha256.Sum256([]byte(cfg.Issuer))
			cfg.CacheFile = filepath.Join(stateDir, "oidc-cache-"+hex.EncodeToString(sum[:6])+".json")
		}
		configs = append(configs, cfg)
	}
	return configs, nil
}
