// SPDX-License-Identifier: Apache-2.0
package daemon

import (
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

// resolveMentions extracts @-patterns from the message body (ignoring code
// blocks, inline code, and embedded addresses like emails), expands @all to
// current channel members excluding senderID, resolves direct usernames, and
// expands mention groups to their members. Unknown tokens are silently ignored.
func resolveMentions(store domain.Store, channelID int64, senderID string, body string) ([]string, []string) {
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

		identity, err := store.GetIdentityByUsername(u)
		if err != nil {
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
		expanded, err := store.ExpandMentionGroups(unresolved)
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
