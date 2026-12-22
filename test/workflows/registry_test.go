package workflows

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// checkTag is the script publish.yml reads a pushed tag back with, as its
// steps name it.
const checkTag = "scripts/check-tag.sh"

// The programs of publish.yml's that ask a registry.
const docker, helm, cosign = "docker", "helm", "cosign"

// What a program answers when it fails: that the registry does not show what it
// took a moment before, and the error of the last run it is given.
const notFound, lastError = "error: not found", "error the last"

// annotation begins a line GitHub shows as the step's error.
const annotation = "::error::"

// asked is one run of a command against testdata/standin.sh: what it answered,
// and what each program it ran was given, run by run.
type asked struct {
	err  error
	last string // the last line it said
	runs map[string][]string
}

// ask runs argv where publish.yml's steps run, beside scripts/ and bin/helm,
// with every program that asks a registry answered by testdata/standin.sh:
// answers is each one's, run by run.
func ask(t *testing.T, answers map[string][]string, env []string, argv ...string) asked {
	t.Helper()
	root, dir := repoRoot(t), t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{filepath.Join(dir, "scripts"): filepath.Join(root, "scripts")}
	for _, program := range []string{docker, helm, cosign, "sleep"} {
		links[filepath.Join(bin, program)] = filepath.Join(root, "test", "workflows", "testdata", "standin.sh")
	}
	for link, to := range links {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for program, lines := range answers {
		body := []byte(strings.Join(lines, "\n") + "\n")
		if err := os.WriteFile(filepath.Join(dir, program+".answers"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "STANDIN="+dir, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	t.Logf("%q said:\n%s", argv, out)
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	got := asked{err: err, last: lines[len(lines)-1], runs: map[string][]string{}}
	for link := range links {
		program := filepath.Base(link)
		raw, err := os.ReadFile(filepath.Clean(filepath.Join(dir, program+".runs")))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got.runs[program] = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
	return got
}

// pauses is what sleep is given between n runs of a command.
func pauses(n int) []string { return slices.Repeat([]string{"5"}, n-1) }

// A TAG IS READ BACK UNTIL THE REGISTRY ANSWERS, AND ITS ANSWER IS FINAL: a
// registry may not show a tag in the second it took the push, so a read that
// errs is asked again, up to five in all, the last error said when none
// answers; a tag that names another digest fails on the read that says so.
// Mutation, red: run once, ask again after another digest, pass once the runs
// are used up, or drop the pause.
func TestAPushedTagIsReadBackUntilTheRegistryAnswers(t *testing.T) {
	t.Parallel()
	const tag, want, other = "ghcr.io/example/image:v1", "sha256:aaaa", "sha256:bbbb"
	for name, c := range map[string]struct {
		answers []string
		passes  bool
		reads   int
		says    []string // what the check's last line holds
	}{
		"the digest at once":          {[]string{want}, true, 1, nil},
		"two errors, then the digest": {[]string{notFound, notFound, want}, true, 3, nil},
		"the digest on the last read": {[]string{notFound, notFound, notFound, notFound, want}, true, 5, nil},
		"an error every time": {
			[]string{notFound, notFound, notFound, notFound, lastError, want}, false, 5,
			[]string{annotation, tag, lastError},
		},
		"another digest":                {[]string{other, want}, false, 1, []string{annotation, tag, other, want}},
		"an error, then another digest": {[]string{notFound, other, want}, false, 2, []string{annotation, tag, other, want}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := ask(t, map[string][]string{docker: c.answers}, nil, checkTag, tag, want)
			if (got.err == nil) != c.passes {
				t.Errorf("the check answered %v, want it to pass: %v", got.err, c.passes)
			}
			read := "buildx imagetools inspect " + tag + " --format {{.Manifest.Digest}}"
			if !slices.Equal(got.runs[docker], slices.Repeat([]string{read}, c.reads)) {
				t.Errorf("docker was run with %q, want %q %d times", got.runs[docker], read, c.reads)
			}
			if !slices.Equal(got.runs["sleep"], pauses(c.reads)) {
				t.Errorf("the reads were %q seconds apart, want 5 between each of %d", got.runs["sleep"], c.reads)
			}
			for _, says := range c.says {
				if !strings.Contains(got.last, says) {
					t.Errorf("the check ends saying %q, want %q in it", got.last, says)
				}
			}
		})
	}
}

// stepOf is the one step of publish.yml's job whose script holds part.
func stepOf(t *testing.T, name, part string) step {
	t.Helper()
	var found []step
	for _, s := range every(t)["publish.yml"].Jobs[name].Steps {
		if strings.Contains(s.Run, part) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		t.Fatalf("publish.yml: %d steps of job %s hold %q, want one", len(found), name, part)
	}
	return found[0]
}

// THE CHART IS PUSHED AND SIGNED ONCE THE REGISTRY SHOWS IT: helm reads the
// manifest it has just pushed back to tag it, and cosign to sign it, and either
// may be told it is not found, so each is run again on an error, up to five
// times; what is signed is the digest of the push that succeeded, never one a
// failed push said. It runs the step's own script, as GitHub does.
// Mutation, red: run helm or cosign without the retry, run once, pass once the
// runs are used up, or pass a failed run's output on.
func TestTheChartIsPushedAndSignedOnceTheRegistryShowsIt(t *testing.T) {
	t.Parallel()
	const push = "push crewlet-operator-1.2.3.tgz oci://ghcr.io/example/charts"
	const sign = "sign --yes ghcr.io/example/charts/crewlet-operator@sha256:aaaa"
	const pushed, signed = "Digest: sha256:aaaa", "signed"
	script := filepath.Join(t.TempDir(), "step.sh")
	if err := os.WriteFile(script, []byte(stepOf(t, "chart", "helm push").Run), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"CHART_VERSION=1.2.3", "APP_VERSION=v1.2.3", "CHART_REPOSITORY=oci://ghcr.io/example/charts",
		"REGISTRY_USER=nobody", "REGISTRY_PASSWORD=none",
	}
	for name, c := range map[string]struct {
		helm, cosign  []string
		passes        bool
		pushes, signs int
		says          string // what the step's last line holds
	}{
		"both at once": {[]string{pushed}, []string{signed}, true, 1, 1, signed},
		"a push that errs, then one that succeeds": {
			[]string{notFound + `\nDigest: sha256:bbbb`, pushed}, []string{signed}, true, 2, 1, signed,
		},
		"a push that errs every time": {
			[]string{notFound, notFound, notFound, notFound, lastError, pushed}, []string{signed}, false, 5, 0,
			lastError,
		},
		"a signature that errs, then one that succeeds": {
			[]string{pushed}, []string{notFound, notFound, signed}, true, 1, 3, signed,
		},
		"a signature that errs every time": {
			[]string{pushed}, []string{notFound, notFound, notFound, notFound, lastError, signed}, false, 1, 5,
			lastError,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := ask(t, map[string][]string{helm: c.helm, cosign: c.cosign}, env, "bash", "-e", script)
			if (got.err == nil) != c.passes {
				t.Errorf("the step answered %v, want it to pass: %v", got.err, c.passes)
			}
			if !slices.Equal(got.runs[helm], slices.Repeat([]string{push}, c.pushes)) {
				t.Errorf("helm was run with %q, want %q %d times", got.runs[helm], push, c.pushes)
			}
			if !slices.Equal(got.runs[cosign], slices.Repeat([]string{sign}, c.signs)) {
				t.Errorf("cosign was run with %q, want %q %d times", got.runs[cosign], sign, c.signs)
			}
			if want := len(pauses(c.pushes)) + len(pauses(max(c.signs, 1))); len(got.runs["sleep"]) != want {
				t.Errorf("the step paused %d times, want %d", len(got.runs["sleep"]), want)
			}
			if !strings.Contains(got.last, c.says) {
				t.Errorf("the step ends saying %q, want %q in it", got.last, c.says)
			}
		})
	}
}

// PUBLISH.YML READS BACK WHAT IT TAGS, WITH A SCRIPT IT CHECKED OUT: the engine
// job's copy and the publish job's tags, each after the push that made them. A
// job that runs a script of the repository's without a checkout before it fails
// first on a push to main, past the gate and the scan.
// Mutation, red: drop the publish or the chart job's checkout, or either check.
func TestPublishReadsBackWhatItTagsWithScriptsItCheckedOut(t *testing.T) {
	t.Parallel()
	publish := every(t)["publish.yml"]
	for _, name := range []string{"engine", "publish"} {
		if !slices.ContainsFunc(publish.Jobs[name].Steps, func(s step) bool {
			_, after, pushed := strings.Cut(s.Run, "docker buildx imagetools create ")
			return pushed && strings.Contains(after, checkTag+" ")
		}) {
			t.Errorf("publish.yml: no step of job %s runs %s after its push", name, checkTag)
		}
	}
	var scripts int
	for name, j := range publish.Jobs {
		at := slices.IndexFunc(j.Steps, func(s step) bool { return strings.Contains(s.Run, "scripts/") })
		if at < 0 {
			continue
		}
		scripts++
		if !slices.ContainsFunc(j.Steps[:at], func(s step) bool { return strings.HasPrefix(s.Uses, "actions/checkout@") }) {
			t.Errorf("publish.yml: job %s runs a script of the repository's with no checkout before it", name)
		}
	}
	if scripts == 0 {
		t.Error("no job of publish.yml runs a script, so no checkout was checked")
	}
}
