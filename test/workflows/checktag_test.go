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

// The stand-ins check-tag.sh runs in place of the real programs: docker
// answers its n-th call with line n of $STANDIN/answers, a digest on stdout or
// anything else as an error, and sleep returns at once. Each writes down what
// it was called with.
const (
	standInDocker = `#!/bin/sh
echo "$*" >>"$STANDIN/asked"
answer="$(sed -n "$(grep -c '' "$STANDIN/asked")p" "$STANDIN/answers")"
case "$answer" in
sha256:*) echo "$answer" ;;
*) echo "$answer" >&2; exit 1 ;;
esac
`
	standInSleep = `#!/bin/sh
echo "$1" >>"$STANDIN/slept"
`
)

// A TAG IS READ BACK UNTIL THE REGISTRY ANSWERS, AND ITS ANSWER IS FINAL: a
// registry may not show a tag in the second it took the push, so a read that
// errs is asked again, up to five in all, the last error said when none
// answers; a tag that names another digest fails on the read that says so.
// Mutation, red: read once, ask again after another digest, pass once the
// reads are used up, or drop the pause.
func TestAPushedTagIsReadBackUntilTheRegistryAnswers(t *testing.T) {
	t.Parallel()
	const tag, want, other = "ghcr.io/example/image:v1", "sha256:aaaa", "sha256:bbbb"
	// Written before a case starts a program: a file still open for writing in
	// a process another case is forking does not run (ETXTBSY).
	bin := t.TempDir()
	for file, body := range map[string]string{"docker": standInDocker, "sleep": standInSleep} {
		//nolint:gosec // G306: the stand-ins are programs, so they need the execute bit.
		if err := os.WriteFile(filepath.Join(bin, file), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		answers []string // what docker says, read by read
		passes  bool
		reads   int
		says    []string // what the check's last line holds
	}{
		"the digest at once":            {[]string{want}, true, 1, nil},
		"two errors, then the digest":   {[]string{"error 1", "error 2", want}, true, 3, nil},
		"the digest on the last read":   {[]string{"e", "e", "e", "e", want}, true, 5, nil},
		"an error every time":           {[]string{"e", "e", "e", "e", "error 5", want}, false, 5, []string{tag, "error 5"}},
		"another digest":                {[]string{other, want}, false, 1, []string{tag, other, want}},
		"an error, then another digest": {[]string{"e", other, want}, false, 2, []string{tag, other, want}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			answers := []byte(strings.Join(c.answers, "\n") + "\n")
			if err := os.WriteFile(filepath.Join(dir, "answers"), answers, 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), filepath.Join(repoRoot(t), checkTag), tag, want)
			cmd.Env = append(os.Environ(), "STANDIN="+dir, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err == nil) != c.passes {
				t.Errorf("the check answered %v, want it to pass: %v\n%s", err, c.passes, out)
			}
			asked := slices.Repeat([]string{"buildx imagetools inspect " + tag + " --format {{.Manifest.Digest}}"}, c.reads)
			if got := called(t, dir, "asked"); !slices.Equal(got, asked) {
				t.Errorf("docker was called with %q, want %q", got, asked)
			}
			if got := called(t, dir, "slept"); !slices.Equal(got, slices.Repeat([]string{"5"}, c.reads-1)) {
				t.Errorf("the reads were %q seconds apart, want 5 between each of %d", got, c.reads)
			}
			for _, says := range c.says {
				if !strings.Contains(lastLine(out), says) {
					t.Errorf("the check ends saying %q, want %q in it", lastLine(out), says)
				}
			}
		})
	}
}

// called is what a stand-in wrote down in file, a line a call.
func called(t *testing.T, dir, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(filepath.Join(dir, file)))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// lastLine is the last line of what a program said.
func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return lines[len(lines)-1]
}

// PUBLISH.YML READS BACK WHAT IT TAGS, WITH A SCRIPT IT CHECKED OUT: the engine
// job's copy and the publish job's tags, each after the push that made them.
// A job that runs the script without a checkout before it fails first on a push
// to main, past the gate and the scan.
// Mutation, red: drop the publish job's checkout, or either check.
func TestPublishReadsBackWhatItTagsWithTheScriptItCheckedOut(t *testing.T) {
	t.Parallel()
	publish := every(t)["publish.yml"]
	for _, name := range []string{"engine", "publish"} {
		steps := publish.Jobs[name].Steps
		at := slices.IndexFunc(steps, func(s step) bool {
			_, after, pushed := strings.Cut(s.Run, "docker buildx imagetools create ")
			return pushed && strings.Contains(after, checkTag+" ")
		})
		if at < 0 {
			t.Errorf("publish.yml: no step of job %s runs %s after its push", name, checkTag)
			continue
		}
		if !slices.ContainsFunc(steps[:at], func(s step) bool { return strings.HasPrefix(s.Uses, "actions/checkout@") }) {
			t.Errorf("publish.yml: job %s runs %s with no checkout before it", name, checkTag)
		}
	}
}
