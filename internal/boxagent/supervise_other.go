//go:build !linux

package boxagent

import (
	"errors"
	"io"
	"os"
)

// Supervise refuses: a job's supervisor waits for its job without reaping it
// (waitid with WNOWAIT), which Linux alone offers, and every box is a Linux
// pod. The rest of the agent builds anywhere, so the service does too.
func Supervise(io.Reader, *os.File) error {
	return errors.New("a box's jobs run on Linux alone")
}
