package sandboxd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/boxagent"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// TestMain runs the test binary as a job's supervisor where a box's agent
// runs it so.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == boxagent.SuperviseArgs[0] && os.Args[2] == boxagent.SuperviseArgs[1] {
		if err := boxagent.Supervise(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeBox is one box of fakeCluster: its record and the directories its agent
// serves.
type fakeBox struct {
	box Box
	cfg *boxagent.Config
}

// fakeCluster keeps boxes in memory, each a directory under root its agent
// runs in, as a box's pod would hold it.
type fakeCluster struct {
	root string
	now  func() time.Time

	mu     sync.Mutex
	boxes  map[string]*fakeBox
	noRoom bool
	// made are the directories of every box made, removed or not.
	made []*boxagent.Config
	// reaped counts the sweeps that removed ended boxes' pods.
	reaped int
}

func (f *fakeCluster) MakeBox(_ context.Context, account *boxaccount.Account, id string, req *boxproto.CreateBox) (*Box, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noRoom {
		return nil, ErrNoRoom
	}
	dir, err := os.MkdirTemp(f.root, "box-")
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cfg := &boxagent.Config{Home: filepath.Join(dir, "home"), State: filepath.Join(dir, "state"),
		EnvFile: filepath.Join(dir, "env.json"), Self: self}
	if err := os.MkdirAll(cfg.Home, 0o750); err != nil {
		return nil, err
	}
	env, _ := json.Marshal(req.Env)
	if err := os.WriteFile(cfg.EnvFile, env, 0o600); err != nil {
		return nil, err
	}
	b := Box{
		ID: id, State: boxproto.StateRunning, Home: boxproto.Home, Owner: req.Owner, Turn: req.Turn, Check: req.Check,
		Namespace:   account.Settings.BoxesNamespace,
		Lease:       time.Duration(req.LeaseSeconds * float64(time.Second)),
		PausedLease: time.Duration(req.PausedLeaseSeconds * float64(time.Second)),
		Created:     f.now(),
	}
	if f.boxes == nil {
		f.boxes = map[string]*fakeBox{}
	}
	f.boxes[key(b.Namespace, id)] = &fakeBox{box: b, cfg: cfg}
	f.made = append(f.made, cfg)
	return &b, nil
}

// killJobs ends every job a test left in any box it made.
func (f *fakeCluster) killJobs() {
	f.mu.Lock()
	made := slices.Clone(f.made)
	f.mu.Unlock()
	for _, cfg := range made {
		killJobsIn(cfg)
	}
}

// killJobsIn ends every job a test left in a box, and waits for each job's
// supervisor to record its end in the box's state, its last write there.
func killJobsIn(cfg *boxagent.Config) {
	entries, _ := os.ReadDir(filepath.Join(cfg.State, "jobs"))
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(cfg.State, "jobs", e.Name(), "job.json"))
		var rec struct{ Group int }
		if err == nil && json.Unmarshal(data, &rec) == nil && rec.Group > 1 {
			_ = syscall.Kill(-rec.Group, syscall.SIGCONT)
			_ = syscall.Kill(-rec.Group, syscall.SIGKILL)
		}
		for deadline := time.Now().Add(10 * time.Second); jobRunning(cfg, e.Name()) && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// jobRunning reports whether box's agent still reads job id as running.
func jobRunning(cfg *boxagent.Config, id string) bool {
	line, err := json.Marshal(boxagent.Request{Op: boxagent.OpJob, Job: id})
	if err != nil {
		return false
	}
	var out bytes.Buffer
	if boxagent.Serve(cfg, bytes.NewReader(append(line, '\n')), &out) != nil {
		return false
	}
	var a boxagent.Answer
	return json.Unmarshal(out.Bytes(), &a) == nil && a.Job != nil && a.Job.State == boxproto.JobRunning
}

func (f *fakeCluster) Box(_ context.Context, namespace, id string) (*Box, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.boxes[key(namespace, id)]
	if !ok {
		return nil, ErrGone
	}
	copied := b.box
	return &copied, nil
}

func (f *fakeCluster) Boxes(_ context.Context, namespace string) ([]Box, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Box
	for _, b := range f.boxes {
		if b.box.Namespace == namespace {
			out = append(out, b.box)
		}
	}
	return out, nil
}

func (f *fakeCluster) RemoveEnded(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reaped++
	return nil
}

func (f *fakeCluster) RemoveBox(_ context.Context, namespace, id string) error {
	f.mu.Lock()
	b, ok := f.boxes[key(namespace, id)]
	delete(f.boxes, key(namespace, id))
	f.mu.Unlock()
	if ok {
		killJobsIn(b.cfg)
	}
	return nil
}

func (f *fakeCluster) SetState(_ context.Context, namespace, id string, state boxproto.BoxState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.boxes[key(namespace, id)]
	if !ok {
		return ErrGone
	}
	b.box.State = state
	return nil
}

func (f *fakeCluster) Run(_ context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error {
	f.mu.Lock()
	b, ok := f.boxes[key(namespace, id)]
	f.mu.Unlock()
	if !ok {
		return ErrGone
	}
	in, done := streamed(stdin)
	defer done()
	return boxagent.Serve(b.cfg, in, stdout)
}

// streamed is stdin as an exec's agent reads it: copied in by the stream,
// each piece taken by the agent before the stream reads the next. done ends
// the copy once the agent reads no more.
func streamed(stdin io.Reader) (io.Reader, func()) {
	pr, pw := io.Pipe()
	go func() {
		_, err := io.Copy(pw, stdin)
		_ = pw.CloseWithError(err)
	}()
	return pr, func() { _ = pr.Close() }
}

// staticAccounts are accounts by token.
type staticAccounts map[string]*boxaccount.Account

func (s staticAccounts) Account(token string) (*boxaccount.Account, bool) {
	a, ok := s[token]
	return a, ok
}

func (s staticAccounts) All() []*boxaccount.Account {
	var out []*boxaccount.Account
	for _, a := range s {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// ownerA is the engine node most boxes of the tests are made under.
const ownerA = "node-a"

// The tokens of the two accounts the tests serve.
const (
	tokenNimbus = "token-nimbus"
	tokenAcme   = "token-acme"
)

func testAccount(name string, maxBoxes int32) *boxaccount.Account {
	return &boxaccount.Account{Name: name, UID: "uid-" + name, Settings: boxaccount.Settings{
		BoxesNamespace: "co-" + name + "-box", Image: "registry.example.com/box:v1",
		CPU: resource.MustParse("1"), Memory: resource.MustParse("2Gi"), EphemeralStorage: resource.MustParse("10Gi"),
		MaxBoxes: maxBoxes,
	}}
}

// clock is a time a test moves.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// service is a Server over a fakeCluster serving two accounts, nimbus with
// room for two boxes and acme for one.
type service struct {
	*Server
	cluster *fakeCluster
	clock   *clock
	url     string
	// served counts the requests the service has finished answering.
	served atomic.Int64
}

// newService serves a fakeCluster until the test ends. A request whose
// client gave up may still run in a box then, so the boxes' jobs are ended
// and their directories removed only after the server has closed, which
// waits for every request it took.
func newService(t *testing.T) *service {
	t.Helper()
	c := &clock{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	cluster := &fakeCluster{root: t.TempDir(), now: c.now}
	t.Cleanup(cluster.killJobs)
	s := &Server{
		Cluster:  cluster,
		Accounts: staticAccounts{tokenNimbus: testAccount("nimbus", 2), tokenAcme: testAccount("acme", 1)},
		Now:      c.now,
	}
	svc := &service{Server: s, cluster: cluster, clock: c}
	handler := s.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer svc.served.Add(1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	svc.url = ts.URL
	return svc
}

// awaitServed waits until the service has finished answering n requests.
func (s *service) awaitServed(t *testing.T, n int64) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); s.served.Load() < n; {
		if time.Now().After(deadline) {
			t.Fatalf("the service answered %d requests, want %d", s.served.Load(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// call makes one request as token and returns its status, header and body.
func (s *service) call(t *testing.T, token, method, route string, body any, segments ...string) (int, http.Header, []byte) {
	t.Helper()
	_, path, _ := strings.Cut(route, " ")
	for _, seg := range segments {
		start, end := strings.Index(path, "{"), strings.Index(path, "}")
		if start < 0 {
			break
		}
		path = path[:start] + seg + path[end+1:]
	}
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case io.Reader:
		reader = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, s.url+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, data
}

func codeOf(t *testing.T, body []byte) boxproto.Code {
	t.Helper()
	var p boxproto.Problem
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("a refusal that is no envelope: %s", body)
	}
	return p.Error.Code
}

// create makes a box as token for a turn and returns it.
func (s *service) create(t *testing.T, token, owner string) boxproto.Box {
	t.Helper()
	status, _, body := s.call(t, token, http.MethodPost, boxproto.RouteCreate, boxproto.CreateBox{
		Owner: owner, Turn: "turn-" + owner, Harness: "claude-code", Env: map[string]string{"RUN_KEY": "sk-run"},
		LeaseSeconds: 960, PausedLeaseSeconds: 2760,
	})
	if status != http.StatusCreated {
		t.Fatalf("create answered %d: %s", status, body)
	}
	var b boxproto.Box
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestEveryRouteNeedsATokenTheServiceKnows holds every route to refusing a
// request with no token, or one no account holds, as unauthorized.
func TestEveryRouteNeedsATokenTheServiceKnows(t *testing.T) {
	s := newService(t)
	for _, route := range boxproto.Routes {
		method, _, _ := strings.Cut(route, " ")
		for _, token := range []string{"", "token-unknown"} {
			status, _, body := s.call(t, token, method, route, nil, "b", "j")
			if status != http.StatusUnauthorized || codeOf(t, body) != boxproto.CodeUnauthorized {
				t.Errorf("%s with token %q answered %d %s, want 401 unauthorized", route, token, status, body)
			}
		}
	}
	status, _, body := s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteService, nil)
	var svc boxproto.Service
	if status != http.StatusOK || json.Unmarshal(body, &svc) != nil || !slices.Equal(svc.Versions, []string{boxproto.Version}) {
		t.Errorf("the service answered %d %s, want the versions it speaks", status, body)
	}
}

// TestABoxBelongsToTheAccountThatMadeIt holds every route naming a box to
// answering box_gone to another account, and a listing to an account's own
// boxes, by owner where it names one.
//
// Mutation: look a box up in the namespace the request names rather than the
// account's, and acme reads nimbus's box.
func TestABoxBelongsToTheAccountThatMadeIt(t *testing.T) {
	s := newService(t)
	mine := s.create(t, tokenNimbus, ownerA)
	s.create(t, tokenNimbus, "node-b")
	if mine.Home != boxproto.Home || mine.State != boxproto.StateRunning || mine.Owner != ownerA || mine.Turn != "turn-node-a" {
		t.Errorf("the box made is %+v", mine)
	}
	for _, route := range []string{boxproto.RouteBox, boxproto.RouteRemove, boxproto.RoutePause, boxproto.RouteResume,
		boxproto.RouteTouch, boxproto.RouteExec, boxproto.RouteJob, boxproto.RouteReadFile} {
		method, _, _ := strings.Cut(route, " ")
		var body any
		if route == boxproto.RouteExec {
			body = boxproto.Command{Command: ":"}
		}
		status, _, answer := s.call(t, tokenAcme, method, route, body, mine.ID, "1")
		if status != http.StatusNotFound || codeOf(t, answer) != boxproto.CodeBoxGone {
			t.Errorf("another account's %s answered %d %s, want 404 box_gone", route, status, answer)
		}
	}
	_, _, body := s.call(t, tokenAcme, http.MethodGet, boxproto.RouteList, nil)
	if !strings.Contains(string(body), `"boxes":[]`) {
		t.Errorf("another account lists %s", body)
	}
	_, _, body = s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteList+"?owner=node-a", nil)
	var list boxproto.BoxList
	if err := json.Unmarshal(body, &list); err != nil || len(list.Boxes) != 1 || list.Boxes[0].ID != mine.ID {
		t.Errorf("listing node-a's boxes answered %s, want its box alone", body)
	}
	status, _, _ := s.call(t, tokenNimbus, http.MethodDelete, boxproto.RouteRemove, nil, mine.ID)
	status2, _, answer := s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteBox, nil, mine.ID)
	if status != http.StatusNoContent || status2 != http.StatusNotFound || codeOf(t, answer) != boxproto.CodeBoxGone {
		t.Errorf("removing the box answered %d, then reading it %d", status, status2)
	}
}

// TestABoxRunsTheProtocolThroughItsAgent drives one box through the routes a
// run uses: a command with the box's environment, a file written and read
// back with its size, a refusal the agent decides, and a job started, read
// and killed.
func TestABoxRunsTheProtocolThroughItsAgent(t *testing.T) {
	s := newService(t)
	b := s.create(t, tokenNimbus, ownerA)
	status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec,
		boxproto.Command{Command: `printf %s "$RUN_KEY $EXTRA"`, Env: map[string]string{"EXTRA": "x"}, TimeoutSeconds: 30}, b.ID)
	var res boxproto.ExecResult
	if status != http.StatusOK || json.Unmarshal(body, &res) != nil || res.Stdout != "sk-run x" || res.ExitCode != 0 {
		t.Errorf("exec answered %d %s, want the box's environment and the command's", status, body)
	}

	file := boxproto.Home + "/notes.txt"
	status, _, body = s.call(t, tokenNimbus, http.MethodPut, boxproto.RouteWriteFile+"?path="+file,
		strings.NewReader("hello box"), b.ID)
	if status != http.StatusNoContent {
		t.Fatalf("the write answered %d %s", status, body)
	}
	status, header, body := s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteReadFile+"?path="+file+"&tail=3", nil, b.ID)
	if status != http.StatusOK || header.Get(boxproto.HeaderFileSize) != "9" || string(body) != "box" {
		t.Errorf("the tail read answered %d, size %q and %q", status, header.Get(boxproto.HeaderFileSize), body)
	}
	status, _, body = s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteReadFile+"?path="+file+"&max=4", nil, b.ID)
	var p boxproto.Problem
	if status != http.StatusRequestEntityTooLarge || json.Unmarshal(body, &p) != nil || p.Error.Size != 9 {
		t.Errorf("a read past its max answered %d %s, want 413 with size 9", status, body)
	}
	status, _, body = s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteReadFile+"?path=/etc/passwd", nil, b.ID)
	if status != http.StatusBadRequest || codeOf(t, body) != boxproto.CodeOutsideHome {
		t.Errorf("a read outside the home answered %d %s", status, body)
	}
	status, _, body = s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteReadFile+"?path="+file+"&tail=-1", nil, b.ID)
	if status != http.StatusBadRequest || codeOf(t, body) != boxproto.CodeInvalid {
		t.Errorf("a negative count answered %d %s", status, body)
	}

	status, _, body = s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteStartJob, boxproto.Command{Command: "sleep 30"}, b.ID)
	var job boxproto.Job
	if status != http.StatusCreated || json.Unmarshal(body, &job) != nil || job.State != boxproto.JobRunning {
		t.Fatalf("start-job answered %d %s", status, body)
	}
	if status, _, _ := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteKillJob, nil, b.ID, job.ID); status != http.StatusNoContent {
		t.Errorf("the kill answered %d", status)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, _, body = s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteJob, nil, b.ID, job.ID)
		if json.Unmarshal(body, &job) == nil && job.State == boxproto.JobEnded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the killed job reads %s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	status, _, body = s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteJob, nil, b.ID, "99999")
	if status != http.StatusNotFound || codeOf(t, body) != boxproto.CodeJobGone {
		t.Errorf("an unknown job answered %d %s", status, body)
	}
}

