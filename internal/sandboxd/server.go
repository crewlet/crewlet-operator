package sandboxd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/boxagent"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// Cluster is what the service asks of Kubernetes: its boxes' pods, and an
// operation of a box's agent run through the API server's exec.
type Cluster interface {
	// MakeBox makes box id for account, with req, and returns it once it can
	// take commands; ErrNoRoom where no node has room for it.
	MakeBox(ctx context.Context, account *boxaccount.Account, id string, req *boxproto.CreateBox) (*Box, error)
	// Box is box id in namespace; ErrGone where there is none.
	Box(ctx context.Context, namespace, id string) (*Box, error)
	// Boxes are every box in namespace.
	Boxes(ctx context.Context, namespace string) ([]Box, error)
	// RemoveEnded removes every box pod in namespace whose box ended on its
	// own, its container gone, which no request names any more.
	RemoveEnded(ctx context.Context, namespace string) error
	// RemoveBox removes box id and its files; nil where it is gone already.
	RemoveBox(ctx context.Context, namespace, id string) error
	// SetState records whether box id is paused.
	SetState(ctx context.Context, namespace, id string, state boxproto.BoxState) error
	// Run runs one operation of box id's agent, stdin its request and stdout
	// its answer.
	Run(ctx context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error
}

// Errors a Cluster answers with.
var (
	// ErrGone is a box that does not exist, or is on its way out.
	ErrGone = errors.New("no such box")
	// ErrNoRoom is a box no node has room for now.
	ErrNoRoom = errors.New("no node has room for the box")
)

// Accounts finds the account a token authenticates.
type Accounts interface {
	// Account is the account token is one of, false for none.
	Account(token string) (*boxaccount.Account, bool)
	// All are every account.
	All() []*boxaccount.Account
}

// Server serves the protocol over a Cluster, holding every box to its
// account and to the limits.
type Server struct {
	Cluster  Cluster
	Accounts Accounts
	// MaxBoxes is how many boxes the service runs at once across every
	// account; 0 is no bound beyond each account's.
	MaxBoxes int
	// MaxLease is the longest lease, running or paused, a box may be made
	// with; 0 is no bound.
	MaxLease time.Duration
	// MaxStreams is how many operations each account may run in its boxes
	// at once, each an exec through the API server; 0 is no bound.
	MaxStreams int
	// MaxHolding bounds the bytes of every answer being read at once, across
	// every account; 0 is DefaultMaxHolding.
	MaxHolding int
	// MaxHoldingPerAccount bounds the bytes of one account's answers being
	// read at once, so a box that never ends its answers holds none of the
	// room other accounts read in; 0 is a quarter of MaxHolding, or MaxAnswer
	// where that is more.
	MaxHoldingPerAccount int
	// OperationTimeout bounds one operation, an exec's own timeout held
	// within it; 0 is DefaultOperationTimeout.
	OperationTimeout time.Duration
	// MaxExecTimeout is the longest an exec runs: one asking for longer
	// runs this long, and its answer says the service's bound ended it. 0,
	// or more than the operation timeout admits, is the most it admits.
	MaxExecTimeout time.Duration
	// StreamTimeout bounds a stalled exec stream: the agent's answer is read
	// whole within it of its first byte, and each write to the agent is
	// taken within it; 0 is DefaultStreamTimeout.
	StreamTimeout time.Duration
	// AgentImage is the service's own image, whose agent every box runs.
	AgentImage string
	// Now is the service's clock; nil is time.Now.
	Now func() time.Time
	// Log is where the service logs; nil is slog's default.
	Log *slog.Logger

	mu sync.Mutex
	// touched is when each box was last touched, by namespace/id. A box the
	// service has not seen since it started counts as touched when first
	// seen, so a restart extends a lease by at most one lease.
	touched map[string]time.Time
	// counts are each account's boxes as last listed, and making those being
	// made, so the limits hold across concurrent creates. Every sweep drops
	// what they hold of an account the service no longer has.
	counts, making map[string]int
	totals         map[string]*accountTotals
	// streams are each account's operations under way, holding the bytes of
	// the answers being read, and held those of each account's.
	streams map[string]int
	holding int
	held    map[string]int
}

// Bounds the service holds an operation to where its Server names none.
const (
	// MaxAnswer bounds the answer line the service reads from a box's agent:
	// an exec's two streams of boxproto.OutputBytes, each byte six once
	// escaped as JSON at worst, and room for the rest.
	MaxAnswer = 2*6*boxproto.OutputBytes + 64<<10
	// DefaultMaxHolding keeps the answers being read within the service's
	// memory limit, whatever the number of accounts.
	DefaultMaxHolding = 32 << 20
	// DefaultOperationTimeout is past the ten minutes the engine gives a
	// command whose caller names no timeout.
	DefaultOperationTimeout = 30 * time.Minute
	// DefaultStreamTimeout is far past the time an agent takes to write the
	// longest answer.
	DefaultStreamTimeout = time.Minute
)

// orDefault is v, or d where v is not positive.
func orDefault[T int | time.Duration](v, d T) T {
	if v > 0 {
		return v
	}
	return d
}

func (s *Server) maxHolding() int { return orDefault(s.MaxHolding, DefaultMaxHolding) }

// maxHoldingPerAccount is at least one longest answer, so any answer may be
// read while the account reads no other.
func (s *Server) maxHoldingPerAccount() int {
	return orDefault(s.MaxHoldingPerAccount, max(s.maxHolding()/4, MaxAnswer))
}

func (s *Server) operationTimeout() time.Duration {
	return orDefault(s.OperationTimeout, DefaultOperationTimeout)
}

func (s *Server) streamTimeout() time.Duration {
	return orDefault(s.StreamTimeout, DefaultStreamTimeout)
}

// maxExecTimeout is the longest an exec runs: MaxExecTimeout, held a stream
// timeout within the operation timeout (or to half of it, when that is
// longer), so the agent ends the command and its answer still arrives.
func (s *Server) maxExecTimeout() time.Duration {
	most := max(s.operationTimeout()-s.streamTimeout(), s.operationTimeout()/2)
	if s.MaxExecTimeout > 0 {
		return min(s.MaxExecTimeout, most)
	}
	return most
}

// accountTotals are the totals of the account of UID: an account of the same
// name and another UID starts its own.
type accountTotals struct {
	uid string
	boxaccount.Totals
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// totalsOf is account's totals, made on first use and made again for an
// account that is not the one of its name they were counted for. The caller
// holds s.mu.
func (s *Server) totalsOf(account *boxaccount.Account) *boxaccount.Totals {
	if s.totals == nil {
		s.totals = map[string]*accountTotals{}
	}
	t, ok := s.totals[account.Name]
	if !ok || t.uid != account.UID {
		t = &accountTotals{uid: account.UID}
		s.totals[account.Name] = t
	}
	return &t.Totals
}

func key(namespace, id string) string { return namespace + "/" + id }

// touch starts box id's lease again.
func (s *Server) touch(namespace, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.touched == nil {
		s.touched = map[string]time.Time{}
	}
	s.touched[key(namespace, id)] = s.now()
}

// accountKey carries the authenticated account on a request's context.
type accountKey struct{}

func accountOf(r *http.Request) *boxaccount.Account {
	a, _ := r.Context().Value(accountKey{}).(*boxaccount.Account)
	return a
}

// Handler is the protocol's routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	routes := map[string]http.HandlerFunc{
		boxproto.RouteService:   s.service,
		boxproto.RouteCreate:    s.create,
		boxproto.RouteList:      s.list,
		boxproto.RouteBox:       s.boxed(s.get),
		boxproto.RouteRemove:    s.boxed(s.remove),
		boxproto.RouteResume:    s.boxed(s.resume),
		boxproto.RoutePause:     s.boxed(s.pause),
		boxproto.RouteTouch:     s.running(func(http.ResponseWriter, *http.Request, *Box) error { return nil }),
		boxproto.RouteExec:      s.running(s.exec),
		boxproto.RouteStartJob:  s.running(s.startJob),
		boxproto.RouteJob:       s.running(s.job),
		boxproto.RouteEndJob:    s.running(s.endJob),
		boxproto.RouteKillJob:   s.running(s.killJob),
		boxproto.RouteWriteFile: s.running(s.writeFile),
		boxproto.RouteReadFile:  s.running(s.readFile),
	}
	for _, route := range boxproto.Routes {
		mux.HandleFunc(route, s.authorized(routes[route]))
	}
	return mux
}

