package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// usageEngine answers the operate routes of a Company's engine: its
// capabilities, announcing features, and its usage totals, with body and
// status, counting the requests.
type usageEngine struct {
	t        *testing.T
	url      string
	status   int
	body     atomic.Value
	features string
	reads    atomic.Int32
	asked    atomic.Int32
	// resolved counts the reconcile's asks for the operate client.
	resolved atomic.Int32
	// down answers every operate request 503.
	down bool
	// noAdmin answers a request for the admin routes with an error, as an
	// engine the operator cannot reach, rather than failing the test.
	noAdmin bool
}

func newUsageEngine(t *testing.T, status int, body string) *usageEngine {
	u := &usageEngine{t: t, status: status, features: `"operate.health","` + engine.FeatureUsageTotals + `"`}
	u.body.Store(body)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case u.down:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"unavailable"}`))
		case r.URL.Path == "/operate/capabilities":
			_, _ = w.Write([]byte(`{"schema":1,"version":"v1.2.0","operate":["v1"],"features":[` + u.features + `]}`))
		case r.URL.Path == "/operate/v1/usage/totals":
			u.reads.Add(1)
			w.WriteHeader(u.status)
			_, _ = w.Write([]byte(u.body.Load().(string)))
		default:
			t.Errorf("the operator asked %s %s, want only the operate reads", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	u.url = server.URL
	return u
}

func (u *usageEngine) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	if !u.noAdmin {
		u.t.Error("the usage read asked for the engine's admin routes")
	}
	return nil, errors.New("the engine does not answer")
}

func (u *usageEngine) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	u.resolved.Add(1)
	return engine.New(u.url, "operate-credential"), nil
}

// The meters the cases count, and the source every answer names.
const (
	meterRuns   = "agent_runs"
	meterInput  = "llm_input_tokens"
	usageSource = "estate-1"
)

// totalsBody is an answer of the usage totals route, in epoch e1.
func totalsBody(runs, tokens int) string {
	return `{"source":"` + usageSource + `","epoch":"e1","observed_at":"2026-12-01T08:30:00.123456Z","meters":[` +
		`{"name":"` + meterRuns + `","total":` + strconv.Itoa(runs) + `},{"name":"` + meterInput + `","total":` +
		strconv.Itoa(tokens) + `}]}`
}

// runningCompany is a Company whose engine runs and whose data pods all run
// the current crewlet.yaml, with held as its status.usageTotals.
func runningCompany(held crewletaiv1alpha1.UsageTotalsStatus) *crewletaiv1alpha1.Company {
	company := &crewletaiv1alpha1.Company{Namespace: "ns", Name: fleetCompany}
	company.Status.Conditions = []metav1.Condition{
		{Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid},
		{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: metav1.ConditionTrue, Reason: "Ready"},
	}
	company.Status.UsageTotals = held
	return company
}

// usageRun is a reconcile of a running Company whose engine served its
// operate routes this reconcile (readOperate) with the features named, and
// whose status holds held.
func usageRun(engines EngineResolver, polls *CompanyConfigReconciler, held crewletaiv1alpha1.UsageTotalsStatus,
	features ...string) *configRun {
	if polls == nil {
		polls = &CompanyConfigReconciler{}
	}
	polls.Engines = engines
	return &configRun{
		CompanyConfigReconciler: polls,
		company:                 runningCompany(held),
		class:                   &crewletaiv1alpha1.EngineClass{Name: fleetCompany},
		operateServed:           &metav1.Condition{Type: crewletaiv1alpha1.ConditionOperateServed, Status: metav1.ConditionTrue},
		capabilities:            engine.OperateCapabilities{Versions: []string{"v1"}, Features: features},
		capabilitiesRead:        true,
	}
}

// recorded is what an answer read by run makes of status, as its patch writes it.
func recorded(t *testing.T, run *configRun) (*crewletaiv1alpha1.UsageTotalsStatus, *metav1.Condition) {
	t.Helper()
	if run.usageAnswer == nil {
		t.Fatalf("no answer was read (%+v)", run.usageReported)
	}
	return recordUsageTotals(&run.company.Status.UsageTotals, run.usageAnswer)
}

// TestUsageTotalsFollowTheEngine pins what one read makes of status: an
// engine without the feature is not asked and says so, one with it is
// recorded whole, to the microsecond, and one whose answer cannot be read
// keeps the last answer and says why, without failing the reconcile.
func TestUsageTotalsFollowTheEngine(t *testing.T) {
	served := []string{"operate.health", engine.FeatureUsageTotals}

	absent := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	run := usageRun(absent, nil, crewletaiv1alpha1.UsageTotalsStatus{}, "operate.health")
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonUsageTotalsUnserved ||
		run.usageAnswer != nil || absent.reads.Load() != 0 {
		t.Errorf("an engine without the feature: %+v, answer %+v, %d reads; want UsageTotalsUnserved and no read",
			c, run.usageAnswer, absent.reads.Load())
	}

	present := newUsageEngine(t, http.StatusOK, totalsBody(3, 120))
	run = usageRun(present, nil, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	run.readUsageTotals(context.Background())
	got, c := recorded(t, run)
	if c.Status != metav1.ConditionTrue || got == nil || got.Source != usageSource || got.Epoch != "e1" ||
		len(got.Meters) != 2 || *got.Meters[0].Total != 3 || *got.Meters[1].Total != 120 ||
		!got.ObservedAt.Time.Equal(time.Date(2026, 12, 1, 8, 30, 0, 123456000, time.UTC)) {
		t.Fatalf("an engine with the feature: %+v, totals %+v; want its answer recorded whole", c, got)
	}

	failing := newUsageEngine(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`)
	run = usageRun(failing, nil, *got, served...)
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonUsageTotalsNotReported || run.usageAnswer != nil ||
		!strings.Contains(c.Message, "keeps the answer observed at 2026-12-01T08:30:00Z") {
		t.Errorf("a failing read: %+v, answer %+v; want Unknown, the last answer kept and named", c, run.usageAnswer)
	}

	waiting := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	run = usageRun(waiting, nil, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	run.operateServed = &metav1.Condition{Type: crewletaiv1alpha1.ConditionOperateServed, Status: metav1.ConditionUnknown}
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionUnknown || waiting.asked.Load() != 0 {
		t.Errorf("before OperateServed: %+v after %d requests, want Unknown and none", c, waiting.asked.Load())
	}

	ungranted := usageRun(waiting, nil, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	ungranted.operateUngranted = true
	ungranted.readUsageTotals(context.Background())
	if ungranted.usageReported != nil || waiting.asked.Load() != 0 {
		t.Errorf("a class without the grant: %+v after %d requests, want nothing", ungranted.usageReported,
			waiting.asked.Load())
	}
}

// TestUsageTotalsAreReadWhateverBecameOfTheDocument: a reconcile whose document
// never reached the engine (unreachable, refused, a Secret missing) still
// reads a due total through the operate routes, asking their capabilities
// itself, with the operate credential read once for both requests; where
// those fail, or the engine does not run, the last answer stays and
// UsageTotalsReported says it is not current, never True.
func TestUsageTotalsAreReadWhateverBecameOfTheDocument(t *testing.T) {
	held := crewletaiv1alpha1.UsageTotalsStatus{Source: usageSource, Epoch: "e1",
		ObservedAt: &metav1.MicroTime{Time: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
		Meters:     []crewletaiv1alpha1.UsageMeter{{Name: meterRuns, Total: new(int64(1))}}}
	apart := func(engines EngineResolver) *configRun {
		run := usageRun(engines, nil, held)
		run.operateServed, run.capabilitiesRead, run.capabilities = nil, false, engine.OperateCapabilities{}
		return run
	}

	up := newUsageEngine(t, http.StatusOK, totalsBody(2, 20))
	run := apart(up)
	run.readUsageTotals(context.Background())
	if got, c := recorded(t, run); c.Status != metav1.ConditionTrue || *got.Meters[0].Total != 2 {
		t.Errorf("an engine whose document did not apply: %+v, %+v; want its totals read", c, got)
	}
	if n := up.resolved.Load(); n != 1 {
		t.Errorf("the reconcile read the operate credential %d times for its capabilities and totals, want once", n)
	}

	down := newUsageEngine(t, http.StatusOK, totalsBody(2, 20))
	down.down = true
	run = apart(down)
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionUnknown || run.usageAnswer != nil ||
		!strings.Contains(c.Message, "keeps the answer observed at 2026-12-01T08:00:00Z") {
		t.Errorf("an engine that does not answer: %+v; want Unknown and the last answer kept", c)
	}
	again := apart(down)
	again.CompanyConfigReconciler = run.CompanyConfigReconciler
	asked := down.asked.Load()
	if again.readUsageTotals(context.Background()); down.asked.Load() != asked {
		t.Errorf("a failed read was asked again inside its interval")
	}

	for name, mutate := range map[string]func(*crewletaiv1alpha1.Company){
		"suspended":   func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) },
		"rolling out": func(c *crewletaiv1alpha1.Company) { c.Status.Conditions[1].Status = metav1.ConditionFalse },
	} {
		t.Run(name, func(t *testing.T) {
			idle := newUsageEngine(t, http.StatusOK, totalsBody(2, 20))
			run := apart(idle)
			mutate(run.company)
			run.readUsageTotals(context.Background())
			if c := run.usageReported; c == nil || c.Status != metav1.ConditionUnknown || idle.asked.Load() != 0 {
				t.Errorf("%+v after %d requests; want Unknown, asking nothing", c, idle.asked.Load())
			}
		})
	}
}

