package boxagent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// The files of a job's record, in its directory under the agent's state: what
// its supervisor recorded as it started it, and how it ended.
const (
	jobFile   = "job.json"
	endedFile = "ended"
)

// SuperviseArgs are the arguments, after the executable, that run a job's
// supervisor: what start-job runs, and what the binary dispatches to
// Supervise.
var SuperviseArgs = []string{Command, "supervise"}

// Command is the binary's command that runs the agent: box install, init, op
// and supervise.
const Command = "box"

// The bounds of a kill: SIGTERM, five seconds, SIGKILL and five more, as the
// protocol states.
const killGrace = 5 * time.Second

// supervisorStart bounds how long start-job waits for its supervisor to
// name the job it started.
const supervisorStart = 30 * time.Second

// jobRecord is what a supervisor records of the job it started.
type jobRecord struct {
	PID   int    `json:"pid"`
	Group int    `json:"group"`
	Start uint64 `json:"start"`
}

// supervision is what start-job hands a supervisor on its stdin.
type supervision struct {
	Config  Config           `json:"config"`
	Command boxproto.Command `json:"command"`
}

func (cfg *Config) jobsDir() string { return filepath.Join(cfg.State, "jobs") }

// record reads job id's record; a job_gone refusal for an id that names none.
func (cfg *Config) record(id string) (string, *jobRecord, error) {
	pid, err := strconv.Atoi(id)
	if err != nil || pid < 2 || strconv.Itoa(pid) != id {
		return "", nil, jobGone(id)
	}
	dir := filepath.Join(cfg.jobsDir(), id)
	data, err := os.ReadFile(filepath.Join(dir, jobFile)) //nolint:gosec // the agent's own record, by a job id held to digits above
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, jobGone(id)
	}
	if err != nil {
		return "", nil, fmt.Errorf("reading job %s: %w", id, err)
	}
	var rec jobRecord
	if err := json.Unmarshal(data, &rec); err != nil || rec.PID != pid {
		return "", nil, fmt.Errorf("job %s's record does not read as one: %w", id, err)
	}
	return dir, &rec, nil
}

func jobGone(id string) *boxproto.ProblemBody {
	return &boxproto.ProblemBody{Code: boxproto.CodeJobGone, Message: fmt.Sprintf("no job %q in this box", id)}
}

func (cfg *Config) startJob(req *Request) (*Answer, error) {
	if req.Command == nil || req.Command.Command == "" {
		return &Answer{Problem: invalid("a job names its command")}, nil
	}
	if _, err := cfg.workdir(req.Command.Cwd); err != nil {
		return nil, err
	}
	spec, err := json.Marshal(supervision{Config: *cfg, Command: *req.Command})
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(cfg.Self, SuperviseArgs...) //nolint:noctx,gosec // this binary, which outlives the operation by design
	cmd.Stdin = strings.NewReader(string(spec))
	// A session of its own: it outlives this operation, and a kill of the
	// job's group, or a pause of the job's session, never reaches it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting the job's supervisor: %w", err)
	}
	named := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		named <- strings.TrimSpace(line)
	}()
	select {
	case id := <-named:
		if _, _, err := cfg.record(id); err != nil {
			_ = cmd.Wait()
			return nil, fmt.Errorf("the job's supervisor named no job it recorded (%q): %w", id, err)
		}
		// Released, not waited for: the supervisor lives on, and is reaped
		// by whatever adopts it once this operation exits.
		_ = cmd.Process.Release()
		return &Answer{Job: &boxproto.Job{ID: id, State: boxproto.JobRunning}}, nil
	case <-time.After(supervisorStart):
		_ = cmd.Process.Kill()
		return nil, errors.New("the job's supervisor named no job in time")
	}
}