// authorized admits a request whose bearer token one account accepts.
func (s *Server) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		account, known := s.Accounts.Account(token)
		if !ok || token == "" || !known {
			refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeUnauthorized, Message: "no token this service knows"})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), accountKey{}, account)))
	}
}

func (s *Server) service(w http.ResponseWriter, _ *http.Request) {
	answer(w, http.StatusOK, boxproto.Service{Versions: []string{boxproto.Version}})
}

// reserve holds a place for a box of account under both limits, or says
// which is reached.
func (s *Server) reserve(ctx context.Context, account *boxaccount.Account) (bool, error) {
	boxes, err := s.Cluster.Boxes(ctx, account.Settings.BoxesNamespace)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.counts == nil {
		s.counts, s.making = map[string]int{}, map[string]int{}
	}
	s.counts[account.Name] = len(boxes)
	total := 0
	for name, n := range s.counts {
		total += n + s.making[name]
	}
	if len(boxes)+s.making[account.Name] >= int(account.Settings.MaxBoxes) || (s.MaxBoxes > 0 && total >= s.MaxBoxes) {
		s.totalsOf(account).AtCapacity++
		return false, nil
	}
	s.making[account.Name]++
	return true, nil
}

// release gives up a place reserve held, counting the box where it was made.
func (s *Server) release(account *boxaccount.Account, made bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.making[account.Name]--
	if made {
		s.counts[account.Name]++
		s.totalsOf(account).BoxesMade++
	}
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var req boxproto.CreateBox
	if !decode(w, r, &req) {
		return
	}
	switch {
	case req.Owner == "" || (req.Turn == "") == (req.Check == ""):
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeInvalid, Message: "a box names its owner and one of a turn and a check"})
		return
	case req.LeaseSeconds <= 0 || req.PausedLeaseSeconds <= 0:
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeInvalid, Message: "a box's leases are positive"})
		return
	}
	account := accountOf(r)
	// A lease past the bound would keep a box an engine left behind, and its
	// share of the quota, for as long as it asks.
	if s.MaxLease > 0 && max(req.LeaseSeconds, req.PausedLeaseSeconds) > s.MaxLease.Seconds() {
		s.log().Info("refused a box whose lease is past the service's maximum", "account", account.Name,
			"leaseSeconds", req.LeaseSeconds, "pausedLeaseSeconds", req.PausedLeaseSeconds,
			"maxLeaseSeconds", s.MaxLease.Seconds())
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeInvalid,
			Message: fmt.Sprintf("a box's leases are at most %d seconds on this service", int64(s.MaxLease.Seconds()))})
		return
	}
	ok, err := s.reserve(r.Context(), account)
	if err != nil {
		s.unavailable(w, "listing the account's boxes", err)
		return
	}
	if !ok {
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeAtCapacity, Message: "the account, or the service, has as many boxes as it may"})
		return
	}
	box, err := s.Cluster.MakeBox(r.Context(), account, boxID(), &req)
	s.release(account, err == nil)
	switch {
	case errors.Is(err, ErrNoRoom):
		s.mu.Lock()
		s.totalsOf(account).AtCapacity++
		s.mu.Unlock()
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeAtCapacity, Message: "no node has room for the box now"})
		return
	case err != nil:
		s.unavailable(w, "making a box", err)
		return
	}
	s.touch(box.Namespace, box.ID)
	answer(w, http.StatusCreated, box.Box)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	account := accountOf(r)
	boxes, err := s.Cluster.Boxes(r.Context(), account.Settings.BoxesNamespace)
	if err != nil {
		s.unavailable(w, "listing the account's boxes", err)
		return
	}
	owner := r.URL.Query().Get(boxproto.ParamOwner)
	out := boxproto.BoxList{Boxes: []boxproto.Box{}}
	for i := range boxes {
		if owner == "" || boxes[i].Owner == owner {
			out.Boxes = append(out.Boxes, boxes[i].Box)
		}
	}
	answer(w, http.StatusOK, out)
}

