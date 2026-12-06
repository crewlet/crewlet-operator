package controller

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/yaml"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// The namespaces of the box pods tests.
const (
	boxPodsTestBoxes  = "co-orbit-box"
	boxPodsTestEngine = "co-orbit"
)

// boxPodsClass is a class with box pods whose boxes quota allows 8 pods and
// 4 CPUs, whose boxes default to 500m and 1Gi under a ceiling of 2 CPUs and
// 4Gi, and whose box pods run for an hour at most.
func boxPodsClass() *crewletaiv1alpha1.EngineClass {
	return &crewletaiv1alpha1.EngineClass{Spec: crewletaiv1alpha1.EngineClassSpec{
		BoxPods: crewletaiv1alpha1.BoxPodsSettings{
			Image: "registry.example.com/box@sha256:" + strings.Repeat("a", 64), MaxRunSeconds: 3600,
		},
		Namespaces: crewletaiv1alpha1.CompanyNamespaces{
			Mode: crewletaiv1alpha1.CompanyNamespacesPerCompany,
			PerCompany: crewletaiv1alpha1.PerCompanyNamespaces{Boxes: crewletaiv1alpha1.BoxNamespaceGuards{
				Quota: corev1.ResourceList{
					corev1.ResourcePods:        resource.MustParse("8"),
					corev1.ResourceRequestsCPU: resource.MustParse("4"),
				},
				Containers: crewletaiv1alpha1.ContainerLimits{
					DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"),
						corev1.ResourceMemory: resource.MustParse("1Gi")},
					Max: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"),
						corev1.ResourceMemory: resource.MustParse("4Gi")},
				},
			}},
		},
	}}
}

// boxPodsTestNow is the clock of the box pods tests, when the engine's
// totals of budgetedCompany were read.
var boxPodsTestNow = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// budgetedCompany is a Company whose box budget has limit, priced at two per
// box second, one per 1000 millicore-seconds and one per 1024 MiB-seconds
// above the default, and whose engine's totals, read at boxPodsTestNow in
// series s1/e1, hold 7 agent runs and boxSeconds box seconds.
func budgetedCompany(limit, boxSeconds int64) *crewletaiv1alpha1.Company {
	c := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
	c.Spec.BoxBudget = crewletaiv1alpha1.BoxBudget{Limit: new(limit), Rates: []crewletaiv1alpha1.BoxBudgetRate{
		{Meter: meterBoxSeconds, Amount: new(int64(2)), Per: 1},
		{Meter: meterBoxCPUAboveDefault, Amount: new(int64(1)), Per: 1000},
		{Meter: meterBoxMemoryAboveDefault, Amount: new(int64(1)), Per: 1024},
	}}
	c.Status.UsageTotals = crewletaiv1alpha1.UsageTotalsStatus{
		Source: "s1", Epoch: "e1", ObservedAt: &metav1.MicroTime{Time: boxPodsTestNow},
		Meters: []crewletaiv1alpha1.UsageMeter{
			{Name: meterRuns, Total: new(int64(7))},
			{Name: meterBoxCPUAboveDefault, Total: new(int64(0))},
			{Name: meterBoxMemoryAboveDefault, Total: new(int64(0))},
			{Name: meterBoxSeconds, Total: new(boxSeconds)},
		},
	}
	return c
}

// runningBoxPod is a box pod started ran ago at 1 CPU and 2Gi, with an hour's
// hard time limit.
func runningBoxPod(ran time.Duration) corev1.Pod {
	pod := boxPod("box-running", boxPodsTestNow.Add(-ran), corev1.PodRunning)
	pod.Status.StartTime = &metav1.Time{Time: boxPodsTestNow.Add(-ran)}
	pod.Spec.ActiveDeadlineSeconds = new(int64(3600))
	pod.Spec.Containers = []corev1.Container{{Name: boxComponent, Resources: corev1.ResourceRequirements{
		Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("2Gi")},
	}}}
	return *pod
}

