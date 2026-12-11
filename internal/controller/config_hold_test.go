package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// holdEngine is an engine's limits record behind its operate routes, as the
// engine keeps it: a write at a version other than the record's is refused
// stale_version, a write that names since is refused, a hold left out is
// kept, and a hold kept keeps when it began.
type holdEngine struct {
	t        *testing.T
	url      string
	features string

	mu      sync.Mutex
	record  map[string]json.RawMessage
	version uint64
	hold    *holdOnRecord
	puts    []map[string]json.RawMessage
	asked   int
	// raceOnce is a write another writer lands between the next read and
	// write, once.
	raceOnce func(h *holdEngine)
	// answersNoHold answers every read and write with no hold, outside the
	// operate contract.
	answersNoHold bool
	// failPuts answers every write 503.
	failPuts bool
	clock    time.Time
}

// The limits record's members a write replaces, and the capabilities route.
const (
	recordPeople     = "max_people"
	recordSeats      = "max_agent_seats"
	recordNotices    = "notices"
	capabilitiesPath = "/operate/capabilities"
	limitsPath       = "/operate/v1/limits"
)

type holdOnRecord struct {
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

func newHoldEngine(t *testing.T, features ...string) *holdEngine {
	h := &holdEngine{t: t, record: map[string]json.RawMessage{
		recordPeople: json.RawMessage("7"), recordSeats: json.RawMessage("null"),
		recordNotices: json.RawMessage("[]"),
	}, clock: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}
	quoted, _ := json.Marshal(features)
	h.features = strings.Trim(string(quoted), "[]")
	server := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(server.Close)
	h.url = server.URL
	return h
}

func (h *holdEngine) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == capabilitiesPath:
		_, _ = w.Write([]byte(`{"schema":1,"version":"v1.2.0","operate":["v1"],"features":[` + h.features + `]}`))
	case r.Method == http.MethodGet && r.URL.Path == limitsPath:
		_, _ = w.Write(h.answer())
		if h.raceOnce != nil {
			race := h.raceOnce
			h.raceOnce = nil
			race(h)
		}
	case r.Method == http.MethodPut && r.URL.Path == limitsPath && h.failPuts:
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"unavailable","message":"not now"}`))
	case r.Method == http.MethodPut && r.URL.Path == limitsPath:
		body, _ := io.ReadAll(r.Body)
		var asked map[string]json.RawMessage
		if err := json.Unmarshal(body, &asked); err != nil {
			h.t.Errorf("the operator wrote %s, not a JSON object", body)
		}
		h.puts = append(h.puts, asked)
		var version uint64
		_ = json.Unmarshal(asked["version"], &version)
		if version != h.version {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"stale_version","message":"stale","version":1}`))
			return
		}
		for _, member := range []string{recordPeople, recordSeats, recordNotices} {
			h.record[member] = asked[member]
		}
		if raw, ok := asked["hold"]; ok {
			var hold map[string]json.RawMessage
			_ = json.Unmarshal(raw, &hold)
			if _, named := hold["since"]; named {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid","message":"since is the engine's"}`))
				return
			}
			switch {
			case hold == nil:
				h.hold = nil
			case h.hold == nil:
				var reason string
				_ = json.Unmarshal(hold["reason"], &reason)
				h.hold = &holdOnRecord{Reason: reason, Since: h.clock}
			default:
				_ = json.Unmarshal(hold["reason"], &h.hold.Reason)
			}
		}
		h.version++
		_, _ = w.Write(h.answer())
	default:
		h.t.Errorf("the operator asked %s %s, want only the operate routes of the hold", r.Method, r.URL.Path)
	}
}

// answer is the record as the engine answers it, the hold null where none.
func (h *holdEngine) answer() []byte {
	out := map[string]any{"version": h.version, "hold": h.hold}
	if h.answersNoHold {
		out["hold"] = nil
	}
	for k, v := range h.record {
		out[k] = v
	}
	b, _ := json.Marshal(out)
	return b
}