// failingBody is a request body that breaks off after its first bytes.
type failingBody struct{ sent bool }

func (f *failingBody) Read(p []byte) (int, error) {
	if f.sent {
		return 0, errors.New("the connection broke")
	}
	f.sent = true
	return copy(p, "partial"), nil
}

// TestABodyCutShortLeavesTheFileAsItWas holds a write whose body breaks off
// to leaving the file whole. The client gives up as its body breaks, before
// the service has handled the write, so the test waits for the service.
func TestABodyCutShortLeavesTheFileAsItWas(t *testing.T) {
	s := newService(t)
	b := s.create(t, tokenNimbus, ownerA)
	file := boxproto.Home + "/kept.txt"
	if status, _, body := s.call(t, tokenNimbus, http.MethodPut, boxproto.RouteWriteFile+"?path="+file,
		strings.NewReader("whole"), b.ID); status != http.StatusNoContent {
		t.Fatalf("the write answered %d %s", status, body)
	}
	req, err := http.NewRequest(http.MethodPut, s.url+"/v1/boxes/"+b.ID+"/files?path="+file, &failingBody{})
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tokenNimbus)
	before := s.served.Load()
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
	s.awaitServed(t, before+1)
	_, _, body := s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteReadFile+"?path="+file, nil, b.ID)
	if string(body) != "whole" {
		t.Errorf("a body cut short left the file %q", body)
	}
}