// boxed serves a route that names a box: in the account's own namespace
// alone, so every other account is told it is gone.
func (s *Server) boxed(serve func(http.ResponseWriter, *http.Request, *Box)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		box, err := s.Cluster.Box(r.Context(), accountOf(r).Settings.BoxesNamespace, r.PathValue("box"))
		switch {
		case errors.Is(err, ErrGone):
			refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeBoxGone, Message: "no such box"})
		case err != nil:
			s.unavailable(w, "reading a box", err)
		default:
			serve(w, r, box)
		}
	}
}

func (s *Server) get(w http.ResponseWriter, _ *http.Request, box *Box) {
	answer(w, http.StatusOK, box.Box)
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, box *Box) {
	if err := s.Cluster.RemoveBox(r.Context(), box.Namespace, box.ID); err != nil {
		s.unavailable(w, "removing a box", err)
		return
	}
	s.forget(accountOf(r).Name, box)
	w.WriteHeader(http.StatusNoContent)
}

// forget drops a removed box from the service's own records, counting the
// seconds it existed.
func (s *Server) forget(account string, box *Box) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.touched, key(box.Namespace, box.ID))
	if s.counts != nil && s.counts[account] > 0 {
		s.counts[account]--
	}
}

// resume wakes a paused box and touches it; a running one is only touched.
func (s *Server) resume(w http.ResponseWriter, r *http.Request, box *Box) {
	if box.State == boxproto.StatePaused {
		if s.agent(w, r, box, &boxagent.Request{Op: boxagent.OpResume}, nil) == nil {
			return
		}
		if err := s.Cluster.SetState(r.Context(), box.Namespace, box.ID, boxproto.StateRunning); err != nil {
			s.unavailable(w, "recording a box resumed", err)
			return
		}
		box.State = boxproto.StateRunning
	}
	s.touch(box.Namespace, box.ID)
	answer(w, http.StatusOK, box.Box)
}

