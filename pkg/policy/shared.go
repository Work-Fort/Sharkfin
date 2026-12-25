// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"github.com/tailscale/hujson"
	"google.golang.org/protobuf/types/known/structpb"
)

// This file translates between the document and the structured policy of
// workfort.policy.v1.
//
// Entries of the older sections have no id of their own, so they get one from
// their place: "channels/<pattern>/<action>", "handles/<pattern>/claim",
// "dms/<n>", "wake/subscribers", "wake/callers" and "prompts/resolvers". The
// second entry for a pattern is "channels/<pattern>#2". Rules of the
// "sharkfin" section keep theirs.

var channelActions = []string{"read", "write", "share", "manage"}

func (r *ChannelRule) list(action string) *[]string {
	switch action {
	case "read":
		return &r.Read
	case "write":
		return &r.Write
	case "share":
		return &r.Share
	default:
		return &r.Manage
	}
}

func (r ChannelRule) principals(action string) []string { return *r.list(action) }

func numberedIDs(section string, patterns []string) []string {
	count := map[string]int{}
	out := make([]string, len(patterns))
	for i, pattern := range patterns {
		count[pattern]++
		out[i] = section + "/" + pattern
		if n := count[pattern]; n > 1 {
			out[i] = fmt.Sprintf("%s#%d", out[i], n)
		}
	}
	return out
}

func (p *Policy) channelRuleIDs() []string {
	patterns := make([]string, len(p.Channels))
	for i, r := range p.Channels {
		patterns[i] = r.Channel
	}
	return numberedIDs(sectionChannels, patterns)
}

func (p *Policy) handleRuleIDs() []string {
	patterns := make([]string, len(p.Handles))
	for i, r := range p.Handles {
		patterns[i] = r.Handle
	}
	return numberedIDs(sectionHandles, patterns)
}

func (p *Policy) sharedRules() []*policyv1.Rule {
	var out []*policyv1.Rule
	add := func(id, capability string, principals []string, scope map[string]string) {
		out = append(out, &policyv1.Rule{Id: id, Principals: principals, Grants: []*policyv1.Grant{{Permission: capability, Scope: scope}}})
	}
	for i, id := range p.channelRuleIDs() {
		r := p.Channels[i]
		scope := map[string]string{ScopeChannel: r.Channel}
		empty := true
		for _, action := range channelActions {
			if who := r.principals(action); len(who) > 0 {
				empty = false
				add(id+"/"+action, "sharkfin:channel:"+action, who, scope)
			}
		}
		if empty {
			// It grants nothing but still closes a public channel.
			add(id+"/read", CapChannelRead, nil, scope)
		}
	}
	for i, id := range p.handleRuleIDs() {
		add(id+"/claim", CapHandleClaim, p.Handles[i].Claim, map[string]string{ScopeHandle: p.Handles[i].Handle})
	}
	for i, r := range p.DMs {
		rule := &policyv1.Rule{Id: fmt.Sprintf("%s/%d", sectionDMs, i), Principals: r.From}
		for _, to := range r.To {
			rule.Grants = append(rule.Grants, &policyv1.Grant{Permission: CapDMSend, Scope: map[string]string{ScopeTo: to}})
		}
		out = append(out, rule)
	}
	for _, capability := range []string{CapWakeSubscribe, CapWakeTrigger, CapPromptResolve} {
		if id, who := p.namedList(capability); len(who) > 0 {
			add(id, capability, who, nil)
		}
	}
	for _, r := range p.Rules {
		rule := &policyv1.Rule{Id: r.ID, Description: r.Description, Principals: r.Principals}
		for _, g := range r.Capabilities {
			rule.Grants = append(rule.Grants, g.proto())
		}
		out = append(out, rule)
	}
	return out
}