// notices are the record's notices.
func (h *holdEngine) notices() []engine.Notice {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []engine.Notice
	_ = json.Unmarshal(h.record[recordNotices], &out)
	return out
}

func (h *holdEngine) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	h.t.Error("the hold asked for the engine's admin routes")
	return nil, errors.New("the engine does not answer")
}

func (h *holdEngine) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return engine.New(h.url, "operate-credential"), nil
}

// holdRun is a reconcile of a running Company at generation, asking for hold,
// whose engine served its operate routes this reconcile with its features.
func holdRun(h *holdEngine, r *CompanyConfigReconciler, generation int64, hold crewletaiv1alpha1.CompanyHold) *configRun {
	run := usageRun(h, r, &crewletaiv1alpha1.UsageTotalsStatus{})
	run.capabilities.Features = strings.Split(strings.ReplaceAll(h.features, `"`, ""), ",")
	run.company.Generation = generation
	run.company.Spec.Hold = hold
	return run
}

// lookAtHold looks at run's Company's hold once and returns HoldApplied and
// status.hold as its patch would write them.
func lookAtHold(t *testing.T, run *configRun) (*metav1.Condition, crewletaiv1alpha1.CompanyHoldStatus) {
	t.Helper()
	run.keepHold(context.Background())
	if !run.holdRecorded {
		t.Fatalf("the look recorded no status.hold (%+v)", run.holdApplied)
	}
	return run.holdApplied, run.holdStatus
}

// TestTheHoldFollowsTheSpec pins a hold's life on the engine's limits record:
// set, it is written by reason with the members' notice in the same write,
// the people limit and another writer's notice kept, and status.hold is the
// engine's; a new reason keeps when it began and rewrites the notice; removed,
// it is lifted with the notice; and a look that finds the record as asked
// writes nothing.
//
// Mutation: write the hold and the notice apart, drop another writer's
// notice, leave the notice behind on a lift, or write since, and this fails.
func TestTheHoldFollowsTheSpec(t *testing.T) {
	e := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.record[recordNotices] = json.RawMessage(`[{"id":"maint","kind":"maintenance","severity":"info","title":"Window"}]`)
	r := &CompanyConfigReconciler{}

	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling, Message: "A payment was declined."}
	c, status := lookAtHold(t, holdRun(e, r, 1, billing))
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonHeld ||
		!strings.Contains(c.Message, "notice "+holdNoticeID) {
		t.Fatalf("set: %+v, want HoldApplied True Held naming the notice", c)
	}
	since := e.clock
	if status.Reason != string(crewletaiv1alpha1.HoldBilling) || status.Since == nil || !status.Since.Time.Equal(since) {
		t.Errorf("set: status.hold = %+v, want Billing since %s", status, since)
	}
	if len(e.puts) != 1 || string(e.puts[0]["hold"]) != `{"reason":"billing"}` || string(e.puts[0][recordPeople]) != "7" {
		t.Fatalf("set: wrote %v, want one write of the billing hold, the people limit kept", e.puts)
	}
	notices := e.notices()
	if len(notices) != 2 || notices[0].ID != "maint" || notices[1].ID != holdNoticeID ||
		notices[1].Kind != engine.NoticeBilling || notices[1].Body != billing.Message {
		t.Fatalf("set: the record's notices are %+v, want the other writer's and the hold's with its message", notices)
	}

	e.clock = since.Add(time.Hour)
	maintenance := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldMaintenance}
	c, status = lookAtHold(t, holdRun(e, r, 2, maintenance))
	if c.Reason != crewletaiv1alpha1.ReasonHeld || status.Reason != "Maintenance" || !status.Since.Time.Equal(since) {
		t.Errorf("a new reason: %+v, status.hold %+v; want Maintenance, still since %s", c, status, since)
	}
	if notices := e.notices(); len(notices) != 2 || notices[1].Kind != engine.NoticeMaintenance ||
		notices[1].Body != holdNoticeBody {
		t.Errorf("a new reason: the notices are %+v, want the hold's rewritten with its own words", notices)
	}

	writes := len(e.puts)
	if c, _ = lookAtHold(t, holdRun(e, r, 3, maintenance)); c.Reason != crewletaiv1alpha1.ReasonHeld || len(e.puts) != writes {
		t.Errorf("a look at a record as asked: %+v after %d writes, want Held and no write", c, len(e.puts)-writes)
	}

	expectLifted(t, e, r, 4)
}

