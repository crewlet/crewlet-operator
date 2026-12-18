package workflows

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// workflow is the part of a GitHub Actions workflow these tests read.
type workflow struct {
	On          triggers          `yaml:"on"`
	Env         map[string]string `yaml:"env"`
	Permissions permissions       `yaml:"permissions"`
	Jobs        map[string]job    `yaml:"jobs"`
}

// trigger is one event under `on:`, with the filters these tests read; an
// event written with no filters (`workflow_call:`, `on: push`) is the zero
// value.
type trigger struct {
	Branches []string `yaml:"branches"`
	Tags     []string `yaml:"tags"`
}

// triggers is a workflow's `on:`, by event, written as one event, a list of
// them, or a map of each to its filters.
type triggers map[string]trigger

func (t *triggers) UnmarshalYAML(v *yaml.Node) error {
	var events []string
	switch v.Kind {
	case yaml.ScalarNode:
		events = []string{v.Value}
	case yaml.SequenceNode:
		if err := v.Decode(&events); err != nil {
			return err
		}
	case yaml.MappingNode:
		*t = triggers{}
		for i := 0; i+1 < len(v.Content); i += 2 {
			event, filters := v.Content[i].Value, v.Content[i+1]
			var f trigger
			// A schedule is a list of crons, which filters nothing here.
			if filters.Kind == yaml.MappingNode {
				if err := filters.Decode(&f); err != nil {
					return err
				}
			}
			(*t)[event] = f
		}
		return nil
	default:
		return fmt.Errorf("line %d: on: is neither an event, a list nor a map of them", v.Line)
	}
	*t = triggers{}
	for _, event := range events {
		(*t)[event] = trigger{}
	}
	return nil
}

type job struct {
	Uses        string      `yaml:"uses"`
	Needs       needs       `yaml:"needs"`
	Permissions permissions `yaml:"permissions"`
	Steps       []step      `yaml:"steps"`
}

type step struct {
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]string `yaml:"with"`
}

// needs is a job's `needs:`, written as one job or a list of them.
type needs []string

func (n *needs) UnmarshalYAML(v *yaml.Node) error {
	if v.Kind == yaml.ScalarNode {
		*n = needs{v.Value}
		return nil
	}
	return v.Decode((*[]string)(n))
}

// permissions is a `permissions:` block, or its read-all or write-all
// shorthand, kept under the key "*".
type permissions map[string]string

func (p *permissions) UnmarshalYAML(v *yaml.Node) error {
	if v.Kind == yaml.ScalarNode {
		*p = permissions{"*": v.Value}
		return nil
	}
	m := map[string]string{}
	if err := v.Decode(&m); err != nil {
		return err
	}
	*p = m
	return nil
}

// writes reports whether the permissions grant any write.
func (p permissions) writes() bool {
	for scope, access := range p {
		if access == writeAccess || (scope == "*" && access == "write-all") {
			return true
		}
	}
	return false
}

// permissionsOf is what a job holds: its own block, or the workflow's.
func (w workflow) permissionsOf(name string) permissions {
	if p := w.Jobs[name].Permissions; p != nil {
		return p
	}
	return w.Permissions
}

// waitsFor reports whether job name needs job dep, directly or through
// another job.
func (w workflow) waitsFor(name, dep string) bool {
	seen := map[string]bool{}
	queue := slices.Clone(w.Jobs[name].Needs)
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if next == dep {
			return true
		}
		if !seen[next] {
			seen[next] = true
			queue = append(queue, w.Jobs[next].Needs...)
		}
	}
	return false
}

// repoRoot is the module root: this package is test/workflows, two levels
// below it.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("%s is not the module root: %v", root, err)
	}
	return root
}

func read(t *testing.T, path string) workflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	var w workflow
	if err := yaml.Unmarshal(raw, &w); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return w
}

// every is each workflow in .github/workflows, by file name.
func every(t *testing.T) map[string]workflow {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repoRoot(t), ".github", "workflows", "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("found no workflow, so these tests would pass on nothing")
	}
	out := map[string]workflow{}
	for _, p := range paths {
		out[filepath.Base(p)] = read(t, p)
	}
	return out
}

var onMain = regexp.MustCompile(`git merge-base --is-ancestor "\$GITHUB_SHA" origin/main`)

// onMainChecks is the jobs of w that check the tagged commit is on main.
func (w workflow) onMainChecks() []string {
	var checks []string
	for name, j := range w.Jobs {
		if slices.ContainsFunc(j.Steps, func(s step) bool { return onMain.MatchString(s.Run) }) {
			checks = append(checks, name)
		}
	}
	return checks
}