// TestLimitsRefuseABoxAsAtCapacity holds a create to each account's own
// limit, to the service's across accounts, and to a cluster with no room,
// each refused as at_capacity and counted, and a removed box to freeing its
// place.
func TestLimitsRefuseABoxAsAtCapacity(t *testing.T) {
	s := newService(t)
	s.MaxBoxes = 2
	first := s.create(t, tokenNimbus, ownerA)
	atCapacity := func(token string) {
		t.Helper()
		status, _, body := s.call(t, token, http.MethodPost, boxproto.RouteCreate, boxproto.CreateBox{
			Owner: ownerA, Turn: "t", LeaseSeconds: 1, PausedLeaseSeconds: 1,
		})
		if status != http.StatusTooManyRequests || codeOf(t, body) != boxproto.CodeAtCapacity {
			t.Errorf("a create past a limit answered %d %s, want 429 at_capacity", status, body)
		}
	}
	s.create(t, tokenAcme, "node-x")
	atCapacity(tokenAcme)
	atCapacity(tokenNimbus)
	s.call(t, tokenNimbus, http.MethodDelete, boxproto.RouteRemove, nil, first.ID)
	s.create(t, tokenNimbus, ownerA)

	s.MaxBoxes = 0
	s.cluster.mu.Lock()
	s.cluster.noRoom = true
	s.cluster.mu.Unlock()
	atCapacity(tokenNimbus)
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.totals["nimbus"]; got.AtCapacity != 2 || got.BoxesMade != 2 {
		t.Errorf("nimbus's totals are %+v, want two made and two refused", got)
	}
}