// expectLifted looks at a Company whose spec.hold was removed at generation
// and expects the hold lifted with its notice, the other writer's kept.
func expectLifted(t *testing.T, e *holdEngine, r *CompanyConfigReconciler, generation int64) {
	t.Helper()
	c, status := lookAtHold(t, holdRun(e, r, generation, crewletaiv1alpha1.CompanyHold{}))
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonNotHeld ||
		status != (crewletaiv1alpha1.CompanyHoldStatus{}) {
		t.Errorf("lifted: %+v, status.hold %+v; want NotHeld and no status.hold", c, status)
	}
	if last := e.puts[len(e.puts)-1]; string(last["hold"]) != "null" {
		t.Errorf("lifted: wrote the hold %s, want null", last["hold"])
	}
	if notices := e.notices(); len(notices) != 1 || notices[0].ID != "maint" {
		t.Errorf("lifted: the notices are %+v, want the other writer's alone", notices)
	}
}

// TestAHoldWriteThatLostARaceIsMadeAgainAtTheNewVersion: another writer's
// write between the operator's read and write refuses it stale_version, and
// the operator reads again and writes at the new version, keeping what the
// other writer wrote.
func TestAHoldWriteThatLostARaceIsMadeAgainAtTheNewVersion(t *testing.T) {
	e := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.raceOnce = func(h *holdEngine) {
		h.record[recordNotices] = json.RawMessage(`[{"id":"another","kind":"general","severity":"info","title":"Hello"}]`)
		h.version++
	}
	c, status := lookAtHold(t, holdRun(e, &CompanyConfigReconciler{}, 1,
		crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldLimit}))
	if c.Reason != crewletaiv1alpha1.ReasonHeld || status.Reason != "Limit" {
		t.Fatalf("%+v, status.hold %+v; want Held with Limit", c, status)
	}
	var second uint64
	if len(e.puts) != 2 || json.Unmarshal(e.puts[1]["version"], &second) != nil || second != 1 {
		t.Fatalf("wrote %v, want a refused write and one at version 1", e.puts)
	}
	if notices := e.notices(); len(notices) != 2 || notices[0].ID != "another" || notices[1].ID != holdNoticeID {
		t.Errorf("the notices are %+v, want the other writer's kept and the hold's", notices)
	}
}

// TestAHoldThatCannotBeCarriedIsNeverDropped: an engine without operate.hold,
// or a class that grants no operate routes, leaves a hold asked for False,
// writing nothing; asked for nothing, there is no condition. A record full of
// other writers' notices still takes the hold, and says the members are not
// told.
func TestAHoldThatCannotBeCarriedIsNeverDropped(t *testing.T) {
	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}

	old := newHoldEngine(t, engine.FeatureNotices)
	c, _ := lookAtHold(t, holdRun(old, &CompanyConfigReconciler{}, 1, billing))
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, engine.FeatureHold) || len(old.puts) != 0 {
		t.Errorf("an engine without the feature: %+v after %d writes, want HoldUnserved naming it and no write",
			c, len(old.puts))
	}
	quiet := holdRun(old, &CompanyConfigReconciler{}, 1, crewletaiv1alpha1.CompanyHold{})
	if quiet.keepHold(context.Background()); quiet.holdApplied != nil || !quiet.holdRemoved {
		t.Errorf("an engine without the feature, no hold asked: %+v, want no condition", quiet.holdApplied)
	}

	ungranted := holdRun(old, &CompanyConfigReconciler{}, 1, billing)
	ungranted.operateUngranted = true
	old.asked = 0
	ungranted.keepHold(context.Background())
	if c = ungranted.holdApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, "spec.operate") || ungranted.holdRecorded || old.asked != 0 {
		t.Errorf("a class without the grant: %+v after %d requests, want HoldUnserved, status kept and none",
			c, old.asked)
	}

	full := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	others := make([]string, 0, engine.MaxNotices)
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		others = append(others, `{"id":"`+id+`","kind":"general","severity":"info","title":"T"}`)
	}
	full.record[recordNotices] = json.RawMessage("[" + strings.Join(others, ",") + "]")
	c, status := lookAtHold(t, holdRun(full, &CompanyConfigReconciler{}, 1, billing))
	if c.Reason != crewletaiv1alpha1.ReasonHeld || status.Reason != string(crewletaiv1alpha1.HoldBilling) ||
		!strings.Contains(c.Message, "not told why") || len(full.notices()) != engine.MaxNotices {
		t.Errorf("a full record: %+v, status.hold %+v; want Held, the members not told, the notices as they were",
			c, status)
	}
}

