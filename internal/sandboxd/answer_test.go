package sandboxd

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// floodMark is what a flooding box writes over and over, so a test finds
// any of it that reaches a log or an answer.
const floodMark = "box-wrote-this "

// floodBound is the most a flooding box writes before it gives up: far past
// MaxAnswer, so a service that reads it all is told from one that stops.
const floodBound = 64 << 20

// floodingCluster is a fakeCluster whose boxes' agents write head to their
// stdout and then floodMark without end, as code in a box may by writing to
// its agent's stdout, until the service stops reading or floodBound.
type floodingCluster struct {
	*fakeCluster
	head    []byte
	written atomic.Int64
	ended   chan struct{}
}

func (f *floodingCluster) Run(ctx context.Context, namespace, id string, _ io.Reader, stdout io.Writer) error {
	defer func() { f.ended <- struct{}{} }()
	if _, err := f.Box(ctx, namespace, id); err != nil {
		return err
	}
	if _, err := stdout.Write(f.head); err != nil {
		return err
	}
	chunk := bytes.Repeat([]byte(floodMark), 32<<10/len(floodMark))
	for f.written.Load() < floodBound {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := stdout.Write(chunk)
		f.written.Add(int64(n))
		if err != nil {
			return err
		}
	}
	return nil
}

// TestABoxFloodingItsAgentsStdoutIsCutOff holds the service to reading at
// most MaxAnswer bytes of what a box's agent writes, on every route that
// runs it: an answer line that never ends, and bytes past a whole answer,
// end the operation and answer unavailable, with nothing the box wrote in
// the answer or the service's log; a read streams no more than the size its
// agent answered.
//
// Mutation: read the agent's stdout into a buffer before parsing it, and the
// service reads the whole flood (and holds it in memory) and answers 200.
func TestABoxFloodingItsAgentsStdoutIsCutOff(t *testing.T) {
	for _, tc := range []struct {
		name, method, route string
		body                any
		head                string
		status              int
		answer              string
	}{
		{name: "an exec whose answer never ends", method: http.MethodPost, route: boxproto.RouteExec,
			body: boxproto.Command{Command: ":"}, head: `{"exec":{"stdout":"`, status: http.StatusServiceUnavailable},
		{name: "an exec answered, then more", method: http.MethodPost, route: boxproto.RouteExec,
			body: boxproto.Command{Command: ":"}, head: `{"exec":{"exit_code":0}}` + "\n", status: http.StatusServiceUnavailable},
		{name: "a pause whose answer never ends", method: http.MethodPost, route: boxproto.RoutePause,
			head: `{"problem":{"code":"invalid","message":"`, status: http.StatusServiceUnavailable},
		{name: "a read whose answer never ends", method: http.MethodGet, route: boxproto.RouteReadFile + "?path=/home/user/f",
			head: `{"size":`, status: http.StatusServiceUnavailable},
		{name: "a read answered, then more than its size", method: http.MethodGet,
			route: boxproto.RouteReadFile + "?path=/home/user/f", head: `{"size":4}` + "\nfile", status: http.StatusOK,
			answer: "file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newService(t)
			var logged bytes.Buffer
			s.Log = slog.New(slog.NewTextHandler(&logged, nil))
			b := s.create(t, tokenNimbus, ownerA)
			flood := &floodingCluster{fakeCluster: s.cluster, head: []byte(tc.head), ended: make(chan struct{}, 1)}
			s.Cluster = flood

			status, _, body := s.call(t, tokenNimbus, tc.method, tc.route, tc.body, b.ID)
			<-flood.ended
			if status != tc.status {
				t.Errorf("the service answered %d %.200s, want %d", status, body, tc.status)
			}
			if tc.answer != "" && string(body) != tc.answer {
				t.Errorf("the read streamed %.200q, want the %d bytes its agent answered", body, len(tc.answer))
			}
			if tc.status != http.StatusOK && codeOf(t, body) != boxproto.CodeUnavailable {
				t.Errorf("the service answered %.200s, want unavailable", body)
			}
			// The pipe hands over what the service reads, a chunk and the
			// reader's buffer at most past what it keeps.
			if got, most := flood.written.Load(), int64(MaxAnswer+2*(32<<10)+4096); got > most {
				t.Errorf("the service read %d bytes of the flood, want at most %d", got, most)
			}
			if strings.Contains(string(body)+logged.String(), strings.TrimSpace(floodMark)) && tc.answer == "" {
				t.Errorf("what the box wrote reached the answer or the log: %.300s %.300s", body, logged.String())
			}
		})
	}
}

