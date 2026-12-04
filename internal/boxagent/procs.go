package boxagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// procStat is what the kernel says of one process in /proc/<pid>/stat.
type procStat struct {
	state          byte
	group, session int
	// start is the process's start time in clock ticks after boot, which
	// tells a pid reused since from the process it named.
	start uint64
}

// statOf reads pid's stat, errNoProcess where there is no such process.
func statOf(pid int) (procStat, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return procStat{}, errNoProcess
	}
	if err != nil {
		return procStat{}, err
	}
	// The command name is the process's to choose and may hold spaces or
	// parentheses: the fields are counted after the last ") ".
	_, after, ok := bytes.CutLast(data, []byte(") "))
	if !ok {
		return procStat{}, fmt.Errorf("/proc/%d/stat does not read as a stat line", pid)
	}
	fields := strings.Fields(string(after))
	// state is field 3, pgrp 5, session 6 and starttime 22 of the line, the
	// first two of which precede the ") ".
	if len(fields) < 20 {
		return procStat{}, fmt.Errorf("/proc/%d/stat has %d fields after its name", pid, len(fields))
	}
	group, errGroup := strconv.Atoi(fields[2])
	session, errSession := strconv.Atoi(fields[3])
	start, errStart := strconv.ParseUint(fields[19], 10, 64)
	if err := errors.Join(errGroup, errSession, errStart); err != nil {
		return procStat{}, fmt.Errorf("/proc/%d/stat: %w", pid, err)
	}
	return procStat{state: fields[0][0], group: group, session: session, start: start}, nil
}

// pids are every process /proc lists.
func pids() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			out = append(out, pid)
		}
	}
	return out, nil
}

// groupAlive reports whether a process of group lives, a zombie aside.
func groupAlive(group int) (bool, error) {
	all, err := pids()
	if err != nil {
		return false, err
	}
	for _, pid := range all {
		if s, err := statOf(pid); err == nil && s.group == group && s.state != 'Z' {
			return true, nil
		}
	}
	return false, nil
}

// groupPoll is how often a kill reads whether its group is gone.
const groupPoll = 50 * time.Millisecond

// awaitGroupGone waits up to within for group to have no living process, and
// reports whether it has none.
func awaitGroupGone(group int, within time.Duration) (bool, error) {
	deadline := time.Now().Add(within)
	for {
		alive, err := groupAlive(group)
		if err != nil || !alive {
			return !alive, err
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		time.Sleep(groupPoll)
	}
}

// initMarker is what the command line of a box's first process holds: this
// binary's init.
var initMarker = []byte("box\x00init\x00")

// inBox reports whether the agent runs in a box: the first process of its
// pid namespace is this binary's init, so every other process is the box's.
func inBox() bool {
	cmdline, err := os.ReadFile("/proc/1/cmdline")
	return err == nil && bytes.Contains(cmdline, initMarker)
}