// TestTheHoldIsLookedAtOnEachGenerationAndItsInterval: a reconcile of the
// generation already looked at asks nothing until the interval passes, a new
// generation is looked at at once, and a look that failed brings the
// Company back within holdRetry, Unknown meanwhile.
func TestTheHoldIsLookedAtOnEachGenerationAndItsInterval(t *testing.T) {
	e := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	r := &CompanyConfigReconciler{UsageTotalsInterval: time.Hour}
	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}
	lookAtHold(t, holdRun(e, r, 1, billing))
	asked := e.asked
	again := holdRun(e, r, 1, billing)
	if again.keepHold(context.Background()); e.asked != asked || again.holdApplied != nil {
		t.Errorf("a look inside the interval asked %d times (%+v), want none", e.asked-asked, again.holdApplied)
	}
	if next := again.holdLookResync(ctrl.Result{}).RequeueAfter; next <= 59*time.Minute || next > time.Hour {
		t.Errorf("brought back after %s, want the interval", next)
	}
	if lookAtHold(t, holdRun(e, r, 2, billing)); e.asked == asked {
		t.Error("a new generation was not looked at")
	}

	down := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	failing := holdRun(down, &CompanyConfigReconciler{}, 1, billing)
	failing.capabilitiesRead = false
	failing.Engines = resolverFailing{}
	failing.keepHold(context.Background())
	if c := failing.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || failing.holdRecorded {
		t.Errorf("an engine that does not answer: %+v, want HoldPending and status.hold kept", c)
	}
	if next := failing.holdLookResync(ctrl.Result{}).RequeueAfter; next <= 0 || next > holdRetry {
		t.Errorf("a failed look brings the Company back after %s, want within %s", next, holdRetry)
	}
}

// resolverFailing resolves no operate client.
type resolverFailing struct{}

func (resolverFailing) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return nil, errors.New("no engine")
}

func (resolverFailing) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return nil, errors.New("the operate credential cannot be read")
}

