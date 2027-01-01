// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/tailscale/hujson"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Policy defines coarse group memberships and per-channel ACL rules loaded from HuJSON.
type Policy struct {
	Groups         map[string][]string `json:"groups"`
	Channels       []ChannelRule       `json:"channels"`
	PublicChannels *PublicChannelRule  `json:"public_channels,omitempty"`
	// PublicAlways adds to whatever else decides about a public channel, its own
	// rules included. It never applies to a private one.
	PublicAlways *PublicChannelRule `json:"public_channels_always,omitempty"`
	Handles      []HandleRule       `json:"handles,omitempty"`
	Autocomplete *AutocompleteRule  `json:"autocomplete,omitempty"`
	Wake         *WakeRule          `json:"wake,omitempty"`
	Prompts      *PromptRule        `json:"prompts,omitempty"`
	DMs          []DMRule           `json:"dms,omitempty"`
	// AgentDMs names the agents that may message other agents, which none may
	// by default. nil means there is no such section, [] that it is empty.
	AgentDMs []DMRule `json:"agent_dms,omitempty"`
	// StrictSenders names who needs an explicit rule for every direct message
	// (dms) and question card (prompts.ask, prompts.untargeted). See
	// IsStrictSender. nil means there is no such section, [] that it is empty.
	StrictSenders []string       `json:"strict_senders,omitempty"`
	Directory     *DirectoryRule `json:"directory,omitempty"`
	// Rules and Tests are those of the shared contract (workfort.policy.v1).
	// Rules decide only once an admin activated them.
	Rules []Rule          `json:"sharkfin,omitempty"`
	Tests []AssertionTest `json:"sharkfin_tests,omitempty"`

	teams   TeamMatcher
	denyAll bool
	// rulesPending: nobody activated Rules yet, so they make no administrators.
	rulesPending bool
}

// TeamMatcher resolves "team:<slug>" principals against Hive teams.
type TeamMatcher interface {
	InTeam(slug, subject, username string) bool
	// ShareTeam reports whether two callers are in the same team.
	ShareTeam(subjectA, usernameA, subjectB, usernameB string) bool
}

// WithTeams returns a copy of p that resolves "team:<slug>" principals with m.
// Without a matcher they grant nothing.
func (p *Policy) WithTeams(m TeamMatcher) *Policy {
	if p == nil {
		return nil
	}
	cp := *p
	cp.teams = m
	return &cp
}

const teamPrefix = "team:"

