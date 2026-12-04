package sandboxd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxagent"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// stallingCluster is a fakeCluster whose operations in box write head to
// their agent's stdout and then hold it open, as code in a box writing to
// it may, until the operation ends or release is closed. Its operations
// in any other box run as the fakeCluster's.
type stallingCluster struct {
	*fakeCluster
	box     string
	head    []byte
	release chan struct{}
	// stalled counts the operations stalled now, their head taken whole.
	stalled atomic.Int64
	// deadline is the deadline of the last operation's context.
	mu       sync.Mutex
	deadline time.Time
}

func (c *stallingCluster) Run(ctx context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error {
	if id != c.box {
		return c.fakeCluster.Run(ctx, namespace, id, stdin, stdout)
	}
	c.mu.Lock()
	c.deadline, _ = ctx.Deadline()
	c.mu.Unlock()
	if len(c.head) > 0 {
		if _, err := stdout.Write(c.head); err != nil {
			return err
		}
	}
	c.stalled.Add(1)
	select {
	case <-ctx.Done():
		c.stalled.Add(-1)
		return ctx.Err()
	case <-c.release:
		return nil
	}
}

// within calls call and fails the test where it does not return within a
// bound far past the timeouts the test sets, closing release first.
func within(t *testing.T, release chan struct{}, call func() (int, []byte)) (int, []byte) {
	t.Helper()
	type result struct {
		status int
		body   []byte
	}
	done := make(chan result, 1)
	go func() {
		status, body := call()
		done <- result{status, body}
	}()
	select {
	case r := <-done:
		return r.status, r.body
	case <-time.After(20 * time.Second):
		close(release)
		<-done
		t.Fatal("the request was still served 20 seconds on: nothing cut the stalled operation")
		return 0, nil
	}
}

// TestOneAccountStallingItsOperationsLeavesAnotherRoom holds each account
// to its share of the bytes of the answers being read: one account running
// as many operations as it may, each a box holding an answer that never
// ends, sized so together they fill the bound across every account, holds
// no more than its own share, and another account's exec still runs.
//
// Mutation: bound only the bytes across every account, and nimbus's
// sixteen stalled answers hold all of them, so acme's exec answers 503.
func TestOneAccountStallingItsOperationsLeavesAnotherRoom(t *testing.T) {
	s := newService(t)
	s.MaxStreams = 16
	b := s.create(t, tokenNimbus, ownerA)
	theirs := s.create(t, tokenAcme, "node-x")
	size := DefaultMaxHolding / s.MaxStreams
	prefix := `{"exec":{"stdout":"`
	stall := &stallingCluster{fakeCluster: s.cluster, box: b.ID, release: make(chan struct{}),
		head: append([]byte(prefix), bytes.Repeat([]byte("x"), size-len(prefix))...)}
	s.Cluster = stall
	exec := func(token, box string) (int, []byte) {
		status, _, body := s.call(t, token, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: ":"}, box)
		return status, body
	}

	answered := make(chan int, s.MaxStreams)
	for range s.MaxStreams {
		go func() {
			status, _ := exec(tokenNimbus, b.ID)
			answered <- status
		}()
	}
	refused, settled := 0, time.After(30*time.Second)
	for {
		s.mu.Lock()
		holding := s.holding
		s.mu.Unlock()
		stalled := int(stall.stalled.Load())
		if stalled+refused == s.MaxStreams && holding == stalled*size {
			break
		}
		select {
		case status := <-answered:
			if status != http.StatusServiceUnavailable {
				t.Errorf("an operation past the account's share answered %d, want 503", status)
			}
			refused++
		case <-time.After(5 * time.Millisecond):
		case <-settled:
			close(stall.release)
			t.Fatalf("the stalled operations never settled: %d stalled, %d answered", stalled, refused)
		}
	}
	s.mu.Lock()
	held := s.held["nimbus"]
	s.mu.Unlock()
	if most := s.maxHoldingPerAccount(); held > most || most >= DefaultMaxHolding {
		t.Errorf("nimbus holds %d bytes of answers, its share %d, want at most its share and below the bound %d",
			held, most, DefaultMaxHolding)
	}

	if status, body := exec(tokenAcme, theirs.ID); status != http.StatusOK {
		t.Errorf("another account's exec answered %d %.200s while nimbus stalled its operations, want 200", status, body)
	}

	close(stall.release)
	for range s.MaxStreams - refused {
		<-answered
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.streams) != 0 || s.holding != 0 || len(s.held) != 0 {
		t.Errorf("with nothing running the service holds streams %v and %d bytes of answers, %v by account",
			s.streams, s.holding, s.held)
	}
}