// TestABoxIsGivenItsDiskWhereTheClassNamesNone: under box pods, a boxes
// LimitRange that names ephemeral-storage nowhere gives every box a request
// of 2Gi and a max of 10Gi beside the class's CPU and memory; one that names
// it anywhere, and every class without box pods, is the class's own. The
// class is never changed.
//
// Mutation: fill the disk without box pods, over a class's own value, or
// into the class's ResourceList in place, and this fails.
func TestABoxIsGivenItsDiskWhereTheClassNamesNone(t *testing.T) {
	t.Parallel()
	storage := corev1.ResourceEphemeralStorage
	sized := func(mutate func(*crewletaiv1alpha1.ContainerLimits)) *crewletaiv1alpha1.EngineClass {
		class := boxPodsClass()
		class.Spec.Namespaces.PerCompany.Boxes.Containers = crewletaiv1alpha1.ContainerLimits{
			DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("125m")},
			Max:            corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("8")},
		}
		if mutate != nil {
			mutate(&class.Spec.Namespaces.PerCompany.Boxes.Containers)
		}
		return class
	}
	quantity := func(list corev1.ResourceList, name corev1.ResourceName) string {
		if q, ok := list[name]; ok {
			return q.String()
		}
		return "unset"
	}

	class := sized(nil)
	got := boxesLimits(class)
	if quantity(got.DefaultRequest, storage) != "2Gi" || quantity(got.Max, storage) != "10Gi" ||
		quantity(got.DefaultRequest, corev1.ResourceCPU) != "125m" || quantity(got.Max, corev1.ResourceCPU) != "8" {
		t.Errorf("a box with no disk named is given defaultRequest %v and max %v", got.DefaultRequest, got.Max)
	}
	if got.Default != nil {
		t.Errorf("the disk was written into default too: %v", got.Default)
	}
	if _, written := class.Spec.Namespaces.PerCompany.Boxes.Containers.Max[storage]; written {
		t.Error("the disk was written into the class's own LimitRange")
	}

	for name, mutate := range map[string]func(*crewletaiv1alpha1.ContainerLimits){
		"in defaultRequest and max": func(l *crewletaiv1alpha1.ContainerLimits) {
			l.DefaultRequest[storage] = resource.MustParse("1Gi")
			l.Max[storage] = resource.MustParse("4Gi")
		},
		"in default alone": func(l *crewletaiv1alpha1.ContainerLimits) {
			l.Default = corev1.ResourceList{storage: resource.MustParse("4Gi")}
		},
	} {
		class := sized(mutate)
		want := class.Spec.Namespaces.PerCompany.Boxes.Containers
		if got := boxesLimits(class); !equality.Semantic.DeepEqual(*got, want) {
			t.Errorf("a class naming its disk %s gets %+v, not its own %+v", name, *got, want)
		}
	}

	direct := sized(nil)
	direct.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{}
	if got := boxesLimits(direct); !equality.Semantic.DeepEqual(*got, direct.Spec.Namespaces.PerCompany.Boxes.Containers) {
		t.Errorf("a class without box pods gets %+v, not its own LimitRange", *got)
	}
}