// pause freezes a running box; a paused one is where it was asked to be.
// Either touches it.
func (s *Server) pause(w http.ResponseWriter, r *http.Request, box *Box) {
	if box.State == boxproto.StateRunning {
		if s.agent(w, r, box, &boxagent.Request{Op: boxagent.OpPause}, nil) == nil {
			return
		}
		if err := s.Cluster.SetState(r.Context(), box.Namespace, box.ID, boxproto.StatePaused); err != nil {
			s.unavailable(w, "recording a box paused", err)
			return
		}
	}
	s.touch(box.Namespace, box.ID)
	w.WriteHeader(http.StatusNoContent)
}

// running serves a route of a running box, touching it; a paused box takes
// none, since the service reads no paused box.
func (s *Server) running(serve func(http.ResponseWriter, *http.Request, *Box) error) http.HandlerFunc {
	return s.boxed(func(w http.ResponseWriter, r *http.Request, box *Box) {
		if box.State == boxproto.StatePaused {
			refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeBoxPaused, Message: "the box is paused"})
			return
		}
		s.touch(box.Namespace, box.ID)
		if err := serve(w, r, box); err != nil {
			s.unavailable(w, "serving a box", err)
			return
		}
	})
}

// agent runs req in box, with body framed after it, and answers a refusal
// itself: it returns the agent's answer, or nil once it has answered the
// request. A body the request did not deliver whole is never committed.
func (s *Server) agent(
	w http.ResponseWriter, r *http.Request, box *Box, req *boxagent.Request, body io.Reader,
) *boxagent.Answer {
	done, ok := s.admit(w, accountOf(r))
	if !ok {
		return nil
	}
	defer done()
	line, err := json.Marshal(req)
	if err != nil {
		s.unavailable(w, "encoding an operation", err)
		return nil
	}
	stdin := io.Reader(bytes.NewReader(append(line, '\n')))
	if body != nil {
		// A body that fails part way ends its frames without the end frame,
		// so the agent leaves the file as it was.
		pr, pw := io.Pipe()
		go func() { _ = pw.CloseWithError(boxagent.WriteFrames(pw, body)) }()
		stdin = io.MultiReader(stdin, pr)
	}
	return s.answered(w, r, box, s.start(r.Context(), accountOf(r).Name, box, stdin), true)
}

// admit holds a place for one more operation of account's under MaxStreams,
// and returns the function that gives it up; it answers the request itself,
// at capacity, where there is none.
func (s *Server) admit(w http.ResponseWriter, account *boxaccount.Account) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.MaxStreams > 0 && s.streams[account.Name] >= s.MaxStreams {
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeAtCapacity,
			Message: "the account runs as many operations in its boxes as it may"})
		return nil, false
	}
	if s.streams == nil {
		s.streams = map[string]int{}
	}
	s.streams[account.Name]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.streams[account.Name]--; s.streams[account.Name] <= 0 {
			delete(s.streams, account.Name)
		}
	}, true
}

