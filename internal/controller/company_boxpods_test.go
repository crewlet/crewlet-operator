package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/yaml"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// The namespace of the box pods tests' Company, its box pods and their
// Secrets, and the Company's name.
const (
	boxPodsTestNamespace = "co-orbit"
	boxPodsTestCompany   = "orbit"
)

// boxPodsClass is a class with box pods whose quota allows 8 pods and 4
// CPUs, whose boxes default to 500m and 1Gi under a ceiling of 2 CPUs and
// 4Gi, and whose box pods run for an hour at most.
func boxPodsClass() *crewletaiv1alpha1.EngineClass {
	return &crewletaiv1alpha1.EngineClass{Spec: crewletaiv1alpha1.EngineClassSpec{
		BoxPods: crewletaiv1alpha1.BoxPodsSettings{
			Image: "registry.example.com/box@sha256:" + strings.Repeat("a", 64), MaxRunSeconds: 3600,
			Size: crewletaiv1alpha1.BoxPodSize{
				Default: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"),
					corev1.ResourceMemory: resource.MustParse("1Gi")},
				Ceiling: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"),
					corev1.ResourceMemory: resource.MustParse("4Gi")},
			},
			Quota: corev1.ResourceList{
				corev1.ResourcePods:        resource.MustParse("8"),
				corev1.ResourceRequestsCPU: resource.MustParse("4"),
			},
		},
	}}
}

// boxPodsTestNow is the clock of the box pods tests.
var boxPodsTestNow = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// TestTheBoxesNoticeSaysWhyInWordsThatHoldStill: a closed quota is one
// notice, of kind limit and severity warning, titled by its reason, whose
// words move only with the limit itself, so a look a minute on finds the
// notice it wrote; an open quota, or no limit, is none.
//
// Mutation: name the instant of the look in the body, or write a notice for
// an open quota, and this fails.
func TestTheBoxesNoticeSaysWhyInWordsThatHoldStill(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	unlimited := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany}
	for _, c := range []*crewletaiv1alpha1.Company{unlimited, limitedCompany(new(int64(3)), boxPodsTestNow.Add(time.Hour))} {
		j := judgeBoxLimit(c, class, boxPodsTestNow)
		if n := boxesNotice(c, &j); n != nil {
			t.Errorf("an open quota (%s) is the notice %+v, want none", j.reason, n)
		}
	}

	expired := limitedCompany(new(int64(3)), boxPodsTestNow)
	j := judgeBoxLimit(expired, class, boxPodsTestNow)
	want := engine.Notice{ID: boxesNoticeID, Kind: engine.NoticeLimit, Severity: engine.SeverityWarning,
		Title: "Agent work that needs a box is paused: the box limit lapsed",
		Body:  "The company's box limit was not renewed before 2026-12-05T10:00:00Z." + boxesNoticeHeld}
	if n := boxesNotice(expired, &j); n == nil || !n.Same(&want) {
		t.Fatalf("an expired limit (%s) is the notice %+v, want %+v", j.message, n, want)
	}
	j = judgeBoxLimit(expired, class, boxPodsTestNow.Add(time.Minute))
	if n := boxesNotice(expired, &j); j.reason != crewletaiv1alpha1.ReasonLimitExpired || n == nil || !n.Same(&want) {
		t.Errorf("a minute on (%s) the notice is %+v, want the same %+v", j.message, n, want)
	}
}

// TestBoxesOpenFollowsTheBoxLimit: recordBoxLimit sets BoxesOpen to the
// judgement, False while it closes the quota, with its reason and message at
// the Company's generation, and True with NoLimit once the limit is removed.
//
// Mutation: report a closed quota as open, keep the reason of an earlier
// judgement, or drop the generation, and this fails.
func TestBoxesOpenFollowsTheBoxLimit(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	c := limitedCompany(new(int64(3)), boxPodsTestNow.Add(time.Minute))
	c.Generation = 4
	for _, tc := range []struct {
		at     time.Time
		status metav1.ConditionStatus
		reason string
	}{
		{boxPodsTestNow, metav1.ConditionTrue, crewletaiv1alpha1.ReasonWithinLimit},
		{boxPodsTestNow.Add(time.Minute), metav1.ConditionFalse, crewletaiv1alpha1.ReasonLimitExpired},
		{boxPodsTestNow.Add(time.Minute), metav1.ConditionTrue, crewletaiv1alpha1.ReasonNoLimit},
	} {
		if tc.reason == crewletaiv1alpha1.ReasonNoLimit {
			c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{}
		}
		j := judgeBoxLimit(c, class, tc.at)
		recordBoxLimit(c, &j)
		open := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)
		if open == nil || open.Status != tc.status || open.Reason != tc.reason || open.Message != j.message ||
			open.ObservedGeneration != c.Generation {
			t.Errorf("at %s BoxesOpen = %+v, want %s %s at generation %d", tc.at, open, tc.status, tc.reason, c.Generation)
		}
	}
}

