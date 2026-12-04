//go:build linux

package boxagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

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