// hold takes n more bytes of account's answers being read, false where
// they would pass the account's bound or the bound across every account.
func (s *Server) hold(account string, n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holding+n > s.maxHolding() || s.held[account]+n > s.maxHoldingPerAccount() {
		return false
	}
	if s.held == nil {
		s.held = map[string]int{}
	}
	s.holding += n
	s.held[account] += n
	return true
}

// unhold gives up n bytes hold took for account.
func (s *Server) unhold(account string, n int) {
	if n == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holding -= n
	if s.held[account] -= n; s.held[account] <= 0 {
		delete(s.held, account)
	}
}

// answerError is an answer the service does not read on. It never quotes the
// answer: code in a box runs as its agent's user, and may write anything to
// the agent's stdout.
type answerError string

func (e answerError) Error() string { return string(e) }

// The answers the service does not read on.
const (
	errAnswerTooLong     answerError = "the agent's answer is longer than the service reads"
	errPastAnswer        answerError = "the agent wrote past its answer"
	errAnswerUndecodable answerError = "the agent's answer does not decode"
	errHoldingAnswers    answerError = "the service holds as many answers being read as it may"
)

// cutError is why the service cut an operation short.
type cutError string

func (e cutError) Error() string { return string(e) }

// The operations the service cuts short.
const (
	errPastDeadline  cutError = "the operation ran past the service's operation timeout"
	errAnswerStalled cutError = "the agent did not finish its answer within the service's stream timeout"
	errStdinStalled  cutError = "the agent did not take what the service wrote to it within the service's stream timeout"
)

// operation is one operation of a box's agent under way. Its stdout is read
// through a pipe, so the service holds no more of what a box writes than it
// has read, and the operation is stopped once the service reads no further.
type operation struct {
	s       *Server
	account string
	out     *bufio.Reader
	pipe    *io.PipeReader
	in      *takenWithin
	ran     chan error
	ctx     context.Context
	cancel  context.CancelCauseFunc
	// answering is the stream timeout of the answer being read, from its
	// first byte; only the request's goroutine reads, so it needs no lock.
	answering *time.Timer
	// held is what the answer holds of the bounds until it is decoded.
	held int

	once sync.Once
	err  error
}

// start runs one operation of account's in box, stdin its request, for at
// most the operation timeout.
func (s *Server) start(ctx context.Context, account string, box *Box, stdin io.Reader) *operation {
	ctx, stop := context.WithTimeoutCause(ctx, s.operationTimeout(), errPastDeadline)
	ctx, cancel := context.WithCancelCause(ctx)
	pr, pw := io.Pipe()
	op := &operation{s: s, account: account, pipe: pr, ran: make(chan error, 1), ctx: ctx,
		cancel: func(cause error) { cancel(cause); stop() }}
	// A stall ends the exec, and what the service reads on ends with its cause.
	cut := func(cause error) {
		cancel(cause)
		_ = pw.CloseWithError(cause)
	}
	timeout := s.streamTimeout()
	op.out = bufio.NewReader(&firstRead{r: pr, first: func() {
		op.answering = time.AfterFunc(timeout, func() { cut(errAnswerStalled) })
	}})
	op.in = &takenWithin{r: stdin, timeout: timeout, stalled: func() { cut(errStdinStalled) }}
	go func() {
		err := s.Cluster.Run(ctx, box.Namespace, box.ID, op.in, pw)
		_ = pw.CloseWithError(err)
		op.ran <- err
	}()
	return op
}

// firstRead calls first once, when its first bytes are read.
type firstRead struct {
	r     io.Reader
	first func()
}

func (f *firstRead) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if n > 0 && f.first != nil {
		f.first()
		f.first = nil
	}
	return n, err
}

// takenWithin is an operation's stdin: the exec stream must take each piece
// it hands over, and ask for the next, within timeout, or stalled is called.
// A wait for the request's own body is not counted.
type takenWithin struct {
	r       io.Reader
	timeout time.Duration
	stalled func()

	mu    sync.Mutex
	timer *time.Timer
	ended bool
}

func (t *takenWithin) Read(p []byte) (int, error) {
	t.disarm()
	n, err := t.r.Read(p)
	if n > 0 {
		t.mu.Lock()
		if !t.ended {
			t.timer = time.AfterFunc(t.timeout, t.stalled)
		}
		t.mu.Unlock()
	}
	return n, err
}

