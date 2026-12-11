package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// recordEngine is an engine's limits record behind its operate routes: a stale
// write is refused, as is a member of a feature it does not announce or since;
// a part left out is kept, and a hold kept keeps since.
type recordEngine struct {
	t        *testing.T
	url      string
	features []string

	mu       sync.Mutex
	record   map[string]json.RawMessage
	version  uint64
	hold     *holdOnRecord
	withheld []string
	planPage *string
	puts     []map[string]json.RawMessage
	asked    int
	// raceOnce is a write another writer lands between the next read and
	// write, once.
	raceOnce func(e *recordEngine)
	clock    time.Time
	// answersNoHold answers every read and write with no hold, outside the
	// operate contract.
	answersNoHold bool
	// failPuts answers every write 503.
	failPuts bool
	// answersNothingWithheld answers every read and write with no feature
	// withheld and no plan page, outside the operate contract.
	answersNothingWithheld bool
}

// The limits record's members a write replaces, and the capabilities route.
const (
	recordPeople     = "max_people"
	recordSeats      = "max_agent_seats"
	recordNotices    = "notices"
	recordHold       = "hold"
	recordWithheld   = "withheld"
	recordPlanPage   = "plan_page"
	capabilitiesPath = "/operate/capabilities"
	limitsPath       = "/operate/v1/limits"
	// planPageExample is a plan page a test writes.
	planPageExample = "https://console.example.com/plan"
	// jsonNull is a member written as null.
	jsonNull = "null"
	// otherNotice is another writer's notice on the record.
	otherNotice = "maint"
)