// TestABudgetClosesTheQuotaOnceItsCostReachesItsLimit: the budget's cost is
// what the engine's totals add at its rates since remaining was read (from
// zero in a new series), what the running box pods can still cost to their
// hard time limits, and what the quota's pods could have cost since the
// totals were read and the meters' lag; the quota closes to 0 pods once that
// reaches what was left, and opens again when boxes end or the budget moves.
// The class is never changed.
//
// Mutation: price the totals from zero in the same series, carry the old
// reading into a new one, leave out the running pods or the unread stretch,
// round a cost down, or close the class's ResourceList in place, and this
// fails.
func TestABudgetClosesTheQuotaOnceItsCostReachesItsLimit(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	running := []corev1.Pod{runningBoxPod(10 * time.Minute)}
	// The running pod: 3000 s left at 500m and 1Gi above the default costs
	// 6000 + 1500 + 3000; the quota's 8 pods for the 60 s lag at the
	// ceiling cost 960 + 720 + 1440; 1000 box seconds charged cost 2000.
	for _, tc := range []struct {
		name      string
		company   *crewletaiv1alpha1.Company
		pods      []corev1.Pod
		at        time.Time
		available int64
		reason    string
	}{
		{"within it", budgetedCompany(20000, 1000), running, boxPodsTestNow, 4380, crewletaiv1alpha1.ReasonWithinBudget},
		{"at it", budgetedCompany(15620, 1000), running, boxPodsTestNow, 0, crewletaiv1alpha1.ReasonBudgetSpent},
		{"once the box ended", budgetedCompany(15620, 1000), []corev1.Pod{*boxPod("box-ended", boxPodsTestNow,
			corev1.PodSucceeded)}, boxPodsTestNow, 10500, crewletaiv1alpha1.ReasonWithinBudget},
		{"ten minutes after the totals were read", budgetedCompany(20000, 1000), running,
			boxPodsTestNow.Add(10 * time.Minute), 20000 - 2000 - 8400 - 34320, crewletaiv1alpha1.ReasonBudgetSpent},
		{"from a reading in the same series", withRemaining(budgetedCompany(20000, 1000), 15000, "e1", 700), running,
			boxPodsTestNow, 15000 - 600 - 13620, crewletaiv1alpha1.ReasonWithinBudget},
		{"from a reading in another series", withRemaining(budgetedCompany(20000, 1000), 15000, "e0", 700), running,
			boxPodsTestNow, 15000 - 2000 - 13620, crewletaiv1alpha1.ReasonBudgetSpent},
		{"from a reading above the limit", withRemaining(budgetedCompany(15620, 1000), 90000, "e0", 0), running,
			boxPodsTestNow, 0, crewletaiv1alpha1.ReasonBudgetSpent},
	} {
		j := judgeBoxBudget(tc.company, class, tc.pods, tc.at)
		if !j.judged || j.reason != tc.reason || deref(j.status.Available) != tc.available {
			t.Errorf("%s: %s with %d available (%s); want %s with %d", tc.name, j.reason, deref(j.status.Available),
				j.message, tc.reason, tc.available)
		}
		want := "8"
		if tc.reason == crewletaiv1alpha1.ReasonBudgetSpent {
			want = "0"
		}
		if q := boxesQuota(class, j.closed)[corev1.ResourcePods]; q.String() != want {
			t.Errorf("%s: the quota's pods are %s, want %s", tc.name, q.String(), want)
		}
	}
	j := judgeBoxBudget(budgetedCompany(20000, 1000), class, running, boxPodsTestNow)
	if got := (crewletaiv1alpha1.BoxBudgetStatus{JudgedAt: j.status.JudgedAt, Charged: new(int64(2000)),
		Committed: new(int64(10500)), Unread: new(int64(3120)), Available: new(int64(4380))}); !equality.Semantic.DeepEqual(j.status, got) {
		t.Errorf("status.boxBudget = %+v, want %+v", j.status, got)
	}
	if q := boxesQuota(class, true)[corev1.ResourceRequestsCPU]; q.String() != "4" {
		t.Errorf("closing the quota changed its requests.cpu to %s", q.String())
	}
	if q := class.Spec.Namespaces.PerCompany.Boxes.Quota[corev1.ResourcePods]; q.String() != "8" {
		t.Errorf("closing the quota wrote the class's pods to %s", q.String())
	}
	direct := boxPodsClass()
	direct.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{}
	if q := boxesQuota(direct, true)[corev1.ResourcePods]; q.String() != "8" {
		t.Errorf("a class without box pods closes the quota to %s", q.String())
	}
}

// withRemaining is c with spec.boxBudget.remaining at amount, read in series
// s1/epoch with boxSeconds box seconds.
func withRemaining(c *crewletaiv1alpha1.Company, amount int64, epoch string, boxSeconds int64) *crewletaiv1alpha1.Company {
	c.Spec.BoxBudget.Remaining = crewletaiv1alpha1.BoxBudgetRemaining{Amount: new(amount), Source: "s1", Epoch: epoch,
		Totals: []crewletaiv1alpha1.UsageMeter{{Name: meterBoxSeconds, Total: new(boxSeconds)}}}
	return c
}

