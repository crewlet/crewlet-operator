package boxproto

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// statusRead is the digest of Crewlet's Code.Status as this copy was last read
// against it, at the crewlet version statusReadAt names.
const (
	statusRead   = "9fb9f1b93ad7992133865b459b34db7e9c773b56c9102f7efb221583222afd83"
	statusReadAt = "v1.1.1-0.20261204014434-3547fabe6895"
)

// engineDecls are the constants and struct json tags of one Go file of the
// engine's source, as far as a constant is a string or an integer written
// with literals, names of constants before it, + and <<.
type engineDecls struct {
	consts map[string]string
	tags   map[string][]string
	lists  map[string][]string
}

func readEngine(t *testing.T, root, file string) (*engineDecls, []byte) {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file))) //nolint:gosec // the engine's module source, by a name the test gives
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	d := &engineDecls{consts: map[string]string{}, tags: map[string][]string{}, lists: map[string][]string{}}
	var eval func(ast.Expr) (string, bool)
	eval = func(e ast.Expr) (string, bool) {
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				s, err := strconv.Unquote(e.Value)
				return s, err == nil
			}
			return e.Value, true
		case *ast.Ident:
			v, ok := d.consts[e.Name]
			return v, ok
		case *ast.SelectorExpr:
			v, ok := d.consts[e.Sel.Name]
			return v, ok
		case *ast.ParenExpr:
			return eval(e.X)
		case *ast.BinaryExpr:
			x, okX := eval(e.X)
			y, okY := eval(e.Y)
			if !okX || !okY {
				return "", false
			}
			if e.Op == token.ADD {
				return x + y, true
			}
			if e.Op == token.SHL {
				a, errA := strconv.Atoi(x)
				b, errB := strconv.Atoi(y)
				return strconv.Itoa(a << b), errA == nil && errB == nil
			}
		}
		return "", false
	}
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				for i, name := range spec.Names {
					if i >= len(spec.Values) {
						continue
					}
					if lit, ok := spec.Values[i].(*ast.CompositeLit); ok {
						for _, elt := range lit.Elts {
							if v, ok := eval(elt); ok {
								d.lists[name.Name] = append(d.lists[name.Name], v)
							}
						}
						continue
					}
					if v, ok := eval(spec.Values[i]); ok && gen.Tok == token.CONST {
						d.consts[name.Name] = v
					}
				}
			case *ast.TypeSpec:
				st, ok := spec.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, f := range st.Fields.List {
					if f.Tag != nil {
						tag, _ := strconv.Unquote(f.Tag.Value)
						d.tags[spec.Name.Name] = append(d.tags[spec.Name.Name], reflect.StructTag(tag).Get("json"))
					}
				}
			}
		}
	}
	return d, src
}

// tagsOf are the json tags of v's fields, in order.
func tagsOf(v any) []string {
	t := reflect.TypeOf(v)
	out := make([]string, 0, t.NumField())
	for f := range t.Fields() {
		out = append(out, f.Tag.Get("json"))
	}
	return out
}

// TestTheWireFollowsTheEngine holds this copy of the protocol to Crewlet's own
// declarations at the engine every suite runs: every route, query parameter,
// header, bound, code, file kind and home, the json names of every request
// and answer, and the status each code is answered with. A change to the
// engine's protocol fails here, naming what to read again.
//
// Mutation: rename a route or a json tag here, and the case fails.
func TestTheWireFollowsTheEngine(t *testing.T) {
	root := enginetest.Source(t)
	engine, src := readEngine(t, root, "internal/boxproto/boxproto.go")
	hostbox, _ := readEngine(t, root, "internal/hostbox/hostbox.go")
	sandbox, _ := readEngine(t, root, "internal/sandbox/local.go")

	consts := map[string]string{
		"Version": Version, "RouteService": RouteService, "RouteCreate": RouteCreate, "RouteList": RouteList,
		"RouteBox": RouteBox, "RouteRemove": RouteRemove, "RouteResume": RouteResume, "RoutePause": RoutePause,
		"RouteTouch": RouteTouch, "RouteExec": RouteExec, "RouteStartJob": RouteStartJob, "RouteJob": RouteJob,
		"RouteEndJob": RouteEndJob, "RouteKillJob": RouteKillJob, "RouteWriteFile": RouteWriteFile,
		"RouteReadFile": RouteReadFile, "ParamOwner": ParamOwner, "ParamPath": ParamPath, "ParamMax": ParamMax,
		"ParamTail": ParamTail, "ParamOffset": ParamOffset, "ParamLength": ParamLength,
		"OutputBytes": strconv.Itoa(OutputBytes), "HeaderFileSize": HeaderFileSize,
		"StateRunning": string(StateRunning), "StatePaused": string(StatePaused),
		"JobRunning": string(JobRunning), "JobEnded": string(JobEnded), "JobLost": string(JobLost),
	}
	for _, c := range Codes {
		words := strings.Split(string(c), "_")
		for i, w := range words {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
		consts["Code"+strings.Join(words, "")] = string(c)
	}
	for name, want := range consts {
		if got, ok := engine.consts[name]; !ok || got != want {
			t.Errorf("Crewlet's boxproto.%s is %q (declared %v), this copy says %q: read the engine's protocol again",
				name, got, ok, want)
		}
	}
	codes := 0
	for name := range engine.consts {
		if strings.HasPrefix(name, "Code") {
			codes++
		}
	}
	if codes != len(Codes) {
		t.Errorf("Crewlet declares %d refusal codes, this copy %d: read the engine's protocol again", codes, len(Codes))
	}
	if got := engine.lists["Routes"]; !slices.Equal(got, Routes) {
		t.Errorf("Crewlet's routes are %v, this copy's %v", got, Routes)
	}
	if got := engine.lists["FileKinds"]; !slices.Equal(got, FileKinds) {
		t.Errorf("Crewlet's file kinds are %v, this copy's %v", got, FileKinds)
	}
	if got := hostbox.consts["ContainerHome"]; got != Home {
		t.Errorf("Crewlet's box home is %q, this copy's %q", got, Home)
	}
	if got := sandbox.consts["WorkspaceSubdir"]; got != Workspace {
		t.Errorf("Crewlet's workspace is %q, this copy's %q", got, Workspace)
	}
	for name, v := range map[string]any{
		"Service": Service{}, "CreateBox": CreateBox{}, "Box": Box{}, "BoxList": BoxList{}, "Command": Command{},
		"ExecResult": ExecResult{}, "Job": Job{}, "EndJob": EndJob{}, "Problem": Problem{}, "ProblemBody": ProblemBody{},
	} {
		if got, want := engine.tags[name], tagsOf(v); !slices.Equal(got, want) {
			t.Errorf("Crewlet's %s carries %v, this copy %v", name, got, want)
		}
	}

	digest, err := enginetest.Fingerprint("internal/boxproto/boxproto.go", src, "Code.Status")
	if err != nil {
		t.Fatal(err)
	}
	if digest != statusRead {
		t.Errorf("Crewlet's Code.Status is %s at %s, not %s as read at %s: hold Code.Status here to it, then record "+
			"the new digest and version", digest, enginetest.Version(t), statusRead, statusReadAt)
	}
}
