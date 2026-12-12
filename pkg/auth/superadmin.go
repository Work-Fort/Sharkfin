// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"strings"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// BootstrapSuperAdmins holds a parsed allowlist of immutable external subject
// IDs (IdP sub UUIDs, sub:<id>, mtls:<name>) and optional bare usernames
// guaranteed super_admin access.
type BootstrapSuperAdmins struct {
	subjects       map[string]struct{}
	subjectLower   map[string]struct{}
	usernames      map[string]struct{}
	hasBareNameSet bool
}

// ParseBootstrapSuperAdmins parses a comma-separated allowlist into a
// BootstrapSuperAdmins matcher. Returns nil when raw contains no entries.
func ParseBootstrapSuperAdmins(raw string) *BootstrapSuperAdmins {
	var b BootstrapSuperAdmins
	for _, part := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		if strings.HasPrefix(entry, "sub:") {
			id := strings.TrimSpace(strings.TrimPrefix(entry, "sub:"))
			if id == "" {
				continue
			}
			b.addSubject(id)
			continue
		}
		if strings.HasPrefix(entry, "mtls:") {
			b.addSubject(entry)
			continue
		}
		if _, err := uuid.Parse(entry); err == nil {
			b.addSubject(entry)
			continue
		}
		if b.usernames == nil {
			b.usernames = make(map[string]struct{})
		}
		b.usernames[entry] = struct{}{}
		b.hasBareNameSet = true
	}
	if len(b.subjects) == 0 && len(b.subjectLower) == 0 && len(b.usernames) == 0 {
		return nil
	}
	return &b
}

func (b *BootstrapSuperAdmins) addSubject(subj string) {
	if _, err := uuid.Parse(subj); err == nil {
		if b.subjectLower == nil {
			b.subjectLower = make(map[string]struct{})
		}
		b.subjectLower[strings.ToLower(subj)] = struct{}{}
		return
	}
	if b.subjects == nil {
		b.subjects = make(map[string]struct{})
	}
	b.subjects[subj] = struct{}{}
}

// HasBareUsernames reports whether the allowlist contains non-UUID bare username entries.
func (b *BootstrapSuperAdmins) HasBareUsernames() bool {
	return b != nil && b.hasBareNameSet
}

// Matches reports whether subject or username matches the bootstrap allowlist.
// UUID / sub: / mtls: entries match ONLY against subject (never mutable username).
func (b *BootstrapSuperAdmins) Matches(subject, username string) bool {
	if b == nil {
		return false
	}
	if subject != "" {
		if _, ok := b.subjects[subject]; ok {
			return true
		}
		if _, err := uuid.Parse(subject); err == nil {
			if _, ok := b.subjectLower[strings.ToLower(subject)]; ok {
				return true
			}
		}
	}
	if username != "" {
		if _, ok := b.usernames[username]; ok {
			return true
		}
	}
	return false
}

// MatchesIdentity reports whether caller or local matches the bootstrap allowlist.
func (b *BootstrapSuperAdmins) MatchesIdentity(caller Identity, local *domain.Identity) bool {
	if b.Matches(caller.ID, caller.Username) {
		return true
	}
	if local != nil && b.Matches(local.AuthID, local.Username) {
		return true
	}
	return false
}

// IsStoredSuperAdmin reports whether an existing stored identity matching
// subject (or unlinked legacy username) currently holds the super_admin role.
func IsStoredSuperAdmin(store domain.Store, subject, username string) bool {
	if store == nil || username == "" {
		return false
	}
	ident, err := store.GetIdentityByUsername(username)
	if err != nil || ident == nil || ident.Role != domain.RoleSuperAdmin {
		return false
	}
	return ident.AuthID == "" || (subject != "" && ident.AuthID == subject)
}