// TestABudgetThatCannotBeJudgedClosesTheQuota: no totals, a priced meter the
// totals lack, a total below the reading in its own series, a quota that
// bounds no pods while a box meter is priced, or a cost past int64 closes the
// boxes (BudgetUnjudged); a budget pricing no box meter needs no pod bound,
// and no budget leaves the quota alone.
//
// Mutation: open on missing totals, skip a missing meter, or wrap a cost, and
// this fails.
func TestABudgetThatCannotBeJudgedClosesTheQuota(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	unbounded := boxPodsClass()
	delete(unbounded.Spec.Namespaces.PerCompany.Boxes.Quota, corev1.ResourcePods)
	for _, tc := range []struct {
		name    string
		company *crewletaiv1alpha1.Company
		class   *crewletaiv1alpha1.EngineClass
		says    string
	}{
		{"no totals", func() *crewletaiv1alpha1.Company {
			c := budgetedCompany(100, 0)
			c.Status.UsageTotals = crewletaiv1alpha1.UsageTotalsStatus{}
			return c
		}(), class, "holds no totals"},
		{"a priced meter missing", func() *crewletaiv1alpha1.Company {
			c := budgetedCompany(100, 0)
			c.Spec.BoxBudget.Rates = append(c.Spec.BoxBudget.Rates,
				crewletaiv1alpha1.BoxBudgetRate{Meter: "gpu_seconds", Amount: new(int64(1)), Per: 1})
			return c
		}(), class, "no meter gpu_seconds"},
		{"a total below its reading", withRemaining(budgetedCompany(100, 10), 50, "e1", 20), class, "holds less of box_seconds"},
		{"no pod bound", budgetedCompany(100, 0), unbounded, "bounds no number of pods"},
		{"a cost past int64", func() *crewletaiv1alpha1.Company {
			c := budgetedCompany(100, 1000)
			c.Spec.BoxBudget.Rates[0].Amount = new(int64(math.MaxInt64))
			return c
		}(), class, "overflows"},
	} {
		j := judgeBoxBudget(tc.company, tc.class, nil, boxPodsTestNow)
		if !j.closed || j.judged || j.reason != crewletaiv1alpha1.ReasonBudgetUnjudged || !strings.Contains(j.message, tc.says) {
			t.Errorf("%s: %+v; want it closed and unjudged, saying %q", tc.name, j, tc.says)
		}
		if q := boxesQuota(tc.class, j.closed)[corev1.ResourcePods]; q.String() != "0" {
			t.Errorf("%s: the quota's pods are %s, want 0", tc.name, q.String())
		}
	}
	runs := budgetedCompany(10, 0)
	runs.Spec.BoxBudget.Rates = []crewletaiv1alpha1.BoxBudgetRate{{Meter: meterRuns, Amount: new(int64(1)), Per: 1}}
	if j := judgeBoxBudget(runs, unbounded, nil, boxPodsTestNow); j.closed || deref(j.status.Available) != 3 {
		t.Errorf("a budget pricing no box meter: %+v; want it open with 3 available", j)
	}
	none := budgetedCompany(0, 0)
	none.Spec.BoxBudget = crewletaiv1alpha1.BoxBudget{}
	if j := judgeBoxBudget(none, unbounded, nil, boxPodsTestNow); j.closed || j.set || j.reason != crewletaiv1alpha1.ReasonNoBudget {
		t.Errorf("no budget: %+v; want it open and unset", j)
	}
}

