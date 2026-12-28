// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"slices"
	"strings"
)

// ExternalSubjects recognizes the stored subjects of additional OIDC issuers'
// callers by their principal prefixes. It is for places that have no login
// token to tell, such as sessions and background work. The default prefix
// always counts, also after its issuer has been removed.
type ExternalSubjects struct {
	prefixes []string
}

// NewExternalSubjects returns the subjects of the given additional issuers.
func NewExternalSubjects(extra []OIDCConfig) ExternalSubjects {
	var e ExternalSubjects
	for _, cfg := range extra {
		if cfg.Namespace != nil && cfg.Namespace.PrincipalPrefix != "" {
			e.prefixes = append(e.prefixes, cfg.Namespace.PrincipalPrefix)
		}
	}
	return e
}

// HasConfigured reports whether subject has the prefix of an issuer that is
// configured now. Unlike Has it leaves out the default prefix, which the primary
// issuer's subjects may have too, so it is what may be stored for good.
func (e ExternalSubjects) HasConfigured(subject string) bool {
	return slices.ContainsFunc(e.prefixes, func(p string) bool { return strings.HasPrefix(subject, p) })
}

// Has reports whether subject belongs to an additional issuer's caller.
func (e ExternalSubjects) Has(subject string) bool {
	return strings.HasPrefix(subject, DefaultPrincipalPrefix) || e.HasConfigured(subject)
}
