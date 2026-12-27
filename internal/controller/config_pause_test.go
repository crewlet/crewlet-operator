package controller

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// pauseEngine stands in for an engine's roster (GET /agents) and its pause
// tools, whose answers a running engine cannot be made to give at will: a
// roster that fails or lies, and a tool that refuses.
type pauseEngine struct {
	mu sync.Mutex
	// roster is what GET /agents answers, by handle; rosterDown makes it
	// fail as a serving engine's does, which answers 503 only when it
	// cannot decide who is asking (its auth.Caller).
	roster     map[string]bool
	rosterDown bool
	// record is whether the coordination store holds each seat paused, which
	// the tools answer from and change; refusal, when set, makes them refuse
	// with it as the engine's account, and unknown makes them answer that the
	// write may or may not have landed, with it as the engine's detail.
	record           map[string]bool
	refusal, unknown string
	calls            []string
}

// The engine's words for a pause call that lost the record to other writers
// every time it tried, and for one whose write got no answer (crewlet's
// internal/agent/builtin, seatpause.go).
const (
	pauseLostRaces = "pause_seat lost 4 races in a row for ana to other changes to its pause. " +
		"Read the seat again before retrying."
	pauseMayHaveLanded = "the write may or may not have landed; reading the seat again says which"
)

func (f *pauseEngine) client(t *testing.T) *engine.Client {
	t.Helper()
	return f.clientWith(t)
}

