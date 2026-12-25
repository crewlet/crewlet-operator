package enginetest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// Steps is what the function name in the Go source src of file hands its
// context on to, in the order the source says it: every call whose first
// argument is ctx, by name alone (e.takeOver, kv.OpenFleet). A step that waits
// takes the context, so this is the list of what the function can wait for. It
// ends before the call that says until, a log line's name, which must be there;
// an until of "" reads the whole function.
//
// It holds what Fingerprint can't without moving at every edit: that a long
// function takes no step more than was read. A step's own waits are its
// declaration's, which Fingerprint holds. What only says something (the log's
// calls), what derives a context, and what a failed start takes back (abandon,
// Close) is left out.
func Steps(file string, src []byte, name, until string) ([]string, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || funcName(fn) != name || fn.Body == nil {
			continue
		}
		var steps []string
		ended := until == ""
		reached := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if reached || !ok || len(call.Args) == 0 {
				return !reached
			}
			if until != "" && says(call, until) {
				reached, ended = true, true
				return false
			}
			if first, ok := call.Args[0].(*ast.Ident); ok && first.Name == "ctx" {
				if step := callee(call.Fun); waits(step) {
					steps = append(steps, step)
				}
			}
			return true
		})
		if !ended {
			return nil, fmt.Errorf("%s: %s never says %q: %w", file, name, until, ErrNoDeclaration)
		}
		return steps, nil
	}
	return nil, fmt.Errorf("%s declares no %s: %w", file, name, ErrNoDeclaration)
}

// says reports whether one of call's arguments is the string line.
func says(call *ast.CallExpr, line string) bool {
	for _, arg := range call.Args {
		lit, ok := arg.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		if text, err := strconv.Unquote(lit.Value); err == nil && text == line {
			return true
		}
	}
	return false
}

// callee is a called function as the source names it, or "a function value"
// where it has no name of its own.
func callee(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return callee(f.X) + "." + f.Sel.Name
	}
	return "a function value"
}

// waits reports whether a call of this name is a step Steps lists.
func waits(step string) bool {
	return !strings.HasPrefix(step, "log.") && !strings.HasPrefix(step, "context.") &&
		!strings.HasSuffix(step, ".abandon") && !strings.HasSuffix(step, ".Close")
}
