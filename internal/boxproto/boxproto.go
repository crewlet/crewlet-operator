// Package boxproto is the wire of Crewlet's remote box protocol as
// crewlet-sandboxd serves it: the routes, requests, answers and refusals
// through which an engine drives the boxes a box service makes for its runs
// (Crewlet's internal/boxproto and docs/reference/box-protocol.md, its
// ADR-0188).
//
// It is a copy, since a module outside Crewlet cannot import its internal
// packages: TestTheWireFollowsTheEngine reads Crewlet's own declarations
// from the engine every suite runs and fails when one of these no longer
// says what the engine's does, so a protocol change turns the operator's
// next run red (ADR-0002).
package boxproto

import "slices"

// Version is the protocol's version, the first segment of every route.
const Version = "v1"

// Routes, as Go 1.22 patterns relative to the service's base URL.
const (
	RouteService   = "GET /" + Version + "/service"
	RouteCreate    = "POST /" + Version + "/boxes"
	RouteList      = "GET /" + Version + "/boxes"
	RouteBox       = "GET /" + Version + "/boxes/{box}"
	RouteRemove    = "DELETE /" + Version + "/boxes/{box}"
	RouteResume    = "POST /" + Version + "/boxes/{box}/resume"
	RoutePause     = "POST /" + Version + "/boxes/{box}/pause"
	RouteTouch     = "POST /" + Version + "/boxes/{box}/touch"
	RouteExec      = "POST /" + Version + "/boxes/{box}/exec"
	RouteStartJob  = "POST /" + Version + "/boxes/{box}/jobs"
	RouteJob       = "GET /" + Version + "/boxes/{box}/jobs/{job}"
	RouteEndJob    = "POST /" + Version + "/boxes/{box}/jobs/{job}/end"
	RouteKillJob   = "POST /" + Version + "/boxes/{box}/jobs/{job}/kill"
	RouteWriteFile = "PUT /" + Version + "/boxes/{box}/files"
	RouteReadFile  = "GET /" + Version + "/boxes/{box}/files"
)

// Routes are every route a service serves.
var Routes = []string{
	RouteService, RouteCreate, RouteList, RouteBox, RouteRemove, RouteResume, RoutePause,
	RouteTouch, RouteExec, RouteStartJob, RouteJob, RouteEndJob, RouteKillJob,
	RouteWriteFile, RouteReadFile,
}

// Query parameters.
const (
	ParamOwner  = "owner"
	ParamPath   = "path"
	ParamMax    = "max"
	ParamTail   = "tail"
	ParamOffset = "offset"
	ParamLength = "length"
)

// OutputBytes is the most of each output stream an exec answers.
const OutputBytes = 256 << 10

// HeaderFileSize answers every read with the file's whole size when it was
// opened: 0 for a missing file.
const HeaderFileSize = "Box-File-Size"

// Home is every box's home, the path every file route and a relative working
// directory are under.
const Home = "/home/user"

// Workspace is a command's working directory when it names none, under Home.
const Workspace = "workspace"

// Service is RouteService's answer.
type Service struct {
	Versions []string `json:"versions"`
}

// CreateBox is RouteCreate's request.
type CreateBox struct {
	Owner              string            `json:"owner"`
	Turn               string            `json:"turn,omitempty"`
	Check              string            `json:"check,omitempty"`
	Harness            string            `json:"harness,omitempty"`
	Env                map[string]string `json:"env,omitempty"`
	LeaseSeconds       float64           `json:"lease_seconds"`
	PausedLeaseSeconds float64           `json:"paused_lease_seconds"`
}

// BoxState is whether a box runs or is paused.
type BoxState string

// The box states.
const (
	StateRunning BoxState = "running"
	StatePaused  BoxState = "paused"
)

// Box is one box, as the create, get, resume and list routes answer it.
type Box struct {
	ID    string   `json:"id"`
	State BoxState `json:"state"`
	Home  string   `json:"home"`
	Owner string   `json:"owner"`
	Turn  string   `json:"turn,omitempty"`
	Check string   `json:"check,omitempty"`
}

