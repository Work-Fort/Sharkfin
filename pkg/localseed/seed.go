// SPDX-License-Identifier: Apache-2.0

// Package localseed imports the local-mode bootstrap seed
// (workfort.local-seed/v1) that Pylon writes for each service.
package localseed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	// Schema is the only seed version this importer accepts.
	Schema = "workfort.local-seed/v1"
	// DefaultPath is where the orchestrator mounts the seed volume.
	DefaultPath = "/seed/seed.json"

	service    = "sharkfin"
	maxBytes   = 1 << 20
	importedBy = "local-seed"

	roleSuperAdmin  = "super_admin"
	roleAdmin       = "admin"
	roleLocalWorker = "local-worker"
)

// defaultChannels are the public channels created on first import. Every
// seeded identity (the human and each agent or service) joins them, so the
// human and the onboarding agent land in #general without a join step.
var defaultChannels = []string{"general"}

var (
	keyRe  = regexp.MustCompile(`^sfk_[0-9a-f]{64}$`)
	nameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

// Seed is the subset of the v1 schema Sharkfin uses. Unknown fields are ignored.
type Seed struct {
	Schema  string `json:"schema"`
	Service string `json:"service"`
	OIDC    struct {
		Issuer   string `json:"issuer"`
		JWKSURL  string `json:"jwks_url"`
		Audience string `json:"audience"`
	} `json:"oidc"`
	Human struct {
		Sub         string `json:"sub"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
	} `json:"human"`
	Identities []struct {
		Username    string   `json:"username"`
		Type        string   `json:"type"`
		DisplayName string   `json:"display_name"`
		Role        string   `json:"role"`
		Keys        []string `json:"keys"`
	} `json:"identities"`
	WorkerPolicy struct {
		PrincipalPrefix string `json:"principal_prefix"`
		Role            string `json:"role"`
	} `json:"worker_policy"`
}

// portableRole maps a seed role to the local RBAC role and policy group.
//
//	seed role     RBAC role     policy group  channel manage (incl. create)
//	super_admin   super_admin   super_admin   yes (super admin)
//	admin         admin         admin         yes ("*" manage: group:admin)
//	local-worker  agent         agent-build   no
//
// An onboarding agent must therefore be seeded (or have its key minted) with
// role admin to create project channels; local workers only read and write
// public channels and their direct messages.
func portableRole(name string) (role, group string, err error) {
	switch name {
	case roleSuperAdmin:
		return domain.RoleSuperAdmin, "super_admin", nil
	case roleAdmin:
		return domain.RoleAdmin, "admin", nil
	case roleLocalWorker:
		return domain.RoleAgent, "agent-build", nil
	}
	return "", "", fmt.Errorf("unknown role %q", name)
}

// Load reads and validates a seed file. It refuses files readable by the group
// or others, since the file holds plaintext keys. A missing file is reported
// as fs.ErrNotExist.
func Load(path string) (*Seed, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open seed: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat seed: %w", err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("seed %s has mode %04o: it must not be readable by group or others", path, perm)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read seed: %w", err)
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("seed %s is larger than %d bytes", path, maxBytes)
	}

	var s Seed
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("decode seed: %w", err)
	}
	if err := s.validate(); err != nil {
		return nil, fmt.Errorf("invalid seed: %w", err)
	}
	return &s, nil
}

// validate never puts key material in an error.
func (s *Seed) validate() error {
	if s.Schema != Schema {
		return fmt.Errorf("unsupported schema %q (want %q)", s.Schema, Schema)
	}
	if s.Service != service {
		return fmt.Errorf("seed is for service %q, not %q", s.Service, service)
	}
	for field, raw := range map[string]string{"oidc.issuer": s.OIDC.Issuer, "oidc.jwks_url": s.OIDC.JWKSURL} {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s must be an http(s) URL", field)
		}
	}
	if s.OIDC.Audience == "" {
		return errors.New("oidc.audience is required")
	}

	if s.Human.Sub == "" || s.Human.Username == "" || strings.Contains(s.Human.Sub, "*") {
		return errors.New("human.sub and human.username are required")
	}
	if _, _, err := portableRole(s.Human.Role); err != nil {
		return fmt.Errorf("human: %w", err)
	}

	names := map[string]bool{s.Human.Username: true}
	keys := map[string]bool{}
	for _, ident := range s.Identities {
		if !nameRe.MatchString(ident.Username) || names[ident.Username] {
			return fmt.Errorf("identity %q: username is invalid or duplicated", ident.Username)
		}
		names[ident.Username] = true
		if ident.Type != "service" && ident.Type != "agent" {
			return fmt.Errorf("identity %q: type must be service or agent", ident.Username)
		}
		if ident.Role != roleAdmin && ident.Role != roleLocalWorker {
			return fmt.Errorf("identity %q: role must be admin or local-worker", ident.Username)
		}
		for i, key := range ident.Keys {
			if !keyRe.MatchString(key) || keys[key] {
				return fmt.Errorf("identity %q: key %d is malformed or duplicated (want sfk_ and 64 lowercase hex)", ident.Username, i)
			}
			keys[key] = true
		}
	}

	if !nameRe.MatchString(s.WorkerPolicy.PrincipalPrefix) {
		return errors.New("worker_policy.principal_prefix is required and must be a name prefix")
	}
	if s.WorkerPolicy.Role != roleLocalWorker {
		return fmt.Errorf("worker_policy.role must be %q", roleLocalWorker)
	}
	return nil
}

// policyJSON builds the initial policy: the human by subject, workers by
// username prefix, default access to public channels and direct messages, and
// channel management (including creation) for admins. Direct messages
// additionally require membership. Admins subscribe to wake events, which
// people and admins (not workers) trigger.
func (s *Seed) policyJSON() (string, error) {
	_, humanGroup, err := portableRole(s.Human.Role)
	if err != nil {
		return "", err
	}
	groups := map[string][]string{"agent-build": {s.WorkerPolicy.PrincipalPrefix + "*"}}
	groups[humanGroup] = append(groups[humanGroup], s.Human.Sub)

	everyone := []string{"group:admin", "group:human", "group:agent-operations", "group:agent-build"}
	raw, err := json.MarshalIndent(map[string]any{
		"groups":          groups,
		"public_channels": map[string]any{"read": everyone, "write": everyone},
		"channels": []map[string]any{
			{"channel": "dm-*", "read": everyone, "write": everyone},
			{"channel": "*", "manage": []string{"group:admin"}},
		},
		// Flow (admin) follows offline_mention wake events; only people and
		// admins wake offline identities, never workers.
		"wake": map[string]any{
			"subscribers": []string{"group:admin"},
			"callers":     []string{"group:super_admin", "group:admin", "group:human"},
		},
	}, "", "  ")
	if err != nil {
		return "", err
	}
	if _, err := policy.Parse(raw); err != nil {
		return "", fmt.Errorf("generated policy: %w", err)
	}
	return string(raw), nil
}

// build turns a validated seed into the database writes.
func (s *Seed) build() (domain.SeedImport, error) {
	pol, err := s.policyJSON()
	if err != nil {
		return domain.SeedImport{}, err
	}
	humanRole, _, err := portableRole(s.Human.Role)
	if err != nil {
		return domain.SeedImport{}, err
	}

	display := func(name, username string) string {
		if name != "" {
			return name
		}
		return username
	}
	out := domain.SeedImport{
		PolicyJSON: pol,
		Channels:   append([]string(nil), defaultChannels...),
		UpdatedBy:  importedBy,
		Note:       Schema,
		Settings: map[string]string{
			domain.SettingLocalOIDCIssuer:   s.OIDC.Issuer,
			domain.SettingLocalOIDCJWKSURL:  s.OIDC.JWKSURL,
			domain.SettingLocalOIDCAudience: s.OIDC.Audience,
		},
		Identities: []domain.SeedIdentity{{
			AuthID:      s.Human.Sub,
			Username:    s.Human.Username,
			DisplayName: display(s.Human.DisplayName, s.Human.Username),
			Type:        "user",
			Role:        humanRole,
			ClaimAuthID: true,
		}},
	}
	for _, ident := range s.Identities {
		role, group, err := portableRole(ident.Role)
		if err != nil {
			return domain.SeedImport{}, err
		}
		seeded := domain.SeedIdentity{
			AuthID:      "key:" + ident.Username,
			Username:    ident.Username,
			DisplayName: display(ident.DisplayName, ident.Username),
			Type:        ident.Type,
			Role:        role,
		}
		for i, raw := range ident.Keys {
			seeded.Keys = append(seeded.Keys, auth.APIKeyRecord(
				raw, "", fmt.Sprintf("seed:%s:%d", ident.Username, i), []string{group}, domain.NoExpiry))
		}
		out.Identities = append(out.Identities, seeded)
	}
	return out, nil
}

// Store is what the importer needs from the database.
type Store interface {
	domain.PolicyStore
	domain.SeedStore
}

// Apply imports the seed at path on first start. Once the database has a
// policy the file is not read at all. An uninitialized database with no seed
// is an error: local mode never starts without a policy.
func Apply(store Store, path string) error {
	rev, err := store.GetLatestPolicyRevision()
	if err != nil {
		return fmt.Errorf("check for existing policy: %w", err)
	}
	if rev != nil {
		log.Info("seed ignored: already initialized")
		return nil
	}

	seed, err := Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("database has no policy and there is no seed at %s", path)
	}
	if err != nil {
		return err
	}
	imp, err := seed.build()
	if err != nil {
		return fmt.Errorf("build seed import: %w", err)
	}
	if err := store.ImportSeed(imp); err != nil {
		if errors.Is(err, domain.ErrSeedAlreadyInitialized) {
			log.Info("seed ignored: already initialized")
			return nil
		}
		return fmt.Errorf("import seed: %w", err)
	}
	log.Info("seed imported", "path", path, "identities", len(imp.Identities))
	return nil
}