// blockingCluster is a fakeCluster whose operations in box hold until
// released.
type blockingCluster struct {
	*fakeCluster
	box     string
	release chan struct{}
}

func (b *blockingCluster) Run(ctx context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error {
	if id == b.box {
		select {
		case <-b.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return b.fakeCluster.Run(ctx, namespace, id, stdin, stdout)
}

// TestAnAccountRunsAtMostMaxStreamsOperationsAtOnce holds each account to
// MaxStreams operations in its boxes at once: one more is refused at
// capacity while another account's still runs, and the place is free again
// once an operation ends.
//
// Mutation: admit every operation, and nimbus's second exec runs.
func TestAnAccountRunsAtMostMaxStreamsOperationsAtOnce(t *testing.T) {
	s := newService(t)
	s.MaxStreams = 1
	busy := s.create(t, tokenNimbus, ownerA)
	other := s.create(t, tokenNimbus, "node-b")
	theirs := s.create(t, tokenAcme, "node-x")
	blocking := &blockingCluster{fakeCluster: s.cluster, box: busy.ID, release: make(chan struct{})}
	s.Cluster = blocking
	exec := func(token, box string) (int, []byte) {
		status, _, body := s.call(t, token, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: ":"}, box)
		return status, body
	}
	first := make(chan int, 1)
	go func() {
		status, _ := exec(tokenNimbus, busy.ID)
		first <- status
	}()
	for {
		s.mu.Lock()
		running := s.streams["nimbus"]
		s.mu.Unlock()
		if running == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if status, body := exec(tokenNimbus, other.ID); status != http.StatusTooManyRequests || codeOf(t, body) != boxproto.CodeAtCapacity {
		t.Errorf("an operation past the account's limit answered %d %s, want 429 at_capacity", status, body)
	}
	if status, body := exec(tokenAcme, theirs.ID); status != http.StatusOK {
		t.Errorf("another account's operation answered %d %s", status, body)
	}
	close(blocking.release)
	if status := <-first; status != http.StatusOK {
		t.Errorf("the operation held answered %d", status)
	}
	if status, body := exec(tokenNimbus, other.ID); status != http.StatusOK {
		t.Errorf("an operation once the first ended answered %d %s", status, body)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.streams) != 0 || s.holding != 0 {
		t.Errorf("with nothing running the service holds streams %v and %d bytes of answers", s.streams, s.holding)
	}
}

// TestTheAnswersBeingReadAreBoundAcrossAccounts holds every answer being
// read to DefaultMaxHolding bytes together: an operation whose answer would pass
// it answers unavailable, and the bytes are given back as each ends.
//
// Mutation: hold no count of the answers' bytes, and the exec runs past the
// bound.
func TestTheAnswersBeingReadAreBoundAcrossAccounts(t *testing.T) {
	s := newService(t)
	b := s.create(t, tokenNimbus, ownerA)
	s.mu.Lock()
	s.holding = DefaultMaxHolding - 8
	s.mu.Unlock()
	status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: "echo hello"}, b.ID)
	if status != http.StatusServiceUnavailable || codeOf(t, body) != boxproto.CodeUnavailable {
		t.Errorf("an answer past the service's bound answered %d %s, want 503 unavailable", status, body)
	}
	s.mu.Lock()
	if s.holding != DefaultMaxHolding-8 {
		t.Errorf("after the refused operation the service holds %d bytes, want %d", s.holding, DefaultMaxHolding-8)
	}
	s.holding = 0
	s.mu.Unlock()
	if status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: "echo hello"}, b.ID); status != http.StatusOK {
		t.Errorf("the exec answered %d %s once there was room", status, body)
	}
}
