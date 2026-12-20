// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type confCase struct {
	Name    string   `yaml:"name"`
	Catalog any      `yaml:"catalog"`
	Paths   []string `yaml:"catalogPaths"`
	Steps   []struct {
		Messages    []any `yaml:"messages"`
		ExpectError any   `yaml:"expectError"`
	} `yaml:"steps"`
}

// TestConformanceValidatorV10 runs every step of the A2UI project's
// conformance/core/validator_v1_0.yaml (vendored at the commit in
// vendor/VENDORED.md) through Validate.
//
// A step that expects an error must be refused. A step that expects success
// must be accepted, unless Sharkfin refuses it on purpose (a Policy error);
// each such step is logged, with the reason, by -v.
func TestConformanceValidatorV10(t *testing.T) {
	b, err := os.ReadFile("vendor/validator_v1_0.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cases []confCase
	if err := yaml.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 50 {
		t.Fatalf("expected the 50 vendored cases, got %d", len(cases))
	}
	steps, refused := 0, 0
	for _, c := range cases {
		for i, s := range c.Steps {
			steps++
			var msgs []json.RawMessage
			for _, m := range fold(s.Messages) {
				msgs = append(msgs, mustMarshal(normalize(m)))
			}
			_, errs := Validate(msgs, Options{})
			name := fmt.Sprintf("%s#%d", c.Name, i)
			wantErr := s.ExpectError != nil
			switch {
			case wantErr && len(errs) == 0:
				t.Errorf("%s: expected an error, card accepted", name)
			case wantErr && allPolicy(errs):
				t.Logf("expected error, refused by policy only: %s: %s", name, errs[0].Message)
			case !wantErr && len(errs) > 0:
				if !allPolicy(errs) {
					t.Errorf("%s: wrongly refused: %v", name, errs)
					continue
				}
				refused++
				t.Logf("REFUSED ON PURPOSE %s: %s", name, errs[0].Message)
			}
		}
	}
	t.Logf("%d cases, %d steps, %d valid steps refused on purpose", len(cases), steps, refused)
}

func allPolicy(errs Errors) bool {
	for _, e := range errs {
		if !e.Policy {
			return false
		}
	}
	return true
}

// normalize converts yaml.v3 maps to JSON-marshalable ones.
func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalize(x)
		}
	case map[any]any:
		m := map[string]any{}
		for k, x := range t {
			m[fmt.Sprint(k)] = normalize(x)
		}
		return m
	case []any:
		for i, x := range t {
			t[i] = normalize(x)
		}
	}
	return v
}

var _ = strings.TrimSpace

// fold merges updateComponents messages into the createSurface before them,
// the one-message form Sharkfin accepts, so the cases that build a surface in
// several messages still exercise the structural checks. Anything else is
// left alone.
func fold(in []any) []any {
	if len(in) < 2 {
		return in
	}
	first, _ := normalize(in[0]).(map[string]any)
	cs, ok := first["createSurface"].(map[string]any)
	if !ok {
		return in
	}
	var comps []any
	comps, _ = cs["components"].([]any)
	index := map[string]int{}
	for i, c := range comps {
		if m, ok := c.(map[string]any); ok {
			index[fmt.Sprint(m["id"])] = i
		}
	}
	before := map[string]bool{}
	for id := range index {
		before[id] = true
	}
	for _, m := range in[1:] {
		mm, _ := normalize(m).(map[string]any)
		up, ok := mm["updateComponents"].(map[string]any)
		if !ok || up["surfaceId"] != cs["surfaceId"] {
			return in
		}
		more, _ := up["components"].([]any)
		var added []string
		seenNow := map[string]bool{}
		for _, c := range more {
			id := ""
			if m, ok := c.(map[string]any); ok {
				id = fmt.Sprint(m["id"])
			}
			if i, dup := index[id]; dup && before[id] && !seenNow[id] {
				seenNow[id] = true
				comps[i] = c // an update replaces the component of that id
				continue
			}
			seenNow[id] = true
			index[id] = len(comps)
			added = append(added, id)
			comps = append(comps, c)
		}
		for _, id := range added {
			before[id] = true
		}
	}
	cs["components"] = comps
	return []any{first}
}