func (t *takenWithin) disarm() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// end disarms t for good, once the operation has ended. Marking it ended and
// stopping its timer under one lock leaves no moment in which a read that
// returns arms another.
func (t *takenWithin) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = true
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// answer reads the agent's answer, the first line of its stdout, of at most
// MaxAnswer bytes. The line's bytes are held under the bounds until it is
// decoded.
func (op *operation) answer() (*boxagent.Answer, error) {
	var line []byte
	for {
		chunk, err := op.out.ReadSlice('\n')
		if len(line)+len(chunk) > MaxAnswer {
			return nil, errAnswerTooLong
		}
		if !op.s.hold(op.account, len(chunk)) {
			return nil, errHoldingAnswers
		}
		op.held += len(chunk)
		line = append(line, chunk...)
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, fmt.Errorf("the agent answered no line: %w", err)
		}
	}
	var a boxagent.Answer
	err := json.Unmarshal(line, &a)
	op.release()
	if err != nil {
		return nil, errAnswerUndecodable
	}
	return &a, nil
}

// release gives up the bytes the answer held.
func (op *operation) release() {
	op.s.unhold(op.account, op.held)
	op.held = 0
}

// answered stops the answer's stream timeout once it is read.
func (op *operation) answered() {
	if op.answering != nil {
		op.answering.Stop()
	}
}

// end stops the operation where it still runs, and returns how it ran.
func (op *operation) end() error {
	op.once.Do(func() {
		op.answered()
		op.in.end()
		op.cancel(nil)
		_ = op.pipe.Close()
		op.err = <-op.ran
		op.release()
	})
	return op.err
}

// cut is why the service cut the operation short, nil where it did not.
func (op *operation) cut() error {
	if cut, ok := errors.AsType[cutError](context.Cause(op.ctx)); ok {
		return cut
	}
	return nil
}

// answered reads op's answer and answers the request itself where it holds
// no answer to go on: it returns the answer, or nil once it has answered. An
// answer that is whole is all the operation writes, and the operation has
// ended; any other is followed by bytes the caller reads, then ends.
func (s *Server) answered(w http.ResponseWriter, r *http.Request, box *Box, op *operation, whole bool) *boxagent.Answer {
	a, err := op.answer()
	if err == nil && whole {
		switch _, more := op.out.ReadByte(); {
		case more == nil:
			err = errPastAnswer
		case !errors.Is(more, io.EOF):
			err = more
		}
	}
	op.answered()
	var ran error
	if err != nil || whole {
		ran = op.end()
	}
	cut := op.cut()
	switch {
	case cut != nil && (err != nil || ran != nil):
		s.unavailable(w, "running an operation in a box", cut)
	case errors.As(err, new(answerError)):
		s.unavailable(w, "reading the agent's answer", err)
	case ran != nil:
		s.runFailed(w, r, box, ran)
	case err != nil:
		s.unavailable(w, "reading the agent's answer", err)
	case a.Problem != nil:
		refuse(w, a.Problem)
	default:
		return a
	}
	return nil
}

// runFailed answers an operation that did not run: the box is gone, or the
// service could not reach it.
func (s *Server) runFailed(w http.ResponseWriter, r *http.Request, box *Box, err error) {
	if _, gone := s.Cluster.Box(r.Context(), box.Namespace, box.ID); errors.Is(gone, ErrGone) {
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeBoxGone, Message: "the box is gone"})
		return
	}
	s.unavailable(w, "running an operation in a box", err)
}

func (s *Server) exec(w http.ResponseWriter, r *http.Request, box *Box) error {
	var c boxproto.Command
	if !decode(w, r, &c) {
		return nil
	}
	req := &boxagent.Request{Op: boxagent.OpExec, Command: &c}
	asked := c.TimeoutSeconds
	if asked <= 0 {
		asked = boxagent.DefaultExecTimeout.Seconds()
	}
	// A command asking for longer than the service's bound runs under it
	// rather than being refused, since most end well within it; the agent's
	// answer names the bound where it ends one.
	if most := s.maxExecTimeout().Seconds(); asked > most {
		s.log().Info("held an exec to the service's longest", "account", accountOf(r).Name,
			"timeoutSeconds", asked, "maxExecTimeoutSeconds", most)
		c.TimeoutSeconds, req.AskedTimeoutSeconds = most, asked
	} else {
		c.TimeoutSeconds = asked
	}
	if a := s.agent(w, r, box, req, nil); a != nil {
		answer(w, http.StatusOK, a.Exec)
	}
	return nil
}