// TestAPausedBoxTakesNoCommandUntilItResumes holds pause and resume to the
// protocol: a paused box refuses what would read it, reads as paused, takes a
// second pause, and runs again once resumed.
func TestAPausedBoxTakesNoCommandUntilItResumes(t *testing.T) {
	s := newService(t)
	b := s.create(t, tokenNimbus, ownerA)
	for range 2 {
		if status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RoutePause, nil, b.ID); status != http.StatusNoContent {
			t.Fatalf("the pause answered %d %s", status, body)
		}
	}
	_, _, body := s.call(t, tokenNimbus, http.MethodGet, boxproto.RouteBox, nil, b.ID)
	if !strings.Contains(string(body), `"state":"paused"`) {
		t.Errorf("a paused box reads %s", body)
	}
	status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: ":"}, b.ID)
	if status != http.StatusConflict || codeOf(t, body) != boxproto.CodeBoxPaused {
		t.Errorf("an exec in a paused box answered %d %s, want 409 box_paused", status, body)
	}
	status, _, body = s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteResume, nil, b.ID)
	if status != http.StatusOK || !strings.Contains(string(body), `"state":"running"`) {
		t.Errorf("the resume answered %d %s", status, body)
	}
	if status, _, _ := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteExec, boxproto.Command{Command: ":"}, b.ID); status != http.StatusOK {
		t.Errorf("an exec after the resume answered %d", status)
	}
}

