package boxagent

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// DefaultExecTimeout bounds an exec whose request names no timeout: the
// engine always sends one, ten minutes where its caller named none.
const DefaultExecTimeout = 10 * time.Minute

// timedOutExit is the status of an exec cut off by its timeout, as a shell's
// timeout(1) and the engine's own boxes report it.
const timedOutExit = 124

// local is p, an absolute path under boxproto.Home, as a path under the
// agent's home; an outside_home refusal for any other.
func (cfg *Config) local(p string) (string, error) {
	if !strings.HasPrefix(p, "/") {
		return "", outsideHome(p)
	}
	clean := path.Clean(p)
	rest, ok := strings.CutPrefix(clean, boxproto.Home)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return "", outsideHome(p)
	}
	return cfg.Home + rest, nil
}

func outsideHome(p string) *boxproto.ProblemBody {
	return &boxproto.ProblemBody{Code: boxproto.CodeOutsideHome,
		Message: fmt.Sprintf("%q is not an absolute path under %s", p, boxproto.Home)}
}

// workdir is a command's working directory: absolute under the home, or
// relative to it, and the workspace for none. It is made if it is missing, as
// a container runtime makes a working directory it is given.
func (cfg *Config) workdir(cwd string) (string, error) {
	if cwd == "" {
		cwd = boxproto.Workspace
	}
	if !strings.HasPrefix(cwd, "/") {
		cwd = boxproto.Home + "/" + cwd
	}
	dir, err := cfg.local(cwd)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("making the working directory %s: %w", cwd, err)
	}
	return dir, nil
}

// environ is a command's environment: the agent's own, the box's over it,
// the command's over that, and HOME the box's home.
func (cfg *Config) environ(own map[string]string) ([]string, error) {
	box, err := cfg.boxEnv()
	if err != nil {
		return nil, err
	}
	merged := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			merged[k] = v
		}
	}
	maps.Copy(merged, box)
	maps.Copy(merged, own)
	merged["HOME"] = cfg.Home
	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out, nil
}

// clipped keeps the first boxproto.OutputBytes of what is written to it and
// takes the rest without keeping it, so a command is never blocked on a full
// pipe.
type clipped struct{ buf bytes.Buffer }

func (c *clipped) Write(p []byte) (int, error) {
	if room := boxproto.OutputBytes - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (cfg *Config) exec(req *Request) (*Answer, error) {
	if req.Command == nil || req.Command.Command == "" {
		return &Answer{Problem: invalid("an exec names its command")}, nil
	}
	c := req.Command
	dir, err := cfg.workdir(c.Cwd)
	if err != nil {
		return nil, err
	}
	env, err := cfg.environ(c.Env)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(c.TimeoutSeconds * float64(time.Second))
	if timeout <= 0 {
		timeout = DefaultExecTimeout
	}
	var stdout, stderr clipped
	cmd := exec.Command("sh", "-c", c.Command) //nolint:gosec,noctx // the box runs what it is asked to; its timeout kills the group below
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, &stdout, &stderr
	// A group of its own, so the timeout ends everything it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting the command: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		said := "timed out after " + timeout.String()
		if asked := time.Duration(req.AskedTimeoutSeconds * float64(time.Second)); asked > timeout {
			said += fmt.Sprintf(", the longest the box service runs a command, short of the %s asked for: "+
				"run a longer command as a job", asked)
		}
		if s := strings.TrimSpace(stderr.buf.String()); s != "" {
			said += "\n" + s
		}
		return &Answer{Exec: &boxproto.ExecResult{ExitCode: timedOutExit, Stdout: stdout.buf.String(), Stderr: said}}, nil
	}
	code, said := exitOf(cmd.ProcessState, stderr.buf.String())
	return &Answer{Exec: &boxproto.ExecResult{ExitCode: code, Stdout: stdout.buf.String(), Stderr: said}}, nil
}

// exitOf is a finished command's status, a signal read as a shell reads one:
// 128 and its number, named after what the command printed.
func exitOf(state *os.ProcessState, stderr string) (int, string) {
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return state.ExitCode(), stderr
	}
	note := fmt.Sprintf("killed by signal %d (%s)", int(status.Signal()), status.Signal())
	if s := strings.TrimRight(stderr, "\n"); s != "" {
		note = s + "\n" + note
	}
	return 128 + int(status.Signal()), note
}

// errNoProcess is a pid that names no living process.
var errNoProcess = errors.New("no such process")