// Shared returns the structured form of the policy.
func (p *Policy) Shared() (*policyv1.Policy, error) {
	out := &policyv1.Policy{Rules: p.sharedRules()}
	for _, name := range slices.Sorted(maps.Keys(p.Groups)) {
		out.Groups = append(out.Groups, &policyv1.Group{Name: name, Members: p.Groups[name]})
	}
	for _, t := range p.Tests {
		out.Tests = append(out.Tests, &policyv1.AssertionTest{Name: t.Name, Principal: t.Principal, Resource: t.Resource, Allow: t.Allow, Deny: t.Deny})
	}
	settings := map[string]any{}
	if p.PublicChannels != nil {
		settings["public_channels"] = p.PublicChannels
	}
	if p.Autocomplete != nil {
		settings["autocomplete"] = p.Autocomplete
	}
	if p.Directory != nil {
		settings["directory"] = p.Directory
	}
	if p.Wake != nil && len(p.Wake.Targets) > 0 {
		settings["wake"] = map[string]any{"targets": p.Wake.Targets}
	}
	if len(settings) > 0 {
		raw, err := json.Marshal(settings)
		if err != nil {
			return nil, err
		}
		out.ServiceSettings = &structpb.Struct{}
		if err := out.ServiceSettings.UnmarshalJSON(raw); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// entry is one element of a list section, with the id its place gives it.
type entry struct {
	id    string
	value any
}

// draftSections are the list sections a structured draft asks for.
type draftSections struct {
	channels, handles, dms, rules []entry
	named                         map[string][]string // by capability
}

func (p *Policy) readDraftRules(rules []*policyv1.Rule) (*draftSections, []*policyv1.ValidationIssue) {
	var issues []*policyv1.ValidationIssue
	out := &draftSections{named: map[string][]string{}}
	channels, handles := map[string]*ChannelRule{}, map[string]*HandleRule{}
	var channelOrder, handleOrder []string

	// Known entries keep their place; the rest follow in the draft's order.
	for _, id := range p.channelRuleIDs() {
		channelOrder = append(channelOrder, id)
	}
	for _, id := range p.handleRuleIDs() {
		handleOrder = append(handleOrder, id)
	}
	seen := map[string]bool{}
	for i, r := range rules {
		where := fmt.Sprintf("rules[%d]", i)
		id := r.GetId()
		if id != "" && seen[id] {
			issues = append(issues, issue("invalid_id", where+".id", "the id %q is used twice", id))
			continue
		}
		seen[id] = true
		if len(r.GetGrants()) == 0 {
			issues = append(issues, issue("unknown_permission", where+".grants", "a rule needs grants"))
			continue
		}
		section, mixed := "", false
		for j, g := range r.GetGrants() {
			c := FindCapability(g.GetPermission())
			s := keyRules
			if c != nil && c.section != "" {
				s = c.section
			}
			if _, scoped := g.GetScope()[ScopeChannel]; scoped && c != nil && c.Name == CapChannelRead {
				s = sectionChannels
			}
			if j > 0 && s != section {
				mixed = true
			}
			section = s
			if c == nil || s == keyRules {
				continue // checked with the document
			}
			for key, value := range g.GetScope() {
				if key != c.ScopeKey {
					issues = append(issues, issue("unknown_scope_key", where, "%s has no scope key %q", c.Name, key))
				} else if value == "" {
					issues = append(issues, issue("invalid_pattern", where, "the scope %q must not be empty", key))
				}
			}
		}
		if mixed {
			issues = append(issues, issue("mixed_sections", where, "put access to channels, handles, direct messages, wake and prompts in rules of their own"))
			continue
		}
		who := slices.Clone(r.GetPrincipals())
		if len(who) == 0 && !strings.HasPrefix(id, sectionChannels+"/") && !strings.HasPrefix(id, sectionHandles+"/") {
			issues = append(issues, issue("empty_principals", where+".principals", "a rule needs principals"))
		}
		if section != keyRules && r.GetDescription() != "" {
			issues = append(issues, warning("description_dropped", where+".description", "rules for %s have no description", section))
		}
		switch section {
		case sectionChannels:
			for j, g := range r.GetGrants() {
				_, _, action, _ := splitPermission(FindCapability(g.GetPermission()).Name)
				pattern := g.GetScope()[ScopeChannel]
				if pattern == "" {
					pattern = "*"
				}
				key := strings.TrimSuffix(id, "/"+action)
				if place := sectionChannels + "/" + pattern; len(r.GetGrants()) != 1 || key == id || (key != place && !strings.HasPrefix(key, place+"#")) {
					if strings.HasPrefix(id, sectionChannels+"/") {
						issues = append(issues, issue("invalid_id", where+".id", "the id %q belongs to another channel or action; leave it out for a new rule", id))
						continue
					}
					key = fmt.Sprintf("new/%d/%s", i, pattern)
				}
				if channels[key] == nil {
					channels[key] = &ChannelRule{Channel: pattern}
					if !slices.Contains(channelOrder, key) {
						channelOrder = append(channelOrder, key)
					}
				}
				list := channels[key].list(action)
				for _, w := range who {
					if j == 0 || !slices.Contains(*list, w) {
						*list = append(*list, w)
					}
				}
			}
		case sectionHandles:
			for _, g := range r.GetGrants() {
				pattern := g.GetScope()[ScopeHandle]
				if pattern == "" {
					pattern = "*"
				}
				key := strings.TrimSuffix(id, "/claim")
				if place := sectionHandles + "/" + pattern; len(r.GetGrants()) != 1 || key == id || (key != place && !strings.HasPrefix(key, place+"#")) {
					if strings.HasPrefix(id, sectionHandles+"/") {
						issues = append(issues, issue("invalid_id", where+".id", "the id %q belongs to another handle; leave it out for a new rule", id))
						continue
					}
					key = fmt.Sprintf("new/%d/%s", i, pattern)
				}
				handles[key] = &HandleRule{Handle: pattern, Claim: who}
				if !slices.Contains(handleOrder, key) {
					handleOrder = append(handleOrder, key)
				}
			}
		case sectionDMs:
			rule := DMRule{From: who}
			for _, g := range r.GetGrants() {
				to := g.GetScope()[ScopeTo]
				if to == "" {
					to = "*"
				}
				rule.To = append(rule.To, to)
			}
			out.dms = append(out.dms, entry{id, rule})
		case sectionWake, sectionPrompts:
			for _, g := range r.GetGrants() {
				name := FindCapability(g.GetPermission()).Name
				for _, w := range who {
					if !slices.Contains(out.named[name], w) {
						out.named[name] = append(out.named[name], w)
					}
				}
			}
		default:
			if id == "" {
				id = fmt.Sprintf("rule-%d", i+1)
				for n := i + 2; slices.ContainsFunc(rules, func(r *policyv1.Rule) bool { return r.GetId() == id }); n++ {
					id = fmt.Sprintf("rule-%d", n)
				}
			}
			rule := Rule{ID: id, Description: r.GetDescription(), Principals: who}
			for _, g := range r.GetGrants() {
				rule.Capabilities = append(rule.Capabilities, Grant{Permission: g.GetPermission(), Scope: g.GetScope()})
			}
			out.rules = append(out.rules, entry{id, rule})
		}
	}
	for _, key := range channelOrder {
		if r := channels[key]; r != nil {
			out.channels = append(out.channels, entry{key, *r})
		}
	}
	for _, key := range handleOrder {
		if r := handles[key]; r != nil {
			out.handles = append(out.handles, entry{key, *r})
		}
	}
	return out, issues
}

// ApplyShared writes a structured draft into the document raw, whose parsed
// form is p. Keys that the structured form doesn't model stay as they are, and
// so do comments on groups and rules that are still there. It returns how many
// comments are lost.
func (p *Policy) ApplyShared(raw []byte, draft *policyv1.Policy) ([]byte, uint32, []*policyv1.ValidationIssue, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	doc, err := hujson.Parse(raw)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("parse policy: %w", err)
	}
	root, ok := doc.Value.(*hujson.Object)
	if !ok {
		return nil, 0, nil, fmt.Errorf("parse policy: expected JSON object")
	}
	sections, issues := p.readDraftRules(draft.GetRules())
	if len(draft.GetBundleAssignments()) > 0 {
		issues = append(issues, issue("unknown_bundle", "bundle_assignments", "Sharkfin does not support shared bundles"))
	}
	groups := make([]entry, 0, len(draft.GetGroups()))
	byName := map[string]bool{}
	for i, g := range draft.GetGroups() {
		if g.GetName() == "" || byName[g.GetName()] {
			issues = append(issues, issue("invalid_id", fmt.Sprintf("groups[%d].name", i), "a group needs a name of its own"))
		}
		byName[g.GetName()] = true
		groups = append(groups, entry{g.GetName(), nonNil(g.GetMembers())})
	}
	if HasErrors(issues) {
		return nil, 0, issues, nil
	}

	before := countComments(&doc)
	editGroups(root, groups)
	ids := func(n int, id func(i int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = id(i)
		}
		return out
	}
	editList(root, sectionChannels, p.channelRuleIDs(), toAny(p.Channels), sections.channels)
	editList(root, sectionHandles, p.handleRuleIDs(), toAny(p.Handles), sections.handles)
	editList(root, sectionDMs, ids(len(p.DMs), func(i int) string { return fmt.Sprintf("%s/%d", sectionDMs, i) }), toAny(p.DMs), sections.dms)
	editList(root, keyRules, ids(len(p.Rules), func(i int) string { return p.Rules[i].ID }), toAny(p.Rules), sections.rules)
	tests := make([]entry, 0, len(draft.GetTests()))
	for _, t := range draft.GetTests() {
		tests = append(tests, entry{t.GetName(), AssertionTest{Name: t.GetName(), Principal: t.GetPrincipal(), Resource: t.GetResource(), Allow: t.GetAllow(), Deny: t.GetDeny()}})
	}
	editList(root, keyTests, ids(len(p.Tests), func(i int) string { return p.Tests[i].Name }), toAny(p.Tests), tests)
	for capability, key := range map[string][2]string{
		CapWakeSubscribe: {sectionWake, "subscribers"}, CapWakeTrigger: {sectionWake, "callers"}, CapPromptResolve: {sectionPrompts, "resolvers"},
	} {
		_, old := p.namedList(capability)
		if slices.Equal(old, sections.named[capability]) {
			continue
		}
		section := member(root, key[0])
		if section == nil || section.Value.Kind() != '{' {
			setMember(root, key[0], hujson.Value{Value: &hujson.Object{}})
			section = member(root, key[0])
		}
		setMember(section.Value.(*hujson.Object), key[1], newValue(nonNil(sections.named[capability])))
	}
	doc.Format()
	after := countComments(&doc)
	return doc.Pack(), uint32(max(before-after, 0)), issues, nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func toAny[T any](list []T) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}

func newValue(v any) hujson.Value {
	raw, err := json.Marshal(v)
	if err == nil {
		var out hujson.Value
		if out, err = hujson.Parse(raw); err == nil {
			return out
		}
	}
	panic(fmt.Sprintf("policy: encode %T: %v", v, err)) // only plain structs and strings get here
}

// member returns the last member with a name, the one a JSON reader uses.
func member(obj *hujson.Object, name string) *hujson.Value {
	for i := len(obj.Members) - 1; i >= 0; i-- {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); ok && lit.String() == name {
			return &obj.Members[i].Value
		}
	}
	return nil
}