// TestLimitsJSONIsWhatTheEngineParses: the budget is one ceiling the engine
// names in its words, with what is left, what was charged and what is
// committed and unread; an unjudged budget closes with no ceiling, and no
// budget writes neither.
func TestLimitsJSONIsWhatTheEngineParses(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	running := []corev1.Pod{runningBoxPod(10 * time.Minute)}
	for _, tc := range []struct {
		name    string
		company *crewletaiv1alpha1.Company
		want    string
	}{
		{"judged", budgetedCompany(20000, 1000), `{"closed":false,"ceilings":[{"name":"budget","limit":"20000",` +
			`"spent":"2000","committed":"13620","reached":false}],"observed_at":"2026-12-05T10:00:00Z"}`},
		{"spent", budgetedCompany(100, 1000), `{"closed":true,"ceilings":[{"name":"budget","limit":"100",` +
			`"spent":"2000","committed":"13620","reached":true}],"observed_at":"2026-12-05T10:00:00Z"}`},
		{"unjudged", func() *crewletaiv1alpha1.Company {
			c := budgetedCompany(100, 0)
			c.Status.UsageTotals = crewletaiv1alpha1.UsageTotalsStatus{}
			return c
		}(), `{"closed":true,"ceilings":[]}`},
		{"no budget", func() *crewletaiv1alpha1.Company {
			c := budgetedCompany(100, 0)
			c.Spec.BoxBudget = crewletaiv1alpha1.BoxBudget{}
			return c
		}(), `{"closed":false,"ceilings":[]}`},
	} {
		j := judgeBoxBudget(tc.company, class, running, boxPodsTestNow)
		got, err := boxLimitsJSON(tc.company, &j)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("%s: limits.json = %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestTheBudgetsJudgementIsWrittenOnlyWhenItMoves: status.boxBudget keeps its
// judgedAt while its figures stay, is unset once the budget cannot be judged,
// and BoxesOpen follows the judgement.
func TestTheBudgetsJudgementIsWrittenOnlyWhenItMoves(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	c := budgetedCompany(10, 0)
	c.Spec.BoxBudget.Rates = []crewletaiv1alpha1.BoxBudgetRate{{Meter: meterRuns, Amount: new(int64(1)), Per: 1}}
	judged := judgeBoxBudget(c, class, nil, boxPodsTestNow)
	recordBoxBudget(c, &judged)
	first := c.Status.BoxBudget.JudgedAt
	judged = judgeBoxBudget(c, class, nil, boxPodsTestNow.Add(time.Minute))
	recordBoxBudget(c, &judged)
	if !c.Status.BoxBudget.JudgedAt.Equal(first) {
		t.Errorf("unchanged figures moved judgedAt from %s to %s", first, c.Status.BoxBudget.JudgedAt)
	}
	c.Status.UsageTotals.Meters[0].Total = new(int64(8))
	judged = judgeBoxBudget(c, class, nil, boxPodsTestNow.Add(2*time.Minute))
	recordBoxBudget(c, &judged)
	if c.Status.BoxBudget.JudgedAt.Equal(first) || deref(c.Status.BoxBudget.Available) != 2 {
		t.Errorf("changed figures wrote %+v", c.Status.BoxBudget)
	}
	if open := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen); open == nil ||
		open.Status != metav1.ConditionTrue || open.Reason != crewletaiv1alpha1.ReasonWithinBudget {
		t.Errorf("BoxesOpen = %+v, want True WithinBudget", open)
	}
	spent := budgetedCompany(100, 1000)
	judged = judgeBoxBudget(spent, class, []corev1.Pod{runningBoxPod(10 * time.Minute)}, boxPodsTestNow)
	recordBoxBudget(spent, &judged)
	if open := meta.FindStatusCondition(spent.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen); open == nil ||
		open.Status != metav1.ConditionFalse || open.Reason != crewletaiv1alpha1.ReasonBudgetSpent {
		t.Errorf("BoxesOpen = %+v, want False BudgetSpent", open)
	}
	spent.Status.UsageTotals = crewletaiv1alpha1.UsageTotalsStatus{}
	judged = judgeBoxBudget(spent, class, nil, boxPodsTestNow)
	recordBoxBudget(spent, &judged)
	if spent.Status.BoxBudget != (crewletaiv1alpha1.BoxBudgetStatus{}) {
		t.Errorf("a budget that cannot be judged kept status.boxBudget %+v; want it unset", spent.Status.BoxBudget)
	}
}

// TestBoxBudgetMovedPassesAMoveOfTheTotals passes a write of the engine's
// totals under a budget, and none without a budget or with the same totals.
//
// Mutation: pass every status write, or none, and this fails.
func TestBoxBudgetMovedPassesAMoveOfTheTotals(t *testing.T) {
	t.Parallel()
	update := func(old, updated *crewletaiv1alpha1.Company) bool {
		return boxBudgetMoved().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: updated})
	}
	before, after := budgetedCompany(100, 10), budgetedCompany(100, 20)
	if !update(before, after) {
		t.Error("a write of new totals under a budget does not pass")
	}
	if update(before, before.DeepCopy()) {
		t.Error("a write that keeps the totals passes")
	}
	before.Spec.BoxBudget, after.Spec.BoxBudget = crewletaiv1alpha1.BoxBudget{}, crewletaiv1alpha1.BoxBudget{}
	if update(before, after) {
		t.Error("a write of new totals without a budget passes")
	}
}

// boxPod is a box pod of the engine's labels created at created, in phase.
func boxPod(name string, created time.Time, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		Namespace: boxPodsTestBoxes, Name: name, UID: types.UID("uid-" + name),
		CreationTimestamp: metav1.Time{Time: created},
		Labels:            map[string]string{managedByLabel: boxManagedBy, componentLabel: boxComponent},
		Status:            corev1.PodStatus{Phase: phase},
	}
}