// boxPod is a box pod of the engine's labels created at created, in phase.
func boxPod(name string, created time.Time, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		Namespace: boxPodsTestNamespace, Name: name, UID: types.UID("uid-" + name),
		CreationTimestamp: metav1.Time{Time: created},
		Labels:            map[string]string{managedByLabel: boxManagedBy, componentLabel: boxComponent},
		Status:            corev1.PodStatus{Phase: phase},
	}
}

// TestABoxPodThatFinishedOrNeverStartedIsSwept: in the Company's namespace, a box
// pod that finished more than a day ago (25 hours, not 23), or is still
// Pending fifteen minutes after its creation, is deleted by its UID; a running
// pod, a younger one, one being deleted, and a pod of other labels are left, and
// no finalizer is touched.
//
// Mutation: sweep by creation time alone, sweep running pods, delete a pod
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
	objects := make([]client.Object, 0, len(pods))
	for _, pod := range pods {
		// The other labels' pod is as old as an expired one: only the
		// sweep's selector keeps it.
		if boxPodExpired(pod, now) != slices.Contains(
			[]string{"finished-long-ago", "failed-unstarted", "pending-long", foreign}, pod.Name) {
			t.Errorf("box pod %s expired = %v", pod.Name, boxPodExpired(pod, now))
		}
		objects = append(objects, pod)
	}
	cluster := fakeClient().WithObjects(objects...).Build()
	r := &CompanyReconciler{Client: cluster, APIReader: cluster, Clock: func() time.Time { return now }}
	if err := r.sweepBoxPods(context.Background(), boxPodsTestNamespace, true); err != nil {
		t.Fatal(err)
	}
	left := &corev1.PodList{}
	if err := cluster.List(context.Background(), left, client.InNamespace(boxPodsTestNamespace)); err != nil {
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
		t.Errorf("after the sweep the namespace holds the pods %v, want %v", names, want)
	}
}

// TestTheBoxEngineRoleGrantsTheContractAlone holds the engine's ClusterRole
// to the contract (Crewlet's kubernetes cell: pods, exec into them, the
// pods' metrics, the namespace's quotas, which it only
// lists, and its kept homes' claims, which it never watches or patches), and
// the RoleBinding to one subject: the company's engine ServiceAccount, bound
// in the Company's own namespace alone, owned by the Company.
//
// Mutation: add a verb, a resource or a subresource to the role, or bind
// another subject or namespace, and this fails.
func TestTheBoxEngineRoleGrantsTheContractAlone(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "box-pods", "box_engine_role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	role := &rbacv1.ClusterRole{}
	if err := yaml.UnmarshalStrict(raw, role); err != nil {
		t.Fatal(err)
	}
	const get, list, create, del = "get", "list", "create", "delete"
	want := []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{get, list, "watch", create, del}},
		{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{get, create}},
		{APIGroups: []string{"metrics.k8s.io"}, Resources: []string{"pods"}, Verbs: []string{list}},
		{APIGroups: []string{""}, Resources: []string{"resourcequotas"}, Verbs: []string{list}},
		{APIGroups: []string{""}, Resources: []string{"persistentvolumeclaims"},
			Verbs: []string{get, list, create, "update", del}},
	}
	if role.Name != BoxEngineRole || role.AggregationRule != nil || !equality.Semantic.DeepEqual(role.Rules, want) {
		t.Errorf("ClusterRole %s grants %+v (aggregation %v), want exactly %+v", role.Name, role.Rules, role.AggregationRule, want)
	}

	c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany, UID: "uid-company"}
	binding := boxEngineBinding(c)
	if *binding.Namespace != boxPodsTestNamespace || *binding.Name != BoxEngineRole ||
		*binding.RoleRef.Kind != "ClusterRole" || *binding.RoleRef.Name != BoxEngineRole ||
		*binding.RoleRef.APIGroup != rbacv1.GroupName {
		t.Errorf("the RoleBinding is %s/%s to %s %s", *binding.Namespace, *binding.Name, *binding.RoleRef.Kind, *binding.RoleRef.Name)
	}
	if len(binding.Subjects) != 1 || *binding.Subjects[0].Kind != rbacv1.ServiceAccountKind ||
		*binding.Subjects[0].Name != serviceAccountName(c) || *binding.Subjects[0].Namespace != boxPodsTestNamespace {
		t.Errorf("the RoleBinding binds %+v, want ServiceAccount %s/%s alone", binding.Subjects, boxPodsTestNamespace, serviceAccountName(c))
	}
	if len(binding.OwnerReferences) != 1 || *binding.OwnerReferences[0].UID != c.UID {
		t.Errorf("the RoleBinding is owned by %+v, want the Company alone", binding.OwnerReferences)
	}
}

