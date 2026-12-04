package workflows

import (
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
	Env         map[string]string `yaml:"env"`
	Permissions permissions       `yaml:"permissions"`
	Jobs        map[string]job    `yaml:"jobs"`
}

type job struct {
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
		if access == "write" || (scope == "*" && access == "write-all") {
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

// NOTHING IS PUSHED BEFORE THE TAGGED COMMIT IS KNOWN TO BE ON MAIN: a tag on
// a commit main never merged publishes nothing, not even an untagged image,
// so every release job that can write waits for the job that checks it.
// Mutation, red: drop `needs: on-main` from the engine, image or
// sandboxd-image job, or give that check a write permission.
func TestNothingIsPushedBeforeTheTaggedCommitIsOnMain(t *testing.T) {
	t.Parallel()
	w := read(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	var checks []string
	for name, j := range w.Jobs {
		if slices.ContainsFunc(j.Steps, func(s step) bool { return onMain.MatchString(s.Run) }) {
			checks = append(checks, name)
		}
	}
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
				if access := w.permissionsOf(name)["packages"]; access != "read" && access != "write" {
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

var guarded = regexp.MustCompile(`^\$\{\{ hashFiles\('([^']+)'\) != '' && '([^']+)' \|\| '' \}\}$`)

// AN IGNORE FILE IS NAMED ONLY WHERE IT EXISTS: trivy-action exits 1 on a
// named ignore file that is missing, so a scan names one of this repository's
// files, or one it checked out from elsewhere only when that file is there.
// Mutation, red: name crewlet/.trivyignore.yaml without its hashFiles guard.
func TestAnIgnoreFileIsNamedOnlyWhereItExists(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var named int
	for file, w := range every(t) {
		for name, j := range w.Jobs {
			for _, s := range j.Steps {
				ignores := s.With["trivyignores"]
				if !strings.HasPrefix(s.Uses, "aquasecurity/trivy-action@") || ignores == "" {
					continue
				}
				named++
				if m := guarded.FindStringSubmatch(ignores); len(m) == 3 && m[1] == m[2] {
					continue
				}
				if _, err := os.Stat(filepath.Join(root, ignores)); err != nil {
					t.Errorf("%s: job %s names the ignore file %q, which this repository does not hold: "+
						"name it as ${{ hashFiles('<file>') != '' && '<file>' || '' }}", file, name, ignores)
				}
			}
		}
	}
	if named == 0 {
		t.Error("no scan names an ignore file, so nothing here was checked")
	}
}
