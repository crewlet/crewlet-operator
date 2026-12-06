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

// The ceilings and totals of the box pods tests: a ceiling and a total of
// the meter's own, which no ceiling holds.
const (
	ceilingCompute    = "compute"
	ceilingGPU        = "gpu"
	totalBoxSeconds   = "box-seconds"
	boxPodsTestBoxes  = "co-orbit-box"
	boxPodsTestEngine = "co-orbit"
)

// boxPodsClass is a class with box pods whose boxes quota allows 8 pods and
// 4 CPUs.
func boxPodsClass() *crewletaiv1alpha1.EngineClass {
	return &crewletaiv1alpha1.EngineClass{Spec: crewletaiv1alpha1.EngineClassSpec{
		BoxPods: crewletaiv1alpha1.BoxPodsSettings{Image: "registry.example.com/box@sha256:" + strings.Repeat("a", 64)},
		Namespaces: crewletaiv1alpha1.CompanyNamespaces{
			Mode: crewletaiv1alpha1.CompanyNamespacesPerCompany,
			PerCompany: crewletaiv1alpha1.PerCompanyNamespaces{Boxes: crewletaiv1alpha1.BoxNamespaceGuards{
				Quota: corev1.ResourceList{
					corev1.ResourcePods:        resource.MustParse("8"),
					corev1.ResourceRequestsCPU: resource.MustParse("4"),
				},
			}},
		},
	}}
}