// Supervise is a job's supervisor: it starts the job its stdin names in a
// session of its own, records it, names it on its stdout, and records how it
// ended once it has, before it reaps it, so a job read in between is still
// running.
func Supervise(in io.Reader, out *os.File) error {
	var spec supervision
	if err := json.NewDecoder(in).Decode(&spec); err != nil {
		return fmt.Errorf("reading the job: %w", err)
	}
	cfg := &spec.Config
	dir, err := cfg.workdir(spec.Command.Cwd)
	if err != nil {
		return err
	}
	env, err := cfg.environ(spec.Command.Env)
	if err != nil {
		return err
	}
	job := exec.Command("sh", "-c", spec.Command.Command) //nolint:gosec,noctx // the box runs what it is asked to, until it ends or is killed
	job.Dir, job.Env = dir, env
	job.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := job.Start(); err != nil {
		return fmt.Errorf("starting the job: %w", err)
	}
	pid := job.Process.Pid
	stat, err := statOf(pid)
	if err != nil {
		return fmt.Errorf("reading the job's process: %w", err)
	}
	jobDir := filepath.Join(cfg.jobsDir(), strconv.Itoa(pid))
	rec, err := json.Marshal(jobRecord{PID: pid, Group: stat.group, Start: stat.start})
	if err != nil {
		return err
	}
	if err := writeAtomic(jobDir, jobFile, rec); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, pid); err != nil {
		return err
	}
	// Closed, so the operation that started this reads its answer to the end
	// and exits, rather than waiting on a pipe this holds for the job's life.
	_ = out.Close()

	var info unix.Siginfo
	for {
		err = unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("waiting for job %d: %w", pid, err)
	}
	if err := writeAtomic(jobDir, endedFile, []byte(time.Now().UTC().Format(time.RFC3339))); err != nil {
		return err
	}
	_ = job.Wait()
	return nil
}

// writeAtomic writes data to name in dir, through a file renamed over it.
func writeAtomic(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

func ended(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, endedFile))
	return err == nil
}

func (cfg *Config) job(id string) (*Answer, error) {
	dir, rec, err := cfg.record(id)
	if err != nil {
		return nil, err
	}
	state := boxproto.JobRunning
	if ended(dir) {
		state = boxproto.JobEnded
	} else if s, err := statOf(rec.PID); err != nil || s.start != rec.Start {
		// Gone, or its pid another's: ended if its supervisor recorded it
		// meanwhile, else nothing saw it end.
		state = boxproto.JobLost
		if ended(dir) {
			state = boxproto.JobEnded
		}
	}
	return &Answer{Job: &boxproto.Job{ID: id, State: state}}, nil
}

func (cfg *Config) endJob(id string, pid int) (*Answer, error) {
	_, rec, err := cfg.record(id)
	if err != nil {
		return nil, err
	}
	if s, err := statOf(pid); pid < 2 || err != nil || s.group != rec.Group || s.state == 'Z' {
		return nil, &boxproto.ProblemBody{Code: boxproto.CodeNotJobProcess,
			Message: fmt.Sprintf("process %d is no living process of job %s", pid, id)}
	}
	if err := syscall.Kill(pid, syscall.SIGUSR1); err != nil {
		// Gone since it was read: no living process of the job.
		return nil, &boxproto.ProblemBody{Code: boxproto.CodeNotJobProcess,
			Message: fmt.Sprintf("process %d of job %s took no signal: %v", pid, id, err)}
	}
	return &Answer{}, nil
}

func (cfg *Config) killJob(id string) (*Answer, error) {
	_, rec, err := cfg.record(id)
	if err != nil {
		return nil, err
	}
	if rec.Group < 2 {
		return &Answer{Problem: &boxproto.ProblemBody{Code: boxproto.CodeNoJobGroup,
			Message: fmt.Sprintf("job %s recorded no process group", id)}}, nil
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if err := syscall.Kill(-rec.Group, sig); errors.Is(err, syscall.ESRCH) {
			return &Answer{}, nil
		}
		gone, err := awaitGroupGone(rec.Group, killGrace)
		if err != nil {
			return nil, err
		}
		if gone {
			return &Answer{}, nil
		}
	}
	return nil, fmt.Errorf("job %s's processes outlived SIGKILL", id)
}

// The signals a pause and a resume send.
const (
	stopSignal     = syscall.SIGSTOP
	continueSignal = syscall.SIGCONT
)

// signalBox sends sig to every process of the box but its first and this
// one, in a box; to the processes of its jobs' sessions anywhere else.
func (cfg *Config) signalBox(sig syscall.Signal) (*Answer, error) {
	box := inBox()
	sessions := map[int]bool{}
	if !box {
		entries, err := os.ReadDir(cfg.jobsDir())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			if _, rec, err := cfg.record(e.Name()); err == nil {
				sessions[rec.PID] = true
			}
		}
	}
	all, err := pids()
	if err != nil {
		return nil, err
	}
	self := os.Getpid()
	for _, pid := range all {
		if pid == 1 || pid == self {
			continue
		}
		if !box {
			if s, err := statOf(pid); err != nil || !sessions[s.session] {
				continue
			}
		}
		_ = syscall.Kill(pid, sig)
	}
	return &Answer{}, nil
}
