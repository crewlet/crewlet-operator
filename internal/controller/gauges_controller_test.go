package controller

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// gaugesBody is an answer of the gauges route, observed at at.
func gaugesBody(at string, running, seats, people int) string {
	return fmt.Sprintf(`{"observed_at":%q,"running_turns":%d,"agent_seats":%d,"people":%d}`, at, running, seats,
		people)
}

// gaugeEngine is an engine that serves the operator its operate routes,
// announcing the gauges, and answers body for them.
func gaugeEngine(t *testing.T, body string) *usageEngine {
	e := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	e.features = `"operate.health","` + engine.FeatureGauges + `"`
	e.gauges.Store(body)
	return e
}

// gaugedCompany is a running Company, on a class that grants the operate
// routes, whose engine serves them to the operator.
func gaugedCompany() (*crewletaiv1alpha1.Company, *crewletaiv1alpha1.EngineClass) {
	class := &crewletaiv1alpha1.EngineClass{Name: "granted"}
	class.Spec.Operate.AllowedSources = []string{operatorPods}
	company := runningCompany(nil)
	company.Spec.EngineClassName = class.Name
	company.Status.Conditions = append(company.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionOperateServed, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonOperateServed})
	return company, class
}

// gaugeCluster runs the gauges reconciler over a cluster holding objects, on
// a clock the test moves, counting its status writes.
type gaugeCluster struct {
	r       *CompanyGaugesReconciler
	cl      client.Client
	now     time.Time
	patches atomic.Int32
}

func newGaugeCluster(t *testing.T, engines EngineResolver, objects ...client.Object) *gaugeCluster {
	t.Helper()
	g := &gaugeCluster{now: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}
	base := fakeClient().WithObjects(objects...).WithStatusSubresource(&crewletaiv1alpha1.Company{}).Build()
	g.cl = interceptor.NewClient(base, interceptor.Funcs{
		SubResourcePatch: func(ctx context.Context, c client.Client, sub string, obj client.Object, patch client.Patch,
			opts ...client.SubResourcePatchOption) error {
			g.patches.Add(1)
			return c.SubResource(sub).Patch(ctx, obj, patch, opts...)
		},
	})
	g.r = &CompanyGaugesReconciler{Client: g.cl, APIReader: g.cl, Engines: engines, now: func() time.Time { return g.now }}
	return g
}

// look reconciles the Company and returns what it requeued after and the
// Company as stored.
func (g *gaugeCluster) look(t *testing.T) (time.Duration, *crewletaiv1alpha1.Company) {
	t.Helper()
	key := client.ObjectKey{Namespace: "ns", Name: fleetCompany}
	result, err := g.r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key})
	if err != nil {
		t.Fatal(err)
	}
	stored := &crewletaiv1alpha1.Company{}
	if err := g.cl.Get(context.Background(), key, stored); err != nil {
		t.Fatal(err)
	}
	return result.RequeueAfter, stored
}

func gaugesCondition(c *crewletaiv1alpha1.Company) *metav1.Condition {
	return meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionGaugesReported)
}

