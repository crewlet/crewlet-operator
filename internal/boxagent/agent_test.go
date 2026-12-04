package boxagent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// The command the cwd cases run and the file the file cases write.
const (
	printWorkdir = "pwd"
	digits       = "0123456789"
)

// TestMain runs the test binary as a job's supervisor where start-job runs it
// so, as the service's binary runs itself.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == SuperviseArgs[0] && os.Args[2] == SuperviseArgs[1] {
		if err := Supervise(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// newBox is a box of the test's own: a home, a state directory and an
// environment file holding env.
func newBox(t *testing.T, env map[string]string) *Config {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Home: filepath.Join(dir, "home"), State: filepath.Join(dir, "state"),
		EnvFile: filepath.Join(dir, "env.json"), Self: self}
	if err := os.MkdirAll(cfg.Home, 0o750); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.EnvFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killJobs(cfg) })
	return cfg
}

// killJobs ends every job a test left.
func killJobs(cfg *Config) {
	entries, _ := os.ReadDir(cfg.jobsDir())
	for _, e := range entries {
		if _, rec, err := cfg.record(e.Name()); err == nil {
			_ = syscall.Kill(-rec.Group, syscall.SIGCONT)
			_ = syscall.Kill(-rec.Group, syscall.SIGKILL)
		}
	}
}

// serve runs req against cfg, with body framed after it, and returns the
// answer and the bytes after it.
func serve(t *testing.T, cfg *Config, req *Request, body io.Reader) (Answer, []byte) {
	t.Helper()
	line, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	in := bytes.NewBuffer(append(line, '\n'))
	if body != nil {
		if err := WriteFrames(in, body); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := Serve(cfg, in, &out); err != nil {
		t.Fatalf("%s: %v", req.Op, err)
	}
	r := bufio.NewReader(&out)
	first, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("%s answered no line: %q", req.Op, out.String())
	}
	var a Answer
	if err := json.Unmarshal(first, &a); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(r)
	return a, rest
}

func refused(t *testing.T, a Answer, code boxproto.Code) boxproto.ProblemBody {
	t.Helper()
	if a.Problem == nil || a.Problem.Code != code {
		t.Fatalf("answered %+v, want a refusal %s", a, code)
	}
	return *a.Problem
}

func execIn(t *testing.T, cfg *Config, c boxproto.Command) *boxproto.ExecResult {
	t.Helper()
	a, _ := serve(t, cfg, &Request{Op: OpExec, Command: &c}, nil)
	if a.Exec == nil {
		t.Fatalf("exec %q answered %+v", c.Command, a)
	}
	return a.Exec
}

// eventually polls cond until it holds or ten seconds pass.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within ten seconds", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestAnExecRunsInTheWorkspaceWithTheBoxesEnvironment holds exec to the
// protocol: sh -c in the workspace by default, the box's environment with the
// command's over it and HOME the box's home, every exit status answered, a
// signal as 128 and its number, the streams clipped, and a timeout answered
// 124 with the group killed.
func TestAnExecRunsInTheWorkspaceWithTheBoxesEnvironment(t *testing.T) {
	cfg := newBox(t, map[string]string{"BOX_ONLY": "box", "BOTH": "box"})
	got := execIn(t, cfg, boxproto.Command{
		Command: `printf '%s %s %s %s' "$PWD" "$BOX_ONLY" "$BOTH" "$HOME"; echo err >&2; exit 3`,
		Env:     map[string]string{"BOTH": "command"},
	})
	workspace := filepath.Join(cfg.Home, boxproto.Workspace)
	if want := workspace + " box command " + cfg.Home; got.Stdout != want || got.Stderr != "err\n" || got.ExitCode != 3 {
		t.Errorf("exec answered %+v, want stdout %q, stderr err and exit 3", got, want)
	}

	if got := execIn(t, cfg, boxproto.Command{Command: printWorkdir, Cwd: "project/src"}); strings.TrimSpace(got.Stdout) !=
		filepath.Join(cfg.Home, "project", "src") {
		t.Errorf("a relative cwd ran in %q", got.Stdout)
	}
	if got := execIn(t, cfg, boxproto.Command{Command: printWorkdir, Cwd: boxproto.Home + "/abs"}); strings.TrimSpace(got.Stdout) !=
		filepath.Join(cfg.Home, "abs") {
		t.Errorf("an absolute cwd under the home ran in %q", got.Stdout)
	}
	for _, cwd := range []string{"/etc", "../outside", boxproto.Home + "x"} {
		c := boxproto.Command{Command: printWorkdir, Cwd: cwd}
		a, _ := serve(t, cfg, &Request{Op: OpExec, Command: &c}, nil)
		refused(t, a, boxproto.CodeOutsideHome)
	}

	if got := execIn(t, cfg, boxproto.Command{Command: "kill -TERM $$"}); got.ExitCode != 128+int(syscall.SIGTERM) ||
		!strings.Contains(got.Stderr, "killed by signal 15") {
		t.Errorf("a command killed by SIGTERM answered %+v, want 143 and the signal named", got)
	}

	big := execIn(t, cfg, boxproto.Command{Command: "head -c 300000 /dev/zero; head -c 300000 /dev/zero >&2"})
	if len(big.Stdout) != boxproto.OutputBytes || len(big.Stderr) != boxproto.OutputBytes {
		t.Errorf("streams of 300000 bytes answered %d and %d, want both clipped to %d",
			len(big.Stdout), len(big.Stderr), boxproto.OutputBytes)
	}

	marker := filepath.Join(cfg.Home, "left")
	timed := execIn(t, cfg, boxproto.Command{
		Command: "(sleep 2; touch " + marker + ") & echo started; sleep 30", TimeoutSeconds: 0.5,
	})
	if timed.ExitCode != timedOutExit || !strings.HasPrefix(timed.Stderr, "timed out after 500ms") || timed.Stdout != "started\n" {
		t.Errorf("a command past its timeout answered %+v, want 124, the notice and what it printed", timed)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a process the timed-out command started outlived it")
	}
}