func (f *pauseEngine) clientWith(t *testing.T, opts ...engine.Option) *engine.Client {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	tool := func(name string, paused bool) {
		server.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}},
			func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				var args struct {
					Handle string `json:"handle"`
				}
				if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
					return nil, err
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				f.calls = append(f.calls, name+" "+args.Handle)
				if f.refusal != "" {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
						Text: f.refusal,
					}}}, nil
				}
				answer := map[string]any{"handle": args.Handle}
				switch {
				case f.unknown != "":
					answer["outcome"], answer["detail"] = "unknown", f.unknown
				default:
					answer["outcome"], answer["paused"] = "applied", paused
					answer["changed"] = f.record[args.Handle] != paused
					f.record[args.Handle] = paused
					if paused {
						answer["paused_by"], answer["paused_at"] = engine.TokenLogin(render.TokenOperator), "2026-10-09T08:00:00Z"
					}
				}
				text, err := json.Marshal(answer)
				if err != nil {
					return nil, err
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil
			})
	}
	tool("pause_seat", true)
	tool("resume_seat", false)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	mux := http.NewServeMux()
	mux.Handle(engine.OperatorMCPPath, handler)
	mux.HandleFunc("GET /agents", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.rosterDown {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"identity_unavailable",` +
				`"message":"Can't check who you are right now. Try again in a moment."}`))
			return
		}
		rows := []map[string]any{}
		for handle, paused := range f.roster {
			row := map[string]any{"handle": handle}
			if paused {
				row["paused"] = map[string]any{"by": "jane", "at": "2026-10-09T07:00:00Z"}
			}
			rows = append(rows, row)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return engine.New(srv.URL, "test-bearer-value-0123456789", opts...)
}

// pauseRun is a reconcile of one Company under Enforce, whose one agent Seat,
// ana, sets spec.paused to want.
func pauseRun(want *bool) (*configRun, *part) {
	company := &crewletaiv1alpha1.Company{Namespace: "ns", Name: fleetCompany, Spec: crewletaiv1alpha1.CompanySpec{
		Config: crewletaiv1alpha1.ConfigSettings{ManagementPolicy: crewletaiv1alpha1.ManagementPolicyEnforce},
	}}
	seat := &crewletaiv1alpha1.Seat{Namespace: "ns", Name: seatAna, Generation: 2, Spec: crewletaiv1alpha1.SeatSpec{Paused: want}}
	p := newPart(seat)
	recorder := events.NewFakeRecorder(10)
	return &configRun{CompanyConfigReconciler: &CompanyConfigReconciler{Recorder: recorder}, company: company, parts: []*part{p}}, p
}

// TestAnOwnedPauseFollowsTheRecordNotTheRoster holds an owned pause to the
// coordination store's record, which the tools answer from: a roster that
// says the seat is paused when the record says it runs (a node that missed
// the resume) must not stop the operator from pausing it.
func TestAnOwnedPauseFollowsTheRecordNotTheRoster(t *testing.T) {
	f := &pauseEngine{roster: map[string]bool{seatAna: true}, record: map[string]bool{seatAna: false}}
	run, p := pauseRun(new(true))
	run.syncPauses(context.Background(), f.client(t), ctrl.Result{})
	if !f.record[seatAna] {
		t.Fatalf("the seat runs after the reconcile (calls %v): a stale roster held back the brake", f.calls)
	}
	if p.pause == nil || p.pause.status != metav1.ConditionTrue || p.pause.pause.By != engine.TokenLogin(render.TokenOperator) {
		t.Errorf("the verdict is %+v, want the record's pause, by the operator", p.pause)
	}
}

// TestAPauseThatCannotBeMadeIsAskedForAgainSoon holds a brake asked for to a
// quick retry: when the roster cannot be read, the pause is still taken, and
// a look comes again soon; when the engine refuses the call (contention), it
// is asked for again soon, not at the next resync.
func TestAPauseThatCannotBeMadeIsAskedForAgainSoon(t *testing.T) {
	t.Run("the roster cannot be read", func(t *testing.T) {
		f := &pauseEngine{rosterDown: true, record: map[string]bool{seatAna: false}}
		run, p := pauseRun(new(true))
		result := run.syncPauses(context.Background(), f.client(t), ctrl.Result{RequeueAfter: 5 * time.Minute})
		if !f.record[seatAna] {
			t.Errorf("the seat runs: the pause waited on the roster (calls %v)", f.calls)
		}
		if p.pause == nil || p.pause.status != metav1.ConditionTrue {
			t.Errorf("the verdict is %+v, want the pause the engine took", p.pause)
		}
		if result.RequeueAfter > engineRetryInterval {
			t.Errorf("the next look is in %s, want %s at most", result.RequeueAfter, engineRetryInterval)
		}
	})
	t.Run("the engine refuses the call", func(t *testing.T) {
		f := &pauseEngine{roster: map[string]bool{seatAna: false}, record: map[string]bool{seatAna: false},
			refusal: pauseLostRaces}
		run, p := pauseRun(new(true))
		result := run.syncPauses(context.Background(), f.client(t), ctrl.Result{RequeueAfter: 5 * time.Minute})
		if p.pause == nil || p.pause.reason != crewletaiv1alpha1.ReasonPauseRefused {
			t.Errorf("the verdict is %+v, want %s", p.pause, crewletaiv1alpha1.ReasonPauseRefused)
		}
		if result.RequeueAfter > engineRetryInterval {
			t.Errorf("the next look is in %s, want %s at most", result.RequeueAfter, engineRetryInterval)
		}
	})
}

// TestASeatTheEngineDoesNotRunHasNoPause takes the Paused condition off a
// Seat the engine runs no seat of, rather than leaving the last report of a
// seat that is gone.
func TestASeatTheEngineDoesNotRunHasNoPause(t *testing.T) {
	f := &pauseEngine{roster: map[string]bool{}, record: map[string]bool{}}
	run, p := pauseRun(nil)
	seat := p.obj.(*crewletaiv1alpha1.Seat)
	seat.Status.Conditions = []metav1.Condition{{Type: crewletaiv1alpha1.ConditionPaused, Status: metav1.ConditionTrue,
		Reason: crewletaiv1alpha1.ReasonSeatPaused, ObservedGeneration: 2}}
	seat.Status.Pause = crewletaiv1alpha1.SeatPauseStatus{PausedBy: "jane"}
	run.syncPauses(context.Background(), f.client(t), ctrl.Result{})
	decidePause(p, seat)
	if meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionPaused) != nil || seat.Status.Pause.PausedBy != "" {
		t.Errorf("the Seat still reports a pause: %+v %+v", seat.Status.Conditions, seat.Status.Pause)
	}
	if len(f.calls) > 0 {
		t.Errorf("the operator called %v for a seat the engine does not run", f.calls)
	}
}

// TestAPauseVerdictEndsWhatItQuotesOnce holds each pause verdict that quotes
// the engine to one full stop at its end, whether the engine's words end
// with one or not: its refusal is a sentence with its own, and its detail of
// a write that may not have landed is a clause with none, which either could
// become. Each verdict used to add a full stop of its own, or none, whatever
// it quoted, so one of the two shapes ended with two or none.
func TestAPauseVerdictEndsWhatItQuotesOnce(t *testing.T) {
	const clause = "the record moved under the call each time it tried"
	for _, c := range []struct {
		name, refusal, unknown, reason string
	}{
		{name: "a refusal the engine ends", refusal: pauseLostRaces, reason: crewletaiv1alpha1.ReasonPauseRefused},
		{name: "a refusal the engine does not end", refusal: clause, reason: crewletaiv1alpha1.ReasonPauseRefused},
		{name: "a detail the engine does not end", unknown: pauseMayHaveLanded,
			reason: crewletaiv1alpha1.ReasonPauseUnknown},
		{name: "a detail the engine ends", unknown: "The write may or may not have landed. " +
			"Reading the seat again says which.", reason: crewletaiv1alpha1.ReasonPauseUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &pauseEngine{roster: map[string]bool{seatAna: false}, record: map[string]bool{seatAna: false},
				refusal: c.refusal, unknown: c.unknown}
			run, p := pauseRun(new(true))
			run.syncPauses(context.Background(), f.client(t), ctrl.Result{})
			if p.pause == nil || p.pause.reason != c.reason {
				t.Fatalf("the verdict is %+v, want %s", p.pause, c.reason)
			}
			if message := p.pause.message; !strings.HasSuffix(message, ".") || strings.HasSuffix(message, "..") {
				t.Errorf("the verdict's message does not end with one full stop: %q", message)
			}
		})
	}
}

// TestAPauseReasonIsQuotedAsWrittenOnce holds the Paused message to one full
// stop after the reason whoever paused the seat gave, which is their own
// words and may end a sentence of its own, before the operator's next one.
func TestAPauseReasonIsQuotedAsWrittenOnce(t *testing.T) {
	at := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	for _, reason := range []string{"Hold the deploy.", "hold the deploy", ""} {
		for _, stop := range []bool{false, true} {
			verdict := reported(engine.SeatPause{Paused: true, By: humanJane, At: at, Reason: reason, StopRunning: stop})
			if strings.Contains(verdict.message, "..") || !endsOnce(verdict.message) {
				t.Errorf("reason %q, stop %t: the message is %q, want each sentence ended once", reason, stop, verdict.message)
			}
		}
	}
}

// pausesOf gives run a Seat for each of handles, in that order, whose
// spec.paused is want, and returns their parts by handle.
func pausesOf(run *configRun, handles []string, want bool) map[string]*part {
	parts := map[string]*part{}
	run.parts = nil
	for _, handle := range handles {
		p := newPart(&crewletaiv1alpha1.Seat{Namespace: "ns", Name: handle, Generation: 2,
			Spec: crewletaiv1alpha1.SeatSpec{Paused: new(want)}})
		run.parts, parts[handle] = append(run.parts, p), p
	}
	return parts
}

// TestAPauseJustAskedForGoesFirst holds the calls to the seats the roster shows
// other than as asked, and only then the others, which it asks for all the
// same: a look can run out of time over the pauses of a large company.
//
// Mutation: call in the order of the Seats, or skip those in place, or ask for
// those in the same order each time, and this fails.
func TestAPauseJustAskedForGoesFirst(t *testing.T) {
	f := &pauseEngine{roster: map[string]bool{seatAna: true, "bo": true, "cy": false},
		record: map[string]bool{seatAna: true, "bo": true, "cy": false}}
	eng := f.client(t)
	second := map[string]bool{}
	// One order in all of forty is a chance of one in 2^39.
	for range 40 {
		f.calls = nil
		run, _ := pauseRun(nil)
		pausesOf(run, []string{seatAna, "bo", "cy"}, true)
		run.syncPauses(context.Background(), eng, ctrl.Result{})
		if len(f.calls) != 3 || f.calls[0] != "pause_seat cy" ||
			!slices.Contains(f.calls, "pause_seat "+seatAna) || !slices.Contains(f.calls, "pause_seat bo") {
			t.Fatalf("the calls are %v, want cy's first, and each of the others'", f.calls)
		}
		second[f.calls[1]] = true
	}
	if len(second) != 2 {
		t.Errorf("the pauses in place are asked for in one order: %v", second)
	}
}

// TestASeatTheLookHasNoTimeForKeepsItsPause cuts a look at its second pause: the
// seat of that call says it may not have reached the engine, and when the next
// look comes, and the one after it is left as it was.
//
// Mutation: ask for the pauses left once the time is over, or let the condition
// name a wait a slow look doesn't keep, and this fails.
func TestASeatTheLookHasNoTimeForKeepsItsPause(t *testing.T) {
	f := &pauseEngine{roster: map[string]bool{seatAna: false, "bo": true, "cy": true},
		record: map[string]bool{"bo": true, "cy": true}}
	held := &heldTool{}
	hc := engine.NewHTTPClient()
	held.next, hc.Transport = hc.Transport, held
	eng := f.clientWith(t, engine.WithHTTPClient(hc))
	run, _ := pauseRun(nil)
	parts := pausesOf(run, []string{seatAna, "bo", "cy"}, true)
	run.began, run.lookTimeout, run.slowAfter = time.Now(), time.Second, time.Millisecond

	run.syncPauses(context.Background(), run.within(eng), ctrl.Result{})
	run.restateWaits()
	if p := parts[seatAna].pause; p == nil || p.status != metav1.ConditionTrue {
		t.Errorf("the verdict before the look's end is %+v, want the pause the engine took", p)
	}
	cut, left := parts["bo"], parts["cy"]
	if cut.pause == nil {
		cut, left = left, cut
	}
	if p := cut.pause; p == nil || p.reason != crewletaiv1alpha1.ReasonPauseUnknown ||
		!strings.Contains(p.message, "tries again in 5m0s") || !strings.Contains(p.message, engine.ErrOutOfTime.Error()) {
		t.Errorf("the verdict at the look's end is %+v, want PauseUnknown that names the next look", p)
	}
	if left.pause != nil || left.pauseGone {
		t.Errorf("the verdict after the look's end is %+v, gone %t; want none", left.pause, left.pauseGone)
	}
}

// heldTool answers the first tool call, and none after it.
type heldTool struct {
	calls atomic.Int32
	next  http.RoundTripper
}

func (h *heldTool) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.GetBody != nil {
		body, err := r.GetBody()
		if err != nil {
			return nil, err
		}
		sent, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(sent), `"method":"tools/call"`) && h.calls.Add(1) > 1 {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
	}
	return h.next.RoundTrip(r)
}
