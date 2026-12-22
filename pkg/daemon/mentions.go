// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

var (
	mentionRe    = regexp.MustCompile(`@([a-zA-Z0-9_-]+)`)
	fencedCodeRe = regexp.MustCompile("(?s)```.*?```")
	inlineCodeRe = regexp.MustCompile("`[^`\n]+`")
)

func stripCodeForMentions(body string) string {
	s := fencedCodeRe.ReplaceAllString(body, " ")
	return inlineCodeRe.ReplaceAllString(s, " ")
}

func isMentionBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '(', '[', '{', '"', '\'', '*', '_', '~', ',', ':', ';', '>':
		return true
	default:
		return false
	}
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// isMentionEnd reports whether the @token ending at index i of s is a whole
// mention rather than part of a longer path such as a scoped package
// (@scope/pkg, @scope/pkg@1.0.0) or a domain (@example.com). Trailing
// punctuation like "," ":" ")" "'s" or a sentence-ending "." still ends it.
func isMentionEnd(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	switch b := s[i]; {
	case isASCIIAlnum(b), b == '_', b == '/', b == '@', b == '-':
		return false
	case b == '.' && i+1 < len(s) && isASCIIAlnum(s[i+1]):
		return false
	}
	return true
}

// resolveMentions extracts @-patterns from the message body (ignoring code
// blocks, inline code, and embedded addresses like emails), expands @all to
// current channel members excluding senderID, resolves direct usernames, and
// expands mention groups to their members. Unknown tokens are silently ignored.
func resolveMentions(store domain.Store, channelID int64, senderID string, body string) ([]string, []string) {
	return resolveMentionsFor(store, nil, channelID, senderID, body)
}

// resolveMentionsFor is resolveMentions for a sender with the directory view v:
// names it may not see are ignored like unknown ones.
func resolveMentionsFor(store domain.Store, v *directoryView, channelID int64, senderID string, body string) ([]string, []string) {
	cleaned := stripCodeForMentions(body)
	seen := make(map[string]bool)
	seenIDs := make(map[string]bool)
	seenUsernames := make(map[string]bool)
	seenAll := false
	var identityIDs []string
	var usernames []string
	var unresolved []string

	addIdentity := func(id, username string) {
		if id != "" && !seenIDs[id] {
			seenIDs[id] = true
			identityIDs = append(identityIDs, id)
		}
		if username != "" && !seenUsernames[username] {
			seenUsernames[username] = true
			usernames = append(usernames, username)
		}
	}

	// Extract all valid boundary @candidates from cleaned body.
	for _, match := range mentionRe.FindAllStringSubmatchIndex(cleaned, -1) {
		if match[0] > 0 && !isMentionBoundary(cleaned[match[0]-1]) {
			continue
		}
		if !isMentionEnd(cleaned, match[1]) {
			continue
		}
		u := cleaned[match[2]:match[3]]
		if strings.EqualFold(u, "all") {
			if seenAll {
				continue
			}
			seenAll = true
			if channelID > 0 {
				if members, err := store.ChannelMemberIdentities(channelID); err == nil {
					for _, m := range members {
						if m.ID == senderID || m.IsDeactivated() {
							continue
						}
						addIdentity(m.ID, m.Username)
					}
				}
			}
			continue
		}

		if seen[u] {
			continue
		}
		seen[u] = true

		identity := v.find(store, u)
		if identity == nil {
			unresolved = append(unresolved, u)
			continue
		}
		if identity.IsDeactivated() {
			continue
		}
		addIdentity(identity.ID, identity.Username)
	}

	// Expand unresolved candidates as group slugs.
	if len(unresolved) > 0 {
		expanded, err := v.expandGroups(store, unresolved)
		if err == nil {
			for slug, memberIDs := range expanded {
				if !seenUsernames[slug] {
					seenUsernames[slug] = true
					usernames = append(usernames, slug)
				}
				for _, id := range memberIDs {
					if !seenIDs[id] {
						seenIDs[id] = true
						identityIDs = append(identityIDs, id)
					}
				}
			}
		}
	}

	return identityIDs, usernames
}

// normalizeMentionList validates an explicit mention list, dropping an optional
// leading "@" and duplicates. "all" is not supported in explicit lists.
func normalizeMentionList(names []string) ([]string, error) {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, raw := range names {
		name := strings.TrimPrefix(strings.TrimSpace(raw), "@")
		if name == "" {
			return nil, errors.New("mentions must not contain empty names")
		}
		if strings.EqualFold(name, "all") {
			return nil, errors.New("mentions must not contain \"all\"")
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out, nil
}

// resolveMentionList resolves names from normalizeMentionList to usernames,
// role handles and mention groups. An unheld handle resolves to nobody; names
// that match nothing, or only a deactivated user, are returned as unresolved.
func resolveMentionList(store domain.Store, names []string) (identityIDs, usernames, unresolved []string, err error) {
	return (&handleService{store: store}).resolveMentionList(nil, names)
}

// resolveMentionList is the function of that name for a sender with the
// directory view v: names it may not see are unresolved like unknown ones.
func (s *handleService) resolveMentionList(v *directoryView, names []string) (identityIDs, usernames, unresolved []string, err error) {
	store := s.store
	seenIDs := make(map[string]bool)
	add := func(id string) {
		if !seenIDs[id] {
			seenIDs[id] = true
			identityIDs = append(identityIDs, id)
		}
	}
	for _, name := range names {
		if identity := v.find(store, name); identity != nil {
			if identity.IsDeactivated() {
				unresolved = append(unresolved, name)
				continue
			}
			add(identity.ID)
			usernames = append(usernames, identity.Username)
			continue
		}
		if g, err := store.GetMentionGroup(name); err != nil || !s.sees(v, *g) {
			unresolved = append(unresolved, name)
			continue
		}
		expanded, err := v.expandGroups(store, []string{name})
		if err != nil {
			return nil, nil, nil, err
		}
		usernames = append(usernames, name)
		for _, id := range expanded[name] {
			add(id)
		}
	}
	return identityIDs, usernames, unresolved, nil
}

func isTargetMentioned(username, identityID string, mentions, mentionIdentityIDs []string) bool {
	for _, m := range mentions {
		if m == username {
			return true
		}
	}
	for _, id := range mentionIdentityIDs {
		if id == identityID {
			return true
		}
	}
	return false
}