// TeamRefs returns the sorted, distinct team slugs referenced by the policy.
func (p *Policy) TeamRefs() []string {
	if p == nil {
		return nil
	}
	var lists [][]string
	for _, r := range p.Channels {
		lists = append(lists, r.Read, r.Write, r.Share, r.Manage)
	}
	if p.PublicChannels != nil {
		lists = append(lists, p.PublicChannels.Read, p.PublicChannels.Write)
	}
	if p.PublicAlways != nil {
		lists = append(lists, p.PublicAlways.Read, p.PublicAlways.Write)
	}
	for _, r := range p.Handles {
		lists = append(lists, r.Claim)
	}
	if p.Wake != nil {
		lists = append(lists, p.Wake.Subscribers, p.Wake.Callers, p.Wake.Targets)
	}
	if p.Prompts != nil {
		lists = append(lists, p.Prompts.Resolvers, p.Prompts.Untargeted)
		for _, r := range p.Prompts.Ask {
			lists = append(lists, r.From, r.To)
		}
	}
	lists = append(lists, p.StrictSenders)
	for _, r := range slices.Concat(p.DMs, p.AgentDMs) {
		lists = append(lists, r.From, r.To)
	}
	if p.Directory != nil {
		lists = append(lists, p.Directory.Read)
	}
	for _, r := range p.Rules {
		lists = append(lists, r.Principals)
	}
	var out []string
	for _, list := range lists {
		for _, entry := range list {
			if slug, ok := strings.CutPrefix(entry, teamPrefix); ok {
				out = append(out, slug)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ReadGroups returns the sorted, distinct groups that let their members read
// some channel.
func (p *Policy) ReadGroups() []string {
	if p == nil {
		return nil
	}
	lists := [][]string{p.PublicAlways.list("read")}
	for _, r := range p.Channels {
		lists = append(lists, r.Read)
	}
	if p.PublicChannels != nil {
		lists = append(lists, p.PublicChannels.Read)
	} else {
		lists = append(lists, defaultPublicChannelGroups)
	}
	var out []string
	for _, entry := range slices.Concat(lists...) {
		if group, ok := strings.CutPrefix(entry, "group:"); ok {
			out = append(out, group)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// HandleRule controls who may claim exclusive role handles (for example
// @sharkfin) whose slug matches the Handle glob. Claim entries are principals
// as elsewhere ("*", "group:<name>", "team:<slug>", subject, or username); username entries
// may also be globs such as "agent-sharkfin-*".
type HandleRule struct {
	Handle string   `json:"handle"`
	Claim  []string `json:"claim,omitempty"`
}

// PublicChannelRule names the read/write principals of public channels. As
// public_channels it is the default for those that no channel-specific
// (non-"*") rule matches; as public_channels_always it covers all of them.
type PublicChannelRule struct {
	Read  []string `json:"read,omitempty"`
	Write []string `json:"write,omitempty"`
}

const (
	keyPublicAlways  = "public_channels_always"
	keyStrictSenders = "strict_senders"
)

// list returns the principals for "read" or "write", none for other actions.
func (r *PublicChannelRule) list(action string) []string {
	switch {
	case r == nil:
		return nil
	case action == "read":
		return r.Read
	case action == "write":
		return r.Write
	}
	return nil
}

var defaultPublicChannelGroups = []string{
	"group:admin",
	"group:human",
	"group:agent-operations",
	"group:agent-build",
}

// Principals in group members and in channel / public_channels rules are exact
// subjects or usernames, "group:<name>" or "team:<slug>" (a Hive team) references
// (rules only, so a team can never confer a group or role), or a trailing-"*"
// prefix such as "local-worker-*" matched against the username only. A bare "*"
// means everyone and is valid in channel and public_channels rules only, not in
// public_channels_always, where it would undo every restriction. The
// username of an external person never counts (see Person.GrantName).

// ChannelRule grants read, write, share, or manage access for channels matching a glob pattern.
type ChannelRule struct {
	Channel string   `json:"channel"`
	Read    []string `json:"read,omitempty"`
	Write   []string `json:"write,omitempty"`
	// Share allows public share links for the channel's files. It is a protected
	// right of its own: Manage, which delegated admins may grant, doesn't give it.
	Share  []string `json:"share,omitempty"`
	Manage []string `json:"manage,omitempty"`
}

// Parse parses and validates a HuJSON or JSON policy document.
// Unknown top-level keys (such as configuration sections for other services)
// are ignored, while groups and channels are decoded strictly.
func Parse(data []byte) (*Policy, error) {
	p, issues, err := ParseDraft(data)
	if err != nil {
		return nil, err
	}
	if err := firstError(issues); err != nil {
		return nil, err
	}
	return p, nil
}

// ParseDraft is Parse that returns what is wrong with the rules and tests of
// the shared contract as issues, so that a caller can still inspect them.
func ParseDraft(data []byte) (*Policy, []ValidationIssue, error) {
	p, err := parseDocument(data)
	if err != nil {
		return nil, nil, err
	}
	return p, p.ruleIssues(), nil
}

func parseDocument(data []byte) (*Policy, error) {
	std, err := hujson.Standardize(slices.Clone(data)) // it blanks comments in place
	if err != nil {
		return nil, fmt.Errorf("standardize hujson: %w", err)
	}

	var top map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(std))
	if err := dec.Decode(&top); err != nil {
		return nil, fmt.Errorf("decode policy: %w", err)
	}
	if top == nil {
		return nil, fmt.Errorf("decode policy: expected JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("decode policy: trailing JSON content")
	}

	var p Policy
	if rawGroups, ok := top["groups"]; ok && !bytes.Equal(bytes.TrimSpace(rawGroups), []byte("null")) {
		gDec := json.NewDecoder(bytes.NewReader(rawGroups))
		gDec.DisallowUnknownFields()
		if err := gDec.Decode(&p.Groups); err != nil {
			return nil, fmt.Errorf("decode policy groups: %w", err)
		}
	}
	if p.Groups == nil {
		p.Groups = make(map[string][]string)
	}

	if rawChannels, ok := top["channels"]; ok && !bytes.Equal(bytes.TrimSpace(rawChannels), []byte("null")) {
		cDec := json.NewDecoder(bytes.NewReader(rawChannels))
		cDec.DisallowUnknownFields()
		if err := cDec.Decode(&p.Channels); err != nil {
			return nil, fmt.Errorf("decode policy channels: %w", err)
		}
	}

	if rawPub, ok := top["public_channels"]; ok && !bytes.Equal(bytes.TrimSpace(rawPub), []byte("null")) {
		pubDec := json.NewDecoder(bytes.NewReader(rawPub))
		pubDec.DisallowUnknownFields()
		var rule PublicChannelRule
		if err := pubDec.Decode(&rule); err != nil {
			return nil, fmt.Errorf("decode policy public_channels: %w", err)
		}
		p.PublicChannels = &rule
	}

	if raw, ok := top[keyPublicAlways]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var rule PublicChannelRule
		if err := dec.Decode(&rule); err != nil {
			return nil, fmt.Errorf("decode policy %s: %w", keyPublicAlways, err)
		}
		p.PublicAlways = &rule
	}

	if rawHandles, ok := top["handles"]; ok && !bytes.Equal(bytes.TrimSpace(rawHandles), []byte("null")) {
		hDec := json.NewDecoder(bytes.NewReader(rawHandles))
		hDec.DisallowUnknownFields()
		if err := hDec.Decode(&p.Handles); err != nil {
			return nil, fmt.Errorf("decode policy handles: %w", err)
		}
	}

	if rawAuto, ok := top["autocomplete"]; ok && !bytes.Equal(bytes.TrimSpace(rawAuto), []byte("null")) {
		aDec := json.NewDecoder(bytes.NewReader(rawAuto))
		aDec.DisallowUnknownFields()
		var rule AutocompleteRule
		if err := aDec.Decode(&rule); err != nil {
			return nil, fmt.Errorf("decode policy autocomplete: %w", err)
		}
		if err := rule.validate(); err != nil {
			return nil, err
		}
		p.Autocomplete = &rule
	}

	if rawWake, ok := top["wake"]; ok && !bytes.Equal(bytes.TrimSpace(rawWake), []byte("null")) {
		wDec := json.NewDecoder(bytes.NewReader(rawWake))
		wDec.DisallowUnknownFields()
		var rule WakeRule
		if err := wDec.Decode(&rule); err != nil {
			return nil, fmt.Errorf("decode policy wake: %w", err)
		}
		p.Wake = &rule
	}

	if rawPrompts, ok := top["prompts"]; ok && !bytes.Equal(bytes.TrimSpace(rawPrompts), []byte("null")) {
		pDec := json.NewDecoder(bytes.NewReader(rawPrompts))
		pDec.DisallowUnknownFields()
		var rule PromptRule
		if err := pDec.Decode(&rule); err != nil {
			return nil, fmt.Errorf("decode policy prompts: %w", err)
		}
		p.Prompts = &rule
	}

	// An empty dms list is a rule of its own: only teammates may message each
	// other. It must not read as "no dms section".
	if rawDMs, ok := top["dms"]; ok && !bytes.Equal(bytes.TrimSpace(rawDMs), []byte("null")) {
		dDec := json.NewDecoder(bytes.NewReader(rawDMs))
		dDec.DisallowUnknownFields()
		if err := dDec.Decode(&p.DMs); err != nil {
			return nil, fmt.Errorf("decode policy dms: %w", err)
		}
	}

	if raw, ok := top[keyAgentDMs]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		aDec := json.NewDecoder(bytes.NewReader(raw))
		aDec.DisallowUnknownFields()
		if err := aDec.Decode(&p.AgentDMs); err != nil {
			return nil, fmt.Errorf("decode policy %s: %w", keyAgentDMs, err)
		}
	}

	if raw, ok := top[keyStrictSenders]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := json.Unmarshal(raw, &p.StrictSenders); err != nil {
			return nil, fmt.Errorf("decode policy %s: %w", keyStrictSenders, err)
		}
	}

	if rawDir, ok := top["directory"]; ok && !bytes.Equal(bytes.TrimSpace(rawDir), []byte("null")) {
		dDec := json.NewDecoder(bytes.NewReader(rawDir))
		dDec.DisallowUnknownFields()
		var rule DirectoryRule
		if err := dDec.Decode(&rule); err != nil {
			return nil, fmt.Errorf("decode policy directory: %w", err)
		}
		p.Directory = &rule
	}
	for key, dst := range map[string]any{keyRules: &p.Rules, keyTests: &p.Tests} {
		if raw, ok := top[key]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			sDec := json.NewDecoder(bytes.NewReader(raw))
			sDec.DisallowUnknownFields()
			if err := sDec.Decode(dst); err != nil {
				return nil, fmt.Errorf("decode policy %s: %w", key, err)
			}
		}
	}
	if err := p.validatePrincipals(); err != nil {
		return nil, err
	}

	for i, rule := range p.Handles {
		if strings.TrimSpace(rule.Handle) == "" {
			return nil, fmt.Errorf("handle rule %d: handle pattern is required", i)
		}
		if _, err := path.Match(rule.Handle, "probe"); err != nil {
			return nil, fmt.Errorf("handle rule %d (%q): invalid glob pattern: %w", i, rule.Handle, err)
		}
		for _, entry := range rule.Claim {
			if strings.HasPrefix(entry, "group:") || strings.HasPrefix(entry, teamPrefix) || entry == "*" {
				continue
			}
			if _, err := path.Match(entry, "probe"); err != nil {
				return nil, fmt.Errorf("handle rule %d (%q): invalid claim pattern %q: %w", i, rule.Handle, entry, err)
			}
		}
	}

	for i, rule := range p.Channels {
		if strings.TrimSpace(rule.Channel) == "" {
			return nil, fmt.Errorf("channel rule %d: channel pattern is required", i)
		}
		if _, err := path.Match(rule.Channel, "probe"); err != nil {
			return nil, fmt.Errorf("channel rule %d (%q): invalid glob pattern: %w", i, rule.Channel, err)
		}
	}

	return &p, nil
}

// validatePrincipals rejects wildcard principals that would otherwise be
// silently inert or grant more than intended. Handle claim entries are globs
// and are validated separately.
func (p *Policy) validatePrincipals() error {
	groupNames := make([]string, 0, len(p.Groups))
	for name := range p.Groups {
		groupNames = append(groupNames, name)
	}
	sort.Strings(groupNames)
	for _, name := range groupNames {
		for _, m := range p.Groups[name] {
			if strings.HasPrefix(m, teamPrefix) {
				return fmt.Errorf("group %q: %q is not allowed: teams cannot be members of groups", name, m)
			}
			if !strings.Contains(m, "*") {
				continue
			}
			if name == "super_admin" {
				return fmt.Errorf("group %q: wildcard member %q is not allowed", name, m)
			}
			if _, ok := principalPrefix(m); !ok || strings.HasPrefix(m, "group:") {
				return fmt.Errorf("group %q: invalid member %q: only a single trailing \"*\" after a non-empty prefix is allowed", name, m)
			}
		}
	}

	check := func(where string, principals []string) error {
		for _, entry := range principals {
			if err := checkTeamEntry(where, entry); err != nil {
				return err
			}
			if entry == "*" || !strings.Contains(entry, "*") {
				continue
			}
			if _, ok := principalPrefix(entry); !ok || strings.HasPrefix(entry, "group:") {
				return fmt.Errorf("%s: invalid principal %q: only \"*\" or a single trailing \"*\" after a non-empty prefix is allowed", where, entry)
			}
		}
		return nil
	}
	for i, rule := range p.Channels {
		where := fmt.Sprintf("channel rule %d (%q)", i, rule.Channel)
		for _, list := range [][]string{rule.Read, rule.Write, rule.Share, rule.Manage} {
			if err := check(where, list); err != nil {
				return err
			}
		}
	}
	for i, rule := range p.Handles {
		for _, entry := range rule.Claim {
			if err := checkTeamEntry(fmt.Sprintf("handle rule %d (%q)", i, rule.Handle), entry); err != nil {
				return err
			}
		}
	}
	if p.PublicChannels != nil {
		for _, list := range [][]string{p.PublicChannels.Read, p.PublicChannels.Write} {
			if err := check("public_channels", list); err != nil {
				return err
			}
		}
	}
	if p.PublicAlways != nil {
		list := slices.Concat(p.PublicAlways.Read, p.PublicAlways.Write)
		if slices.Contains(list, "*") {
			return fmt.Errorf("%s: \"*\" is not allowed: it would open every public channel to everyone, outside users included", keyPublicAlways)
		}
		if err := check(keyPublicAlways, list); err != nil {
			return err
		}
	}
	if p.Wake != nil {
		if err := p.Wake.validate(); err != nil {
			return err
		}
	}
	if p.Prompts != nil {
		if err := p.Prompts.validate(); err != nil {
			return err
		}
	}
	return validatePeople(p, check)
}

// checkTeamEntry rejects "team:" principals that name no single team.
func checkTeamEntry(where, entry string) error {
	slug, ok := strings.CutPrefix(entry, teamPrefix)
	if ok && (slug == "" || strings.ContainsAny(slug, "*?[ \t\r\n")) {
		return fmt.Errorf("%s: invalid principal %q: want team:<slug> without wildcards", where, entry)
	}
	return nil
}

// principalPrefix returns the prefix of a "prefix*" principal.
func principalPrefix(entry string) (string, bool) {
	prefix, found := strings.CutSuffix(entry, "*")
	if !found || prefix == "" || strings.Contains(prefix, "*") {
		return "", false
	}
	return prefix, true
}

// matchesMember reports whether a single non-group principal entry names the
// caller. Prefix entries match the username only, never the external subject.
// An external caller is only ever named by its subject.
func matchesMember(entry string, who Person) bool {
	username := who.GrantName()
	if prefix, ok := principalPrefix(entry); ok {
		return strings.HasPrefix(username, prefix)
	}
	return (who.Subject != "" && entry == who.Subject) || (username != "" && entry == username)
}

// LoadFile reads, parses, and validates a policy file from disk.
func LoadFile(filePath string) (*Policy, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read policy file %s: %w", filePath, err)
	}
	return Parse(data)
}

// EffectiveGroups returns the deduplicated, sorted union of tokenGroups and any
// policy groups that list the caller as a member. It describes the
// caller; rights are decided by ordinaryGroups and protectedGroups.
func (p *Policy) EffectiveGroups(who Person, tokenGroups []string) []string {
	set := make(map[string]struct{}, len(tokenGroups))
	for _, g := range tokenGroups {
		if g != "" {
			set[g] = struct{}{}
		}
	}
	if p != nil {
		for groupName, members := range p.Groups {
			for _, m := range members {
				if matchesMember(m, who) {
					set[groupName] = struct{}{}
					break
				}
			}
		}
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for g := range set {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

// IsUUID reports whether s parses as a valid UUID.
func IsUUID(s string) bool {
	_, err := uuid.Parse(strings.TrimSpace(s))
	return err == nil
}

// CanChannel reports whether the caller is allowed to perform action ("read",
// "write", "share", or "manage") on channelRef (either a channel UUID or name).
// Default is deny if no rule matches.
func (p *Policy) CanChannel(caller Person, channelRef, action string) bool {
	return p.CanChannelRef(caller, channelRef, channelRef, action)
}

// CanChannelRef reports whether the caller is allowed to perform action ("read",
// "write", "share", or "manage") on a channel identified by immutable channelUUID and/or
// mutable channelName. Default is deny if no rule matches.
//
// Matching precedence per rule:
//   - "*" matches every channel.
//   - A UUID rule matches only when channelUUID matches case-insensitively.
//   - A non-UUID rule matches channelName via path.Match globbing (legacy compatibility).
//
// Login-token groups count for read and write only. Share and manage are
// protected rights, which need a group the policy defines or Sharkfin granted.
func (p *Policy) CanChannelRef(caller Person, channelUUID, channelName, action string) bool {
	if p == nil {
		return false
	}
	if p.HoldsEverything(caller) {
		return true
	}

	groups := p.protectedGroups(caller)
	if action == "read" || action == "write" {
		groups = p.ordinaryGroups(caller)
	}

	for _, rule := range p.Channels {
		if !ruleMatchesChannel(rule.Channel, channelUUID, channelName) {
			continue
		}
		var principals []string
		switch action {
		case "read":
			principals = rule.Read
		case "write":
			principals = rule.Write
		case "share":
			principals = rule.Share
		case "manage":
			principals = rule.Manage
		default:
			return false
		}
		if p.matchesPrincipal(principals, caller, groups) {
			return true
		}
	}
	return false
}

// HasExplicitChannelRule reports whether the policy contains any channel-specific
// rule (i.e., a rule whose pattern is not the global wildcard "*") matching
// channelUUID or channelName.
func (p *Policy) HasExplicitChannelRule(channelUUID, channelName string) bool {
	if p == nil {
		return false
	}
	for _, rule := range p.Channels {
		if rule.Channel == "*" {
			continue
		}
		if ruleMatchesChannel(rule.Channel, channelUUID, channelName) {
			return true
		}
	}
	return false
}

// CanChannelAccess reports whether the caller is allowed to perform action ("read",
// "write", "share", or "manage") on a channel, factoring in public_channels_always
// for every public channel, and public-channel fallback for those not governed by an
// explicit channel-specific (non-"*") policy rule.
func (p *Policy) CanChannelAccess(caller Person, channelUUID, channelName string, isPublic bool, action string) bool {
	if p == nil {
		return false
	}
	if p.CanChannelRef(caller, channelUUID, channelName, action) {
		return true
	}
	if !isPublic || (action != "read" && action != "write") {
		return false
	}
	if p.matchesPrincipal(p.PublicAlways.list(action), caller, p.ordinaryGroups(caller)) {
		return true
	}
	if p.HasExplicitChannelRule(channelUUID, channelName) {
		return false
	}

	principals := defaultPublicChannelGroups
	if p.PublicChannels != nil {
		if action == "read" {
			principals = p.PublicChannels.Read
		} else {
			principals = p.PublicChannels.Write
		}
	}
	return p.matchesPrincipal(principals, caller, p.ordinaryGroups(caller))
}

// PublicRules returns the principals that may read and write in a public channel
// called name that has no rule of its own. ok is false when it has one, so that
// it wouldn't be open to everyone in the fort. Without a policy it is ["*"].
func (p *Policy) PublicRules(name string) (read, write []string, ok bool) {
	if p == nil {
		return []string{"*"}, []string{"*"}, true
	}
	if p.HasExplicitChannelRule("", name) {
		return nil, nil, false
	}
	read, write = defaultPublicChannelGroups, defaultPublicChannelGroups
	if p.PublicChannels != nil {
		read, write = p.PublicChannels.Read, p.PublicChannels.Write
	}
	for _, r := range p.Channels {
		if r.Channel == "*" {
			read, write = slices.Concat(read, r.Read), slices.Concat(write, r.Write)
		}
	}
	if r := p.PublicAlways; r != nil {
		read, write = slices.Concat(read, r.Read), slices.Concat(write, r.Write)
	}
	return read, write, true
}

func ruleMatchesChannel(pattern, channelUUID, channelName string) bool {
	if pattern == "*" {
		return true
	}
	if IsUUID(pattern) {
		return channelUUID != "" && strings.EqualFold(pattern, channelUUID)
	}
	if channelName == "" {
		return false
	}
	matched, err := path.Match(pattern, channelName)
	return err == nil && matched
}

// matchesPrincipal reports whether any entry names the caller, one of the
// groups in groupSet, or a Hive team the caller belongs to. Teams are never
// looked up in groupSet, which may contain groups asserted by login tokens.
func (p *Policy) matchesPrincipal(principals []string, who Person, groupSet map[string]struct{}) bool {
	for _, entry := range principals {
		if entry == "*" {
			return true
		}
		if strings.HasPrefix(entry, "group:") {
			if _, ok := groupSet[strings.TrimPrefix(entry, "group:")]; ok {
				return true
			}
			continue
		}
		if slug, ok := strings.CutPrefix(entry, teamPrefix); ok {
			if p.teams != nil && p.teams.InTeam(slug, who.Subject, who.GrantName()) {
				return true
			}
			continue
		}
		if matchesMember(entry, who) {
			return true
		}
	}
	return false
}

// IsSuperAdmin reports whether the caller holds the super_admin group through
// the policy or a grant of Sharkfin's own, never through a login token. A rule
// that gives sharkfin:policy:admin doesn't count here: see ManagesSuperAdmins.
func (p *Policy) IsSuperAdmin(caller Person) bool {
	if p == nil {
		return false
	}
	_, ok := p.protectedGroups(caller)["super_admin"]
	return ok
}

// HoldsEverything reports whether the caller is an administrator: in the
// super_admin or admin group, or given sharkfin:policy:admin or
// sharkfin:policy:delegate by a rule. They have every capability that needn't be
// granted by name, also ones that a later version adds. The only difference
// between the two tiers is that an admin can't make or unmake super admins (see
// Holds). It is false for accounts of additional OIDC issuers, which can't be
// super admins either and have only what the rules give them.
func (p *Policy) HoldsEverything(caller Person) bool {
	return len(p.adminSources(caller, false)) > 0
}

// adminSources returns what makes the caller an administrator, or with super a
// super admin: an administrative group, or else the rules that give
// sharkfin:policy:admin or sharkfin:policy:delegate. It must not use Holds, which
// asks it.
func (p *Policy) adminSources(caller Person, super bool) []GrantSource {
	if p == nil {
		return nil
	}
	if p.IsSuperAdmin(caller) {
		return []GrantSource{groupSource(domain.RoleSuperAdmin)}
	}
	if caller.External {
		return nil
	}
	if _, ok := p.protectedGroups(caller)[domain.RoleAdmin]; ok && !super {
		return []GrantSource{groupSource(domain.RoleAdmin)}
	}
	if p.rulesPending {
		return nil
	}
	s := Subject{Person: caller}
	sources := p.ruleSources(s, FindCapability(CapPolicyAdmin), nil, false)
	if !super {
		sources = append(sources, p.ruleSources(s, FindCapability(CapPolicyDelegate), nil, false)...)
	}
	return sources
}

// WithPendingRules returns p as it is while the database roles still decide.
// Its rules then make no administrators, which would open every channel to them
// before the activation.
func (p *Policy) WithPendingRules() *Policy { return p.withPending(true) }

func (p *Policy) withPending(pending bool) *Policy {
	if p == nil || p.rulesPending == pending {
		return p
	}
	cp := *p
	cp.rulesPending = pending
	return &cp
}

// ManagesSuperAdmins reports whether the caller may make and unmake super
// admins, which is what makes them one.
func (p *Policy) ManagesSuperAdmins(caller Person) bool {
	return p.Holds(Subject{Person: caller}, CapPolicyAdmin, nil)
}

// ResolvedRole maps effective groups (or fallback identityType) to Sharkfin's
// built-in RBAC role name ("super_admin", "admin", "agent", "bot", or "user").
// Login-token groups and the identityType choose between the last three only.
//
// Whom a rule makes an administrator is "admin", since the stored role decides
// which channels queries look in. It is never "super_admin", which would stay
// when the rules are deactivated; the rule itself gives the rest. Neither
// counts through a team, because nothing updates the role when somebody leaves.
func (p *Policy) ResolvedRole(caller Person, identityType string) string {
	protected := p.protectedGroups(caller)
	if _, ok := protected["super_admin"]; ok {
		return "super_admin"
	}
	if _, ok := protected["admin"]; ok {
		return "admin"
	}
	if p != nil && p.WithTeams(nil).HoldsEverything(caller) {
		return domain.RoleAdmin
	}
	groupSet := p.ordinaryGroups(caller)
	if _, ok := groupSet["agent-operations"]; ok {
		return "agent"
	}
	if _, ok := groupSet["agent-build"]; ok {
		return "agent"
	}
	if _, ok := groupSet["human"]; ok {
		return "user"
	}

	return domain.RoleForIdentityType(identityType)
}

// HasAnyAccess reports whether the caller is an administrator, has at least one
// group membership or is directly named (or wildcarded, or named through a team) in any channel
// rule or public_channels_always, or belongs to a team listed in public_channels.
func (p *Policy) HasAnyAccess(caller Person) bool {
	if p == nil || p.denyAll {
		return false
	}
	if len(p.ordinaryGroups(caller)) > 0 || p.HoldsEverything(caller) {
		return true
	}
	emptyGroups := map[string]struct{}{}
	for _, rule := range p.Channels {
		if p.matchesPrincipal(rule.Read, caller, emptyGroups) ||
			p.matchesPrincipal(rule.Write, caller, emptyGroups) ||
			p.matchesPrincipal(rule.Share, caller, emptyGroups) ||
			p.matchesPrincipal(rule.Manage, caller, emptyGroups) {
			return true
		}
	}
	if p.matchesPrincipal(p.PublicAlways.list("read"), caller, emptyGroups) ||
		p.matchesPrincipal(p.PublicAlways.list("write"), caller, emptyGroups) {
		return true
	}
	if p.PublicChannels != nil && p.teams != nil {
		for _, entry := range slices.Concat(p.PublicChannels.Read, p.PublicChannels.Write) {
			if slug, ok := strings.CutPrefix(entry, teamPrefix); ok && p.teams.InTeam(slug, caller.Subject, caller.GrantName()) {
				return true
			}
		}
	}
	return false
}

// DefaultHandleClaimPattern returns the username glob allowed to claim a
// handle when no policy handle rule matches it: the project's own agents,
// e.g. "agent-sharkfin-*" for @sharkfin.
func DefaultHandleClaimPattern(handle string) string {
	return "agent-" + handle + "-*"
}

// CanClaimHandle reports whether the caller may claim the exclusive handle.
// The first rule whose Handle glob matches decides. With no matching rule (or
// a nil policy) only usernames matching DefaultHandleClaimPattern may claim.
// Super-admin/admin overrides are applied by the caller. External callers never
// may.
func (p *Policy) CanClaimHandle(caller Person, handle string) bool {
	if caller.External {
		return false
	}
	if p != nil {
		for _, rule := range p.Handles {
			if ok, err := path.Match(rule.Handle, handle); err != nil || !ok {
				continue
			}
			if p.matchesPrincipal(rule.Claim, caller, p.ordinaryGroups(caller)) {
				return true
			}
			for _, entry := range rule.Claim {
				if strings.HasPrefix(entry, "group:") || strings.HasPrefix(entry, teamPrefix) || !strings.ContainsAny(entry, "*?[") {
					continue
				}
				if ok, err := path.Match(entry, caller.Username); err == nil && ok {
					return true
				}
			}
			return false
		}
	}
	ok, err := path.Match(DefaultHandleClaimPattern(handle), caller.Username)
	return err == nil && ok
}