// TestADeletedCompanyNeverGrantedBoxPodsIsReleasedWithoutTheirRights: a
// manager installed without the box pods rights may not read the box shape;
// a deleted Company the operator never wrote box pods' guards for (no
// BoxesOpen) is released all the same, and one it did is kept until the
// rights let it remove what its engine made.
//
// Mutation: keep a Company on any refusal to read the shape, and every
// deleted Company of such an install is kept forever, which this fails.
func TestADeletedCompanyNeverGrantedBoxPodsIsReleasedWithoutTheirRights(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		granted bool
	}{{"never granted", false}, {"granted", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany, UID: testCompanyUID}
			if tc.granted {
				meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{Type: crewletaiv1alpha1.ConditionBoxesOpen,
					Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonNoLimit})
			}
			cluster := fakeClient().WithObjects(c).WithStatusSubresource(c).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object,
					opts ...client.GetOption) error {
					if key.Name == boxShapeName {
						return apierrors.NewForbidden(corev1.Resource("configmaps"), key.Name, errors.New("no box pods rights"))
					}
					return cl.Get(ctx, key, obj, opts...)
				},
			}).Build()
			r := &CompanyReconciler{Client: cluster, APIReader: cluster, Clock: func() time.Time { return boxPodsTestNow }}
			kept, _, err := r.releaseBoxes(ctx, c)
			if err != nil || kept != tc.granted {
				t.Errorf("releaseBoxes kept the Company %t (%v), want %t", kept, err, tc.granted)
			}
		})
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
		{"one not yet deleting", []boxLeft{held, {name: "Pod box-c"}}, boxPodsWithdrawPoll,
			[]string{"Pod box-c."}, []string{"an administrator"}},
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

// TestARefusedGuardSaysWhatRefusedIt: a guard of the box pods that the API
// server refuses for good holds the pods with its words, a policy webhook's
// among them, which says 400 and no reason, and only a refusal that may be about
// the operator's rights says to install them. One that another try may settle is
// an error, and is tried again.
//
// Mutation: go by the reason of the refusal (apierrors.IsForbidden and
// IsInvalid), or name the rights for each, and this fails.
func TestARefusedGuardSaysWhatRefusedIt(t *testing.T) {
	t.Parallel()
	guard := corev1ac.ConfigMap(boxShapeName, testTenant)
	for name, c := range map[string]struct {
		err             error
		refused, rights bool
	}{
		"a right the operator has not": {answered(http.StatusForbidden, metav1.StatusReasonForbidden), true, true},
		"no role to bind":              {answered(http.StatusNotFound, metav1.StatusReasonNotFound), true, true},
		"a webhook that names no code": {answered(http.StatusBadRequest, ""), true, false},
		"a write that came between":    {answered(http.StatusConflict, metav1.StatusReasonConflict), false, false},
		"a failure of the server's":    {answered(http.StatusInternalServerError, metav1.StatusReasonInternalError), false, false},
	} {
		r := &CompanyReconciler{Client: fakeClient().WithInterceptorFuncs(interceptor.Funcs{
			Apply: func(context.Context, client.WithWatch, runtime.ApplyConfiguration, ...client.ApplyOption) error {
				return c.err
			},
		}).Build()}
		refused, err := r.applyBoxGuard(t.Context(), guard)
		if (refused != "") != c.refused || (err != nil) == c.refused {
			t.Errorf("%s: the guard is refused with %q and %v, want a refusal: %t", name, refused, err, c.refused)
		}
		if strings.Contains(refused, boxPodsRights) != c.rights {
			t.Errorf("%s: %q, want the rights to install named: %t", name, refused, c.rights)
		}
	}
}