// boxPodsTestNow is the clock of the box pods tests, when the meter of
// meteredCompany counted its totals.
var boxPodsTestNow = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// meteredCompany is a Company with ceilings of these limits, by name, and
// the meter's totals of spent and committed, by name, counted at
// boxPodsTestNow.
func meteredCompany(ceilings map[string]int64, totals map[string][2]int64) *crewletaiv1alpha1.Company {
	c := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
	if totals != nil {
		c.Status.Meter.ObservedAt = &metav1.Time{Time: boxPodsTestNow}
	}
	for _, name := range sortedKeys(ceilings) {
		c.Spec.BoxCeilings = append(c.Spec.BoxCeilings, crewletaiv1alpha1.BoxCeiling{Name: name, Limit: new(ceilings[name])})
	}
	for _, name := range sortedKeys(totals) {
		c.Status.Meter.Totals = append(c.Status.Meter.Totals, crewletaiv1alpha1.BoxMeterTotal{
			Name: name, Spent: new(totals[name][0]), Committed: new(totals[name][1]),
		})
	}
	return c
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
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

// TestACeilingClosesTheQuotaAndItsMoveOpensIt: a ceiling whose total's spent
// plus committed reaches it sets the boxes quota's pods to 0 and reports
// CeilingReached, and moving it above the total, or removing it, gives the
// class's quota back; the class is never changed, a total no ceiling holds
// counts for nothing, a ceiling without a total closes nothing, and the sum
// never overflows. limits.json is what the engine parses, byte for byte.
//
// Mutation: compare spent alone, add spent and committed in int64, close the
// quota on the meter's own total, or write the class's ResourceList in
// place, and this fails.
func TestACeilingClosesTheQuotaAndItsMoveOpensIt(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	pods := func(c *crewletaiv1alpha1.Company) string {
		q := boxesQuota(c, class)[corev1.ResourcePods]
		return q.String()
	}

	reached := meteredCompany(map[string]int64{ceilingCompute: 360000},
		map[string][2]int64{ceilingCompute: {351000, 9000}, totalBoxSeconds: {math.MaxInt64, 1}})
	if got := pods(reached); got != "0" {
		t.Errorf("a reached ceiling leaves the quota's pods at %s, want 0", got)
	}
	if q := boxesQuota(reached, class)[corev1.ResourceRequestsCPU]; q.String() != "4" {
		t.Errorf("closing the quota changed its requests.cpu to %s", q.String())
	}
	if q := class.Spec.Namespaces.PerCompany.Boxes.Quota[corev1.ResourcePods]; q.String() != "8" {
		t.Errorf("closing the quota wrote the class's pods to %s", q.String())
	}
	condition := boxesOpen(reached, boxPodsTestNow)
	if condition.Status != metav1.ConditionFalse || condition.Reason != crewletaiv1alpha1.ReasonCeilingReached ||
		!strings.Contains(condition.Message, "compute (351000 spent and 9000 committed of 360000)") ||
		strings.Contains(condition.Message, totalBoxSeconds) {
		t.Errorf("a reached ceiling: %+v", condition)
	}

	moved := reached.DeepCopy()
	moved.Spec.BoxCeilings[0].Limit = new(int64(360001))
	if got := pods(moved); got != "8" {
		t.Errorf("a ceiling moved above its total leaves the quota's pods at %s, want the class's 8", got)
	}
	if c := boxesOpen(moved, boxPodsTestNow); c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonWithinCeilings {
		t.Errorf("a ceiling above its total: %+v", c)
	}

	removed := reached.DeepCopy()
	removed.Spec.BoxCeilings = nil
	if got, c := pods(removed), boxesOpen(removed, boxPodsTestNow); got != "8" || c.Reason != crewletaiv1alpha1.ReasonNoCeilings {
		t.Errorf("no ceiling: pods %s, %+v; want 8 and NoCeilings", got, c)
	}

	unmetered := meteredCompany(map[string]int64{ceilingCompute: 360000, ceilingGPU: 0},
		map[string][2]int64{ceilingCompute: {1, 1}})
	if got, c := pods(unmetered), boxesOpen(unmetered, boxPodsTestNow); got != "8" || c.Status != metav1.ConditionTrue ||
		c.Reason != crewletaiv1alpha1.ReasonUnmetered || !strings.Contains(c.Message, ceilingGPU) {
		t.Errorf("a ceiling without a total: pods %s, %+v; want 8 and Unmetered naming it", got, c)
	}

	for _, tc := range []struct {
		name                    string
		spent, committed, limit int64
		want                    bool
	}{
		{"at the limit", 351000, 9000, 360000, true},
		{"one below", 350999, 9000, 360000, false},
		{"committed alone", 0, 10, 10, true},
		{"a limit of 0", 0, 0, 0, true},
		{"sums past int64", math.MaxInt64, math.MaxInt64, math.MaxInt64, true},
		{"the largest limit not reached", math.MaxInt64 - 1, 0, math.MaxInt64, false},
	} {
		if got := ceilingReached(tc.spent, tc.committed, tc.limit); got != tc.want {
			t.Errorf("%s: %d spent and %d committed of %d reached = %v", tc.name, tc.spent, tc.committed, tc.limit, got)
		}
	}

	direct := boxPodsClass()
	direct.Spec.BoxPods = crewletaiv1alpha1.BoxPodsSettings{}
	if q := boxesQuota(reached, direct)[corev1.ResourcePods]; q.String() != "8" {
		t.Errorf("a class without box pods closes the quota to %s", q.String())
	}

	// The engine's own fixture, as it parses it.
	engineFixture := meteredCompany(map[string]int64{"box-hours": 100}, map[string][2]int64{"box-hours": {98, 3}})
	engineFixture.Status.Meter.ObservedAt = nil
	got, err := boxLimitsJSON(engineFixture)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"closed":true,"ceilings":[{"name":"box-hours","limit":"100","spent":"98","committed":"3","reached":true}]}`; string(got) != want {
		t.Errorf("limits.json = %s, want %s", got, want)
	}
	unmetered.Status.Meter.ObservedAt = &metav1.Time{Time: time.Date(2026, 12, 5, 10, 0, 0, 0, time.FixedZone("x", 3600))}
	got, err = boxLimitsJSON(unmetered)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"closed":false,"ceilings":[{"name":"compute","limit":"360000","spent":"1","committed":"1","reached":false},` +
		`{"name":"gpu","limit":"0","reached":false}],"observed_at":"2026-12-05T09:00:00Z"}`; string(got) != want {
		t.Errorf("limits.json = %s, want %s", got, want)
	}
	got, err = boxLimitsJSON(removed)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"closed":false,"ceilings":[],"observed_at":"2026-12-05T10:00:00Z"}`; string(got) != want {
		t.Errorf("limits.json without ceilings = %s, want %s", got, want)
	}
}

// TestAStaleMeterIsSaidAndDecidesAsItsTotals: while a ceiling has a total
// and the meter counted the totals more than five minutes ago, or never said
// when, BoxesOpen says MeterStale with the time they were counted, and stays
// True or False, and the quota open or closed, as the totals decide. A meter
// that wrote no total of any ceiling is Unmetered, however old, and a Company
// without ceilings has nothing for a meter to be stale about.
//
// Mutation: close the quota on a stale meter, take an unset observedAt for a
// fresh one, or say the age instead of the time, and this fails.
func TestAStaleMeterIsSaidAndDecidesAsItsTotals(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	counted := func(c *crewletaiv1alpha1.Company, ago time.Duration) *crewletaiv1alpha1.Company {
		c.Status.Meter.ObservedAt = &metav1.Time{Time: boxPodsTestNow.Add(-ago)}
		return c
	}
	later := boxPodsTestNow.Add(time.Hour)
	for _, tc := range []struct {
		name       string
		company    *crewletaiv1alpha1.Company
		status     metav1.ConditionStatus
		reason     string
		says, pods string
	}{
		{"within its ceilings", counted(meteredCompany(map[string]int64{ceilingCompute: 100},
			map[string][2]int64{ceilingCompute: {10, 10}}), 6*time.Minute),
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonMeterStale, "at 2026-12-05T09:54:00Z", "8"},
		{"at a ceiling", counted(meteredCompany(map[string]int64{ceilingCompute: 100},
			map[string][2]int64{ceilingCompute: {90, 10}}), 6*time.Minute),
			metav1.ConditionFalse, crewletaiv1alpha1.ReasonMeterStale, "Reached: compute", "0"},
		{"five minutes old", counted(meteredCompany(map[string]int64{ceilingCompute: 100},
			map[string][2]int64{ceilingCompute: {10, 10}}), 5*time.Minute),
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonWithinCeilings, "below it", "8"},
		{"never said when", func() *crewletaiv1alpha1.Company {
			c := meteredCompany(map[string]int64{ceilingCompute: 100}, map[string][2]int64{ceilingCompute: {10, 10}})
			c.Status.Meter.ObservedAt = nil
			return c
		}(), metav1.ConditionTrue, crewletaiv1alpha1.ReasonMeterStale, "(observedAt)", "8"},
		{"metering no ceiling", counted(meteredCompany(map[string]int64{ceilingCompute: 100},
			map[string][2]int64{totalBoxSeconds: {10, 10}}), time.Hour),
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonUnmetered, ceilingCompute, "8"},
		{"without ceilings", counted(meteredCompany(nil, map[string][2]int64{ceilingCompute: {10, 10}}), time.Hour),
			metav1.ConditionTrue, crewletaiv1alpha1.ReasonNoCeilings, "sets no box ceiling", "8"},
	} {
		c := boxesOpen(tc.company, boxPodsTestNow)
		if c.Status != tc.status || c.Reason != tc.reason || !strings.Contains(c.Message, tc.says) {
			t.Errorf("%s: %+v, want %s %s saying %q", tc.name, c, tc.status, tc.reason, tc.says)
		}
		if q := boxesQuota(tc.company, class)[corev1.ResourcePods]; q.String() != tc.pods {
			t.Errorf("%s: the quota's pods are %s, want %s", tc.name, q.String(), tc.pods)
		}
		if again := boxesOpen(tc.company, later); tc.reason == crewletaiv1alpha1.ReasonMeterStale && again.Message != c.Message {
			t.Errorf("%s: the message moves with the clock: %q, then %q", tc.name, c.Message, again.Message)
		}
	}
}

// TestBoxCeilingsDecidedPassesWhatTheCeilingsDecide passes a meter's write
// that opens or closes the quota, meters a ceiling that was not, or brings a
// stale meter back, and none that only moves the totals or when they were
// counted.
//
// Mutation: compare the totals or observedAt, or pass nothing, and this fails.
func TestBoxCeilingsDecidedPassesWhatTheCeilingsDecide(t *testing.T) {
	t.Parallel()
	update := func(old, updated *crewletaiv1alpha1.Company) bool {
		return boxCeilingsDecided(func() time.Time { return boxPodsTestNow }).
			Update(event.UpdateEvent{ObjectOld: old, ObjectNew: updated})
	}
	countedAt := func(c *crewletaiv1alpha1.Company, ago time.Duration) *crewletaiv1alpha1.Company {
		c = c.DeepCopy()
		c.Status.Meter.ObservedAt = &metav1.Time{Time: boxPodsTestNow.Add(-ago)}
		return c
	}
	within := meteredCompany(map[string]int64{ceilingCompute: 100}, map[string][2]int64{ceilingCompute: {10, 10}})
	moved := meteredCompany(map[string]int64{ceilingCompute: 100}, map[string][2]int64{ceilingCompute: {20, 10}})
	reached := meteredCompany(map[string]int64{ceilingCompute: 100}, map[string][2]int64{ceilingCompute: {90, 10}})
	unmetered := meteredCompany(map[string]int64{ceilingCompute: 100}, nil)
	if update(within, moved) {
		t.Error("a write that only moves a total passes")
	}
	if !update(within, reached) || !update(reached, within) {
		t.Error("a write that closes or opens the quota does not pass")
	}
	if !update(unmetered, within) {
		t.Error("a write that meters a ceiling does not pass")
	}
	if update(countedAt(within, time.Minute), within) || update(countedAt(within, 7*time.Minute), countedAt(within, 6*time.Minute)) {
		t.Error("a write that only moves when the totals were counted passes")
	}
	if !update(countedAt(within, 6*time.Minute), within) || !update(within, countedAt(within, 6*time.Minute)) {
		t.Error("a write that makes the meter stale or fresh does not pass")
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
// pod that finished more than ten minutes ago, or is still Pending fifteen
// minutes after its creation, is deleted by its UID; a running one, a younger
// one, one being deleted, and a pod of other labels are left, and no
// finalizer is touched.
//
// Mutation: sweep by creation time alone, sweep running pods, delete a pod
// already being deleted, or list without the box labels, and this fails.
func TestABoxPodThatFinishedOrNeverStartedIsSwept(t *testing.T) {
	t.Parallel()
	const foreign = "foreign"
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	terminated := func(pod *corev1.Pod, at time.Time) *corev1.Pod {
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "box", State: corev1.ContainerState{
			Terminated: &corev1.ContainerStateTerminated{FinishedAt: metav1.Time{Time: at}},
		}}}
		return pod
	}
	finishedLongAgo := terminated(boxPod("finished-long-ago", ago(3*time.Hour), corev1.PodSucceeded), ago(11*time.Minute))
	finishedLately := terminated(boxPod("finished-lately", ago(3*time.Hour), corev1.PodFailed), ago(9*time.Minute))
	failedUnstarted := boxPod("failed-unstarted", ago(3*time.Hour), corev1.PodFailed)
	failedUnstarted.Status.Conditions = []corev1.PodCondition{{
		Type: corev1.PodReady, Status: corev1.ConditionFalse, LastTransitionTime: metav1.Time{Time: ago(20 * time.Minute)},
	}}
	pendingLong := boxPod("pending-long", ago(16*time.Minute), corev1.PodPending)
	pendingLately := boxPod("pending-lately", ago(14*time.Minute), corev1.PodPending)
	running := boxPod("running", ago(5*time.Hour), corev1.PodRunning)
	deleting := terminated(boxPod("deleting", ago(3*time.Hour), corev1.PodSucceeded), ago(time.Hour))
	deleting.DeletionTimestamp = &metav1.Time{Time: ago(time.Hour)}
	deleting.Finalizers = []string{"meter.example.com/recorded"}
	other := terminated(boxPod(foreign, ago(3*time.Hour), corev1.PodSucceeded), ago(time.Hour))
	other.Labels = map[string]string{managedByLabel: "someone-else", componentLabel: boxComponent}

	objects := []client.Object{finishedLongAgo, finishedLately, failedUnstarted, pendingLong, pendingLately, running, deleting, other}
	for _, obj := range objects {
		if pod, ok := obj.(*corev1.Pod); ok && boxPodExpired(pod, now) != slices.Contains(
			// The other labels' pod is as old as an expired one: only the
			// sweep's selector keeps it.
			[]string{"finished-long-ago", "failed-unstarted", "pending-long", foreign}, pod.Name) {
			t.Errorf("box pod %s expired = %v", pod.Name, boxPodExpired(pod, now))
		}
	}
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
	if want := []string{"deleting", "finished-lately", foreign, "pending-lately", "running"}; !slices.Equal(names, want) {
		t.Errorf("after the sweep the boxes namespace holds %v, want %v", names, want)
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
	c := meteredCompany(nil, nil)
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
