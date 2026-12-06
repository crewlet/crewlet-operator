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

// meteredCompany is a Company with ceilings of these limits, by name, and
// the meter's totals of spent and committed, by name.
func meteredCompany(ceilings map[string]int64, totals map[string][2]int64) *crewletaiv1alpha1.Company {
	c := &crewletaiv1alpha1.Company{Namespace: recordsNS, Name: nsCompany}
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
	condition := boxesOpen(reached)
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
	if c := boxesOpen(moved); c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonWithinCeilings {
		t.Errorf("a ceiling above its total: %+v", c)
	}

	removed := reached.DeepCopy()
	removed.Spec.BoxCeilings = nil
	if got, c := pods(removed), boxesOpen(removed); got != "8" || c.Reason != crewletaiv1alpha1.ReasonNoCeilings {
		t.Errorf("no ceiling: pods %s, %+v; want 8 and NoCeilings", got, c)
	}

	unmetered := meteredCompany(map[string]int64{ceilingCompute: 360000, ceilingGPU: 0},
		map[string][2]int64{ceilingCompute: {1, 1}})
	if got, c := pods(unmetered), boxesOpen(unmetered); got != "8" || c.Status != metav1.ConditionTrue ||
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
	if want := `{"closed":false,"ceilings":[]}`; string(got) != want {
		t.Errorf("limits.json without ceilings = %s, want %s", got, want)
	}
}

// TestBoxCeilingsDecidedPassesWhatTheCeilingsDecide passes a meter's write
// that opens or closes the quota, or meters a ceiling that was not, and
// none that only moves the totals.
//
// Mutation: compare the totals, or pass nothing, and this fails.
func TestBoxCeilingsDecidedPassesWhatTheCeilingsDecide(t *testing.T) {
	t.Parallel()
	update := func(old, updated *crewletaiv1alpha1.Company) bool {
		return boxCeilingsDecided().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: updated})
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