// TestTheBoxLimitClockLooksAtEveryLimitedCompany: each tick enqueues every
// Company that sets a box limit, was granted box pods (BoxesOpen) and is not
// being deleted, and none other, until the manager stops.
//
// Mutation: enqueue a Company without a limit, never granted box pods or
// being deleted, or stop after a tick, and this fails.
func TestTheBoxLimitClockLooksAtEveryLimitedCompany(t *testing.T) {
	t.Parallel()
	company := func(name string, limited, granted bool) *crewletaiv1alpha1.Company {
		c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: name}
		if limited {
			c.Spec.BoxLimit.ExpiresAt = &metav1.Time{Time: boxPodsTestNow}
		}
		if granted {
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
				Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonNoLimit,
			})
		}
		return c
	}
	deleting := company("deleting", true, true)
	deleting.Finalizers = []string{"example.com/clock-test"}
	deleting.DeletionTimestamp = &metav1.Time{Time: boxPodsTestNow}
	scheme := runtime.NewScheme()
	if err := crewletaiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		company("limited", true, true),
		company("unlimited", false, true),
		company("no-boxes", true, false),
		deleting,
	).Build()
	r := &CompanyReconciler{Client: reader}
	events := make(chan event.GenericEvent)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.boxLimitClock(time.Millisecond, events)(ctx) }()
	for tick := range 3 {
		select {
		case e := <-events:
			if name := e.Object.GetName(); name != "limited" {
				t.Errorf("tick %d enqueued %s", tick, name)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("tick %d enqueued nothing", tick)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("the clock stopped with %v", err)
	}
}

// limitedCompany is a Company with a box limit of pods (none for nil) that
// expires at expires.
func limitedCompany(pods *int64, expires time.Time) *crewletaiv1alpha1.Company {
	c := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany}
	c.Spec.BoxLimit = crewletaiv1alpha1.BoxLimit{Pods: pods, ExpiresAt: &metav1.Time{Time: expires}}
	return c
}

// TestABoxLimitBoundsTheQuotaUntilItExpires: a current box limit bounds the
// quota's pods, never past the class's; one of no pods, or one past its
// expiresAt, closes the quota; no limit leaves the class's quota as it is.
// The class is never changed.
//
// Mutation: widen the class's pods to the limit's, keep an expired limit
// open, open one of 0 pods, or close the class's ResourceList in place, and
// this fails.
func TestABoxLimitBoundsTheQuotaUntilItExpires(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	later := boxPodsTestNow.Add(5 * time.Minute)
	none := &crewletaiv1alpha1.Company{Namespace: boxPodsTestNamespace, Name: boxPodsTestCompany}
	for _, tc := range []struct {
		name    string
		company *crewletaiv1alpha1.Company
		closed  bool
		reason  string
		quota   string
	}{
		{"no limit", none, false, crewletaiv1alpha1.ReasonNoLimit, "8"},
		{"of some pods", limitedCompany(new(int64(3)), later), false, crewletaiv1alpha1.ReasonWithinLimit, "3"},
		{"of more pods than the class's", limitedCompany(new(int64(20)), later), false,
			crewletaiv1alpha1.ReasonWithinLimit, "8"},
		{"of no pods", limitedCompany(new(int64(0)), later), true, crewletaiv1alpha1.ReasonLimitReached, "0"},
		{"with no pods named", limitedCompany(nil, later), false, crewletaiv1alpha1.ReasonWithinLimit, "8"},
		{"expired", limitedCompany(new(int64(3)), boxPodsTestNow), true, crewletaiv1alpha1.ReasonLimitExpired, "0"},
	} {
		j := judgeBoxLimit(tc.company, class, boxPodsTestNow)
		if j.closed != tc.closed || j.reason != tc.reason {
			t.Errorf("%s: closed %t with %s (%s); want closed %t with %s", tc.name, j.closed, j.reason, j.message,
				tc.closed, tc.reason)
		}
		if q := boxesQuota(class, &j)[corev1.ResourcePods]; q.String() != tc.quota {
			t.Errorf("%s: the quota's pods are %s, want %s (%s)", tc.name, q.String(), tc.quota, j.message)
		}
	}
	closed := &boxLimitJudgement{closed: true}
	if q := boxesQuota(class, closed)[corev1.ResourceRequestsCPU]; q.String() != "4" {
		t.Errorf("a closed quota's requests.cpu became %s", q.String())
	}
	if pods := class.Spec.BoxPods.Quota[corev1.ResourcePods]; pods.String() != "8" {
		t.Errorf("the class's pods became %s", pods.String())
	}
}