// memoryReporter keeps reports in memory.
type memoryReporter struct {
	mu      sync.Mutex
	reports map[string]boxaccount.Report
}

func (m *memoryReporter) Reports(context.Context) (map[string]boxaccount.Report, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.reports), nil
}

func (m *memoryReporter) Remove(_ context.Context, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.reports, account)
	return nil
}

func (m *memoryReporter) Report(_ context.Context, account string, r *boxaccount.Report) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reports == nil {
		m.reports = map[string]boxaccount.Report{}
	}
	m.reports[account] = *r
	return nil
}

// TestASweepRemovesWhatNobodyTouchesAndReportsEachAccount holds the sweep to
// each box's lease in its state, a touch starting one again, the seconds
// each box existed counted, and every account reported, with totals a
// restarted service carries on from.
func TestASweepRemovesWhatNobodyTouchesAndReportsEachAccount(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("pausing a box has its agent read /proc, which only Linux has")
	}
	s := newService(t)
	idle := s.create(t, tokenNimbus, ownerA)
	busy := s.create(t, tokenNimbus, "node-b")
	paused := s.create(t, tokenAcme, "node-x")
	s.call(t, tokenAcme, http.MethodPost, boxproto.RoutePause, nil, paused.ID)
	reporter := &memoryReporter{}
	ctx := context.Background()

	s.clock.add(15 * time.Minute)
	s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteTouch, nil, busy.ID)
	s.clock.add(2 * time.Minute)
	if err := s.Sweep(ctx, 17*time.Minute, reporter); err != nil {
		t.Fatal(err)
	}
	gone := func(token string, b boxproto.Box) bool {
		status, _, _ := s.call(t, token, http.MethodGet, boxproto.RouteBox, nil, b.ID)
		return status == http.StatusNotFound
	}
	if s.cluster.reaped != 2 {
		t.Errorf("a sweep removed the ended boxes' pods of %d accounts, want both", s.cluster.reaped)
	}
	if !gone(tokenNimbus, idle) || gone(tokenNimbus, busy) || gone(tokenAcme, paused) {
		t.Errorf("after 17 minutes: the idle box gone %v (want true), the touched one %v, the paused one %v (want false)",
			gone(tokenNimbus, idle), gone(tokenNimbus, busy), gone(tokenAcme, paused))
	}
	nimbus := reporter.reports["nimbus"]
	if nimbus.Boxes != 1 || nimbus.MaxBoxes != 2 || nimbus.BoxesMade != 2 || nimbus.BoxSeconds != 2*17*60 {
		t.Errorf("nimbus's report is %+v, want one box of two, two made and 2040 box-seconds", nimbus)
	}
	if acme := reporter.reports["acme"]; acme.Paused != 1 || !acme.ReportedAt.Equal(s.clock.now()) {
		t.Errorf("acme's report is %+v, want its paused box, reported now", acme)
	}

	s.clock.add(30 * time.Minute)
	if err := s.Sweep(ctx, 30*time.Minute, reporter); err != nil {
		t.Fatal(err)
	}
	if !gone(tokenAcme, paused) {
		t.Error("a paused box untouched past its paused lease was kept")
	}

	restarted := &Server{Cluster: s.cluster, Accounts: s.Accounts, Now: s.clock.now}
	if err := restarted.Load(ctx, reporter); err != nil {
		t.Fatal(err)
	}
	if got := restarted.totals["nimbus"]; got.BoxesMade != 2 || got.BoxSeconds < 2*17*60 {
		t.Errorf("a restarted service carries on from %+v", got)
	}
}