// TestABoxPodThatFinishedOrNeverStartedIsSwept: in the boxes namespace, a box
// pod that finished more than a day ago (25 hours, not 23), or is still
// Pending fifteen minutes after its creation, is deleted by its UID, and so is
// the Secret of every box pod that finished more than ten minutes ago (11
// minutes, not 9); a running pod, a younger one,
// one being deleted, and a pod or Secret of other labels are left, and no
// finalizer is touched.
//
// Mutation: sweep by creation time alone, sweep running pods, delete a
// finished pod with its Secret, keep the Secret to the pod's day, delete a pod
// already being deleted, or list without the box labels, and this fails.
func TestABoxPodThatFinishedOrNeverStartedIsSwept(t *testing.T) {
	t.Parallel()
	const foreign = "foreign"
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	terminated := func(pod *corev1.Pod, at time.Time) *corev1.Pod {
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: boxComponent, State: corev1.ContainerState{
			Terminated: &corev1.ContainerStateTerminated{FinishedAt: metav1.Time{Time: at}},
		}}}
		return pod
	}
	finishedLongAgo := terminated(boxPod("finished-long-ago", ago(30*time.Hour), corev1.PodSucceeded), ago(25*time.Hour))
	finishedLately := terminated(boxPod("finished-lately", ago(3*time.Hour), corev1.PodFailed), ago(11*time.Minute))
	finishedYesterday := terminated(boxPod("finished-yesterday", ago(30*time.Hour), corev1.PodSucceeded),
		ago(23*time.Hour))
	finishedJustNow := terminated(boxPod("finished-just-now", ago(3*time.Hour), corev1.PodSucceeded), ago(9*time.Minute))
	failedUnstarted := boxPod("failed-unstarted", ago(30*time.Hour), corev1.PodFailed)
	failedUnstarted.Status.Conditions = []corev1.PodCondition{{
		Type: corev1.PodReady, Status: corev1.ConditionFalse, LastTransitionTime: metav1.Time{Time: ago(25 * time.Hour)},
	}}
	pendingLong := boxPod("pending-long", ago(16*time.Minute), corev1.PodPending)
	pendingLately := boxPod("pending-lately", ago(14*time.Minute), corev1.PodPending)
	running := boxPod("running", ago(5*time.Hour), corev1.PodRunning)
	deleting := terminated(boxPod("deleting", ago(3*time.Hour), corev1.PodSucceeded), ago(time.Hour))
	deleting.DeletionTimestamp = &metav1.Time{Time: ago(time.Hour)}
	deleting.Finalizers = []string{"meter.example.com/recorded"}
	other := terminated(boxPod(foreign, ago(30*time.Hour), corev1.PodSucceeded), ago(25*time.Hour))
	other.Labels = map[string]string{managedByLabel: "someone-else", componentLabel: boxComponent}

	pods := []*corev1.Pod{finishedLongAgo, finishedYesterday, finishedLately, finishedJustNow, failedUnstarted,
		pendingLong, pendingLately, running, deleting, other}
	objects := make([]client.Object, 0, 2*len(pods)+1)
	for _, pod := range pods {
		// The other labels' pod is as old as an expired one: only the
		// sweep's selector keeps it.
		if boxPodExpired(pod, now) != slices.Contains(
			[]string{"finished-long-ago", "failed-unstarted", "pending-long", foreign}, pod.Name) {
			t.Errorf("box pod %s expired = %v", pod.Name, boxPodExpired(pod, now))
		}
		secret := &corev1.Secret{
			Namespace: boxPodsTestBoxes, Name: pod.Name, UID: types.UID("secret-" + pod.Name), Labels: pod.Labels,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}},
		}
		objects = append(objects, pod, secret)
	}
	// A Secret of other labels that a finished box pod owns is not the
	// engine's box Secret.
	const notABoxSecret = "not-a-box-secret"
	objects = append(objects, &corev1.Secret{
		Namespace: boxPodsTestBoxes, Name: notABoxSecret, UID: "secret-" + notABoxSecret,
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: finishedLately.Name,
			UID: finishedLately.UID}},
	})
	cluster := fakeClient().WithObjects(objects...).Build()
	r := &CompanyReconciler{Client: cluster, APIReader: cluster, Clock: func() time.Time { return now }}
	if err := r.sweepBoxPods(context.Background(), boxPodsTestBoxes); err != nil {
		t.Fatal(err)
	}
	left := &corev1.PodList{}
	if err := cluster.List(context.Background(), left, client.InNamespace(boxPodsTestBoxes)); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(left.Items))
	for _, pod := range left.Items {
		names = append(names, pod.Name)
		if pod.Name == "deleting" && !slices.Equal(pod.Finalizers, deleting.Finalizers) {
			t.Errorf("the sweep changed a deleting pod's finalizers to %v", pod.Finalizers)
		}
	}
	slices.Sort(names)
	if want := []string{"deleting", "finished-just-now", "finished-lately", "finished-yesterday", foreign,
		"pending-lately", "running"}; !slices.Equal(names, want) {
		t.Errorf("after the sweep the boxes namespace holds the pods %v, want %v", names, want)
	}
	secrets := &corev1.SecretList{}
	if err := cluster.List(context.Background(), secrets, client.InNamespace(boxPodsTestBoxes)); err != nil {
		t.Fatal(err)
	}
	names = names[:0]
	for _, secret := range secrets.Items {
		names = append(names, secret.Name)
	}
	slices.Sort(names)
	// The fake client collects no garbage: the Secret of a Pending pod the
	// sweep deleted goes with its pod in a cluster.
	if want := []string{"finished-just-now", foreign, notABoxSecret, "pending-lately", "pending-long",
		"running"}; !slices.Equal(names, want) {
		t.Errorf("after the sweep the boxes namespace holds the Secrets %v, want %v", names, want)
	}
}

