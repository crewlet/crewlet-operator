// Command crewlet-sandboxd is the box service that ships with the operator:
// it serves Crewlet's remote box protocol to each company's engine and runs
// each box as a pod in the company's boxes namespace (internal/sandboxd).
// The same binary is the agent in every box (internal/boxagent):
//
//	crewlet-sandboxd serve [flags]       the service
//	crewlet-sandboxd box install <dir>   copy the agent into a box
//	crewlet-sandboxd box init            a box's first process
//	crewlet-sandboxd box op              one operation of the service's, on stdin
//	crewlet-sandboxd box supervise       a job's supervisor
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/crewlet/crewlet-operator/internal/boxagent"
	"github.com/crewlet/crewlet-operator/internal/sandboxd"
)

// boxConfig is where the agent finds a box it serves: the paths every box's
// pod mounts (internal/sandboxd's boxPod).
var boxConfig = boxagent.Config{
	Home:    "/home/user",
	State:   "/crewlet/state",
	EnvFile: "/crewlet/env/env.json",
	Self:    "/crewlet/bin/" + boxagent.Executable,
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "crewlet-sandboxd:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("name a command: serve, or box install, init, op or supervise")
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case boxagent.Command:
		return box(args[1:])
	}
	return fmt.Errorf("no command %q: serve, or box install, init, op or supervise", args[0])
}

func box(args []string) error {
	if len(args) == 0 {
		return errors.New("name a box command: install, init, op or supervise")
	}
	switch args[0] {
	case "install":
		if len(args) != 2 {
			return errors.New("box install takes the directory to copy the agent to")
		}
		return boxagent.Install(args[1])
	case "init":
		return boxagent.Init(&boxConfig)
	case "op":
		return boxagent.Serve(&boxConfig, os.Stdin, os.Stdout)
	case "supervise":
		return boxagent.Supervise(os.Stdin, os.Stdout)
	}
	return fmt.Errorf("no box command %q", args[0])
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	opts := &sandboxd.Options{}
	fs.StringVar(&opts.Namespace, "namespace", os.Getenv("POD_NAMESPACE"),
		"the service's namespace, where it reads each company's account and writes its report")
	fs.StringVar(&opts.Listen, "listen", ":8443", "the address the protocol is served on, over TLS")
	fs.StringVar(&opts.CertFile, "tls-cert-file", "/etc/crewlet-sandboxd/tls/tls.crt", "the service's certificate")
	fs.StringVar(&opts.KeyFile, "tls-key-file", "/etc/crewlet-sandboxd/tls/tls.key", "the certificate's key")
	fs.StringVar(&opts.ProbeListen, "probe-listen", ":8081", "the address /healthz and /readyz are served on")
	fs.IntVar(&opts.MaxBoxes, "max-boxes", 20, "the most boxes the service runs at once across every company")
	fs.DurationVar(&opts.MaxLease, "max-lease", 24*time.Hour,
		"the longest lease, running or paused, a box may be made with: a create asking for more is refused")
	fs.IntVar(&opts.MaxStreams, "max-streams-per-company", 16,
		"the most operations (commands, file reads and writes, pauses) each company may run in its boxes at once")
	fs.IntVar(&opts.MaxHolding, "max-answer-bytes", sandboxd.DefaultMaxHolding,
		"the most bytes of the boxes' answers the service reads at once across every company")
	fs.IntVar(&opts.MaxHoldingPerCompany, "max-answer-bytes-per-company", 0,
		"the most bytes of one company's answers the service reads at once; 0 is a quarter of --max-answer-bytes")
	fs.DurationVar(&opts.OperationTimeout, "operation-timeout", sandboxd.DefaultOperationTimeout,
		"the longest one operation runs: a command's own timeout is held within it")
	fs.DurationVar(&opts.StreamTimeout, "stream-timeout", sandboxd.DefaultStreamTimeout,
		"how long a box's agent may take to finish an answer it began, or to take what the service writes to it")
	fs.DurationVar(&opts.MaxExecTimeout, "max-exec-timeout", 0,
		"the longest a command runs: one asking for longer runs this long, and its answer says the service's bound "+
			"ended it; at most --operation-timeout less --stream-timeout; 0 is that difference, or half "+
			"--operation-timeout when that is longer")
	fs.StringVar(&opts.AgentImage, "agent-image", "", "the service's own image, whose agent every box runs")
	fs.DurationVar(&opts.ReadyWithin, "ready-within", 45*time.Second,
		"how long a box may take to start before it is given up: below the minute the engine waits for one")
	fs.DurationVar(&opts.SweepEvery, "sweep-every", 30*time.Second,
		"how often leases are read and each company's report written")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case opts.Namespace == "":
		return errors.New("--namespace, or POD_NAMESPACE, names the service's namespace")
	case opts.AgentImage == "":
		return errors.New("--agent-image names the service's own image, whose agent every box runs")
	case opts.MaxBoxes < 1:
		return errors.New("--max-boxes is at least 1")
	case opts.MaxLease <= 0:
		return errors.New("--max-lease is positive")
	case opts.MaxStreams < 1:
		return errors.New("--max-streams-per-company is at least 1")
	case opts.MaxHolding < 2*sandboxd.MaxAnswer:
		return fmt.Errorf("--max-answer-bytes is at least %d, two of the longest answers", 2*sandboxd.MaxAnswer)
	case opts.MaxHoldingPerCompany != 0 &&
		(opts.MaxHoldingPerCompany < sandboxd.MaxAnswer || opts.MaxHoldingPerCompany > opts.MaxHolding-sandboxd.MaxAnswer):
		// Below one longest answer a company could never read it; above the
		// rest, one company could hold the room every other reads in.
		return fmt.Errorf("--max-answer-bytes-per-company is 0, or from %d to --max-answer-bytes less %[1]d",
			sandboxd.MaxAnswer)
	case opts.StreamTimeout <= 0:
		return errors.New("--stream-timeout is positive")
	case opts.OperationTimeout <= opts.StreamTimeout:
		return errors.New("--operation-timeout is longer than --stream-timeout")
	case opts.MaxExecTimeout < 0 || opts.MaxExecTimeout > opts.OperationTimeout-opts.StreamTimeout:
		// Past it, the operation would end before the command's answer arrives.
		return errors.New("--max-exec-timeout is at most --operation-timeout less --stream-timeout")
	}
	config, err := ctrlconfig.GetConfig()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return sandboxd.Run(ctx, config, opts, log)
}