// TestGaugesFollowTheEngine pins what one read makes of status: an engine
// with the feature is recorded, to the microsecond, and the Company comes
// back within the minute; one without it is not asked for its gauges and
// says so; a 503 keeps the last answer and names it; and a Company whose
// engine does not run, rolls out or does not serve the operator its operate
// routes is asked nothing.
func TestGaugesFollowTheEngine(t *testing.T) {
	company, class := gaugedCompany()
	e := gaugeEngine(t, gaugesBody("2026-12-01T08:00:00.123456Z", 2, 9, 4))
	g := newGaugeCluster(t, e, company, class)
	wait, got := g.look(t)
	gauges := got.Status.Gauges
	if c := gaugesCondition(got); c == nil || c.Status != metav1.ConditionTrue ||
		c.Reason != crewletaiv1alpha1.ReasonGaugesReported || gauges.ObservedAt == nil ||
		!gauges.ObservedAt.Time.Equal(time.Date(2026, 12, 1, 8, 0, 0, 123456000, time.UTC)) ||
		*gauges.RunningTurns != 2 || *gauges.AgentSeats != 9 || *gauges.People != 4 {
		t.Fatalf("an engine with the feature: %+v, gauges %+v; want its answer recorded", c, gauges)
	}
	if wait < 48*time.Second || wait > time.Minute {
		t.Errorf("the Company comes back after %s, want by the next read, 48 to 60 seconds away", wait)
	}

	g.now = g.now.Add(time.Minute)
	e.gaugeStatus.Store(http.StatusServiceUnavailable)
	e.gauges.Store(`{"error":"unavailable","message":"The engine could not answer now."}`)
	_, got = g.look(t)
	if c := gaugesCondition(got); c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonGaugesNotReported ||
		!strings.Contains(c.Message, "keeps the answer observed at 2026-12-01T08:00:00Z") ||
		*got.Status.Gauges.RunningTurns != 2 {
		t.Errorf("a 503: %+v, gauges %+v; want Unknown, the last answer kept and named", c, got.Status.Gauges)
	}

	unserved, class := gaugedCompany()
	absent := newUsageEngine(t, http.StatusOK, totalsBody(1, 10))
	_, got = newGaugeCluster(t, absent, unserved, class).look(t)
	if c := gaugesCondition(got); c == nil || c.Status != metav1.ConditionFalse ||
		c.Reason != crewletaiv1alpha1.ReasonGaugesUnserved || absent.gaugeReads.Load() != 0 {
		t.Errorf("an engine without the feature: %+v after %d gauge reads; want GaugesUnserved and none", c,
			absent.gaugeReads.Load())
	}

	for name, gate := range map[string]func(*crewletaiv1alpha1.Company){
		"suspended": func(c *crewletaiv1alpha1.Company) { c.Spec.Suspend = new(true) },
		"rolling out": func(c *crewletaiv1alpha1.Company) {
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{Type: crewletaiv1alpha1.ConditionRuntimeReady,
				Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonPodsNotReady})
		},
		"not served": func(c *crewletaiv1alpha1.Company) {
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{Type: crewletaiv1alpha1.ConditionOperateServed,
				Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonOperateNotReported})
		},
	} {
		t.Run(name, func(t *testing.T) {
			company, class := gaugedCompany()
			gate(company)
			idle := gaugeEngine(t, gaugesBody("2026-12-01T08:00:00Z", 0, 0, 0))
			wait, got := newGaugeCluster(t, idle, company, class).look(t)
			if c := gaugesCondition(got); c == nil || c.Status != metav1.ConditionUnknown || idle.asked.Load() != 0 ||
				wait != 0 {
				t.Errorf("%+v after %d requests, back after %s; want Unknown, asking nothing, brought back by the gate",
					c, idle.asked.Load(), wait)
			}
		})
	}
}