// TestTheBoxEngineRoleGrantsTheContractAlone holds the ClusterRole the
// operator binds to the contract's table (docs/reference/box-pods.md), and
// the RoleBinding to one subject: the company's engine ServiceAccount, in
// its workload namespace, bound in its boxes namespace alone.
//
// Mutation: add a verb, a resource or a subresource to the role, drop the
// ConfigMap's resource name, or bind another subject or namespace, and this
// fails.
func TestTheBoxEngineRoleGrantsTheContractAlone(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "company-namespaces", "box_engine_role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	role := &rbacv1.ClusterRole{}
	if err := yaml.UnmarshalStrict(raw, role); err != nil {
		t.Fatal(err)
	}
	const get, create = "get", "create"
	want := []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{get, "list", "watch", create, "delete"}},
		{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{get, create}},
		{APIGroups: []string{""}, Resources: []string{"configmaps"}, ResourceNames: []string{boxLimitsName}, Verbs: []string{get}},
		{APIGroups: []string{"metrics.k8s.io"}, Resources: []string{"pods"}, Verbs: []string{get, "list"}},
	}
	if role.Name != BoxEngineRole || role.AggregationRule != nil || !equality.Semantic.DeepEqual(role.Rules, want) {
		t.Errorf("ClusterRole %s grants %+v (aggregation %v), want exactly %+v", role.Name, role.Rules, role.AggregationRule, want)
	}

	c := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
	c.Status.Namespaces = crewletaiv1alpha1.CompanyNamespacesStatus{Workload: boxPodsTestEngine, Boxes: boxPodsTestBoxes}
	binding := boxEngineBinding(c, boxPodsTestBoxes)
	if *binding.Namespace != boxPodsTestBoxes || *binding.Name != BoxEngineRole ||
		*binding.RoleRef.Kind != "ClusterRole" || *binding.RoleRef.Name != BoxEngineRole ||
		*binding.RoleRef.APIGroup != rbacv1.GroupName {
		t.Errorf("the RoleBinding is %s/%s to %s %s", *binding.Namespace, *binding.Name, *binding.RoleRef.Kind, *binding.RoleRef.Name)
	}
	if len(binding.Subjects) != 1 || *binding.Subjects[0].Kind != rbacv1.ServiceAccountKind ||
		*binding.Subjects[0].Name != serviceAccountName(c) || *binding.Subjects[0].Namespace != boxPodsTestEngine {
		t.Errorf("the RoleBinding binds %+v, want ServiceAccount %s/%s alone", binding.Subjects, boxPodsTestEngine, serviceAccountName(c))
	}
}

// TestTheDocumentWaitsForTheBoxesNamespace holds the config reconciler to
// rendering no document for a Company whose class starts boxes as pods until
// status.namespaces names its boxes namespace, which the document's
// kubernetes block names: rendered before, it would name none.
func TestTheDocumentWaitsForTheBoxesNamespace(t *testing.T) {
	class := boxPodsClass()
	class.Name = "boxed"
	c := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
	c.Spec.EngineClassName = class.Name
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionAccepted, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonValid,
	})
	run := &configRun{
		CompanyConfigReconciler: &CompanyConfigReconciler{Client: fakeClient().WithObjects(class, c).Build()},
		company:                 c,
	}
	result, err := run.reconcileDocument(context.Background())
	if err != nil || !result.IsZero() {
		t.Fatalf("the reconcile returned %v, %v", result, err)
	}
	if run.objectsChecked || run.doc != nil {
		t.Error("the document was rendered before status.namespaces named the boxes namespace")
	}
}

