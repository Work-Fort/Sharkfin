// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"encoding/json"
	"maps"
	"slices"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// This file is the wire adapter: it translates to and from workfort.policy.v1
// for the REST API. No other file of the package may import generated types;
// TestNothingGoesAroundThePorts checks that.

func protoList[T, M any](list []T, convert func(T) M) []M {
	if list == nil {
		return nil
	}
	out := make([]M, len(list))
	for i, v := range list {
		out[i] = convert(v)
	}
	return out
}

func grantProto(g Grant) *policyv1.Grant {
	return &policyv1.Grant{Permission: g.Permission, Scope: g.Scope}
}

func sourceProto(s GrantSource) *policyv1.GrantSource {
	return &policyv1.GrantSource{Kind: s.Kind, Rule: s.Rule, MatchedPrincipal: s.MatchedPrincipal, Grant: grantProto(s.Grant)}
}

func ruleProto(r Rule) *policyv1.Rule {
	return &policyv1.Rule{Id: r.ID, Description: r.Description, Principals: r.Principals, Grants: protoList(r.Capabilities, grantProto)}
}

// Proto returns the wire form of a decision.
func (d *EvalDecision) Proto() *policyv1.EvalDecision {
	return &policyv1.EvalDecision{
		Principal: d.Principal, Permission: d.Permission, Allowed: d.Allowed,
		Sources: protoList(d.Sources, sourceProto), DeniedReason: d.DeniedReason,
	}
}

// IssuesProto returns the wire form of issues.
func IssuesProto(issues []ValidationIssue) []*policyv1.ValidationIssue {
	return protoList(issues, func(i ValidationIssue) *policyv1.ValidationIssue {
		return &policyv1.ValidationIssue{Severity: i.Severity, Code: i.Code, Path: i.Path, Message: i.Message}
	})
}

// AssertionsProto returns the wire form of test results.
func AssertionsProto(results []AssertionResult) []*policyv1.AssertionResult {
	return protoList(results, func(r AssertionResult) *policyv1.AssertionResult {
		return &policyv1.AssertionResult{
			TestIndex: uint32(r.TestIndex), TestName: r.TestName, Principal: r.Principal, Resource: r.Resource, Permission: r.Permission,
			WantAllowed: r.WantAllowed, Allowed: r.Allowed, Passed: r.Passed, Sources: protoList(r.Sources, sourceProto),
		}
	})
}

// Shared returns the structured form of the policy.
func (p *Policy) Shared() (*policyv1.Policy, error) {
	out := &policyv1.Policy{Rules: protoList(p.sharedRules(), ruleProto)}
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
	if p.PublicAlways != nil {
		settings[keyPublicAlways] = p.PublicAlways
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
	// The omitempty of the types would turn an empty list into a missing one.
	if p.AgentDMs != nil {
		settings[keyAgentDMs] = p.AgentDMs
	}
	if p.StrictSenders != nil {
		settings[keyStrictSenders] = p.StrictSenders
	}
	if r := p.Prompts; r != nil {
		prompts := map[string]any{}
		if r.Resolvers != nil {
			prompts["resolvers"] = r.Resolvers
		}
		if r.Ask != nil {
			prompts["ask"] = r.Ask
		}
		if r.Untargeted != nil {
			prompts["untargeted"] = r.Untargeted
		}
		if len(prompts) > 0 {
			settings[sectionPrompts] = prompts
		}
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

// ApplyShared writes a structured draft into the document raw, whose parsed
// form is p. See applyDraft.
func (p *Policy) ApplyShared(raw []byte, draft *policyv1.Policy) ([]byte, uint32, []ValidationIssue, error) {
	in := structured{bundles: len(draft.GetBundleAssignments()) > 0}
	for _, r := range draft.GetRules() {
		rule := Rule{ID: r.GetId(), Description: r.GetDescription(), Principals: r.GetPrincipals()}
		for _, g := range r.GetGrants() {
			rule.Capabilities = append(rule.Capabilities, Grant{Permission: g.GetPermission(), Scope: g.GetScope()})
		}
		in.rules = append(in.rules, rule)
	}
	for _, g := range draft.GetGroups() {
		in.groups = append(in.groups, draftGroup{g.GetName(), g.GetMembers()})
	}
	for _, t := range draft.GetTests() {
		in.tests = append(in.tests, AssertionTest{Name: t.GetName(), Principal: t.GetPrincipal(), Resource: t.GetResource(), Allow: t.GetAllow(), Deny: t.GetDeny()})
	}
	return p.applyDraft(raw, in)
}