func setMember(obj *hujson.Object, name string, v hujson.Value) {
	if old := member(obj, name); old != nil {
		old.Value = v.Value
		return
	}
	obj.Members = append(obj.Members, hujson.ObjectMember{Name: hujson.Value{Value: hujson.String(name)}, Value: v})
}

// splitTrailing splits the text before an element into what still belongs to
// the line of the element before it, and the rest.
func splitTrailing(extra hujson.Extra) (trailing, lead hujson.Extra) {
	if i := bytes.IndexByte(extra, '\n'); i >= 0 {
		return slices.Clone(extra[:i+1]), slices.Clone(extra[i+1:])
	}
	return nil, slices.Clone(extra)
}

// placed is an element with the comments around it.
type placed struct {
	lead, trailing hujson.Extra
	put            func(before hujson.Extra)
}

// layOut writes elements back with their comments. open is the text on the line
// of the opening bracket. It returns the text before the closing one.
func layOut(items []placed, open, closing hujson.Extra) hujson.Extra {
	carry := open
	for _, it := range items {
		it.put(slices.Concat(carry, it.lead))
		carry = it.trailing
	}
	return slices.Concat(carry, closing)
}

// around returns the comments of each element, given the text before each and
// the text before the closing bracket.
func around(before []hujson.Extra, end hujson.Extra) (leads, trailings []hujson.Extra, open, closing hujson.Extra) {
	leads, trailings = make([]hujson.Extra, len(before)), make([]hujson.Extra, len(before))
	for i, extra := range before {
		trailing, lead := splitTrailing(extra)
		leads[i] = lead
		if i == 0 {
			open = trailing
		} else {
			trailings[i-1] = trailing
		}
	}
	if len(before) == 0 {
		return leads, trailings, nil, slices.Clone(end)
	}
	trailings[len(before)-1], closing = splitTrailing(end)
	return leads, trailings, open, closing
}

