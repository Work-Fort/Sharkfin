// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"github.com/tailscale/hujson"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	actionWakeSubscribe = "wake_subscribe"
	actionWakeTrigger   = "wake_trigger"
	actionResolvePrompt = "resolve_prompt"
	actionDM            = "dm"
	actionAsk           = "ask"
	actionAskUntargeted = "ask_untargeted"
	actionDirectory     = "directory"
)

// TestSuite represents a HuJSON/JSON file containing policy assertion test cases.
type TestSuite struct {
	Tests []TestCase `json:"tests"`
}

// TestCase defines a single authorization check against a Policy.
type TestCase struct {
	Name     string `json:"name"`
	Subject  string `json:"subject,omitempty"`
	Username string `json:"username,omitempty"`
	// External makes the caller a user of an additional OIDC issuer. A subject
	// with the principal prefix of one does too.
	External bool `json:"external,omitempty"`
	// Type is the caller's identity type: user (the default), agent or service.
	Type string `json:"type,omitempty"`
	// Groups are login-token groups, which never give a protected right.
	Groups []string `json:"groups,omitempty"`
	// Scopes are the scopes of the caller's API key.
	Scopes      []string `json:"scopes,omitempty"`
	ChannelUUID string   `json:"channel_uuid,omitempty"`
	Channel     string   `json:"channel"`
	Public      bool     `json:"public,omitempty"`
	Action      string   `json:"action"` // read, write, share, manage, wake_subscribe, wake_trigger, resolve_prompt, dm, ask, ask_untargeted or directory
	// Target is the username the caller messages or names in a card (actions dm and ask only).
	Target string `json:"target,omitempty"`
	// TargetType is the identity type of the target. dm needs it when the caller
	// is an agent, for which it decides.
	TargetType string `json:"target_type,omitempty"`
	Expect     string `json:"expect"` // "allow" or "deny"
}

// TestResult captures the outcome of running one TestCase.
type TestResult struct {
	Name   string
	Passed bool
	Got    string
	Want   string
}

// RunTests parses testData (HuJSON/JSON) and evaluates every TestCase against pol.
// outside lists the prefixes of the additional OIDC issuers, if any.
func RunTests(pol *Policy, testData []byte, outside ...OutsidePrefixes) ([]TestResult, error) {
	if pol == nil {
		return nil, fmt.Errorf("policy is nil")
	}
	std, err := hujson.Standardize(bytes.Clone(testData))
	if err != nil {
		return nil, fmt.Errorf("standardize test suite hujson: %w", err)
	}

	var suite TestSuite
	dec := json.NewDecoder(bytes.NewReader(std))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&suite); err != nil {
		return nil, fmt.Errorf("decode test suite: %w", err)
	}

	results := make([]TestResult, 0, len(suite.Tests))
	for i, tc := range suite.Tests {
		switch tc.Action {
		case "read", "write", "share", "manage", actionWakeSubscribe, actionWakeTrigger, actionResolvePrompt, actionDirectory, actionAskUntargeted:
		case actionDM, actionAsk:
			if tc.Target == "" {
				return nil, fmt.Errorf("test %d (%q): action %s needs a target", i, tc.Name, tc.Action)
			}
		default:
			return nil, fmt.Errorf("test %d (%q): invalid action %q (want read, write, share, manage, wake_subscribe, wake_trigger, resolve_prompt, dm, ask, ask_untargeted or directory)", i, tc.Name, tc.Action)
		}
		for _, kind := range []string{tc.Type, tc.TargetType} {
			if kind == "" {
				continue
			}
			if err := domain.ValidateIdentityType(kind); err != nil {
				return nil, fmt.Errorf("test %d (%q): %w", i, tc.Name, err)
			}
		}
		if tc.Action == actionDM && tc.Type == domain.IdentityTypeAgent && tc.TargetType == "" {
			return nil, fmt.Errorf("test %d (%q): action dm of an agent needs a target_type", i, tc.Name)
		}
		if tc.Expect != "allow" && tc.Expect != "deny" {
			return nil, fmt.Errorf("test %d (%q): invalid expect %q (want allow or deny)", i, tc.Name, tc.Expect)
		}
		channelUUID := tc.ChannelUUID
		if channelUUID == "" {
			channelUUID = tc.Channel
		}
		target := Person{Username: tc.Target, Type: tc.TargetType}
		caller := Person{Subject: tc.Subject, Username: tc.Username, Type: tc.Type, TokenGroups: tc.Groups, Granted: tc.Scopes, External: tc.External || isOutsideSubject(tc.Subject, outside)}
		var allowed bool
		switch tc.Action {
		case actionWakeSubscribe:
			allowed = pol.CanSubscribeWake(caller)
		case actionWakeTrigger:
			allowed = pol.CanTriggerWake(caller)
		case actionResolvePrompt:
			allowed = pol.CanResolvePrompt(caller)
		case actionDM:
			allowed = pol.CanMessage(caller, target)
		case actionAsk:
			allowed = pol.CanAsk(caller, target)
		case actionAskUntargeted:
			allowed = pol.CanAskUntargeted(caller)
		case actionDirectory:
			allowed = pol.CanReadDirectory(caller)
		default:
			allowed = pol.CanChannelAccess(caller, channelUUID, tc.Channel, tc.Public, tc.Action)
		}
		got := "deny"
		if allowed {
			got = "allow"
		}
		results = append(results, TestResult{
			Name:   tc.Name,
			Passed: got == tc.Expect,
			Got:    got,
			Want:   tc.Expect,
		})
	}
	return results, nil
}

// RunTestsFile reads a test suite file from disk and evaluates it against pol.
func RunTestsFile(pol *Policy, testFilePath string, outside ...OutsidePrefixes) ([]TestResult, error) {
	data, err := os.ReadFile(testFilePath)
	if err != nil {
		return nil, fmt.Errorf("read policy tests %s: %w", testFilePath, err)
	}
	return RunTests(pol, data, outside...)
}