// NOTHING IS PUSHED BEFORE THE TAGGED COMMIT IS KNOWN TO BE ON MAIN: a tag on
// a commit main never merged publishes nothing, not even an untagged image,
// so every release job that can write waits for the job that checks it.
// Mutation, red: drop `needs: on-main` from the engine or image job, or give
// that check a write permission.
func TestNothingIsPushedBeforeTheTaggedCommitIsOnMain(t *testing.T) {
	t.Parallel()
	w := read(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	checks := w.onMainChecks()
	if len(checks) != 1 {
		t.Fatalf("release.yml checks that the tagged commit is on main in %d jobs (%v), "+
			"want one that every writing job waits for", len(checks), checks)
	}
	check := checks[0]
	if w.permissionsOf(check).writes() {
		t.Errorf("release.yml: %s checks the tag and can write, so it can push before its own check", check)
	}
	var writers int
	for name := range w.Jobs {
		if name == check || !w.permissionsOf(name).writes() {
			continue
		}
		writers++
		if !w.waitsFor(name, check) {
			t.Errorf("release.yml: job %s can write (%v) but does not wait for %s", name, w.permissionsOf(name), check)
		}
	}
	if writers == 0 {
		t.Error("release.yml has no job that can write, so nothing here was checked")
	}
}

var envRef = regexp.MustCompile(`\$\{\{\s*env\.([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

// EVERY SCAN OF A REGISTRY IMAGE CAN READ IT, whatever the package's
// visibility: GHCR creates a package private on its first push, and an
// anonymous pull of a private package fails the scan, and with it the release.
// Mutation, red: drop the scan job's registry login or its packages: read.
func TestEveryScanOfARegistryImageCanReadIt(t *testing.T) {
	t.Parallel()
	var scans int
	for file, w := range every(t) {
		for name, j := range w.Jobs {
			for i, s := range j.Steps {
				if !strings.HasPrefix(s.Uses, "aquasecurity/trivy-action@") || s.Env["TRIVY_IMAGE_SRC"] == "docker" {
					continue
				}
				scans++
				ref := envRef.ReplaceAllStringFunc(s.With["image-ref"], func(m string) string {
					return w.Env[envRef.FindStringSubmatch(m)[1]]
				})
				registry, _, _ := strings.Cut(ref, "/")
				if access := w.permissionsOf(name)["packages"]; access != readAccess && access != writeAccess {
					t.Errorf("%s: job %s scans %s but cannot read packages (packages: %q)", file, name, ref, access)
				}
				if !slices.ContainsFunc(j.Steps[:i], func(l step) bool {
					return strings.HasPrefix(l.Uses, "docker/login-action@") && l.With["registry"] == registry
				}) {
					t.Errorf("%s: job %s scans %s without logging in to %s first", file, name, ref, registry)
				}
			}
		}
	}
	if scans == 0 {
		t.Error("no workflow scans a registry image, so nothing here was checked")
	}
}

// publishCall is how a workflow names publish.yml in a job's `uses:`.
const publishCall = "./.github/workflows/publish.yml"

// PUBLISH.YML PUBLISHES ONLY A COMMIT OF MAIN: it runs only when called, and
// every caller runs only for a push to main, or for a `v*` tag once its job
// that checks the tagged commit is on main has passed. A pull request, a
// branch or a dispatch from any ref would sign code that main never took.
// Mutation, red: add `pull_request:` to main-build.yml's triggers, or drop
// release.yml's `needs: on-main` from its publish job.
func TestPublishRunsOnlyForACommitOfMain(t *testing.T) {
	t.Parallel()
	all := every(t)
	publish, ok := all["publish.yml"]
	if !ok {
		t.Fatal("no .github/workflows/publish.yml")
	}
	if _, called := publish.On["workflow_call"]; !called || len(publish.On) != 1 {
		t.Errorf("publish.yml is triggered by %v, want workflow_call alone", slices.Sorted(maps.Keys(publish.On)))
	}
	var callers int
	for file, w := range all {
		for name, j := range w.Jobs {
			if !strings.Contains(j.Uses, "publish.yml") {
				continue
			}
			callers++
			if j.Uses != publishCall {
				t.Errorf("%s: job %s calls %s, want %s, this commit's own", file, name, j.Uses, publishCall)
			}
			for event, filter := range w.On {
				switch {
				case event == "push" && slices.Equal(filter.Branches, []string{"main"}) && filter.Tags == nil:
				case event == "push" && slices.Equal(filter.Tags, []string{"v*"}) && filter.Branches == nil:
					checks := w.onMainChecks()
					if len(checks) != 1 || !w.waitsFor(name, checks[0]) {
						t.Errorf("%s: job %s publishes a tag without waiting for the check that its commit is on main (%v)",
							file, name, checks)
					}
				default:
					t.Errorf("%s: job %s calls publish.yml and the workflow runs on %s %+v, "+
						"want a push to main or of a v* tag alone", file, name, event, filter)
				}
			}
		}
	}
	if callers == 0 {
		t.Error("no workflow calls publish.yml, so nothing here was checked")
	}
}

// The levels a permission grants.
const (
	readAccess  = "read"
	writeAccess = "write"
)

// access orders a permission's levels; GitHub refuses a called job more
// than its caller grants.
var access = map[string]int{"": 0, "none": 0, readAccess: 1, writeAccess: 2}

// granted is the level p grants scope, its read-all or write-all shorthand
// included.
func (p permissions) granted(scope string) int {
	switch p["*"] {
	case "write-all":
		return access[writeAccess]
	case "read-all":
		return access[readAccess]
	}
	return access[p[scope]]
}

// EVERY CALLER GRANTS WHAT PUBLISH.YML'S JOBS ASK FOR: GitHub refuses a run
// whose called job asks for more than the calling job holds, and it finds
// that out only when the run starts, on a push to main or a release tag, not
// on the pull request that caused it.
// Mutation, red: drop `attestations: write` from main-build.yml's publish job.
func TestEveryCallerGrantsWhatPublishAsks(t *testing.T) {
	t.Parallel()
	all := every(t)
	publish := all["publish.yml"]
	if len(publish.Jobs) == 0 {
		t.Fatal("publish.yml has no jobs, so nothing here was checked")
	}
	var callers int
	for file, w := range all {
		for name, j := range w.Jobs {
			if j.Uses != publishCall {
				continue
			}
			callers++
			grant := w.permissionsOf(name)
			for called := range publish.Jobs {
				for scope, level := range publish.permissionsOf(called) {
					if access[level] > grant.granted(scope) {
						t.Errorf("%s: job %s grants %s %q, and publish.yml's %s asks for %q",
							file, name, scope, grant[scope], called, level)
					}
				}
			}
		}
	}
	if callers == 0 {
		t.Error("no workflow calls publish.yml, so nothing here was checked")
	}
}
