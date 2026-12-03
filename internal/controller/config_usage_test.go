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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// usageEngine answers GET /operate/v1/usage/totals with body and status,
// counting the reads, as the engine a Company's operate routes reach.
type usageEngine struct {
	t      *testing.T
	url    string
	status int
	body   atomic.Value
	reads  atomic.Int32
}

func newUsageEngine(t *testing.T, status int, body string) *usageEngine {
	u := &usageEngine{t: t, status: status}
	u.body.Store(body)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/operate/v1/usage/totals" {
			t.Errorf("the operator asked %s %s, want only the usage totals", r.Method, r.URL.Path)
		}
		u.reads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(u.status)
		_, _ = w.Write([]byte(u.body.Load().(string)))
	}))
	t.Cleanup(server.Close)
	u.url = server.URL
	return u
}

func (u *usageEngine) Engine(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	u.t.Error("the usage read asked for the engine's admin routes")
	return nil, errors.New("not asked for")
}

func (u *usageEngine) Operate(context.Context, *crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) (*engine.Client, error) {
	return engine.New(u.url, "operate-credential"), nil
}

// The meters the cases count.
const (
	meterRuns  = "agent_runs"
	meterInput = "llm_input_tokens"
)

// totalsBody is an answer of the usage totals route, in epoch e1.
func totalsBody(runs, tokens int) string {
	return `{"source":"estate-1","epoch":"e1","observed_at":"2026-12-01T08:30:00Z","meters":[` +
		`{"name":"` + meterRuns + `","total":` + strconv.Itoa(runs) + `},{"name":"` + meterInput + `","total":` +
		strconv.Itoa(tokens) + `}]}`
}

// usageRun is a reconcile of a Company whose engine serves its operate routes
// with the features named, and whose status holds held.
func usageRun(engines EngineResolver, polls *CompanyConfigReconciler, held crewletaiv1alpha1.UsageTotalsStatus,
	features ...string) *configRun {
	if polls == nil {
		polls = &CompanyConfigReconciler{}
	}
	polls.Engines = engines
	company := &crewletaiv1alpha1.Company{Namespace: "ns", Name: fleetCompany}
	company.Status.UsageTotals = held
	return &configRun{
		CompanyConfigReconciler: polls,
		company:                 company,
		class:                   &crewletaiv1alpha1.EngineClass{Name: fleetCompany},
		operateServed:           &metav1.Condition{Type: crewletaiv1alpha1.ConditionOperateServed, Status: metav1.ConditionTrue},
		capabilities:            engine.OperateCapabilities{Versions: []string{"v1"}, Features: features},
	}
}

// TestUsageTotalsFollowTheEngine pins what one read makes of status: an
// engine without the feature is not asked and says so, one with it is
// recorded whole, and one whose answer cannot be read keeps the last answer
// and says why, without failing the reconcile.
func TestUsageTotalsFollowTheEngine(t *testing.T) {
	served := []string{"operate.health", engine.FeatureUsageTotals}

	absent := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	run := usageRun(absent, nil, crewletaiv1alpha1.UsageTotalsStatus{}, "operate.health")
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonUsageTotalsUnserved ||
		run.usageTotals != nil || absent.reads.Load() != 0 {
		t.Errorf("an engine without the feature: %+v, totals %+v, %d reads; want UsageTotalsUnserved and no read",
			c, run.usageTotals, absent.reads.Load())
	}

	present := newUsageEngine(t, http.StatusOK, totalsBody(3, 120))
	run = usageRun(present, nil, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	run.readUsageTotals(context.Background())
	got := run.usageTotals
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionTrue || got == nil || got.Source != "estate-1" ||
		got.Epoch != "e1" || len(got.Meters) != 2 || *got.Meters[0].Total != 3 || *got.Meters[1].Total != 120 ||
		!got.ObservedAt.Equal(&metav1.Time{Time: time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)}) {
		t.Fatalf("an engine with the feature: %+v, totals %+v; want its answer recorded whole", c, got)
	}

	failing := newUsageEngine(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`)
	run = usageRun(failing, nil, *got, served...)
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonUsageTotalsNotReported || run.usageTotals != nil ||
		!strings.Contains(c.Message, "keeps the answer observed at 2026-12-01T08:30:00Z") {
		t.Errorf("a failing read: %+v, totals %+v; want Unknown, the last answer kept and named", c, run.usageTotals)
	}

	waiting := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	run = usageRun(waiting, nil, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	run.operateServed = &metav1.Condition{Type: crewletaiv1alpha1.ConditionOperateServed, Status: metav1.ConditionUnknown}
	run.readUsageTotals(context.Background())
	if c := run.usageReported; c == nil || c.Status != metav1.ConditionUnknown || waiting.reads.Load() != 0 {
		t.Errorf("before OperateServed: %+v after %d reads, want Unknown and no read", c, waiting.reads.Load())
	}

	ungranted := usageRun(waiting, nil, crewletaiv1alpha1.UsageTotalsStatus{}, served...)
	ungranted.operateUngranted = true
	ungranted.readUsageTotals(context.Background())
	if ungranted.usageReported != nil || waiting.reads.Load() != 0 {
		t.Errorf("a class without the grant: %+v after %d reads, want nothing", ungranted.usageReported, waiting.reads.Load())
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
	if e.reads.Load() != 1 || again.usageReported != nil || again.usageTotals != nil {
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
	held := crewletaiv1alpha1.UsageTotalsStatus{Source: "estate-1", Epoch: "e1",
		ObservedAt: &metav1.Time{Time: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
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
		{"grown", answer("estate-1", "e1", engine.UsageMeter{Name: meterRuns, Total: 6},
			engine.UsageMeter{Name: meterInput, Total: 100}), true, crewletaiv1alpha1.ReasonUsageTotalsReported},
		{"a meter added", answer("estate-1", "e1", engine.UsageMeter{Name: meterRuns, Total: 5},
			engine.UsageMeter{Name: meterInput, Total: 100}, engine.UsageMeter{Name: "tool_calls", Total: 1}),
			true, crewletaiv1alpha1.ReasonUsageTotalsReported},
		{"a total fell", answer("estate-1", "e1", engine.UsageMeter{Name: meterRuns, Total: 4},
			engine.UsageMeter{Name: meterInput, Total: 200}), false, crewletaiv1alpha1.ReasonUsageTotalsWentBack},
		{"a meter gone", answer("estate-1", "e1", engine.UsageMeter{Name: meterRuns, Total: 9}), false,
			crewletaiv1alpha1.ReasonUsageTotalsWentBack},
		{"a new epoch, lower", answer("estate-1", "e2", engine.UsageMeter{Name: meterRuns, Total: 1}), true,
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