func editGroups(root *hujson.Object, want []entry) {
	section := member(root, "groups")
	if section == nil || section.Value.Kind() != '{' {
		if len(want) == 0 {
			return
		}
		setMember(root, "groups", hujson.Value{Value: &hujson.Object{}})
		section = member(root, "groups")
	}
	obj := section.Value.(*hujson.Object)
	before := make([]hujson.Extra, len(obj.Members))
	index := map[string]int{}
	for i, m := range obj.Members {
		before[i] = m.Name.BeforeExtra
		index[m.Name.Value.(hujson.Literal).String()] = i
	}
	leads, trailings, open, closing := around(before, obj.AfterExtra)
	// The document's order stays; new groups follow.
	slices.SortStableFunc(want, func(a, b entry) int {
		ia, oka := index[a.id]
		ib, okb := index[b.id]
		switch {
		case oka && okb:
			return ia - ib
		case oka:
			return -1
		case okb:
			return 1
		}
		return 0
	})
	members := make([]hujson.ObjectMember, len(want))
	items := make([]placed, len(want))
	for i, w := range want {
		if old, ok := index[w.id]; ok {
			members[i] = obj.Members[old]
			editMembers(&members[i].Value, w.value.([]string))
			items[i].lead, items[i].trailing = leads[old], trailings[old]
		} else {
			members[i] = hujson.ObjectMember{Name: hujson.Value{Value: hujson.String(w.id)}, Value: newValue(w.value)}
		}
		items[i].put = func(b hujson.Extra) { members[i].Name.BeforeExtra = b }
	}
	obj.AfterExtra = layOut(items, open, closing)
	obj.Members = members
}

