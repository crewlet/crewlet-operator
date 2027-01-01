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
	If          string            `yaml:"if"`
	Uses        string            `yaml:"uses"`
	With        map[string]string `yaml:"with"`
	Needs       needs             `yaml:"needs"`
	Permissions permissions       `yaml:"permissions"`
	Strategy    strategy          `yaml:"strategy"`
	Steps       []step            `yaml:"steps"`
}

// strategy is a job's matrix, by the one key these tests read.
type strategy struct {
	Matrix struct {
		Platform []string `yaml:"platform"`
	} `yaml:"matrix"`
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

// THE BOX'S ACCEPTED FINDINGS ARE ACCEPTED IN THE BOX ALONE: its file names
// npm's copy of tar by path, but a finding there says nothing of an image that
// is not the box, so no other scan reads it, and both box scans do, or a pull
// request would pass what its merge fails to publish.
// Mutation, red: give the scan job's manager image step the box's
// `trivyignores`, or drop it from either box scan.
func TestOnlyTheBoxScansReadTheBoxsAcceptedFindings(t *testing.T) {
	t.Parallel()
	const accepted = "box/.trivyignore.yaml"
	if _, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(accepted))); err != nil {
		t.Errorf("the box scans name a file that is not there: %v", err)
	}
	got := map[string]string{}
	for file, w := range every(t) {
		for name, j := range w.Jobs {
			for _, s := range j.Steps {
				if strings.HasPrefix(s.Uses, "aquasecurity/trivy-action@") {
					got[file+" "+name+": "+s.Name] = s.With["trivyignores"]
				}
			}
		}
	}
	want := map[string]string{
		"ci.yml scan: scan the manager image":      "",
		"ci.yml box-scan: scan the box":            accepted,
		"publish.yml scan: scan the manager image": "",
		"publish.yml scan: scan the engine":        "",
		"publish.yml box-scan: scan the box":       accepted,
	}
	if !maps.Equal(got, want) {
		t.Errorf("the image scans and the findings each accepts are\n\t%q\nwant\n\t%q", got, want)
	}
}

// EVERY IMAGE SCAN HAS THE SAME SETTINGS, AND FAILS ON WHAT IT FINDS: without its
// exit code a scan passes whatever it reports, and with settings of its own a
// pull request passes what its merge fails to publish. What is published is
// scanned on both platforms it is built for.
// Mutation, red: drop `exit-code` from any scan, change its severity, or scan
// one platform of the box.
func TestEveryImageScanFailsOnTheSameFindings(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"scanners": "vuln", "severity": "HIGH,CRITICAL", "ignore-unfixed": "true", "exit-code": "1", "cache": "false",
	}
	platforms := []string{"linux/amd64", "linux/arm64"}
	var scans int
	for file, w := range every(t) {
		for name, j := range w.Jobs {
			for _, s := range j.Steps {
				if !strings.HasPrefix(s.Uses, "aquasecurity/trivy-action@") {
					continue
				}
				scans++
				got := maps.Clone(s.With)
				// What is scanned, and what is accepted in it, are each scan's own.
				delete(got, "image-ref")
				delete(got, "trivyignores")
				if !maps.Equal(got, want) {
					t.Errorf("%s: job %s: %q scans with %q, want %q", file, name, s.Name, got, want)
				}
				if s.Env["TRIVY_IMAGE_SRC"] == docker {
					continue // the image this machine built, of its platform alone
				}
				if s.Env["TRIVY_PLATFORM"] != "${{ matrix.platform }}" || !slices.Equal(j.Strategy.Matrix.Platform, platforms) {
					t.Errorf("%s: job %s: %q scans platform %q of %q, want each of %q",
						file, name, s.Name, s.Env["TRIVY_PLATFORM"], j.Strategy.Matrix.Platform, platforms)
				}
			}
		}
	}
	if scans == 0 {
		t.Error("no workflow scans an image, so nothing here was checked")
	}
}

// publishCall is how a workflow names publish.yml in a job's `uses:`.
const publishCall = "./.github/workflows/publish.yml"

// The events that may start a caller of publish.yml.
const onPush, onSchedule = "push", "schedule"

// box reports whether a job that calls publish.yml asks it for the box alone.
func (j *job) box() bool { return j.With["box"] == "true" }

// PUBLISH.YML PUBLISHES ONLY A COMMIT OF MAIN: it runs only when called, and
// every caller runs only for a push to main, for a `v*` tag once its job that
// checks the tagged commit is on main has passed, or on a schedule, which runs
// on the default branch at its newest commit, and then for the box alone. A
// pull request, a branch or a dispatch from any ref would sign code that main
// never took.
// Mutation, red: add `pull_request:` to main-build.yml's triggers or
// `workflow_dispatch:` to box-rebuild.yml's, drop `box: true` from
// box-rebuild.yml, or drop `on-main` from the needs of release.yml's box job.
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
				case event == onPush && slices.Equal(filter.Branches, []string{"main"}) && filter.Tags == nil:
				case event == onPush && slices.Equal(filter.Tags, []string{"v*"}) && filter.Branches == nil:
					checks := w.onMainChecks()
					if len(checks) != 1 || !w.waitsFor(name, checks[0]) {
						t.Errorf("%s: job %s publishes a tag without waiting for the check that its commit is on main (%v)",
							file, name, checks)
					}
				case event == onSchedule && j.box():
				default:
					t.Errorf("%s: job %s calls publish.yml and the workflow runs on %s %+v, "+
						"want a push to main or of a v* tag alone, or a schedule for the box alone", file, name, event, filter)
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