// TestABoxLimitsCeilingsReachTheMembers: the notice carries a box limit's
// ceilings as they are and when their figures were read, and as many of
// eight at their widest as the engine's bound on a body holds, saying how
// many more there are.
//
// Mutation: drop a ceiling's figures, or list every ceiling whatever its
// width, and this fails.
func TestABoxLimitsCeilingsReachTheMembers(t *testing.T) {
	t.Parallel()
	class := boxPodsClass()
	c := limitedCompany(new(int64(0)), boxPodsTestNow.Add(time.Minute))
	c.Spec.BoxLimit.Ceilings = []crewletaiv1alpha1.BoxLimitCeiling{
		{Name: "compute", Limit: "40000", Spent: "28000", Committed: "8160", Reached: new(true)},
		{Name: "seats", Limit: "12"},
	}
	c.Spec.BoxLimit.ObservedAt = &metav1.Time{Time: boxPodsTestNow.Add(-time.Minute)}
	j := judgeBoxLimit(c, class, boxPodsTestNow)
	want := "The company's box limit admits no box." + boxesNoticeHeld + " compute: 28000 spent and 8160 committed " +
		"of 40000, reached. seats: limit 12. Figures as of 2026-12-05T09:59:00Z."
	if n := boxesNotice(c, &j); n == nil || n.Body != want ||
		n.Title != "Agent work that needs a box is paused: the box limit admits no box" {
		t.Errorf("the notice is %+v, want the body %q", n, want)
	}

	widest := limitedCompany(new(int64(3)), boxPodsTestNow.Add(-time.Minute))
	figure := "-" + strings.Repeat("9", 19)
	for i := range 8 {
		widest.Spec.BoxLimit.Ceilings = append(widest.Spec.BoxLimit.Ceilings, crewletaiv1alpha1.BoxLimitCeiling{
			Name: fmt.Sprintf("c%d", i) + strings.Repeat("x", 61), Limit: figure, Spent: figure, Committed: figure,
			Reached: new(true),
		})
	}
	widest.Spec.BoxLimit.ObservedAt = &metav1.Time{Time: boxPodsTestNow}
	j = judgeBoxLimit(widest, class, boxPodsTestNow)
	n := boxesNotice(widest, &j)
	switch {
	case n == nil || j.reason != crewletaiv1alpha1.ReasonLimitExpired:
		t.Fatalf("an expired limit (%s) is the notice %+v, want one", j.reason, n)
	case len(n.Body) > engine.MaxNoticeBodyBytes || len(n.Title) > engine.MaxNoticeTitleBytes:
		t.Errorf("the notice's title is %d bytes and its body %d, past the engine's %d and %d", len(n.Title),
			len(n.Body), engine.MaxNoticeTitleBytes, engine.MaxNoticeBodyBytes)
	case !strings.Contains(n.Body, " c0"+strings.Repeat("x", 61)+": ") || !strings.Contains(n.Body, " more ceilings.") ||
		!strings.HasSuffix(n.Body, " Figures as of 2026-12-05T10:00:00Z."):
		t.Errorf("the notice of eight ceilings at their widest says %q, want the first, how many more, and when", n.Body)
	}
}