// TestAHoldTheOperatorCanNoLongerLiftIsReported: a held company whose class
// drops the operate grant keeps status.hold, False while spec.hold or
// status.hold names the hold; a lift that cannot be written is Unknown.
//
// Mutation: clear status.hold without the grant, or leave HoldApplied as it
// was once spec.hold is removed, and this fails.
func TestAHoldTheOperatorCanNoLongerLiftIsReported(t *testing.T) {
	e := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}
	_, held := lookAtHold(t, holdRun(e, &CompanyConfigReconciler{}, 1, billing))

	look := func(hold crewletaiv1alpha1.CompanyHold, ungranted, running bool) *configRun {
		t.Helper()
		run := holdRun(e, &CompanyConfigReconciler{}, 2, hold)
		run.company.Status.Hold, run.operateUngranted = held, ungranted
		if !running {
			run.class = nil
		}
		run.keepHold(context.Background())
		if run.holdRecorded {
			t.Errorf("status.hold was recorded as %+v, want the last report kept", run.holdStatus)
		}
		return run
	}
	if c := look(billing, true, true).holdApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		strings.Contains(c.Message, "not held") {
		t.Errorf("held, then ungranted: %+v, want HoldUnserved without saying the company is not held", c)
	}
	if c := look(crewletaiv1alpha1.CompanyHold{}, true, true).holdApplied; c == nil ||
		c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, "can no longer write or lift") {
		t.Errorf("then spec.hold removed: %+v, want HoldUnserved naming the hold the operator cannot lift", c)
	}
	if c := look(crewletaiv1alpha1.CompanyHold{}, false, false).holdApplied; c == nil ||
		c.Status != metav1.ConditionUnknown || !strings.Contains(c.Message, "has not lifted yet") {
		t.Errorf("a lift while the engine does not run: %+v, want HoldPending", c)
	}

	failing := holdRun(e, &CompanyConfigReconciler{}, 3, crewletaiv1alpha1.CompanyHold{})
	failing.company.Status.Hold = held
	failing.capabilitiesRead = false
	failing.Engines = resolverFailing{}
	failing.keepHold(context.Background())
	if c := failing.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || failing.holdRecorded {
		t.Errorf("a lift the engine does not answer: %+v, want HoldPending and status.hold kept", c)
	}
	if e.hold == nil || len(e.puts) != 1 {
		t.Errorf("the engine holds %+v after %d writes, want the hold untouched", e.hold, len(e.puts))
	}
}

// TestAHoldAnswerWithoutTheHoldIsOutsideTheContract: an engine that answers a
// write of a hold with none is Pending and recorded as nothing, never Held.
//
// Mutation: drop the answer's check, and the look reports Held with no since.
func TestAHoldAnswerWithoutTheHoldIsOutsideTheContract(t *testing.T) {
	e := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.answersNoHold = true
	run := holdRun(e, &CompanyConfigReconciler{}, 1, crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldLimit})
	run.keepHold(context.Background())
	if c := run.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || !strings.Contains(c.Message, "outside the operate contract") ||
		run.holdRecorded {
		t.Errorf("%+v, status recorded %t; want HoldPending outside the contract and status kept", c, run.holdRecorded)
	}
	if next := run.holdLookResync(ctrl.Result{}).RequeueAfter; next <= 0 || next > holdRetry {
		t.Errorf("brought back after %s, want within %s", next, holdRetry)
	}
}

// TestAHoldAnswerOutsideTheContractIsRefused: a hold reason this API cannot
// spell, or one with no since, is refused rather than recorded.
func TestAHoldAnswerOutsideTheContractIsRefused(t *testing.T) {
	for _, h := range []*engine.Hold{
		{Reason: engine.NoticeKind(crewletaiv1alpha1.HoldBilling), Since: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
		{Reason: "billing"},
	} {
		if got, err := holdStatusOf(h); err == nil {
			t.Errorf("the hold %+v was recorded as %+v, want refused", h, got)
		}
	}
}

// TestALiftThatFailsReportsTheHoldItRead: a hold the operator never recorded
// (written by other means, or brought back by a restore) whose lift cannot be
// written is recorded as read and reported Pending, never left NotHeld.
//
// Mutation: drop the record of the hold read before a failed write, and the
// look leaves HoldApplied as it was.
func TestALiftThatFailsReportsTheHoldItRead(t *testing.T) {
	e := newHoldEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.hold = &holdOnRecord{Reason: "billing", Since: e.clock}
	e.failPuts = true
	run := holdRun(e, &CompanyConfigReconciler{}, 1, crewletaiv1alpha1.CompanyHold{})
	run.keepHold(context.Background())
	if c := run.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || !strings.Contains(c.Message, "has not lifted yet") {
		t.Errorf("a failed lift of a hold never recorded: %+v, want HoldPending", c)
	}
	if !run.holdRecorded || run.holdStatus.Reason != string(crewletaiv1alpha1.HoldBilling) {
		t.Errorf("status.hold recorded %t as %+v, want the hold read", run.holdRecorded, run.holdStatus)
	}
}