type holdOnRecord struct {
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

func newRecordEngine(t *testing.T, features ...string) *recordEngine {
	e := &recordEngine{t: t, features: features, record: map[string]json.RawMessage{
		recordPeople: json.RawMessage("7"), recordSeats: json.RawMessage("null"),
		recordNotices: json.RawMessage("[]"),
	}, clock: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}
	server := httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(server.Close)
	e.url = server.URL
	return e
}

func (e *recordEngine) serve(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked++
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == capabilitiesPath:
		features, _ := json.Marshal(e.features)
		_, _ = w.Write([]byte(`{"schema":1,"version":"v1.2.0","operate":["v1"],"features":` + string(features) + `}`))
	case r.Method == http.MethodGet && r.URL.Path == limitsPath:
		_, _ = w.Write(e.answer())
		if e.raceOnce != nil {
			race := e.raceOnce
			e.raceOnce = nil
			race(e)
		}
	case r.Method == http.MethodPut && r.URL.Path == limitsPath && e.failPuts:
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"unavailable","message":"not now"}`))
	case r.Method == http.MethodPut && r.URL.Path == limitsPath:
		body, _ := io.ReadAll(r.Body)
		var asked map[string]json.RawMessage
		if err := json.Unmarshal(body, &asked); err != nil {
			e.t.Errorf("the operator wrote %s, not a JSON object", body)
		}
		e.puts = append(e.puts, asked)
		if refused := e.refuse(asked); refused != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid","message":"` + refused + `"}`))
			return
		}
		var version uint64
		_ = json.Unmarshal(asked["version"], &version)
		if version != e.version {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"stale_version","message":"stale","version":1}`))
			return
		}
		for _, member := range []string{recordPeople, recordSeats, recordNotices} {
			e.record[member] = asked[member]
		}
		if raw, ok := asked[recordHold]; ok {
			var hold map[string]json.RawMessage
			_ = json.Unmarshal(raw, &hold)
			switch {
			case hold == nil:
				e.hold = nil
			case e.hold == nil:
				var reason string
				_ = json.Unmarshal(hold["reason"], &reason)
				e.hold = &holdOnRecord{Reason: reason, Since: e.clock}
			default:
				_ = json.Unmarshal(hold["reason"], &e.hold.Reason)
			}
		}
		if raw, ok := asked[recordWithheld]; ok {
			e.withheld = nil
			_ = json.Unmarshal(raw, &e.withheld)
		}
		if raw, ok := asked[recordPlanPage]; ok {
			e.planPage = nil
			_ = json.Unmarshal(raw, &e.planPage)
		}
		e.version++
		_, _ = w.Write(e.answer())
	default:
		e.t.Errorf("the operator asked %s %s, want only the operate routes of the limits record", r.Method, r.URL.Path)
	}
}

// refuse is why the engine refuses asked, empty where it takes it.
func (e *recordEngine) refuse(asked map[string]json.RawMessage) string {
	for member, feature := range map[string]string{recordHold: engine.FeatureHold,
		recordWithheld: engine.FeatureWithheld, recordPlanPage: engine.FeatureWithheld} {
		if _, named := asked[member]; named && !slices.Contains(e.features, feature) {
			e.t.Errorf("the operator wrote %s to an engine without %s", member, feature)
			return "unknown member " + member
		}
	}
	var hold map[string]json.RawMessage
	_ = json.Unmarshal(asked[recordHold], &hold)
	if _, named := hold["since"]; named {
		return "since is the engine's"
	}
	if string(asked[recordPlanPage]) == `""` {
		return "plan_page is an https address, or null for none"
	}
	return ""
}

// answer is the record as the engine answers it: the hold null where none,
// and the withheld features and plan page where it announces them.
func (e *recordEngine) answer() []byte {
	out := map[string]any{"version": e.version, recordHold: e.hold}
	if e.answersNoHold {
		out[recordHold] = nil
	}
	for k, v := range e.record {
		out[k] = v
	}
	if slices.Contains(e.features, engine.FeatureWithheld) {
		out[recordWithheld], out[recordPlanPage] = e.withheldInOrder(), e.planPage
		if e.answersNothingWithheld {
			out[recordWithheld], out[recordPlanPage] = []string{}, nil
		}
	}
	b, _ := json.Marshal(out)
	return b
}

// withheldInOrder is the withheld features in the order the engine answers
// them, never null.
func (e *recordEngine) withheldInOrder() []string {
	out := []string{}
	for _, f := range []engine.WithheldFeature{engine.WithheldApprovals, engine.WithheldTeamBudgets,
		engine.WithheldAuditLog, engine.WithheldAuditExport} {
		if slices.Contains(e.withheld, string(f)) {
			out = append(out, string(f))
		}
	}
	return out
}

// notices are the record's notices.
func (e *recordEngine) notices() []engine.Notice {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []engine.Notice
	_ = json.Unmarshal(e.record[recordNotices], &out)
	return out
}

func (e *recordEngine) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	e.t.Error("the limits record asked for the engine's admin routes")
	return nil, errors.New("the engine does not answer")
}

func (e *recordEngine) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return engine.New(e.url, "operate-credential"), nil
}

// limitsRun is a reconcile of a running Company at generation, whose engine
// served its operate routes this reconcile with its features.
func limitsRun(e *recordEngine, r *CompanyConfigReconciler, generation int64) *configRun {
	run := usageRun(e, r, &crewletaiv1alpha1.UsageTotalsStatus{}, e.features...)
	run.company.Generation = generation
	return run
}

// TestOneWriteCarriesTheHoldAndTheWithheldFeatures: a hold and withheld
// features asked at once are one write with the notice; a later change of
// one part writes it alone, the other left out for the engine to keep.
func TestOneWriteCarriesTheHoldAndTheWithheldFeatures(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	r := &CompanyConfigReconciler{}
	run := limitsRun(e, r, 1)
	run.company.Spec.Hold = crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldLimit}
	run.company.Spec.Withheld = []crewletaiv1alpha1.WithheldFeature{crewletaiv1alpha1.WithheldAuditLog}
	run.company.Spec.PlanPage = planPageExample
	run.keepLimits(context.Background())
	if len(e.puts) != 1 || string(e.puts[0][recordHold]) != `{"reason":"limit"}` ||
		string(e.puts[0][recordWithheld]) != `["audit_log"]` ||
		string(e.puts[0][recordPlanPage]) != `"https://console.example.com/plan"` {
		t.Fatalf("wrote %v, want one write of the hold, the withheld feature and the plan page", e.puts)
	}
	if run.holdApplied == nil || run.holdApplied.Reason != crewletaiv1alpha1.ReasonHeld ||
		run.withheldApplied == nil || run.withheldApplied.Reason != crewletaiv1alpha1.ReasonWithheld {
		t.Fatalf("HoldApplied %+v, WithheldApplied %+v; want Held and Withheld", run.holdApplied, run.withheldApplied)
	}
	if notices := e.notices(); len(notices) != 1 || notices[0].ID != holdNoticeID {
		t.Errorf("the notices are %+v, want the hold's", notices)
	}

	next := limitsRun(e, r, 2)
	next.company.Spec.Hold = run.company.Spec.Hold
	next.company.Spec.Withheld = []crewletaiv1alpha1.WithheldFeature{crewletaiv1alpha1.WithheldAuditExport}
	next.company.Spec.PlanPage = run.company.Spec.PlanPage
	next.keepLimits(context.Background())
	last := e.puts[len(e.puts)-1]
	if _, hold := last[recordHold]; len(e.puts) != 2 || hold || string(last[recordWithheld]) != `["audit_export"]` {
		t.Errorf("a new feature wrote %v, want one write of the features alone, the hold left out", e.puts[1:])
	}
	if e.hold == nil || e.hold.Reason != "limit" || len(e.notices()) != 1 {
		t.Errorf("a new feature left the hold %+v and the notices %+v, want both kept", e.hold, e.notices())
	}
}

// TestALimitsWriteThatLostARaceIsMadeAgainAtTheNewVersion: a write refused
// stale_version is read and made again at the new version, keeping what the
// other writer wrote.
func TestALimitsWriteThatLostARaceIsMadeAgainAtTheNewVersion(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	e.raceOnce = func(e *recordEngine) {
		e.record[recordNotices] = json.RawMessage(`[{"id":"another","kind":"general","severity":"info","title":"Hello"}]`)
		e.version++
	}
	run := limitsRun(e, &CompanyConfigReconciler{}, 1)
	run.company.Spec.Hold = crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldLimit}
	run.company.Spec.Withheld = []crewletaiv1alpha1.WithheldFeature{crewletaiv1alpha1.WithheldApprovals}
	run.keepLimits(context.Background())
	if run.holdApplied.Reason != crewletaiv1alpha1.ReasonHeld || run.holdStatus.Reason != "Limit" ||
		run.withheldApplied.Reason != crewletaiv1alpha1.ReasonWithheld ||
		!slices.Equal(run.withheldStatus, []string{string(crewletaiv1alpha1.WithheldApprovals)}) {
		t.Fatalf("%+v and %+v, status %+v and %v; want Held with Limit and Withheld with Approvals",
			run.holdApplied, run.withheldApplied, run.holdStatus, run.withheldStatus)
	}
	var second uint64
	if len(e.puts) != 2 || json.Unmarshal(e.puts[1]["version"], &second) != nil || second != 1 ||
		string(e.puts[1][recordWithheld]) != `["approvals"]` {
		t.Fatalf("wrote %v, want a refused write and one of both parts at version 1", e.puts)
	}
	if notices := e.notices(); len(notices) != 2 || notices[0].ID != "another" || notices[1].ID != holdNoticeID {
		t.Errorf("the notices are %+v, want the other writer's kept and the hold's", notices)
	}
}

// TestALimitsWriteLostToEveryRaceIsPending: a record another writer changes
// before each of limitsWrites writes leaves both parts Unknown, status as the
// last read answered it, and the Company is brought back within limitsRetry.
func TestALimitsWriteLostToEveryRaceIsPending(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	var race func(e *recordEngine)
	race = func(e *recordEngine) {
		e.version++
		e.raceOnce = race
	}
	e.raceOnce = race
	run := limitsRun(e, &CompanyConfigReconciler{}, 1)
	run.company.Spec.Hold = crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}
	run.company.Spec.PlanPage = planPageExample
	run.keepLimits(context.Background())
	for _, c := range []*metav1.Condition{run.holdApplied, run.withheldApplied} {
		if c == nil || c.Status != metav1.ConditionUnknown || !strings.Contains(c.Message, "before each of 3 writes") {
			t.Errorf("%+v, want Unknown saying every write lost", c)
		}
	}
	if len(e.puts) != limitsWrites || !run.holdRecorded || run.holdStatus.Reason != "" || !run.withheldRecorded ||
		run.planPageStatus != "" {
		t.Errorf("%d writes, status %+v and plan page %q; want %d and nothing held or withheld, as last read",
			len(e.puts), run.holdStatus, run.planPageStatus, limitsWrites)
	}
	if next := run.limitsLookResync(ctrl.Result{}).RequeueAfter; next <= 0 || next > limitsRetry {
		t.Errorf("brought back after %s, want within %s", next, limitsRetry)
	}
}

// TestTheLimitsAreLookedAtOnEachGenerationAndItsInterval: a generation looked
// at waits for the interval, a new one is looked at at once, and a failed look
// comes back within limitsRetry, Unknown meanwhile.
func TestTheLimitsAreLookedAtOnEachGenerationAndItsInterval(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	r := &CompanyConfigReconciler{UsageTotalsInterval: time.Hour}
	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}
	lookAtHold(t, holdRun(e, r, 1, billing))
	asked := e.asked
	again := holdRun(e, r, 1, billing)
	if again.keepLimits(context.Background()); e.asked != asked || again.holdApplied != nil ||
		again.withheldApplied != nil {
		t.Errorf("a look inside the interval asked %d times (%+v), want none", e.asked-asked, again.holdApplied)
	}
	if next := again.limitsLookResync(ctrl.Result{}).RequeueAfter; next <= 59*time.Minute || next > time.Hour {
		t.Errorf("brought back after %s, want the interval", next)
	}
	if lookAtHold(t, holdRun(e, r, 2, billing)); e.asked == asked {
		t.Error("a new generation was not looked at")
	}

	down := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	failing := holdRun(down, &CompanyConfigReconciler{}, 1, billing)
	failing.company.Spec.Withheld = []crewletaiv1alpha1.WithheldFeature{crewletaiv1alpha1.WithheldAuditLog}
	failing.capabilitiesRead = false
	failing.Engines = resolverFailing{}
	failing.keepLimits(context.Background())
	for _, c := range []*metav1.Condition{failing.holdApplied, failing.withheldApplied} {
		if c == nil || c.Status != metav1.ConditionUnknown || (c.Reason != crewletaiv1alpha1.ReasonHoldPending &&
			c.Reason != crewletaiv1alpha1.ReasonWithheldPending) {
			t.Errorf("an engine that does not answer: %+v, want pending", c)
		}
	}
	if failing.holdRecorded || failing.withheldRecorded {
		t.Error("an engine that does not answer cleared the status, want it kept")
	}
	if next := failing.limitsLookResync(ctrl.Result{}).RequeueAfter; next <= 0 || next > limitsRetry {
		t.Errorf("a failed look brings the Company back after %s, want within %s", next, limitsRetry)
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
