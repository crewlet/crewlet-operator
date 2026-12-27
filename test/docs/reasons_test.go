package docs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// apiConstants are the string constants of the API's package whose name starts
// with prefix, by name.
func apiConstants(t *testing.T, prefix string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "api", "v1alpha1", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	constants := map[string]string{}
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				constant := spec.(*ast.ValueSpec)
				for i, ident := range constant.Names {
					if !strings.HasPrefix(ident.Name, prefix) || i >= len(constant.Values) {
						continue
					}
					literal, ok := constant.Values[i].(*ast.BasicLit)
					if !ok || literal.Kind != token.STRING {
						t.Fatalf("%s: %s is not a string literal", name, ident.Name)
					}
					value, err := strconv.Unquote(literal.Value)
					if err != nil {
						t.Fatal(err)
					}
					constants[ident.Name] = value
				}
			}
		}
	}
	if len(constants) == 0 {
		t.Fatalf("the API declares no constant named %s…", prefix)
	}
	return constants
}

// TestTroubleshootingNamesEveryReason holds the troubleshooting page to what
// the index says it lists, every condition and reason an object reports: a
// reason somebody reads on an object is on the page they look it up on.
func TestTroubleshootingNamesEveryReason(t *testing.T) {
	const page = "docs/guides/troubleshooting.md"
	text, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(page)))
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"Condition", "Reason"} {
		constants := apiConstants(t, prefix)
		for _, name := range slices.Sorted(maps.Keys(constants)) {
			if !strings.Contains(string(text), "`"+constants[name]+"`") {
				t.Errorf("%s does not say what %s means (v1alpha1.%s)", page, constants[name], name)
			}
		}
	}
}