func (s *Server) startJob(w http.ResponseWriter, r *http.Request, box *Box) error {
	var c boxproto.Command
	if !decode(w, r, &c) {
		return nil
	}
	if a := s.agent(w, r, box, &boxagent.Request{Op: boxagent.OpStartJob, Command: &c}, nil); a != nil {
		answer(w, http.StatusCreated, a.Job)
	}
	return nil
}

func (s *Server) job(w http.ResponseWriter, r *http.Request, box *Box) error {
	if a := s.agent(w, r, box, &boxagent.Request{Op: boxagent.OpJob, Job: r.PathValue("job")}, nil); a != nil {
		answer(w, http.StatusOK, a.Job)
	}
	return nil
}

func (s *Server) endJob(w http.ResponseWriter, r *http.Request, box *Box) error {
	var req boxproto.EndJob
	if !decode(w, r, &req) {
		return nil
	}
	if s.agent(w, r, box, &boxagent.Request{Op: boxagent.OpEndJob, Job: r.PathValue("job"), PID: req.PID}, nil) != nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return nil
}

func (s *Server) killJob(w http.ResponseWriter, r *http.Request, box *Box) error {
	if s.agent(w, r, box, &boxagent.Request{Op: boxagent.OpKillJob, Job: r.PathValue("job")}, nil) != nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return nil
}

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request, box *Box) error {
	req := &boxagent.Request{Op: boxagent.OpWrite, Path: r.URL.Query().Get(boxproto.ParamPath)}
	if s.agent(w, r, box, req, r.Body) != nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return nil
}

// readFile streams the bytes of one read, the file's size in its header
// before the first.
func (s *Server) readFile(w http.ResponseWriter, r *http.Request, box *Box) error {
	q := r.URL.Query()
	req := &boxagent.Request{Op: boxagent.OpRead, Path: q.Get(boxproto.ParamPath)}
	count := func(name string) (*int64, bool) {
		if !q.Has(name) {
			return nil, true
		}
		n, err := strconv.ParseInt(q.Get(name), 10, 64)
		return &n, err == nil && n >= 0
	}
	var ok [4]bool
	req.Read.Max, ok[0] = count(boxproto.ParamMax)
	req.Read.Tail, ok[1] = count(boxproto.ParamTail)
	req.Read.Offset, ok[2] = count(boxproto.ParamOffset)
	req.Read.Length, ok[3] = count(boxproto.ParamLength)
	if !ok[0] || !ok[1] || !ok[2] || !ok[3] {
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeInvalid, Message: "a read's counts are byte counts"})
		return nil
	}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	done, admitted := s.admit(w, accountOf(r))
	if !admitted {
		return nil
	}
	defer done()
	op := s.start(r.Context(), accountOf(r).Name, box, bytes.NewReader(append(line, '\n')))
	defer func() { _ = op.end() }()
	a := s.answered(w, r, box, op, false)
	if a == nil {
		return nil
	}
	w.Header().Set(boxproto.HeaderFileSize, strconv.FormatInt(a.Size, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	// No more than the size the agent answered: past it is nothing it read.
	_, _ = io.Copy(w, io.LimitReader(op.out, a.Size))
	return nil
}

// unavailable answers a failure on the service's side that a wait may clear,
// and logs it; the engine never repeats the message.
func (s *Server) unavailable(w http.ResponseWriter, what string, err error) {
	s.log().Warn("box service failure", "while", what, "error", err.Error())
	refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeUnavailable, Message: what + " failed"})
}

func refuse(w http.ResponseWriter, p *boxproto.ProblemBody) {
	answer(w, p.Code.Status(), boxproto.Problem{Error: *p})
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// maxRequest bounds a request body the service decodes: a command and its
// environment, never a file, which streams.
const maxRequest = 1 << 20

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxRequest)).Decode(v); err != nil {
		refuse(w, &boxproto.ProblemBody{Code: boxproto.CodeInvalid, Message: "the body does not decode: " + err.Error()})
		return false
	}
	return true
}