// TestRemovingSaysWhatHoldsWhatIsLeft: a removal looks again soon while what
// it removes may still stop, and once every object left has been deleting a
// minute past its deletionTimestamp (for a pod, the end of its grace period)
// it looks every minute and says what holds each: a finalizer, or the node a
// pod no finalizer holds was placed on.
//
// Mutation: hold a pod stuck only where a finalizer holds it, or leave out its
// node, and this fails.
func TestRemovingSaysWhatHoldsWhatIsLeft(t *testing.T) {
	t.Parallel()
	const lead = "Removing"
	deleting := func(ago time.Duration) *metav1.Time { return &metav1.Time{Time: boxPodsTestNow.Add(-ago)} }
	lost := boxLeft{name: "Pod box-a", node: "node-1", deletedAt: deleting(61 * time.Second)}
	held := boxLeft{name: "Pod box-b", deletedAt: deleting(2 * time.Minute), finalizers: []string{"meter.example.com/usage"}}
	for _, tc := range []struct {
		name  string
		left  []boxLeft
		again time.Duration
		says  []string
		not   []string
	}{
		{"a pod just past its grace period", []boxLeft{{name: "Pod box-a", node: "node-1", deletedAt: deleting(30 * time.Second)}},
			boxPodsWithdrawPoll, []string{"Pod box-a (on node node-1)"}, []string{"force-deletes"}},
		{"a pod whose node never said it stopped", []boxLeft{lost}, boxPodsResync,
			[]string{"Pod box-a (on node node-1)", "force-deletes it"}, []string{"A finalizer"}},
		{"a pod a finalizer holds", []boxLeft{held}, boxPodsResync,
			[]string{"Pod box-b (held by meter.example.com/usage)", "an administrator removes it"}, []string{"force-deletes"}},
		{"both", []boxLeft{lost, held}, boxPodsResync, []string{"force-deletes it", "an administrator removes it"}, nil},
		{"one not yet deleting", []boxLeft{held, {name: "Secret box-c"}}, boxPodsWithdrawPoll,
			[]string{"Secret box-c."}, []string{"an administrator"}},
	} {
		got := removing(lead, tc.left, boxPodsTestNow)
		if got.again != tc.again {
			t.Errorf("%s: looks again in %s, want %s", tc.name, got.again, tc.again)
		}
		for _, want := range tc.says {
			if !strings.Contains(got.message, want) {
				t.Errorf("%s: %q does not say %q", tc.name, got.message, want)
			}
		}
		for _, unwanted := range tc.not {
			if strings.Contains(got.message, unwanted) {
				t.Errorf("%s: %q says %q", tc.name, got.message, unwanted)
			}
		}
	}
}

// TestBoxesNeverReachTheAPIServer: under box pods the API server's endpoints
// are kept out of every family the boxes may reach outside the cluster, and
// open none of their own: a family no exceptCIDRs name stays closed.
//
// Mutation: add the API server's blocks before choosing the families, or
// leave them out, and this fails.
func TestBoxesNeverReachTheAPIServer(t *testing.T) {
	t.Parallel()
	const cluster, node, service = "10.0.0.0/8", "172.18.0.2/32", "10.0.0.1/32"
	apiServer := []string{service, node, "fd00::1/128"}
	open := &crewletaiv1alpha1.NetworkPolicyEgress{ExceptCIDRs: []string{cluster, node}}
	rules := boxEgress(open, &crewletaiv1alpha1.NetworkPolicyEgress{}, apiServer)
	if len(rules) != 1 || len(rules[0].To) != 1 || rules[0].To[0].IPBlock == nil {
		t.Fatalf("an IPv4 exceptCIDRs gives %d rules, want one of one IPv4 block", len(rules))
	}
	block := rules[0].To[0].IPBlock
	if want := []string{metadataIPv4, cluster, node, service}; *block.CIDR != anyIPv4 ||
		!slices.Equal(block.Except, want) {
		t.Errorf("the boxes reach %s except %v, want %s except %v", *block.CIDR, block.Except, anyIPv4, want)
	}
	none := &crewletaiv1alpha1.NetworkPolicyEgress{}
	if rules := boxEgress(none, none, apiServer); len(rules) != 0 {
		t.Errorf("the API server's endpoints alone open %d egress rules for the boxes, want none", len(rules))
	}
}
