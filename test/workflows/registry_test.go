package workflows

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The scripts publish.yml reads back with what it pushed, a tag and an image's
// signature and provenance, as its steps name them.
const checkTag, checkSigned = "scripts/check-tag.sh", "scripts/check-signed.sh"

// publish.yml's two jobs that sign and tag: the box, and everything else.
const boxPublish, publishRest = "box-publish", "publish"

// The programs of publish.yml's that ask a registry.
const docker, helm, cosign, gh = "docker", "helm", "cosign", "gh"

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
	for _, program := range []string{docker, helm, cosign, gh, "sleep"} {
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

// What the registry holds of an image: the list of what belongs to it, and the
// two manifests cosign and actions/attest each add to it.
const (
	listsBoth       = `{"manifests": [{"digest": "sha256:51"}, {"digest": "sha256:a7"}]}`
	listsSignature  = `{"manifests": [{"digest": "sha256:51"}]}`
	listsProvenance = `{"manifests": [{"digest": "sha256:a7"}]}`
	signature       = `{"annotations": {"dev.sigstore.bundle.predicateType": "https://sigstore.dev/cosign/sign/v1"}}`
	provenance      = `{"annotations": {"dev.sigstore.bundle.predicateType": "https://slsa.dev/provenance/v1"}}`
)

// noSignature is what the check says of a list that lost the signature.
const noSignature = "holds no https://sigstore.dev/cosign/sign/v1"

// AN IMAGE IS SIGNED AND ATTESTED ONLY WHERE ONE LIST SAYS BOTH: the attestation
// can be written over the signature, and an older copy of the list, which holds
// the signature alone, may answer a second read.
// Mutation, red: want either one, take an entry of another kind for one of them,
// or read the list once for each.
func TestAnImageIsSignedOnlyWhereOneListHoldsBoth(t *testing.T) {
	t.Parallel()
	const image = "ghcr.io/example/image"
	for name, c := range map[string]struct {
		answers []string
		passes  bool
		says    string // what the check's last line holds
	}{
		"both":                       {[]string{listsBoth, signature, provenance}, true, ""},
		"the provenance alone":       {[]string{listsProvenance, provenance, listsSignature, signature}, false, noSignature},
		"the signature alone":        {[]string{listsSignature, signature, listsProvenance, provenance}, false, "slsa.dev"},
		"neither":                    {[]string{`{"manifests": []}`}, false, "nothing"},
		"an entry of no kind":        {[]string{listsBoth, `{}`, provenance}, false, noSignature},
		"no list":                    {[]string{notFound}, false, notFound},
		"an entry that is not there": {[]string{listsBoth, signature, notFound}, false, notFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := ask(t, map[string][]string{docker: c.answers}, nil, checkSigned, image+"@sha256:aaaa")
			if (got.err == nil) != c.passes || !strings.Contains(got.last, c.says) {
				t.Errorf("the check answered %v, saying %q: want it to pass: %v, with %q in it",
					got.err, got.last, c.passes, c.says)
			}
			lists := slices.DeleteFunc(slices.Clone(got.runs[docker]), func(run string) bool {
				return run != "buildx imagetools inspect --raw "+image+":sha256-aaaa"
			})
			if len(lists) != 1 {
				t.Errorf("the list was read %d times, want once: %q", len(lists), got.runs[docker])
			}
		})
	}
}