// editMembers changes a group's member list, keeping the comments of members
// that stay.
func editMembers(v *hujson.Value, want []string) {
	arr, ok := v.Value.(*hujson.Array)
	if !ok {
		v.Value = newValue(want).Value
		return
	}
	ids := make([]string, len(arr.Elements))
	have := make([]any, len(arr.Elements))
	for i, el := range arr.Elements {
		if lit, ok := el.Value.(hujson.Literal); ok {
			ids[i] = lit.String()
		}
		have[i] = ids[i]
	}
	entries := make([]entry, len(want))
	for i, w := range want {
		entries[i] = entry{w, w}
	}
	editArray(arr, ids, have, entries)
}

func editList(root *hujson.Object, key string, ids []string, have []any, want []entry) {
	section := member(root, key)
	if section == nil || section.Value.Kind() != '[' {
		if len(want) == 0 {
			return
		}
		setMember(root, key, hujson.Value{Value: &hujson.Array{}})
		section = member(root, key)
	}
	editArray(section.Value.(*hujson.Array), ids, have, want)
}

func editArray(arr *hujson.Array, ids []string, have []any, want []entry) {
	before := make([]hujson.Extra, len(arr.Elements))
	index := map[string]int{}
	for i, el := range arr.Elements {
		before[i] = el.BeforeExtra
		index[ids[i]] = i
	}
	leads, trailings, open, closing := around(before, arr.AfterExtra)
	elements := make([]hujson.Value, len(want))
	items := make([]placed, len(want))
	for i, w := range want {
		if old, ok := index[w.id]; ok && w.id != "" {
			elements[i] = arr.Elements[old]
			if !sameJSON(have[old], w.value) {
				elements[i].Value = newValue(w.value).Value
			}
			items[i].lead, items[i].trailing = leads[old], trailings[old]
			delete(index, w.id)
		} else {
			elements[i] = newValue(w.value)
		}
		items[i].put = func(b hujson.Extra) { elements[i].BeforeExtra = b }
	}
	arr.AfterExtra = layOut(items, open, closing)
	arr.Elements = elements
}

func sameJSON(a, b any) bool {
	ra, errA := json.Marshal(a)
	rb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ra, rb)
}

func countComments(v *hujson.Value) int {
	n := 0
	count := func(extra hujson.Extra) {
		for b := []byte(extra); len(b) > 0; {
			switch {
			case bytes.HasPrefix(b, []byte("//")):
				n++
				if i := bytes.IndexByte(b, '\n'); i >= 0 {
					b = b[i:]
				} else {
					b = nil
				}
			case bytes.HasPrefix(b, []byte("/*")):
				n++
				if i := bytes.Index(b[2:], []byte("*/")); i >= 0 {
					b = b[i+4:]
				} else {
					b = nil
				}
			default:
				b = b[1:]
			}
		}
	}
	for x := range v.All() {
		count(x.BeforeExtra)
		count(x.AfterExtra)
		switch t := x.Value.(type) {
		case *hujson.Object:
			count(t.AfterExtra)
		case *hujson.Array:
			count(t.AfterExtra)
		}
	}
	return n
}
