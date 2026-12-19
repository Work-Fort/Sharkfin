// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type ghWorkflow struct {
	Jobs map[string]struct {
		Steps []struct {
			Name string         `yaml:"name"`
			Uses string         `yaml:"uses"`
			With map[string]any `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// TestClientGoReleaseNotLatest guards against client/go/v* releases
// overwriting the repository's GitHub "latest" release, which must always
// point at the main v* server release (#infrastructure#3026).
func TestClientGoReleaseNotLatest(t *testing.T) {
	path := filepath.Join("..", ".github", "workflows", "release-client-go.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var wf ghWorkflow
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	found := 0
	for jobName, job := range wf.Jobs {
		for _, step := range job.Steps {
			if !strings.HasPrefix(step.Uses, "softprops/action-gh-release@") {
				continue
			}
			found++
			v, ok := step.With["make_latest"]
			if !ok {
				t.Errorf("job %q step %q: softprops/action-gh-release must set make_latest: false", jobName, step.Name)
				continue
			}
			if got := fmt.Sprint(v); got != "false" {
				t.Errorf("job %q step %q: make_latest = %q, want \"false\"", jobName, step.Name, got)
			}
		}
	}
	if found == 0 {
		t.Fatalf("%s: no softprops/action-gh-release step found", path)
	}
}