// TestFilesAreWrittenWholeAndReadAsTheyStoodWhenOpened holds write and read to
// the protocol: a write replaces the file whole and a body cut short leaves
// it as it was; each of the four reads answers the size when opened; a
// missing file is empty; a path outside the home, a directory, a link and a
// file on the way are refused as the protocol names them.
func TestFilesAreWrittenWholeAndReadAsTheyStoodWhenOpened(t *testing.T) {
	cfg := newBox(t, nil)
	p := boxproto.Home + "/notes/today.txt"
	if a, _ := serve(t, cfg, &Request{Op: OpWrite, Path: p}, strings.NewReader(digits)); a.Problem != nil {
		t.Fatalf("the write was refused: %+v", a.Problem)
	}
	i64 := func(n int64) *int64 { return &n }
	for name, c := range map[string]struct {
		mode ReadMode
		want string
	}{
		"whole":                 {ReadMode{}, digits},
		"under its max":         {ReadMode{Max: i64(10)}, digits},
		"tail":                  {ReadMode{Tail: i64(3)}, "789"},
		"tail past its size":    {ReadMode{Tail: i64(99)}, digits},
		"range":                 {ReadMode{Offset: i64(2), Length: i64(3)}, "234"},
		"range past its end":    {ReadMode{Offset: i64(8), Length: i64(9)}, "89"},
		"range from beyond end": {ReadMode{Offset: i64(20), Length: i64(1)}, ""},
	} {
		a, bytesRead := serve(t, cfg, &Request{Op: OpRead, Path: p, Read: c.mode}, nil)
		if a.Problem != nil || a.Size != 10 || string(bytesRead) != c.want {
			t.Errorf("%s: answered %+v and %q, want size 10 and %q", name, a, bytesRead, c.want)
		}
	}
	a, _ := serve(t, cfg, &Request{Op: OpRead, Path: p, Read: ReadMode{Max: i64(9)}}, nil)
	if refused(t, a, boxproto.CodeFileTooLarge).Size != 10 {
		t.Errorf("a whole read past its max names size %d, want 10", a.Problem.Size)
	}

	var cut bytes.Buffer
	line, _ := json.Marshal(&Request{Op: OpWrite, Path: p})
	cut.Write(append(line, '\n'))
	cut.Write([]byte{0, 0, 0, 5, 'x', 'y'})
	var out bytes.Buffer
	if err := Serve(cfg, &cut, &out); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(cfg.Home, "notes", "today.txt")); string(data) != digits {
		t.Errorf("a body cut short changed the file to %q", data)
	}
	if left, _ := filepath.Glob(filepath.Join(cfg.Home, "notes", ".today.txt.crewlet-*")); len(left) > 0 {
		t.Errorf("a body cut short left its staging file %v", left)
	}

	if a, rest := serve(t, cfg, &Request{Op: OpRead, Path: boxproto.Home + "/missing/file"}, nil); a.Problem != nil ||
		a.Size != 0 || len(rest) != 0 {
		t.Errorf("a missing file answered %+v and %q, want size 0 and no bytes", a, rest)
	}
	for _, outside := range []string{"/etc/passwd", "notes/today.txt", boxproto.Home + "/../etc/passwd"} {
		a, _ := serve(t, cfg, &Request{Op: OpRead, Path: outside}, nil)
		refused(t, a, boxproto.CodeOutsideHome)
		a, _ = serve(t, cfg, &Request{Op: OpWrite, Path: outside}, strings.NewReader("x"))
		refused(t, a, boxproto.CodeOutsideHome)
	}

	if err := os.Symlink("/etc/hostname", filepath.Join(cfg.Home, "link")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, kind string
		onTheWay   bool
	}{
		{boxproto.Home + "/notes", boxproto.KindDirectory, false},
		{boxproto.Home, boxproto.KindDirectory, false},
		{boxproto.Home + "/link", boxproto.KindSymlink, false},
		{boxproto.Home + "/link/under", boxproto.KindSymlink, true},
		{boxproto.Home + "/notes/today.txt/under", "", true},
	} {
		a, _ := serve(t, cfg, &Request{Op: OpRead, Path: c.path}, nil)
		got := refused(t, a, boxproto.CodeNotRegularFile)
		if got.Kind != c.kind || got.OnTheWay != c.onTheWay {
			t.Errorf("reading %s names %q, on the way %v; want %q, %v", c.path, got.Kind, got.OnTheWay, c.kind, c.onTheWay)
		}
		a, _ = serve(t, cfg, &Request{Op: OpWrite, Path: c.path}, strings.NewReader("x"))
		refused(t, a, boxproto.CodeNotRegularFile)
	}
	if target, _ := os.ReadFile("/etc/hostname"); len(target) > 0 && string(target) == "x" {
		t.Error("a write followed a link out of the box")
	}
}

