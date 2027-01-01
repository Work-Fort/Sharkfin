// SPDX-License-Identifier: Apache-2.0

// Package pkg_test checks the architecture of the packages below pkg.
package pkg_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

const module = "github.com/Work-Fort/sharkfin"

var (
	infra      = []string{module + "/pkg/infra"}
	aws        = []string{"github.com/aws"}
	sqlDrivers = []string{"modernc.org/sqlite", "github.com/jackc/pgx", "github.com/pressly/goose"}
	// identity holds the raw OIDC and JWT provider libraries.
	identity = []string{
		"github.com/coreos/go-oidc", "github.com/go-jose", "github.com/lestrrat-go/jwx",
		"golang.org/x/oauth2", "github.com/Work-Fort/Passport",
	}
	// cli holds the libraries with process-wide flags and settings.
	cli = []string{"github.com/spf13"}
	// wire holds the generated API types and their runtime.
	wire = []string{"github.com/Work-Fort/Proto", "google.golang.org/protobuf"}
)

// adapters are the packages outside pkg/infra whose job is to wrap libraries
// the core may not use itself. Importing the adapter is fine; the libraries
// listed for it are then not held against the importer.
var adapters = map[string][]string{
	"pkg/auth": identity, // turns provider tokens into auth.Identity
}

// portRule applies to the production code of a package and those below it.
type portRule struct {
	pkg string
	// only, when set, lists everything allowed besides the standard library.
	only []string
	// never lists what may not be imported, directly or through other packages
	// of this module.
	never []string
	// files lists, by path, the few files that adapt one of the forbidden
	// libraries, and which. The rest of their package stays without it.
	files map[string][]string
}

var portRules = []portRule{
	{pkg: "pkg/domain", only: []string{}},
	{pkg: "pkg/seqrewrite", only: []string{module + "/pkg/domain"}},
	{pkg: "pkg/messagesearch", only: []string{module + "/pkg/domain", "golang.org/x/text/unicode/norm"}},
	{pkg: "pkg/media", never: slices.Concat(infra, aws)},
	// Rules are parsed, checked and evaluated in plain Go types.
	{
		pkg: "pkg/policy", never: slices.Concat(infra, sqlDrivers, aws, identity, wire),
		files: map[string][]string{"pkg/policy/proto.go": wire},
	},
	{pkg: "pkg/daemon", never: slices.Concat(infra, sqlDrivers, aws, identity)},
	// Reads untrusted pages: it knows nothing of Sharkfin.
	{pkg: "pkg/unfurl", never: []string{module + "/pkg/domain", module + "/pkg/daemon", module + "/pkg/infra"}},
	// Embedded in other programs, whose flags and settings are their own.
	{pkg: "pkg/embed", never: append([]string{module + "/pkg/config", module + "/cmd"}, cli...)},
}

// TestNothingGoesAroundThePorts keeps the core on its side of the ports.
// Adapters are wired in cmd. Test files are exempt: they may use a real adapter
// (see .golangci.yml). Build constraints are ignored, so files for every
// platform are checked. It only parses imports, without the go command or
// network.
func TestNothingGoesAroundThePorts(t *testing.T) {
	violations, err := checkPorts(os.DirFS(".."), portRules)
	require.NoError(t, err)
	require.Empty(t, violations)
}