// TestUsageTotalsAreReadOnTheirIntervalAlone: a reconcile inside the interval
// asks nothing, and the reconcile is brought back by the next read.
func TestUsageTotalsAreReadOnTheirIntervalAlone(t *testing.T) {
	served := []string{engine.FeatureUsageTotals}
	e := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	polls := &CompanyConfigReconciler{UsageTotalsInterval: time.Hour}
	usageRun(e, polls, crewletaiv1alpha1.UsageTotalsStatus{}, served...).readUsageTotals(context.Background())
	again := usageRun(e, polls, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	again.readUsageTotals(context.Background())
	if e.reads.Load() != 1 || again.usageReported != nil || again.usageAnswer != nil {
		t.Fatalf("two reconciles inside the interval read %d times (%+v), want once", e.reads.Load(), again.usageReported)
	}
	result := again.usageResync(ctrl.Result{RequeueAfter: 2 * time.Hour})
	if result.RequeueAfter <= 47*time.Minute || result.RequeueAfter > time.Hour {
		t.Errorf("the reconcile comes back after %s, want by the next read, 48 to 60 minutes away", result.RequeueAfter)
	}
}

// TestAUsageReadIsJittered: each next read falls within the interval's last
// usageTotalsJitter, never after it, and not always at one instant.
func TestAUsageReadIsJittered(t *testing.T) {
	var s usageSchedule
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	key := types.NamespacedName{Namespace: "ns", Name: "a"}
	seen := map[time.Duration]bool{}
	for range 50 {
		s.after(key, now, 10*time.Minute)
		wait := s.pending(key, now)
		if wait < 8*time.Minute || wait > 10*time.Minute {
			t.Fatalf("the next read is %s away, want 8 to 10 minutes", wait)
		}
		seen[wait] = true
	}
	if len(seen) < 2 {
		t.Errorf("50 schedules all fell at one instant, want them spread")
	}
	if s.forget(key); s.pending(key, now) != 0 {
		t.Errorf("a forgotten Company's read is %s away, want due at once", s.pending(key, now))
	}
}

// TestNoTotalEverFallsWithinASeries pins recordUsageTotals: an answer is
// recorded whole unless it is the series status holds with a total below the
// one held, or a meter held missing; a new epoch or source is a new series,
// recorded even where its totals are lower.
func TestNoTotalEverFallsWithinASeries(t *testing.T) {
	held := crewletaiv1alpha1.UsageTotalsStatus{Source: usageSource, Epoch: "e1",
		ObservedAt: &metav1.MicroTime{Time: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
		Meters: []crewletaiv1alpha1.UsageMeter{{Name: meterRuns, Total: new(int64(5))},
			{Name: meterInput, Total: new(int64(100))}}}
	answer := func(source, epoch string, meters ...engine.UsageMeter) engine.UsageTotals {
		return engine.UsageTotals{Source: source, Epoch: epoch, ObservedAt: time.Date(2026, 12, 1, 8, 5, 0, 0, time.UTC),
			Meters: meters}
	}
	for _, c := range []struct {
		name     string
		got      engine.UsageTotals
		recorded bool
		reason   string
	}{
		{"grown", answer(usageSource, "e1", engine.UsageMeter{Name: meterRuns, Total: 6},
			engine.UsageMeter{Name: meterInput, Total: 100}), true, crewletaiv1alpha1.ReasonUsageTotalsReported},
		{"a meter added", answer(usageSource, "e1", engine.UsageMeter{Name: meterRuns, Total: 5},
			engine.UsageMeter{Name: meterInput, Total: 100}, engine.UsageMeter{Name: "tool_calls", Total: 1}),
			true, crewletaiv1alpha1.ReasonUsageTotalsReported},
		{"a total fell", answer(usageSource, "e1", engine.UsageMeter{Name: meterRuns, Total: 4},
			engine.UsageMeter{Name: meterInput, Total: 200}), false, crewletaiv1alpha1.ReasonUsageTotalsWentBack},
		{"a meter gone", answer(usageSource, "e1", engine.UsageMeter{Name: meterRuns, Total: 9}), false,
			crewletaiv1alpha1.ReasonUsageTotalsWentBack},
		{"a new epoch, lower", answer(usageSource, "e2", engine.UsageMeter{Name: meterRuns, Total: 1}), true,
			crewletaiv1alpha1.ReasonUsageTotalsReported},
		{"another estate", answer("estate-2", "e1", engine.UsageMeter{Name: meterRuns, Total: 0}), true,
			crewletaiv1alpha1.ReasonUsageTotalsReported},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, condition := recordUsageTotals(&held, &c.got)
			if (out != nil) != c.recorded || condition.Reason != c.reason {
				t.Fatalf("recordUsageTotals() = %+v, %s; want recorded %v, %s", out, condition.Reason, c.recorded, c.reason)
			}
			if out == nil {
				return
			}
			if out.Epoch != c.got.Epoch || out.Source != c.got.Source || len(out.Meters) != len(c.got.Meters) {
				t.Fatalf("recorded %+v, want the answer whole", out)
			}
			for i, m := range c.got.Meters {
				if out.Meters[i].Name != m.Name || *out.Meters[i].Total != m.Total {
					t.Errorf("meter %d is %s=%d, want %s=%d", i, out.Meters[i].Name, *out.Meters[i].Total, m.Name, m.Total)
				}
			}
		})
	}
}