// BoxList is RouteList's answer.
type BoxList struct {
	Boxes []Box `json:"boxes"`
}

// Command is RouteExec's and RouteStartJob's request.
type Command struct {
	Command        string            `json:"command"`
	Env            map[string]string `json:"env,omitempty"`
	Cwd            string            `json:"cwd,omitempty"`
	TimeoutSeconds float64           `json:"timeout_seconds,omitempty"`
}

// ExecResult is RouteExec's answer.
type ExecResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

// JobState is a detached job's state.
type JobState string

// The job states.
const (
	JobRunning JobState = "running"
	JobEnded   JobState = "ended"
	JobLost    JobState = "lost"
)

// Job is RouteStartJob's and RouteJob's answer.
type Job struct {
	ID    string   `json:"id"`
	State JobState `json:"state"`
}

// EndJob is RouteEndJob's request.
type EndJob struct {
	PID int `json:"pid"`
}

// Code is a refusal's machine-readable reason.
type Code string

// The refusal codes.
const (
	CodeUnauthorized   Code = "unauthorized"
	CodeForbidden      Code = "forbidden"
	CodeInvalid        Code = "invalid"
	CodeBoxGone        Code = "box_gone"
	CodeBoxPaused      Code = "box_paused"
	CodeJobGone        Code = "job_gone"
	CodeAtCapacity     Code = "at_capacity"
	CodeFileTooLarge   Code = "file_too_large"
	CodeNotRegularFile Code = "not_regular_file"
	CodeOutsideHome    Code = "outside_home"
	CodeNotJobProcess  Code = "not_job_process"
	CodeNoJobGroup     Code = "no_job_group"
	CodeUnavailable    Code = "unavailable"
)

// Codes are every code.
var Codes = []Code{
	CodeUnauthorized, CodeForbidden, CodeInvalid, CodeBoxGone, CodeBoxPaused, CodeJobGone,
	CodeAtCapacity, CodeFileTooLarge, CodeNotRegularFile, CodeOutsideHome, CodeNotJobProcess,
	CodeNoJobGroup, CodeUnavailable,
}

// Valid reports whether c is one of Codes.
func (c Code) Valid() bool { return slices.Contains(Codes, c) }

// Status is the HTTP status c is answered with.
func (c Code) Status() int {
	switch c {
	case CodeUnauthorized:
		return 401
	case CodeForbidden:
		return 403
	case CodeBoxGone, CodeJobGone:
		return 404
	case CodeBoxPaused, CodeNotRegularFile, CodeNotJobProcess, CodeNoJobGroup:
		return 409
	case CodeFileTooLarge:
		return 413
	case CodeAtCapacity:
		return 429
	case CodeUnavailable:
		return 503
	case CodeInvalid, CodeOutsideHome:
		return 400
	}
	return 400
}

// The kinds a refusal of a path that is not a regular file names.
const (
	KindDirectory   = "a directory"
	KindNamedPipe   = "a named pipe"
	KindCharDevice  = "a character device"
	KindBlockDevice = "a block device"
	KindSocket      = "a socket"
	KindSymlink     = "a symbolic link"
)

// FileKinds are every kind a refusal may name.
var FileKinds = []string{KindDirectory, KindNamedPipe, KindCharDevice, KindBlockDevice, KindSocket, KindSymlink}

// Problem is every refusal's body.
type Problem struct {
	Error ProblemBody `json:"error"`
}

// ProblemBody is a refusal's code and sentence, with a file's size or kind
// where the code carries one.
type ProblemBody struct {
	Code     Code   `json:"code"`
	Message  string `json:"message"`
	Size     int64  `json:"size,omitempty"`
	Kind     string `json:"kind,omitempty"`
	OnTheWay bool   `json:"on_the_way,omitempty"`
}

// Error makes a refusal an error, so code that decides one can return it.
func (p *ProblemBody) Error() string { return string(p.Code) + ": " + p.Message }
