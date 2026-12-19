// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"strings"
)

// PromptRule controls who may resolve (lock) open questions asked by other
// identities via the a2ui-resolve API.
//
// Resolvers entries are exact subjects or usernames, a single trailing-"*"
// username prefix, "group:<name>" or "team:<slug>"; a bare "*" and
// "type:<kind>" are not allowed.
type PromptRule struct {
	Resolvers []string `json:"resolvers,omitempty"`
}

func (r *PromptRule) validate() error {
	for i, entry := range r.Resolvers {
		where := fmt.Sprintf("prompts.resolvers entry %d", i)
		if strings.TrimSpace(entry) == "" {
			return fmt.Errorf("%s: must not be empty", where)
		}
		if strings.ContainsAny(entry, " \t\r\n") {
			return fmt.Errorf("%s (%q): must not contain whitespace", where, entry)
		}
		if entry == "*" {
			return fmt.Errorf("%s: bare \"*\" is not allowed; name principals explicitly", where)
		}
		if strings.HasPrefix(entry, typePrefix) {
			return fmt.Errorf("%s (%q): type:<kind> is not allowed in prompts.resolvers", where, entry)
		}
		if err := checkTeamEntry(where, entry); err != nil {
			return err
		}
		if strings.HasPrefix(entry, teamPrefix) {
			continue
		}
		if name, ok := strings.CutPrefix(entry, groupPrefix); ok {
			if name == "" || strings.ContainsAny(name, "*?[") {
				return fmt.Errorf("%s (%q): want group:<name> without wildcards", where, entry)
			}
			continue
		}
		if strings.ContainsAny(entry, "?[") {
			return fmt.Errorf("%s (%q): invalid principal: only a single trailing \"*\" is allowed", where, entry)
		}
		if strings.Contains(entry, "*") {
			if _, ok := principalPrefix(entry); !ok {
				return fmt.Errorf("%s (%q): invalid principal: only a single trailing \"*\" after a non-empty prefix is allowed", where, entry)
			}
		}
	}
	return nil
}

// CanResolvePrompt reports whether the caller may resolve questions asked by
// other identities: super_admin or a prompts.resolvers principal. It fails
// closed on a nil policy.
func (p *Policy) CanResolvePrompt(subject, username string, tokenGroups []string) bool {
	if p == nil {
		return false
	}
	if p.IsSuperAdmin(subject, username, tokenGroups) {
		return true
	}
	if p.Prompts == nil || len(p.Prompts.Resolvers) == 0 {
		return false
	}
	return p.matchesPrincipal(p.Prompts.Resolvers, subject, username, p.groupSet(subject, username, tokenGroups))
}
