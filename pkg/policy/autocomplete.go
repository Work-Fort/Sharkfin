// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	groupPrefix = "group:"
	typePrefix  = "type:"
)

// AutocompleteRule hides identities from @-mention suggestions. It never
// affects who can be mentioned: a typed @name still resolves and notifies.
type AutocompleteRule struct {
	// HideHandleHolders hides whoever currently holds an exclusive role handle.
	HideHandleHolders bool `json:"hide_handle_holders,omitempty"`
	// Hide lists exact usernames, "group:<name>" (groups defined in this
	// policy) and "type:user|agent|service".
	Hide []string `json:"hide,omitempty"`
}

func (r *AutocompleteRule) validate() error {
	for i, entry := range r.Hide {
		where := fmt.Sprintf("autocomplete.hide entry %d", i)
		if strings.TrimSpace(entry) == "" {
			return fmt.Errorf("%s: must not be empty", where)
		}
		if strings.ContainsAny(entry, " \t\r\n") {
			return fmt.Errorf("%s (%q): must not contain whitespace", where, entry)
		}
		if strings.HasPrefix(entry, teamPrefix) {
			return fmt.Errorf("%s (%q): teams are not supported here; use an exact username, group:<name> or type:<kind>", where, entry)
		}
		if kind, ok := strings.CutPrefix(entry, typePrefix); ok {
			if err := domain.ValidateIdentityType(kind); err != nil {
				return fmt.Errorf("%s (%q): want type:user, type:agent or type:service", where, entry)
			}
			continue
		}
		if entry == groupPrefix {
			return fmt.Errorf("%s (%q): group name is required", where, entry)
		}
		if strings.ContainsAny(entry, "*?[") {
			return fmt.Errorf("%s (%q): wildcards are not supported; list exact usernames or use group:<name>", where, entry)
		}
	}
	return nil
}

// HideHandleHolders reports whether current holders of exclusive role handles
// are hidden from @-mention suggestions.
func (p *Policy) HideHandleHolders() bool {
	return p != nil && p.Autocomplete != nil && p.Autocomplete.HideHandleHolders
}

// IsAutocompleteHidden reports whether an autocomplete.hide entry covers the
// identity. Only groups defined in the policy count, since groups asserted by
// login tokens are not known for other users.
func (p *Policy) IsAutocompleteHidden(subject, username, identityType string) bool {
	if p == nil || p.Autocomplete == nil || len(p.Autocomplete.Hide) == 0 {
		return false
	}
	groups := p.EffectiveGroups(subject, username, nil)
	for _, entry := range p.Autocomplete.Hide {
		if kind, ok := strings.CutPrefix(entry, typePrefix); ok {
			if kind == effectiveType(identityType) {
				return true
			}
			continue
		}
		if name, ok := strings.CutPrefix(entry, groupPrefix); ok {
			if slices.Contains(groups, name) {
				return true
			}
			continue
		}
		if entry == username {
			return true
		}
	}
	return false
}

// effectiveType maps stored type aliases from identity providers to the types
// a policy can name, matching how the web UI labels them.
func effectiveType(t string) string {
	switch t {
	case "", "id-token":
		return domain.IdentityTypeUser
	case "bot":
		return domain.IdentityTypeService
	}
	return t
}