func TestPortGuardFindsViolations(t *testing.T) {
	file := func(imports ...string) *fstest.MapFile {
		src := "package p\n"
		for _, i := range imports {
			src += "import _ " + strconv.Quote(i) + "\n"
		}
		return &fstest.MapFile{Data: []byte(src)}
	}
	const (
		policyProto = "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
		structpb    = "google.golang.org/protobuf/types/known/structpb"
	)
	// base has every guarded package and no violations.
	base := fstest.MapFS{
		"pkg/domain/a.go":        file("context", "encoding/json"),
		"pkg/domain/a_test.go":   file("github.com/stretchr/testify/require"),
		"pkg/seqrewrite/a.go":    file("strings", module+"/pkg/domain"),
		"pkg/messagesearch/a.go": file("strings", module+"/pkg/domain", "golang.org/x/text/unicode/norm"),
		"pkg/media/a.go":         file("github.com/gabriel-vasile/mimetype"),
		"pkg/policy/a.go":        file("path", module+"/pkg/domain", "github.com/tailscale/hujson"),
		"pkg/policy/a_test.go":   file(policyProto),
		"pkg/policy/proto.go":    file(policyProto, structpb),
		"pkg/daemon/a.go":        file(module+"/pkg/auth", module+"/pkg/media", module+"/pkg/policy", policyProto, "github.com/awslabs/other"),
		"pkg/daemon/a_test.go":   file(module + "/pkg/infra/sqlite"),
		"pkg/unfurl/a.go":        file("net/http", module+"/pkg/netguard"),
		"pkg/embed/a.go":         file(module+"/pkg/daemon", module+"/pkg/infra"),
		"pkg/infra/a.go":         file("modernc.org/sqlite"),
		"pkg/config/a.go":        file("github.com/spf13/viper"),
		"pkg/auth/a.go":          file("github.com/coreos/go-oidc/v3/oidc"),
		"pkg/wirehelper/a.go":    file(policyProto),
		"pkg/helper/a.go":        file(module + "/pkg/infra/s3media"),
		"pkg/infra/s3media/a.go": file("github.com/aws/aws-sdk-go-v2/aws"),
	}
	violations, err := checkPorts(base, portRules)
	require.NoError(t, err)
	require.Empty(t, violations)

	for name, tc := range map[string]struct{ file, imports, want string }{
		"domain third party":  {"pkg/domain/b.go", "github.com/google/uuid", "pkg/domain/b.go imports github.com/google/uuid"},
		"domain sibling":      {"pkg/domain/b.go", module + "/pkg/auth", "pkg/domain/b.go imports " + module + "/pkg/auth"},
		"domain subpackage":   {"pkg/domain/sub/b.go", "github.com/google/uuid", "pkg/domain/sub/b.go imports github.com/google/uuid"},
		"seqrewrite sibling":  {"pkg/seqrewrite/b.go", module + "/pkg/media", "pkg/seqrewrite/b.go imports " + module + "/pkg/media"},
		"media AWS":           {"pkg/media/b.go", "github.com/aws/smithy-go", "pkg/media/b.go imports github.com/aws/smithy-go"},
		"policy Proto":        {"pkg/policy/eval.go", policyProto, "pkg/policy/eval.go imports " + policyProto},
		"policy structpb":     {"pkg/policy/shared.go", structpb, "pkg/policy/shared.go imports " + structpb},
		"policy subpackage":   {"pkg/policy/sub/proto.go", policyProto, "pkg/policy/sub/proto.go imports " + policyProto},
		"policy adapter":      {"pkg/policy/proto.go", "github.com/aws/smithy-go", "pkg/policy/proto.go imports github.com/aws/smithy-go"},
		"policy via helper":   {"pkg/policy/b.go", module + "/pkg/wirehelper", "pkg/policy -> pkg/wirehelper/a.go imports " + policyProto},
		"daemon infra":        {"pkg/daemon/b.go", module + "/pkg/infra", "pkg/daemon/b.go imports " + module + "/pkg/infra"},
		"daemon SQL driver":   {"pkg/daemon/b.go", "github.com/jackc/pgx/v5", "pkg/daemon/b.go imports github.com/jackc/pgx/v5"},
		"daemon OIDC library": {"pkg/daemon/b.go", "golang.org/x/oauth2", "pkg/daemon/b.go imports golang.org/x/oauth2"},
		"other platform":      {"pkg/daemon/b_windows.go", "modernc.org/sqlite", "pkg/daemon/b_windows.go imports modernc.org/sqlite"},
		"through a helper":    {"pkg/daemon/b.go", module + "/pkg/helper", "pkg/daemon -> pkg/helper/a.go imports " + module + "/pkg/infra/s3media"},
		"embed config":        {"pkg/embed/b.go", module + "/pkg/config", "pkg/embed/b.go imports " + module + "/pkg/config"},
		"embed via infra":     {"pkg/infra/b.go", "github.com/spf13/viper", "pkg/embed -> pkg/infra/b.go imports github.com/spf13/viper"},
		"adapter goes beyond": {"pkg/auth/b.go", "modernc.org/sqlite", "pkg/daemon -> pkg/auth/b.go imports modernc.org/sqlite"},
	} {
		t.Run(name, func(t *testing.T) {
			tree := maps.Clone(base)
			tree[tc.file] = file(tc.imports)
			violations, err := checkPorts(tree, portRules)
			require.NoError(t, err)
			require.Contains(t, violations, tc.want)
		})
	}

	_, err = checkPorts(fstest.MapFS{}, portRules)
	require.Error(t, err, "a renamed package must not pass unchecked")
}

// checkPorts returns one line per forbidden import in the module at root.
func checkPorts(root fs.FS, rules []portRule) ([]string, error) {
	var violations []string
	for _, rule := range rules {
		err := fs.WalkDir(root, rule.pkg, func(dir string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			found, err := rule.check(root, dir)
			violations = append(violations, found...)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("check %s: %w", rule.pkg, err)
		}
	}
	return violations, nil
}

// check follows the imports of the package in dir through this module.
func (rule portRule) check(root fs.FS, dir string) ([]string, error) {
	type step struct{ dir, trail string }
	var violations []string
	seen := map[string]bool{dir: true}
	for queue := []step{{dir, dir}}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		imports, err := productionImports(root, at.dir)
		if err != nil {
			return nil, err
		}
		for _, i := range imports {
			imp := i.path
			forbidden := within(imp, rule.never) && !within(imp, adapters[at.dir]) && !within(imp, rule.files[i.file])
			if rule.only != nil && at.dir == dir {
				forbidden = forbidden || !isStdlib(imp) && !within(imp, rule.only)
			}
			if forbidden {
				violations = append(violations, path.Join(at.trail, path.Base(i.file))+" imports "+imp)
				continue
			}
			if next, ok := strings.CutPrefix(imp, module+"/"); ok && !seen[next] {
				seen[next] = true
				queue = append(queue, step{next, at.trail + " -> " + next})
			}
		}
	}
	return violations, nil
}

type fileImport struct{ file, path string }

// productionImports lists what the non-test Go files directly in dir import.
func productionImports(root fs.FS, dir string) ([]fileImport, error) {
	files, err := fs.Glob(root, path.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var imports []fileImport
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(root, name)
		if err != nil {
			return nil, err
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			return nil, err
		}
		for _, spec := range file.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, err
			}
			imports = append(imports, fileImport{name, imp})
		}
	}
	return imports, nil
}

// within reports whether imp is one of the paths or below one.
func within(imp string, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool { return imp == p || strings.HasPrefix(imp, p+"/") })
}

// isStdlib relies on only standard library paths having no dot in their first element.
func isStdlib(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}