// TestAnAccountIsFoundByItsTokensDigests holds the store to the accounts its
// Secrets state: a token is found by its digest, an account that cannot be
// read is dropped, and a deleted one is gone.
func TestAnAccountIsFoundByItsTokensDigests(t *testing.T) {
	settings, err := json.Marshal(testAccount("nimbus", 2).Settings)
	if err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{Name: "tenants.nimbus", Data: map[string][]byte{
		boxaccount.SettingsKey:               settings,
		boxaccount.DigestPrefix + "a1b2c3d4": []byte(boxaccount.Digest("token-one")),
	}}
	var store AccountStore
	store.Set(secret)
	if a, ok := store.Account("token-one"); !ok || a.Name != "tenants.nimbus" {
		t.Errorf("the token is not found: %v %v", a, ok)
	}
	for _, token := range []string{"", "token-two", boxaccount.Digest("token-one")} {
		if _, ok := store.Account(token); ok {
			t.Errorf("%q is found", token)
		}
	}
	broken := secret.DeepCopy()
	broken.Data[boxaccount.SettingsKey] = []byte("{")
	store.Set(broken)
	if _, ok := store.Account("token-one"); ok || len(store.All()) != 0 {
		t.Error("an account that cannot be read is still served")
	}
	store.Set(secret)
	store.Delete(secret.Name)
	if _, ok := store.Account("token-one"); ok {
		t.Error("a deleted account is still served")
	}
}