// TestAConflictedStatusWriteWeighsTheAnswerAgain: when the status write meets
// a conflict, the answer is weighed again against the Company as it is read
// afresh, so a total written since the reconcile read it is never lowered.
// Mutation: carry the decision made against the first read into the retry.
func TestAConflictedStatusWriteWeighsTheAnswerAgain(t *testing.T) {
	held := func(runs int64) crewletaiv1alpha1.UsageTotalsStatus {
		return crewletaiv1alpha1.UsageTotalsStatus{Source: usageSource, Epoch: "e1",
			ObservedAt: &metav1.MicroTime{Time: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
			Meters:     []crewletaiv1alpha1.UsageMeter{{Name: meterRuns, Total: new(runs)}}}
	}
	read := runningCompany(held(5))
	base := fakeClient().WithObjects(read.DeepCopy()).WithStatusSubresource(&crewletaiv1alpha1.Company{}).Build()
	if err := base.Get(context.Background(), client.ObjectKeyFromObject(read), read); err != nil {
		t.Fatal(err)
	}
	raced := false
	cl := interceptor.NewClient(base, interceptor.Funcs{
		SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch,
			opts ...client.SubResourcePatchOption) error {
			if !raced {
				raced = true
				fresh := &crewletaiv1alpha1.Company{}
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), fresh); err != nil {
					return err
				}
				fresh.Status.UsageTotals = held(9)
				if err := c.Status().Update(ctx, fresh); err != nil {
					return err
				}
				return apierrors.NewConflict(schema.GroupResource{Group: "crewlet.ai", Resource: "companies"},
					obj.GetName(), errors.New("the object has been modified"))
			}
			return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
		},
	})
	run := &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{Client: cl, APIReader: cl},
		company:                 read,
		class:                   &crewletaiv1alpha1.EngineClass{Name: fleetCompany},
		usageAnswer: &engine.UsageTotals{Source: usageSource, Epoch: "e1",
			ObservedAt: time.Date(2026, 12, 1, 8, 5, 0, 0, time.UTC), Meters: []engine.UsageMeter{{Name: meterRuns, Total: 7}}},
	}
	if err := run.patchCompanyStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	stored := &crewletaiv1alpha1.Company{}
	if err := base.Get(context.Background(), client.ObjectKeyFromObject(read), stored); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(stored.Status.Conditions, crewletaiv1alpha1.ConditionUsageTotalsReported)
	if !raced || *stored.Status.UsageTotals.Meters[0].Total != 9 || c == nil ||
		c.Reason != crewletaiv1alpha1.ReasonUsageTotalsWentBack {
		t.Errorf("after a conflict the status holds %d runs with %+v; want the 9 written since, kept, and "+
			"UsageTotalsWentBack", *stored.Status.UsageTotals.Meters[0].Total, c)
	}
}

