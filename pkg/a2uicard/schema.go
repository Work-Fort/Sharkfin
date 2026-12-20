// SPDX-License-Identifier: Apache-2.0
package a2uicard

import (
	"bytes"
	"embed"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var printer = message.NewPrinter(language.English)

//go:embed vendor/common_types.json vendor/catalog.json vendor/agent_to_renderer.json vendor/renderer_to_agent.json vendor/renderer_capabilities.json vendor/catalog_definition.json
var vendorFS embed.FS

// Catalog IDs a card may name. The first is the one the v1.0 catalog file
// declares for itself.
var basicCatalogIDs = map[string]bool{
	"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json": true,
	"https://a2ui.org/catalogs/basic/v1/catalog.json":                 true,
}

const (
	specBase    = "https://a2ui.org/specification/v1_0/"
	catalogURL  = specBase + "catalog.json"
	envelopeURL = specBase + "agent_to_renderer.json"
	rendererURL = specBase + "renderer_to_agent.json"
	capsURL     = specBase + "renderer_capabilities.json"
)

type compiled struct {
	envelope   *jsonschema.Schema
	renderer   *jsonschema.Schema
	caps       *jsonschema.Schema
	components map[string]*jsonschema.Schema
	functions  map[string]*jsonschema.Schema
}

var (
	compileOnce sync.Once
	compileVal  *compiled
	compileErr  error
)

func load(name string) (any, error) {
	b, err := vendorFS.ReadFile("vendor/" + name)
	if err != nil {
		return nil, err
	}
	return jsonschema.UnmarshalJSON(bytes.NewReader(b))
}

func schemas() (*compiled, error) {
	compileOnce.Do(func() {
		compileVal, compileErr = compileSchemas()
	})
	return compileVal, compileErr
}

func compileSchemas() (*compiled, error) {
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseRegexpEngine(compileRegexp)
	cat, err := load("catalog.json")
	if err != nil {
		return nil, err
	}
	// The catalog names itself under its published URL, where its relative
	// references would not find common_types.json. The reference harness
	// aliases it the same way.
	cat.(map[string]any)["$id"] = catalogURL
	for name, doc := range map[string]string{"common_types.json": specBase + "common_types.json", "agent_to_renderer.json": envelopeURL, "renderer_to_agent.json": rendererURL, "renderer_capabilities.json": capsURL, "catalog_definition.json": specBase + "catalog_definition.json"} {
		v, err := load(name)
		if err != nil {
			return nil, err
		}
		if err := c.AddResource(doc, v); err != nil {
			return nil, err
		}
	}
	if err := c.AddResource(catalogURL, cat); err != nil {
		return nil, err
	}
	out := &compiled{components: map[string]*jsonschema.Schema{}, functions: map[string]*jsonschema.Schema{}}
	if out.envelope, err = c.Compile(envelopeURL); err != nil {
		return nil, fmt.Errorf("compile envelope: %w", err)
	}
	if out.renderer, err = c.Compile(rendererURL); err != nil {
		return nil, fmt.Errorf("compile renderer_to_agent: %w", err)
	}
	if out.caps, err = c.Compile(capsURL); err != nil {
		return nil, fmt.Errorf("compile renderer_capabilities: %w", err)
	}
	comps, _ := cat.(map[string]any)["components"].(map[string]any)
	for name := range comps {
		s, err := c.Compile(catalogURL + "#/components/" + name)
		if err != nil {
			return nil, fmt.Errorf("compile %s: %w", name, err)
		}
		out.components[name] = s
	}
	funcs, _ := cat.(map[string]any)["functions"].(map[string]any)
	for name := range funcs {
		s, err := c.Compile(catalogURL + "#/functions/" + name)
		if err != nil {
			return nil, fmt.Errorf("compile function %s: %w", name, err)
		}
		out.functions[name] = s
	}
	return out, nil
}

// ComponentNames lists the components of the basic catalog.
func ComponentNames() []string {
	s, err := schemas()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(s.components))
	for n := range s.components {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// FunctionNames lists the functions of the basic catalog.
func FunctionNames() []string {
	s, err := schemas()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(s.functions))
	for n := range s.functions {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// RefusedProperties lists the component properties refused on purpose, with
// the reason.
func RefusedProperties() map[string]string {
	out := map[string]string{}
	for k, v := range refusedProps {
		out[k] = v
	}
	return out
}

// schemaErrors flattens a validation failure to its leaf causes.
func schemaErrors(err error, surfaceID, base string) Errors {
	ve, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return Errors{{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: base, Message: err.Error()}}
	}
	var out Errors
	seen := map[string]bool{}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			p := base + "/" + strings.Join(e.InstanceLocation, "/")
			if len(e.InstanceLocation) == 0 {
				p = base
			}
			msg := e.ErrorKind.LocalizedString(printer)
			if !seen[p+msg] {
				seen[p+msg] = true
				out = append(out, Error{Code: CodeValidationFailed, SurfaceID: surfaceID, Path: pointer(p), Message: msg})
			}
			return
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func pointer(p string) string {
	if p == "" {
		return ""
	}
	return strings.ReplaceAll(p, "//", "/")
}

func parseJSON(b []byte) (any, error) {
	return jsonschema.UnmarshalJSON(bytes.NewReader(b))
}

// Go's regexp has no XID_Start / XID_Continue (UAX #31); the schemas use them
// for component IDs. These classes cover the same characters closely enough.
var xidRewriter = strings.NewReplacer(
	`\p{XID_Start}`, `\p{L}\p{Nl}`,
	`\p{XID_Continue}`, `\p{L}\p{Nl}\p{Mn}\p{Mc}\p{Nd}\p{Pc}`,
)

func compileRegexp(expr string) (jsonschema.Regexp, error) {
	re, err := regexp.Compile(xidRewriter.Replace(expr))
	if err != nil {
		return nil, err
	}
	return re, nil
}