// TestAnIdleCompanyIsNotWrittenEveryMinute: a read whose gauges are the ones
// held, while GaugesReported is True, writes nothing and keeps the observedAt
// they were first answered at; a change of a gauge, a failed read and the
// read after it each write.
// Mutation: record every answer whole.
func TestAnIdleCompanyIsNotWrittenEveryMinute(t *testing.T) {
	company, class := gaugedCompany()
	e := gaugeEngine(t, gaugesBody("2026-12-01T08:00:00Z", 0, 3, 2))
	g := newGaugeCluster(t, e, company, class)
	g.look(t)
	written := g.patches.Load()

	g.now = g.now.Add(time.Minute)
	e.gauges.Store(gaugesBody("2026-12-01T08:01:00Z", 0, 3, 2))
	_, got := g.look(t)
	if g.patches.Load() != written || e.gaugeReads.Load() != 2 ||
		!got.Status.Gauges.ObservedAt.Time.Equal(time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("a read that agrees wrote %d times after %d reads, observedAt %s; want no write, the first instant kept",
			g.patches.Load()-written, e.gaugeReads.Load(), got.Status.Gauges.ObservedAt)
	}

	for _, step := range []struct {
		name, body string
		status     int32
		want       metav1.ConditionStatus
		observed   time.Time
	}{
		{"a turn starts", gaugesBody("2026-12-01T08:02:00Z", 1, 3, 2), 0, metav1.ConditionTrue,
			time.Date(2026, 12, 1, 8, 2, 0, 0, time.UTC)},
		{"a 503", `{"error":"unavailable"}`, http.StatusServiceUnavailable, metav1.ConditionUnknown,
			time.Date(2026, 12, 1, 8, 2, 0, 0, time.UTC)},
		{"the same gauges once more", gaugesBody("2026-12-01T08:04:00Z", 1, 3, 2), http.StatusOK, metav1.ConditionTrue,
			time.Date(2026, 12, 1, 8, 4, 0, 0, time.UTC)},
	} {
		g.now = g.now.Add(time.Minute)
		e.gauges.Store(step.body)
		e.gaugeStatus.Store(step.status)
		before := g.patches.Load()
		_, got := g.look(t)
		if c := gaugesCondition(got); g.patches.Load() != before+1 || c.Status != step.want ||
			!got.Status.Gauges.ObservedAt.Time.Equal(step.observed) {
			t.Errorf("%s: %d writes, %s, observedAt %s; want one write, %s, observedAt %s", step.name,
				g.patches.Load()-before, c.Status, got.Status.Gauges.ObservedAt, step.want, step.observed)
		}
	}
}

// TestGaugesAreReadOnTheirIntervalAlone: a look inside the interval asks
// nothing and comes back by the next read.
func TestGaugesAreReadOnTheirIntervalAlone(t *testing.T) {
	company, class := gaugedCompany()
	e := gaugeEngine(t, gaugesBody("2026-12-01T08:00:00Z", 1, 1, 1))
	g := newGaugeCluster(t, e, company, class)
	g.look(t)
	g.now = g.now.Add(10 * time.Second)
	wait, _ := g.look(t)
	if e.gaugeReads.Load() != 1 || wait <= 38*time.Second || wait > 50*time.Second {
		t.Errorf("two looks ten seconds apart read %d times and come back after %s; want one read, back 38 to 50 "+
			"seconds on", e.gaugeReads.Load(), wait)
	}
}

// TestAClassWithoutTheGrantDropsGaugesReported: a class that grants no
// operate route drops the condition, keeps the last gauges and asks nothing.
func TestAClassWithoutTheGrantDropsGaugesReported(t *testing.T) {
	company, class := gaugedCompany()
	class.Spec.Operate.AllowedSources = nil
	observed := metav1.NewMicroTime(time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC))
	company.Status.Gauges = crewletaiv1alpha1.GaugesStatus{ObservedAt: &observed, RunningTurns: new(int64(1)),
		AgentSeats: new(int64(2)), People: new(int64(3))}
	company.Status.Conditions = append(company.Status.Conditions, gaugesReported)
	e := gaugeEngine(t, gaugesBody("2026-12-01T08:00:00Z", 0, 0, 0))
	wait, got := newGaugeCluster(t, e, company, class).look(t)
	if gaugesCondition(got) != nil || got.Status.Gauges.People == nil || *got.Status.Gauges.People != 3 ||
		e.asked.Load() != 0 || wait != 0 {
		t.Errorf("a class without the grant left %+v and %+v after %d requests, back after %s; want the condition "+
			"gone, the gauges kept, nothing asked", gaugesCondition(got), got.Status.Gauges, e.asked.Load(), wait)
	}
}

