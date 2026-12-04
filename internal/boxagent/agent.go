// Package boxagent is what runs inside every box crewlet-sandboxd makes: the
// box's first process, which reaps what it is handed, and the operations the
// service runs in the box, one process each, over the stdin and stdout of a
// Kubernetes exec (internal/sandboxd).
//
// # One operation, one process
//
// The service reaches a box only through the API server's exec of this
// binary, never over the box's network, so a box needs no listener and no
// credential of its own, and the policy that keeps a box from everything but
// its engine also keeps it from the service. Each operation reads one
// [Request] as the first line of its stdin and writes one [Answer] as the
// first line of its stdout: a write's bytes follow the request in frames, and
// a read's follow the answer, raw.
//
// # Jobs
//
// A detached job runs under a supervisor of its own, a process of this binary
// in a session of its own, which starts the job's shell in a further session,
// so the job's process group is the shell's and a kill of it spares the
// supervisor. The supervisor records the job when it starts and how it ended
// once it has, before it reaps it, so a job is running while its shell lives,
// ended once the supervisor saw it end, and lost when neither holds: the
// supervisor gone with nothing recorded. The job's id is its shell's pid.
//
// # Pause
//
// A pause stops every process of the box but its first and the agent's own,
// where the agent runs in a box (the box's first process is this binary's
// init), and the processes of its jobs' sessions alone anywhere else, so a
// test on a machine of its own stops nothing but its jobs.
package boxagent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// Config is where an agent finds the box it serves.
type Config struct {
	// Home is the directory the protocol's home (boxproto.Home) is in the
	// box: the same path in a box, another in a test.
	Home string
	// State is the agent's own directory, where it records jobs.
	State string
	// EnvFile is the box's environment, a JSON object of variables every
	// command and job runs with; a missing file is none.
	EnvFile string
	// Self is this executable, which a job's supervisor runs as.
	Self string
}

// The operations of a Request.
const (
	OpExec     = "exec"
	OpStartJob = "start-job"
	OpJob      = "job"
	OpEndJob   = "end-job"
	OpKillJob  = "kill-job"
	OpWrite    = "write"
	OpRead     = "read"
	OpPause    = "pause"
	OpResume   = "resume"
)

// Request is one operation, the first line of the operation's stdin.
type Request struct {
	Op string `json:"op"`
	// Command is what exec and start-job run.
	Command *boxproto.Command `json:"command,omitempty"`
	// AskedTimeoutSeconds is the timeout an exec's caller asked for where
	// the service runs the command for less, Command.TimeoutSeconds: an exec
	// that runs out of that says the service's bound ended it.
	AskedTimeoutSeconds float64 `json:"asked_timeout_seconds,omitempty"`
	// Job is the job of job, end-job and kill-job, and PID the process
	// end-job signals.
	Job string `json:"job,omitempty"`
	PID int    `json:"pid,omitempty"`
	// Path is the file of read and write, a path under boxproto.Home.
	Path string `json:"path,omitempty"`
	// Read is which bytes of the file a read answers.
	Read ReadMode `json:"read,omitzero"`
}

// ReadMode picks one of a read's four modes: Max for the whole file or a
// refusal past it, Tail for its last bytes, Offset and Length for a range,
// none for the whole file.
type ReadMode struct {
	Max    *int64 `json:"max,omitempty"`
	Tail   *int64 `json:"tail,omitempty"`
	Offset *int64 `json:"offset,omitempty"`
	Length *int64 `json:"length,omitempty"`
}

// Answer is an operation's outcome, the first line of its stdout: a refusal,
// or what it answers. A read's bytes follow it.
type Answer struct {
	Problem *boxproto.ProblemBody `json:"problem,omitempty"`
	Exec    *boxproto.ExecResult  `json:"exec,omitempty"`
	Job     *boxproto.Job         `json:"job,omitempty"`
	// Size is a read's file size when it was opened.
	Size int64 `json:"size,omitempty"`
}

// Serve runs the one operation in in and answers it on out. An error is a
// failure of the agent's own, which the service answers as unavailable; a
// refusal is an Answer.
func Serve(cfg *Config, in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("reading the request: %w", err)
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		return answer(out, &Answer{Problem: invalid("the request does not decode: " + err.Error())})
	}
	var (
		a       *Answer
		payload io.ReadCloser
	)
	switch req.Op {
	case OpExec:
		a, err = cfg.exec(&req)
	case OpStartJob:
		a, err = cfg.startJob(&req)
	case OpJob:
		a, err = cfg.job(req.Job)
	case OpEndJob:
		a, err = cfg.endJob(req.Job, req.PID)
	case OpKillJob:
		a, err = cfg.killJob(req.Job)
	case OpWrite:
		a, err = cfg.write(req.Path, r)
	case OpRead:
		a, payload, err = cfg.read(req.Path, req.Read)
	case OpPause:
		a, err = cfg.signalBox(stopSignal)
	case OpResume:
		a, err = cfg.signalBox(continueSignal)
	default:
		a = &Answer{Problem: invalid(fmt.Sprintf("no operation %q", req.Op))}
	}
	if problem, ok := errors.AsType[*boxproto.ProblemBody](err); ok {
		a, err = &Answer{Problem: problem}, nil
	}
	if err != nil {
		return err
	}
	if payload == nil {
		return answer(out, a)
	}
	defer func() { _ = payload.Close() }()
	if err := answer(out, a); err != nil {
		return err
	}
	_, err = io.Copy(out, payload)
	return err
}

func answer(out io.Writer, a *Answer) error {
	line, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = out.Write(append(line, '\n'))
	return err
}

func invalid(msg string) *boxproto.ProblemBody {
	return &boxproto.ProblemBody{Code: boxproto.CodeInvalid, Message: msg}
}

// boxEnv is the box's environment from its file, nil where there is none.
func (cfg *Config) boxEnv() (map[string]string, error) {
	data, err := os.ReadFile(cfg.EnvFile)
	if errors.Is(err, os.ErrNotExist) || cfg.EnvFile == "" {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the box's environment: %w", err)
	}
	env := map[string]string{}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("the box's environment does not decode: %w", err)
	}
	return env, nil
}