func startJob(t *testing.T, cfg *Config, command string) string {
	t.Helper()
	a, _ := serve(t, cfg, &Request{Op: OpStartJob, Command: &boxproto.Command{Command: command}}, nil)
	if a.Job == nil || a.Job.State != boxproto.JobRunning {
		t.Fatalf("start-job answered %+v", a)
	}
	return a.Job.ID
}

func jobState(t *testing.T, cfg *Config, id string) boxproto.JobState {
	t.Helper()
	a, _ := serve(t, cfg, &Request{Op: OpJob, Job: id}, nil)
	if a.Job == nil {
		t.Fatalf("job %s answered %+v", id, a)
	}
	return a.Job.State
}

// TestAJobIsRunningUntilItsSupervisorSeesItEnd holds a job's states: running
// while its shell lives, ended once its supervisor recorded its end, lost
// where its supervisor went first, and job_gone for an id the box never
// started.
func TestAJobIsRunningUntilItsSupervisorSeesItEnd(t *testing.T) {
	cfg := newBox(t, map[string]string{"JOB_VALUE": "from-box"})
	id := startJob(t, cfg, `echo "$JOB_VALUE" > out; sleep 0.3`)
	if got := jobState(t, cfg, id); got != boxproto.JobRunning {
		t.Errorf("a job just started is %s", got)
	}
	eventually(t, "the job ending", func() bool { return jobState(t, cfg, id) == boxproto.JobEnded })
	if data, _ := os.ReadFile(filepath.Join(cfg.Home, boxproto.Workspace, "out")); string(data) != "from-box\n" {
		t.Errorf("the job ran without the box's environment, or elsewhere than the workspace: %q", data)
	}

	lost := startJob(t, cfg, "sleep 30")
	_, rec, err := cfg.record(lost)
	if err != nil {
		t.Fatal(err)
	}
	supervisor := 0
	all, _ := pids()
	for _, pid := range all {
		if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); err == nil &&
			bytes.Contains(data, []byte("box\x00supervise")) {
			if s, err := statOf(pid); err == nil && s.session == pid {
				if children, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/task/" + strconv.Itoa(pid) + "/children"); strings.Contains(" "+string(children), " "+lost+" ") {
					supervisor = pid
				}
			}
		}
	}
	if supervisor == 0 {
		t.Fatal("no supervisor of the job found")
	}
	_ = syscall.Kill(supervisor, syscall.SIGKILL)
	_ = syscall.Kill(-rec.Group, syscall.SIGKILL)
	eventually(t, "the job being lost", func() bool { return jobState(t, cfg, lost) == boxproto.JobLost })

	for _, unknown := range []string{"999999", "1", "x", "007"} {
		a, _ := serve(t, cfg, &Request{Op: OpJob, Job: unknown}, nil)
		refused(t, a, boxproto.CodeJobGone)
	}
}