// TestTheGaugeGatesBringACompanyBack: a change of a gate's status brings the
// Company back to the gauges reconciler; its own writes do not.
func TestTheGaugeGatesBringACompanyBack(t *testing.T) {
	company, _ := gaugedCompany()
	passes := gaugeGatesChanged()
	for name, c := range map[string]struct {
		change func(*crewletaiv1alpha1.Company)
		want   bool
	}{
		"RuntimeReady turns False": {func(c *crewletaiv1alpha1.Company) {
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{Type: crewletaiv1alpha1.ConditionRuntimeReady,
				Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonPodsNotReady})
		}, true},
		"OperateServed goes": {func(c *crewletaiv1alpha1.Company) {
			meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionOperateServed)
		}, true},
		"its own write": {func(c *crewletaiv1alpha1.Company) {
			meta.SetStatusCondition(&c.Status.Conditions, gaugesReported)
			c.Status.Gauges.People = new(int64(5))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			updated := company.DeepCopy()
			c.change(updated)
			if got := passes.Update(event.UpdateEvent{ObjectOld: company, ObjectNew: updated}); got != c.want {
				t.Errorf("the update passes: %v, want %v", got, c.want)
			}
		})
	}
}

// TestAStalledEngineHoldsAGaugesReadForItsDeadlineAlone: an engine that never
// answers the gauges holds the read for the read's deadline, not the client's
// own timeout, and the read keeps the last gauges and says why.
// Mutation: read without the deadline.
func TestAStalledEngineHoldsAGaugesReadForItsDeadlineAlone(t *testing.T) {
	company, class := gaugedCompany()
	e := gaugeEngine(t, "")
	e.gaugeStall = true
	g := newGaugeCluster(t, e, company, class)
	g.r.readTimeout = 200 * time.Millisecond
	start := time.Now()
	_, got := g.look(t)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("a stalled engine held the read %s, want about its 200ms deadline", took)
	}
	if c := gaugesCondition(got); c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonGaugesNotReported {
		t.Errorf("a stalled engine: %+v, want Unknown GaugesNotReported", c)
	}
	if gaugesReadTimeout >= gaugesInterval/2 {
		t.Errorf("a read may take %s of its %s interval, want well inside it", gaugesReadTimeout, gaugesInterval)
	}
}

// TestARefusedClassLeavesNoGaugesReportedTrue: once the Company's class
// cannot be resolved, a GaugesReported held turns Unknown naming why and the
// gauges kept, asking the engine nothing; a Company that never had one gets
// none.
func TestARefusedClassLeavesNoGaugesReportedTrue(t *testing.T) {
	company, _ := gaugedCompany()
	observed := metav1.NewMicroTime(time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC))
	company.Status.Gauges = crewletaiv1alpha1.GaugesStatus{ObservedAt: &observed, RunningTurns: new(int64(1)),
		AgentSeats: new(int64(2)), People: new(int64(3))}
	held := company.DeepCopy()
	held.Status.Conditions = append(held.Status.Conditions, gaugesReported)
	e := gaugeEngine(t, gaugesBody("2026-12-01T08:00:00Z", 0, 0, 0))
	_, got := newGaugeCluster(t, e, held).look(t)
	c := gaugesCondition(got)
	if c == nil || c.Status != metav1.ConditionUnknown || c.Reason != crewletaiv1alpha1.ReasonGaugesNotReported ||
		!strings.Contains(c.Message, "EngineClass granted does not exist") ||
		!strings.Contains(c.Message, "keeps the answer observed at 2026-12-01T07:00:00Z") || e.asked.Load() != 0 {
		t.Errorf("a refused class left %+v after %d requests; want Unknown naming the class and the gauges kept, "+
			"nothing asked", c, e.asked.Load())
	}
	if _, got := newGaugeCluster(t, e, company).look(t); gaugesCondition(got) != nil {
		t.Errorf("a Company that never reported gauges got %+v, want none", gaugesCondition(got))
	}
}