// TestARemovedAccountGivesUpWhatTheServiceHeldOfIt holds a sweep to dropping
// every account the service no longer has: its boxes no longer count toward
// the service's limit, and its touches, totals and report are gone.
//
// Mutation: keep counts of accounts the sweep no longer reads, and acme's
// create is refused at the service's limit for good.
func TestARemovedAccountGivesUpWhatTheServiceHeldOfIt(t *testing.T) {
	s := newService(t)
	s.MaxBoxes = 2
	s.create(t, tokenNimbus, ownerA)
	s.create(t, tokenNimbus, "node-b")
	reporter := &memoryReporter{}
	ctx := context.Background()
	if err := s.Sweep(ctx, time.Minute, reporter); err != nil {
		t.Fatal(err)
	}
	if status, _, body := s.call(t, tokenAcme, http.MethodPost, boxproto.RouteCreate, boxproto.CreateBox{
		Owner: ownerA, Turn: "t", LeaseSeconds: 1, PausedLeaseSeconds: 1,
	}); status != http.StatusTooManyRequests {
		t.Fatalf("a create past the service's limit answered %d %s", status, body)
	}

	delete(s.Accounts.(staticAccounts), tokenNimbus)
	if err := s.Sweep(ctx, time.Minute, reporter); err != nil {
		t.Fatal(err)
	}
	s.create(t, tokenAcme, ownerA)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.counts["nimbus"]; ok {
		t.Errorf("the service still counts the removed account's boxes: %v", s.counts)
	}
	if _, ok := s.totals["nimbus"]; ok {
		t.Error("the service still holds the removed account's totals")
	}
	for k := range s.touched {
		if strings.HasPrefix(k, "co-nimbus-box/") {
			t.Errorf("the service still holds the touch of the removed account's box %s", k)
		}
	}
	if _, ok := reporter.reports["nimbus"]; ok {
		t.Error("the removed account's report is still there")
	}
}