// TestAJobIsEndedByItsScriptAndKilledByItsGroup holds end and kill to the
// protocol: SIGUSR1 to a living process of the job alone, and a kill that
// returns once every process of the job's group is gone, the supervisor
// spared to record the end.
func TestAJobIsEndedByItsScriptAndKilledByItsGroup(t *testing.T) {
	cfg := newBox(t, nil)
	id := startJob(t, cfg, `trap 'echo ended > ended; exit 0' USR1; touch trapped; while :; do sleep 0.05; done`)
	pid, _ := strconv.Atoi(id)
	eventually(t, "the job's script setting its trap", func() bool {
		_, err := os.Stat(filepath.Join(cfg.Home, boxproto.Workspace, "trapped"))
		return err == nil
	})
	a, _ := serve(t, cfg, &Request{Op: OpEndJob, Job: id, PID: os.Getpid()}, nil)
	refused(t, a, boxproto.CodeNotJobProcess)
	if a, _ := serve(t, cfg, &Request{Op: OpEndJob, Job: id, PID: pid}, nil); a.Problem != nil {
		t.Fatalf("an end to the job's script was refused: %+v", a.Problem)
	}
	eventually(t, "the job ending on SIGUSR1", func() bool { return jobState(t, cfg, id) == boxproto.JobEnded })
	if data, _ := os.ReadFile(filepath.Join(cfg.Home, boxproto.Workspace, "ended")); string(data) != "ended\n" {
		t.Errorf("the job's script did not take SIGUSR1: %q", data)
	}

	stubborn := startJob(t, cfg, `trap '' TERM; sleep 60 & sleep 60 & wait`)
	_, rec, err := cfg.record(stubborn)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := serve(t, cfg, &Request{Op: OpKillJob, Job: stubborn}, nil); a.Problem != nil {
		t.Fatalf("the kill was refused: %+v", a.Problem)
	}
	if alive, _ := groupAlive(rec.Group); alive {
		t.Error("a kill returned with a process of the job's group alive")
	}
	eventually(t, "the killed job's end recorded", func() bool { return jobState(t, cfg, stubborn) == boxproto.JobEnded })
	a, _ = serve(t, cfg, &Request{Op: OpKillJob, Job: "424242"}, nil)
	refused(t, a, boxproto.CodeJobGone)
}

// TestAPauseStopsTheBoxesJobsUntilItResumes holds pause to stopping the
// processes of the box's jobs, and resume to continuing them, and outside a
// box to touching nothing else.
func TestAPauseStopsTheBoxesJobsUntilItResumes(t *testing.T) {
	cfg := newBox(t, nil)
	id := startJob(t, cfg, "sleep 60")
	pid, _ := strconv.Atoi(id)
	if a, _ := serve(t, cfg, &Request{Op: OpPause}, nil); a.Problem != nil {
		t.Fatal(a.Problem)
	}
	eventually(t, "the job stopping", func() bool { s, err := statOf(pid); return err == nil && s.state == 'T' })
	if s, _ := statOf(os.Getpid()); s.state == 'T' {
		t.Fatal("the pause stopped a process outside the box's jobs")
	}
	if a, _ := serve(t, cfg, &Request{Op: OpResume}, nil); a.Problem != nil {
		t.Fatal(a.Problem)
	}
	eventually(t, "the job continuing", func() bool { s, err := statOf(pid); return err == nil && s.state != 'T' })
}

// TestAWriteBodyIsFramed holds the frames to carrying every byte and their
// end, so a body that arrived whole is told from one cut short.
func TestAWriteBodyIsFramed(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), 5000)
	var framed bytes.Buffer
	if err := WriteFrames(&framed, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := readFrames(bufio.NewReader(bytes.NewReader(framed.Bytes())), &got); err != nil || !bytes.Equal(got.Bytes(), body) {
		t.Errorf("the frames read back %d bytes (%v), want %d", got.Len(), err, len(body))
	}
	short := framed.Bytes()[:framed.Len()-4]
	if err := readFrames(bufio.NewReader(bytes.NewReader(short)), io.Discard); err == nil {
		t.Error("frames without their end read as a whole body")
	}
}