// THE MANAGER IMAGE AND THE BOX ARE EACH HELD TO THEIR SIGNATURE AND THEIR
// PROVENANCE by the step's own script: what the registry lists first, then the
// commands a user verifies them with, at this ref's identity. Each is run again
// on an error, up to five times, and a signature that stays lost ends the step
// red.
// Mutation, red: drop any of the three or its retry, or verify the signature of
// another workflow, ref or image, in either job.
func TestTheImageIsHeldToItsSignatureAndProvenance(t *testing.T) {
	t.Parallel()
	// Each job's own image, by a name and a digest of its own, so one that
	// verifies the other's is seen.
	images := map[string]string{
		publishRest: "ghcr.io/example/operator@sha256:aaaa",
		boxPublish:  "ghcr.io/example/operator/box@sha256:bbbb",
	}
	const workflow = "example/operator/.github/workflows/publish.yml"
	const signed = "verify %s --certificate-identity https://github.com/" + workflow +
		"@refs/tags/v1.2.3 --certificate-oidc-issuer https://token.actions.githubusercontent.com"
	const attested = "attestation verify oci://%s --repo example/operator --signer-workflow " + workflow +
		" --source-ref refs/tags/v1.2.3"
	scripts := map[string]string{}
	for name := range images {
		scripts[name] = filepath.Join(t.TempDir(), "step.sh")
		if err := os.WriteFile(scripts[name], []byte(stepOf(t, name, checkSigned).Run), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{
		"IMAGE=ghcr.io/example/operator", "MANAGER_DIGEST=sha256:aaaa",
		"BOX_IMAGE=ghcr.io/example/operator/box", "BOX_DIGEST=sha256:bbbb",
		"GITHUB_REPOSITORY=example/operator", "GITHUB_REF=refs/tags/v1.2.3",
	}
	const verified = "verified"
	both, ok := []string{listsBoth, signature, provenance}, []string{verified}
	failing := []string{notFound, notFound, notFound, notFound, lastError, verified}
	for name, c := range map[string]struct {
		docker, cosign, gh        []string
		passes                    bool
		verifies, attests, pauses int    // how often cosign, gh and sleep are run
		says                      string // what the step's last line holds
	}{
		"all at once": {both, ok, ok, true, 1, 1, 0, ""},
		"an older list, then the newest": {
			slices.Concat([]string{notFound, listsSignature, signature}, both), ok, ok, true, 1, 1, 2, "",
		},
		"a signature that stays lost": {
			slices.Repeat([]string{listsProvenance, provenance}, 6), ok, ok, false, 0, 0, 4, noSignature,
		},
		"a signature that verifies late":   {both, []string{notFound, verified}, ok, true, 2, 1, 1, ""},
		"a signature that never verifies":  {both, failing, ok, false, 5, 0, 4, lastError},
		"a provenance that verifies late":  {both, ok, []string{notFound, verified}, true, 1, 2, 1, ""},
		"a provenance that never verifies": {both, ok, failing, false, 1, 5, 4, lastError},
	} {
		for job, script := range scripts {
			t.Run(job+"/"+name, func(t *testing.T) {
				t.Parallel()
				got := ask(t, map[string][]string{docker: c.docker, cosign: c.cosign, gh: c.gh}, env, "bash", "-e", script)
				if (got.err == nil) != c.passes || !strings.Contains(got.last, c.says) {
					t.Errorf("the step answered %v, saying %q: want it to pass: %v, with %q in it",
						got.err, got.last, c.passes, c.says)
				}
				for program, want := range map[string][]string{
					cosign:  slices.Repeat([]string{fmt.Sprintf(signed, images[job])}, c.verifies),
					gh:      slices.Repeat([]string{fmt.Sprintf(attested, images[job])}, c.attests),
					"sleep": pauses(c.pauses + 1),
				} {
					if !slices.Equal(got.runs[program], want) {
						t.Errorf("%s was run with\n\t%q\nwant\n\t%q", program, got.runs[program], want)
					}
				}
			})
		}
	}
}

// NOTHING POINTS AT AN IMAGE BEFORE IT IS SIGNED, and at the manager image or
// the box before its signature and its provenance hold: the check comes after
// both are written, or it would pass before the second could drop the first. The
// chart and the Release come after the publish job.
// Mutation, red: move any of the steps past its neighbour in either job, or tag
// the engine before it is signed.
func TestNothingPointsAtAnImageBeforeItsSignatureHolds(t *testing.T) {
	t.Parallel()
	jobs := every(t)["publish.yml"].Jobs
	only := func(name, part string) int {
		steps := jobs[name].Steps
		holds := func(s step) bool { return strings.Contains(s.Run, part) || strings.HasPrefix(s.Uses, part) }
		at := slices.IndexFunc(steps, holds)
		if at < 0 || slices.ContainsFunc(steps[at+1:], holds) {
			t.Fatalf("publish.yml: want exactly one step of job %s to hold %q", name, part)
		}
		return at
	}
	for name, order := range map[string][]string{
		publishRest: {
			`cosign sign --yes "${IMAGE}@`, "actions/attest@", checkSigned + " ", `imagetools create "${args[@]}" "${IMAGE}@`,
		},
		boxPublish: {
			`cosign sign --yes "${BOX_IMAGE}@`, "actions/attest@", checkSigned + " ", `imagetools create --tag "${BOX_IMAGE}:`,
		},
	} {
		at := make([]int, len(order))
		for i, part := range order {
			at[i] = only(name, part)
		}
		if !slices.IsSorted(at) {
			t.Errorf("publish.yml's %s job has %q at steps %v, want them in that order", name, order, at)
		}
	}
	engine := jobs[publishRest].Steps[only(publishRest, `cosign sign --yes "${ENGINE_IMAGE}@`)].Run
	before, _, tagged := strings.Cut(engine, "imagetools create ")
	if !tagged || !strings.Contains(before, "cosign sign ") {
		t.Errorf("publish.yml: the engine is tagged before it is signed:\n%s", engine)
	}
}

// PUBLISH.YML READS BACK WHAT IT TAGS, WITH A SCRIPT IT CHECKED OUT: the engine
// job's copy and the publishing jobs' tags, each after the push that made them.
// A job that runs a script of the repository's without a checkout before it
// fails first on a push to main, past the gate and the scan.
// Mutation, red: drop the publish or the chart job's checkout, or any check.
func TestPublishReadsBackWhatItTagsWithScriptsItCheckedOut(t *testing.T) {
	t.Parallel()
	publish := every(t)["publish.yml"]
	for name, want := range map[string]int{"engine": 1, publishRest: 2, boxPublish: 1} {
		var pushes int
		for _, s := range publish.Jobs[name].Steps {
			_, after, pushed := strings.Cut(s.Run, "docker buildx imagetools create ")
			if !pushed {
				continue
			}
			pushes++
			if !strings.Contains(after, checkTag+" ") {
				t.Errorf("publish.yml: job %s does not run %s after this push:\n%s", name, checkTag, s.Run)
			}
		}
		if pushes != want {
			t.Errorf("publish.yml: %d steps of job %s push a tag, want %d", pushes, name, want)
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

// THE BOX IS TAGGED AS THE ENGINE IS, AND A REBUILD BY ITS DAY AS WELL, so the
// tag of a push's own build stays on the box that build signed. It runs the
// names job's own script, as GitHub does.
// Mutation, red: drop the day, give it to a push, or tag a release's box by its
// commit.
func TestTheBoxIsTaggedAsTheEngineAndARebuildByItsDay(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "step.sh")
	if err := os.WriteFile(script, []byte(stepOf(t, "names", "box-tag=").Run), 0o600); err != nil {
		t.Fatal(err)
	}
	const sha, short = "0123456789abcdef0123456789abcdef01234567", "sha-0123456789ab"
	for name, c := range map[string]struct {
		event, ref string
		passes     bool
		engine     string
		box        string // the pattern its tag matches whole
	}{
		"a push to main": {onPush, "refs/heads/main", true, short, `^` + short + `$`},
		"a schedule":     {onSchedule, "refs/heads/main", true, short, `^` + short + `-20[0-9]{6}$`},
		"a release tag":  {onPush, "refs/tags/v1.2.3", true, "v1.2.3", `^v1\.2\.3$`},
		"a branch":       {onSchedule, "refs/heads/feature", false, "", `^$`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			output := filepath.Join(t.TempDir(), "output")
			got := ask(t, nil, []string{
				"GITHUB_EVENT_NAME=" + c.event, "GITHUB_REF=" + c.ref, "GITHUB_REF_NAME=" + filepath.Base(c.ref),
				"GITHUB_SHA=" + sha, "GITHUB_OUTPUT=" + output,
			}, "bash", "-e", script)
			if (got.err == nil) != c.passes {
				t.Fatalf("the step answered %v, want it to pass: %v", got.err, c.passes)
			}
			raw, err := os.ReadFile(filepath.Clean(output))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			tags := map[string]string{}
			for line := range strings.Lines(string(raw)) {
				key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
				tags[key] = value
			}
			if tags["engine-tag"] != c.engine || !regexp.MustCompile(c.box).MatchString(tags["box-tag"]) {
				t.Errorf("the engine is tagged %q and the box %q, want %q and %s",
					tags["engine-tag"], tags["box-tag"], c.engine, c.box)
			}
		})
	}
}