// TestAStalledAnswerIsCutAtTheStreamTimeout holds the agent's answer, once
// begun, to the stream timeout: a box that holds the agent's stdout open
// part way through an answer, or past a whole one, has the operation cut
// and answered unavailable, every byte it held given back.
//
// Mutation: start no stream timeout at the answer's first byte, and the
// request is still served 20 seconds on.
func TestAStalledAnswerIsCutAtTheStreamTimeout(t *testing.T) {
	for name, head := range map[string]string{
		"an answer that never ends":         `{"exec":{"stdout":"part of an answer`,
		"an answer whose stdout stays open": `{"exec":{"exit_code":0}}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			s := newService(t)
			s.StreamTimeout = 100 * time.Millisecond
			var logged bytes.Buffer
			s.Log = slog.New(slog.NewTextHandler(&logged, nil))
			b := s.create(t, tokenNimbus, ownerA)
			stall := &stallingCluster{fakeCluster: s.cluster, box: b.ID, head: []byte(head), release: make(chan struct{})}
			s.Cluster = stall

			status, body := within(t, stall.release, func() (int, []byte) {
				status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: ":"}, b.ID)
				return status, body
			})
			if status != http.StatusServiceUnavailable || codeOf(t, body) != boxproto.CodeUnavailable {
				t.Errorf("a stalled answer answered %d %s, want 503 unavailable", status, body)
			}
			if !strings.Contains(logged.String(), string(errAnswerStalled)) {
				t.Errorf("the service logged %q, want the stream timeout named", logged.String())
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if len(s.streams) != 0 || s.holding != 0 {
				t.Errorf("after the cut the service holds streams %v and %d bytes of answers", s.streams, s.holding)
			}
		})
	}
}

// TestAnOperationEndsAtTheOperationTimeout holds every operation to the
// operation timeout: one whose agent never answers is cut there and
// answered unavailable.
//
// Mutation: run the operation under the request's context alone, and the
// request is still served 20 seconds on.
func TestAnOperationEndsAtTheOperationTimeout(t *testing.T) {
	s := newService(t)
	s.OperationTimeout = 300 * time.Millisecond
	s.StreamTimeout = 100 * time.Millisecond
	var logged bytes.Buffer
	s.Log = slog.New(slog.NewTextHandler(&logged, nil))
	b := s.create(t, tokenNimbus, ownerA)
	stall := &stallingCluster{fakeCluster: s.cluster, box: b.ID, release: make(chan struct{})}
	s.Cluster = stall

	started := time.Now()
	status, body := within(t, stall.release, func() (int, []byte) {
		status, _, body := s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteJob, nil, b.ID, "job-1")
		return status, body
	})
	if status != http.StatusServiceUnavailable || codeOf(t, body) != boxproto.CodeUnavailable {
		t.Errorf("an operation past the timeout answered %d %s, want 503 unavailable", status, body)
	}
	stall.mu.Lock()
	deadline := stall.deadline
	stall.mu.Unlock()
	// A second's room for the time the request took to reach the operation.
	if deadline.IsZero() || deadline.Sub(started) > s.OperationTimeout+time.Second {
		t.Errorf("the operation ran with the deadline %v, want %v from %v", deadline, s.OperationTimeout, started)
	}
	if !strings.Contains(logged.String(), string(errPastDeadline)) {
		t.Errorf("the service logged %q, want the operation timeout named", logged.String())
	}
}

// deafCluster is a fakeCluster whose agent in box reads its request and
// then takes nothing more from its stdin, until the operation ends.
type deafCluster struct {
	*fakeCluster
	box     string
	release chan struct{}
}

func (c *deafCluster) Run(ctx context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error {
	if id != c.box {
		return c.fakeCluster.Run(ctx, namespace, id, stdin, stdout)
	}
	in, done := streamed(stdin)
	defer done()
	if _, err := bufio.NewReader(in).ReadBytes('\n'); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.release:
		return nil
	}
}

// TestAWriteTheAgentNeverTakesIsCutAtTheStreamTimeout holds each write of
// an operation's stdin to the stream timeout: a file write whose agent
// stops taking its bytes is cut and answered unavailable, and the
// account's place is free again.
//
// Mutation: hand the exec stream the request's body with no timeout, and
// the request is still served 20 seconds on.
func TestAWriteTheAgentNeverTakesIsCutAtTheStreamTimeout(t *testing.T) {
	s := newService(t)
	s.StreamTimeout = 100 * time.Millisecond
	var logged bytes.Buffer
	s.Log = slog.New(slog.NewTextHandler(&logged, nil))
	b := s.create(t, tokenNimbus, ownerA)
	deaf := &deafCluster{fakeCluster: s.cluster, box: b.ID, release: make(chan struct{})}
	s.Cluster = deaf

	status, body := within(t, deaf.release, func() (int, []byte) {
		status, _, body := s.call(t, tokenNimbus, http.MethodPut, boxproto.RouteWriteFile+"?path=/home/user/f",
			bytes.NewReader(bytes.Repeat([]byte("f"), 1<<20)), b.ID)
		return status, body
	})
	if status != http.StatusServiceUnavailable || codeOf(t, body) != boxproto.CodeUnavailable {
		t.Errorf("a write the agent never took answered %d %s, want 503 unavailable", status, body)
	}
	if !strings.Contains(logged.String(), string(errStdinStalled)) {
		t.Errorf("the service logged %q, want the stream timeout named", logged.String())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.streams) != 0 {
		t.Errorf("after the cut the service holds streams %v", s.streams)
	}
}

// recordingCluster is a fakeCluster that records each request its agents
// are sent.
type recordingCluster struct {
	*fakeCluster
	mu   sync.Mutex
	sent []boxagent.Request
}

func (c *recordingCluster) Run(ctx context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error {
	in := bufio.NewReader(stdin)
	line, err := in.ReadBytes('\n')
	if err != nil {
		return err
	}
	var req boxagent.Request
	if err := json.Unmarshal(line, &req); err != nil {
		return err
	}
	c.mu.Lock()
	c.sent = append(c.sent, req)
	c.mu.Unlock()
	return c.fakeCluster.Run(ctx, namespace, id, io.MultiReader(bytes.NewReader(line), in), stdout)
}

// TestAnExecsTimeoutIsHeldWithinTheOperationTimeout holds the timeout an
// exec runs under to the service's longest, MaxExecTimeout, itself held a
// stream timeout within the operation timeout, so the agent ends a command
// and answers before the service stops reading: a shorter one is kept, none
// is the agent's default, and the agent is told what was asked of one held.
//
// Mutation: send the exec's timeout as asked, and the agent is sent an
// hour.
func TestAnExecsTimeoutIsHeldWithinTheOperationTimeout(t *testing.T) {
	s := newService(t)
	s.OperationTimeout = 3 * time.Minute
	s.StreamTimeout = time.Minute
	b := s.create(t, tokenNimbus, ownerA)
	rec := &recordingCluster{fakeCluster: s.cluster}
	s.Cluster = rec
	for _, tc := range []struct {
		longest   time.Duration
		asked     float64
		sent, was float64
	}{
		{longest: 0, asked: 3600, sent: 120, was: 3600},
		{longest: 0, asked: 5, sent: 5},
		{longest: 0, asked: 0, sent: 120, was: 600},
		{longest: 90 * time.Second, asked: 3600, sent: 90, was: 3600},
		{longest: 90 * time.Second, asked: 60, sent: 60},
		{longest: time.Hour, asked: 3600, sent: 120, was: 3600},
	} {
		s.MaxExecTimeout = tc.longest
		if status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec,
			boxproto.Command{Command: ":", TimeoutSeconds: tc.asked}, b.ID); status != http.StatusOK {
			t.Fatalf("the exec answered %d %s", status, body)
		}
		rec.mu.Lock()
		got := rec.sent[len(rec.sent)-1]
		rec.mu.Unlock()
		if got.Command.TimeoutSeconds != tc.sent || got.AskedTimeoutSeconds != tc.was {
			t.Errorf("under a longest exec of %s, an exec asking for %vs was sent to the agent as %vs, asked %vs; "+
				"want %vs, asked %vs", tc.longest, tc.asked, got.Command.TimeoutSeconds, got.AskedTimeoutSeconds,
				tc.sent, tc.was)
		}
	}
}

// TestAnExecTheServicesBoundEndsSaysSo holds an exec that runs past the
// service's longest to the answer of a timed-out command, 124, whose stderr
// names the service's bound and the timeout asked for, apart from one that
// ran out of its own.
//
// Mutation: drop what was asked from the agent's request, and the command
// reads as having run out of its own timeout.
func TestAnExecTheServicesBoundEndsSaysSo(t *testing.T) {
	s := newService(t)
	s.MaxExecTimeout = 300 * time.Millisecond
	b := s.create(t, tokenNimbus, ownerA)
	run := func(asked float64) boxproto.ExecResult {
		t.Helper()
		status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec,
			boxproto.Command{Command: "sleep 30", TimeoutSeconds: asked}, b.ID)
		var res boxproto.ExecResult
		if status != http.StatusOK || json.Unmarshal(body, &res) != nil {
			t.Fatalf("the exec answered %d %s", status, body)
		}
		return res
	}
	held := run(60)
	if held.ExitCode != 124 || !strings.HasPrefix(held.Stderr, "timed out after 300ms, the longest the box service "+
		"runs a command, short of the 1m0s asked for") {
		t.Errorf("an exec the service's bound ended answered %+v, want 124 and the bound named", held)
	}
	own := run(0.2)
	if own.ExitCode != 124 || own.Stderr != "timed out after 200ms" {
		t.Errorf("an exec that ran out of its own timeout answered %+v, want 124 and that timeout alone", own)
	}
}

// TestTheProtocolIsServedWithinTheOperationTimeout holds the protocol's
// server to reading and writing no request for longer than an operation and
// its answer take, and to closing an idle connection.
//
// Mutation: drop the server's timeouts, and a connection that stops reading
// or writing is held for ever.
func TestTheProtocolIsServedWithinTheOperationTimeout(t *testing.T) {
	server := &Server{OperationTimeout: 10 * time.Minute, StreamTimeout: 30 * time.Second}
	h := protocolServer(&Options{Listen: ":0"}, server, &certFiles{}, slog.Default())
	if most := 10*time.Minute + 30*time.Second; h.ReadTimeout != most || h.WriteTimeout != most || h.IdleTimeout <= 0 {
		t.Errorf("the protocol is served with read %v, write %v and idle %v timeouts, want %v, %v and one",
			h.ReadTimeout, h.WriteTimeout, h.IdleTimeout, most, most)
	}
}

// TestAnEndedStdinHasNoTimerArmed holds an operation's stdin to arming no
// stream timeout once the operation has ended, a read the stream finishes
// as the operation ends included: an armed one would outlive the operation
// by the stream timeout, and cut it again.
//
// Mutation: mark the stdin ended apart from stopping its timer, and a read
// that returns in between leaves a timer armed.
func TestAnEndedStdinHasNoTimerArmed(t *testing.T) {
	for i := range 100000 {
		in := &takenWithin{r: strings.NewReader("taken"), timeout: time.Hour, stalled: func() {}}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			_, _ = in.Read(make([]byte, 8))
		})
		wg.Go(func() {
			<-start
			in.end()
		})
		close(start)
		wg.Wait()
		in.mu.Lock()
		armed := in.timer != nil
		if armed {
			in.timer.Stop()
		}
		in.mu.Unlock()
		if armed {
			t.Fatalf("run %d: a stream timeout is armed after the operation ended", i)
		}
	}
}