// The conditions that put a job of publish.yml in one half or the other.
const ifBox, ifRest = "${{ inputs.box }}", "${{ !inputs.box }}"

// A CALL OF PUBLISH.YML RUNS ONE HALF, THE BOX OR THE REST: a job starts a half
// by its condition and the others follow it by what they need, so a job of
// neither half would run in both, and one that needs both would run in none.
// The daily rebuild calls the box's half on a commit whose own build may not
// exist, so a job of the rest in it would publish an operator nobody tested.
// Mutation, red: drop `if: ${{ !inputs.box }}` from the engine or image job, or
// add `gate` to box-publish's needs, or `box` to publish's.
func TestACallOfPublishRunsOneHalf(t *testing.T) {
	t.Parallel()
	publish := every(t)["publish.yml"]
	want := map[string][]string{
		ifBox:  {"box", boxPublish, "box-scan"},
		ifRest: {"chart", "engine", "gate", "image", publishRest, "scan"},
		"":     {"names"},
	}
	got := map[string][]string{}
	for name, j := range publish.Jobs {
		if j.If != "" && j.If != ifBox && j.If != ifRest {
			t.Errorf("publish.yml: job %s runs if %q, want %q, %q or no condition", name, j.If, ifBox, ifRest)
		}
		halves := map[string]bool{}
		for other, o := range publish.Jobs {
			if o.If != "" && (other == name || publish.waitsFor(name, other)) {
				halves[o.If] = true
			}
		}
		if len(halves) > 1 {
			t.Errorf("publish.yml: job %s needs jobs of both halves, so no call runs it", name)
		}
		half := strings.Join(slices.Sorted(maps.Keys(halves)), " and ")
		got[half] = append(got[half], name)
	}
	for _, names := range got {
		slices.Sort(names)
	}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("publish.yml's jobs by half are\n\t%q\nwant\n\t%q", got, want)
	}
}

// NOTHING IS SIGNED BEFORE WHAT HOLDS IT HAS PASSED: the box's scan for the box,
// and the gate and the scan for the rest. A job that signs and does not wait
// for them publishes whatever was built, with no step red.
// Mutation, red: drop `box-scan` from box-publish's needs, or `gate` or `scan`
// from publish's.
func TestNothingIsSignedBeforeWhatHoldsItHasPassed(t *testing.T) {
	t.Parallel()
	publish := every(t)["publish.yml"]
	for name, holds := range map[string][]string{publishRest: {"gate", "scan"}, boxPublish: {"box-scan"}} {
		for _, held := range holds {
			if !publish.waitsFor(name, held) {
				t.Errorf("publish.yml: job %s signs without waiting for %s", name, held)
			}
		}
	}
}

// EVERY BUILD PUBLISHES THE BOX TOO, AND WAITS FOR IT ON A TAG ALONE: a tag is
// never moved, so a release stops at a box that fails its scan before it has
// published anything else, while on main such a box must not hold back a fix
// of the operator's.
// Mutation, red: drop main-build.yml's box job, make its publish job need it, or
// drop `box` from the needs of release.yml's publish job.
func TestEveryBuildPublishesTheBoxAndATagWaitsForIt(t *testing.T) {
	t.Parallel()
	all := every(t)
	for file, c := range map[string]struct{ box, rest, waits bool }{
		"main-build.yml":  {box: true, rest: true, waits: false},
		"release.yml":     {box: true, rest: true, waits: true},
		"box-rebuild.yml": {box: true},
	} {
		var box, rest []string
		for name, j := range all[file].Jobs {
			switch {
			case j.Uses != publishCall:
			case j.box():
				box = append(box, name)
			default:
				rest = append(rest, name)
			}
		}
		if (len(box) == 1) != c.box || (len(rest) == 1) != c.rest || len(box) > 1 || len(rest) > 1 {
			t.Errorf("%s publishes the box in jobs %v and the rest in %v, want one each: %v, %v", file, box, rest, c.box, c.rest)
			continue
		}
		if !c.rest {
			continue
		}
		if waits := all[file].waitsFor(rest[0], box[0]); waits != c.waits {
			t.Errorf("%s: job %s waits for %s: %v, want %v", file, rest[0], box[0], waits, c.waits)
		}
		if all[file].waitsFor(box[0], rest[0]) {
			t.Errorf("%s: job %s waits for %s, so the operator's failure holds back the box", file, box[0], rest[0])
		}
	}
}