// TestAReconcileThatNeverReachesTheEngineStillReadsItsTotals runs the
// reconcile of a Company whose engine's admin routes do not answer: the
// document goes nowhere, and the due totals are still read through the
// operate routes and written, rather than left standing as the latest.
// Mutation: read the totals only where the document reached the engine.
func TestAReconcileThatNeverReachesTheEngineStillReadsItsTotals(t *testing.T) {
	class := &crewletaiv1alpha1.EngineClass{Name: fleetCompany}
	class.Spec.Operate.AllowedSources = []string{operatorPods}
	company := runningCompany(crewletaiv1alpha1.UsageTotalsStatus{})
	company.Spec.EngineClassName = class.Name
	cl := fakeClient().WithObjects(class, company).WithStatusSubresource(&crewletaiv1alpha1.Company{}).Build()
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(company), company); err != nil {
		t.Fatal(err)
	}
	e := newUsageEngine(t, http.StatusOK, totalsBody(4, 40))
	e.noAdmin = true
	run := &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{Client: cl, APIReader: cl, Engines: e, Recorder: &eventLog{}},
		company:                 company,
	}
	if _, err := run.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := run.writeStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	stored := &crewletaiv1alpha1.Company{}
	if err := cl.Get(context.Background(), client.ObjectKeyFromObject(company), stored); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(stored.Status.Conditions, crewletaiv1alpha1.ConditionUsageTotalsReported)
	if c == nil || c.Status != metav1.ConditionTrue || len(stored.Status.UsageTotals.Meters) != 2 ||
		*stored.Status.UsageTotals.Meters[0].Total != 4 {
		t.Errorf("a reconcile whose document never reached the engine left %+v and %+v; want the totals read",
			stored.Status.UsageTotals, c)
	}
}
