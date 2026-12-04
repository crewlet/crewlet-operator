package boxagent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// Init is a box's first process: it makes the box's workspace and its own
// state directory, then reaps every process the box's namespace hands it, as
// a job's supervisor is once the operation that started it exits, until it is
// asked to stop. A process nobody reaps would linger as a zombie for the
// box's life.
func Init(cfg *Config) error {
	if err := os.MkdirAll(filepath.Join(cfg.Home, boxproto.Workspace), 0o750); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.jobsDir(), 0o700); err != nil {
		return err
	}
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGCHLD, syscall.SIGTERM, syscall.SIGINT)
	for sig := range signals {
		if sig != syscall.SIGCHLD {
			return nil
		}
		for {
			var status syscall.WaitStatus
			pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
			if pid <= 0 || err != nil {
				break
			}
		}
	}
	return nil
}

// Executable is the agent's name in the directory Install copies it to.
const Executable = "crewlet-sandboxd"

// Install copies this executable to dir, where a box's containers run it:
// how the service's image hands its agent to a box whose image is another's.
func Install(dir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	src, err := os.Open(self) //nolint:gosec // this executable, by the kernel's own name for it
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	dst := filepath.Join(dir, Executable)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755) //nolint:gosec // an executable for the box's user
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		return fmt.Errorf("copying the agent to %s: %w", dst, err)
	}
	return errors.Join(out.Close())
}