// TestABoxGoneOnItsOwnIsForgotten holds a sweep to dropping the touch of a
// box its listing no longer holds, so boxes that end on their own grow no
// record, and to keeping one made after the listing began.
func TestABoxGoneOnItsOwnIsForgotten(t *testing.T) {
	s := newService(t)
	gone := s.create(t, tokenNimbus, ownerA)
	s.cluster.mu.Lock()
	delete(s.cluster.boxes, key("co-nimbus-box", gone.ID))
	s.cluster.mu.Unlock()
	s.clock.add(time.Second)
	made := s.create(t, tokenNimbus, "node-b")
	s.cluster.mu.Lock()
	delete(s.cluster.boxes, key("co-nimbus-box", made.ID))
	s.cluster.mu.Unlock()
	if err := s.Sweep(context.Background(), time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.touched[key("co-nimbus-box", gone.ID)]; ok {
		t.Error("the touch of a box gone before the listing is still held")
	}
	if _, ok := s.touched[key("co-nimbus-box", made.ID)]; !ok {
		t.Error("the touch of a box made as the listing began was dropped")
	}
}

// TestAReportIsOfOneCompany holds the totals to the account of their UID: a
// restarted service carries on none of a report of an earlier account of the
// same name, nor a running one an account created again meanwhile, and the
// report of an account it no longer has is removed.
//
// Mutation: carry every report's totals on by name, and the Company created
// again starts from the earlier one's five boxes.
func TestAReportIsOfOneCompany(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	reporter := &memoryReporter{reports: map[string]boxaccount.Report{
		"nimbus": {UID: "uid-earlier", BoxesMade: 5},
		"acme":   {UID: "uid-acme", BoxesMade: 3},
		"gone":   {UID: "uid-gone", BoxesMade: 1},
	}}
	if err := s.Load(ctx, reporter); err != nil {
		t.Fatal(err)
	}
	s.create(t, tokenNimbus, ownerA)
	if err := s.Sweep(ctx, time.Minute, reporter); err != nil {
		t.Fatal(err)
	}
	if r := reporter.reports["nimbus"]; r.UID != "uid-nimbus" || r.BoxesMade != 1 {
		t.Errorf("nimbus's report is %+v, want its own UID and its one box", r)
	}
	if r := reporter.reports["acme"]; r.UID != "uid-acme" || r.BoxesMade != 3 {
		t.Errorf("acme's report is %+v, want the totals it carried on", r)
	}
	if _, ok := reporter.reports["gone"]; ok {
		t.Error("the report of an account the service does not have is still there")
	}

	again := testAccount("nimbus", 2)
	again.UID = "uid-again"
	s.Accounts.(staticAccounts)[tokenNimbus] = again
	if err := s.Sweep(ctx, time.Minute, reporter); err != nil {
		t.Fatal(err)
	}
	if r := reporter.reports["nimbus"]; r.UID != "uid-again" || r.BoxesMade != 0 {
		t.Errorf("the report of nimbus created again is %+v, want its own UID and none made", r)
	}
}

// TestALeasePastTheServicesMaximumIsRefused holds a create to MaxLease, for
// the running lease and the paused one alike.
//
// Mutation: take any positive lease, and a box asking for a year is made.
func TestALeasePastTheServicesMaximumIsRefused(t *testing.T) {
	s := newService(t)
	s.MaxLease = time.Hour
	for _, leases := range [][2]float64{{3601, 60}, {60, 3601}, {365 * 24 * 3600, 365 * 24 * 3600}} {
		status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteCreate, boxproto.CreateBox{
			Owner: ownerA, Turn: "t", LeaseSeconds: leases[0], PausedLeaseSeconds: leases[1],
		})
		if status != http.StatusBadRequest || codeOf(t, body) != boxproto.CodeInvalid {
			t.Errorf("a create with leases %v answered %d %s, want 400 invalid", leases, status, body)
		}
	}
	if status, _, body := s.call(t, tokenNimbus, http.MethodPost, boxproto.RouteCreate, boxproto.CreateBox{
		Owner: ownerA, Turn: "t", LeaseSeconds: 3600, PausedLeaseSeconds: 3600,
	}); status != http.StatusCreated {
		t.Errorf("a create with leases at the maximum answered %d %s", status, body)
	}
}
