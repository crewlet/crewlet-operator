package sandboxd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// TestABoxPodIsSizedAndPlacedByItsAccount holds a box's pod to its account:
// in the account's boxes namespace, under its RuntimeClass, running its
// image, requesting what it is limited to, with no token of the cluster's,
// the agent copied from the service's own image, its home and /tmp volumes
// of its own, and its environment only in a Secret, never the pod's spec.
// And the box reads back from its pod as it was made.
func TestABoxPodIsSizedAndPlacedByItsAccount(t *testing.T) {
	account := testAccount("nimbus", 2)
	account.Settings.RuntimeClassName = "gvisor"
	req := &boxproto.CreateBox{Owner: "fleet/node-0", Turn: "turn-1", Harness: "codex",
		Env: map[string]string{"OPENAI_API_KEY": "sk-secret"}, LeaseSeconds: 960, PausedLeaseSeconds: 2760.5}
	pod := boxPod(account, "box-abc", req, "registry.example.com/crewlet-sandboxd:v1")

	if pod.Namespace != account.Settings.BoxesNamespace || pod.Name != "box-abc" {
		t.Errorf("the box's pod is %s/%s", pod.Namespace, pod.Name)
	}
	if pod.Spec.RuntimeClassName == nil || *pod.Spec.RuntimeClassName != "gvisor" {
		t.Errorf("the box runs under %v, not its account's RuntimeClass", pod.Spec.RuntimeClassName)
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Error("the box mounts a token of the cluster's")
	}
	box := pod.Spec.Containers[0]
	if box.Image != account.Settings.Image || pod.Spec.InitContainers[0].Image != "registry.example.com/crewlet-sandboxd:v1" {
		t.Errorf("the box runs %s with its agent from %s", box.Image, pod.Spec.InitContainers[0].Image)
	}
	for _, r := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory, corev1.ResourceEphemeralStorage} {
		req, lim := box.Resources.Requests[r], box.Resources.Limits[r]
		if req.Cmp(lim) != 0 || req.IsZero() {
			t.Errorf("the box requests %s of %s and is limited to %s", req.String(), r, lim.String())
		}
	}
	data, err := json.Marshal(pod)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sk-secret") {
		t.Error("the run's credential is in the box's pod spec")
	}
	mounts := map[string]bool{}
	for _, m := range box.VolumeMounts {
		mounts[m.MountPath] = true
	}
	for _, path := range []string{boxproto.Home, tmpDir, agentDir, agentState, agentEnvDir} {
		if !mounts[path] {
			t.Errorf("the box mounts nothing at %s", path)
		}
	}

	pod.CreationTimestamp = metav1.NewTime(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	got, ok := boxOf(pod)
	if !ok || got.Box != (boxproto.Box{ID: "box-abc", State: boxproto.StateRunning, Home: boxproto.Home,
		Owner: "fleet/node-0", Turn: "turn-1"}) || got.Lease != 960*time.Second || got.PausedLease != 2760500*time.Millisecond {
		t.Errorf("the box reads back as %+v", got)
	}
	pod.Annotations[stateAnn] = string(boxproto.StatePaused)
	if got, _ := boxOf(pod); got.State != boxproto.StatePaused || got.lease() != got.PausedLease {
		t.Errorf("a paused box reads back as %+v", got)
	}
	now := metav1.Now()
	pod.DeletionTimestamp = &now
	if _, ok := boxOf(pod); ok {
		t.Error("a box on its way out reads as a box")
	}

	secret, err := envSecret(pod.Namespace, pod.Name, req.Env)
	if err != nil {
		t.Fatal(err)
	}
	var env map[string]string
	if err := json.Unmarshal(secret.Data[envKey], &env); err != nil || env["OPENAI_API_KEY"] != "sk-secret" ||
		secret.Name != envSecretName(pod.Name) {
		t.Errorf("the box's environment Secret is %s holding %v", secret.Name, env)
	}
}

// TestABoxThatCannotStartIsToldFromOneThatMayYet holds the reading of a
// starting box's pod: no node with room is at capacity, a pull or a
// container that fails cannot start, and a pod still on its way may.
func TestABoxThatCannotStartIsToldFromOneThatMayYet(t *testing.T) {
	waiting := func(reason string) corev1.ContainerStatus {
		return corev1.ContainerStatus{Name: "box", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}}
	}
	for name, c := range map[string]struct {
		status corev1.PodStatus
		why    string
		failed bool
	}{
		"unschedulable": {status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
		}}}, failed: true},
		"image pull":   {status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{waiting("ImagePullBackOff")}}, why: "ImagePullBackOff", failed: true},
		"creating":     {status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{waiting("ContainerCreating")}}},
		"pending":      {status: corev1.PodStatus{Phase: corev1.PodPending}},
		"init crashed": {status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}}}}, why: "agent ended", failed: true},
	} {
		why, failed := startFailure(&corev1.Pod{Status: c.status})
		if failed != c.failed || !strings.Contains(why, c.why) || (c.why == "" && why != "") {
			t.Errorf("%s: read as %q, failed %v; want %q, %v", name, why, failed, c.why, c.failed)
		}
	}
}

// TestASweepRemovesThePodsOfBoxesThatEndedOnTheirOwn holds Kube to removing
// a box pod that failed or exited, which is no box any more, and leaving a
// running one and a pod that is no box of the service's.
func TestASweepRemovesThePodsOfBoxesThatEndedOnTheirOwn(t *testing.T) {
	account := testAccount("nimbus", 2)
	pod := func(name string, phase corev1.PodPhase) *corev1.Pod {
		p := boxPod(account, name, &boxproto.CreateBox{Owner: "n", Turn: "t", LeaseSeconds: 1, PausedLeaseSeconds: 1}, "img")
		p.Status.Phase = phase
		return p
	}
	other := &corev1.Pod{Namespace: account.Settings.BoxesNamespace, Name: "not-a-box",
		Status: corev1.PodStatus{Phase: corev1.PodFailed}}
	client := fake.NewClientset(pod("box-running", corev1.PodRunning), pod("box-failed", corev1.PodFailed),
		pod("box-exited", corev1.PodSucceeded), other)
	k := &Kube{Client: client}
	ctx := context.Background()
	if err := k.RemoveEnded(ctx, account.Settings.BoxesNamespace); err != nil {
		t.Fatal(err)
	}
	pods, err := client.CoreV1().Pods(account.Settings.BoxesNamespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	left := make([]string, 0, len(pods.Items))
	for i := range pods.Items {
		left = append(left, pods.Items[i].Name)
	}
	slices.Sort(left)
	if !slices.Equal(left, []string{"box-running", "not-a-box"}) {
		t.Errorf("after the sweep the namespace holds %v, want the running box and the pod that is none", left)
	}
	boxes, err := k.Boxes(ctx, account.Settings.BoxesNamespace)
	if err != nil || len(boxes) != 1 || boxes[0].ID != "box-running" {
		t.Errorf("the boxes are %v (%v), want the running one alone", boxes, err)
	}
	if _, err := k.Box(ctx, account.Settings.BoxesNamespace, "not-a-box"); !errors.Is(err, ErrGone) {
		t.Errorf("a pod that is no box of the service's reads as one: %v", err)
	}
}

// TestARemovedBoxKeepsItsQuotaUntilItsContainerStops holds every removal of a
// box pod to a grace of a second: never a force delete, which frees the
// pod's share of the namespace's quota while its container may still run.
//
// Mutation: delete with GracePeriodSeconds 0, and the grace read is 0.
func TestARemovedBoxKeepsItsQuotaUntilItsContainerStops(t *testing.T) {
	account := testAccount("nimbus", 2)
	running := boxPod(account, "box-running", &boxproto.CreateBox{Owner: "n", Turn: "t", LeaseSeconds: 1, PausedLeaseSeconds: 1}, "img")
	ended := running.DeepCopy()
	ended.Name, ended.Status.Phase = "box-ended", corev1.PodFailed
	client := fake.NewClientset(running, ended)
	var graces []string
	client.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		del, _ := action.(k8stesting.DeleteActionImpl)
		grace := "unset"
		if g := del.DeleteOptions.GracePeriodSeconds; g != nil {
			grace = strconv.FormatInt(*g, 10)
		}
		graces = append(graces, del.Name+"="+grace)
		return false, nil, nil
	})
	k := &Kube{Client: client}
	ctx := context.Background()
	if err := k.RemoveBox(ctx, account.Settings.BoxesNamespace, running.Name); err != nil {
		t.Fatal(err)
	}
	if err := k.RemoveEnded(ctx, account.Settings.BoxesNamespace); err != nil {
		t.Fatal(err)
	}
	if want := []string{"box-running=1", "box-ended=1"}; !slices.Equal(graces, want) {
		t.Errorf("the box pods were deleted with graces %v, want %v", graces, want)
	}
}

// TestAReportIsKeptAndRemovedInAConfigMap holds ConfigMapReporter to writing
// a report it reads back whole, with its UID, and to removing it, a report
// already gone being no failure.
func TestAReportIsKeptAndRemovedInAConfigMap(t *testing.T) {
	c := &ConfigMapReporter{Client: fake.NewClientset(), Namespace: "crewlet-sandboxd"}
	ctx := context.Background()
	want := boxaccount.Report{UID: "uid-nimbus", Boxes: 1, MaxBoxes: 2, BoxesMade: 4}
	for range 2 {
		if err := c.Report(ctx, "tenants.nimbus", &want); err != nil {
			t.Fatal(err)
		}
	}
	reports, err := c.Reports(ctx)
	if err != nil || len(reports) != 1 || reports["tenants.nimbus"].UID != want.UID ||
		reports["tenants.nimbus"].BoxesMade != want.BoxesMade {
		t.Errorf("the reports read back as %+v (%v), want %+v", reports, err, want)
	}
	for range 2 {
		if err := c.Remove(ctx, "tenants.nimbus"); err != nil {
			t.Errorf("removing the report: %v", err)
		}
	}
	if reports, err := c.Reports(ctx); err != nil || len(reports) != 0 {
		t.Errorf("after the removal the reports are %+v (%v)", reports, err)
	}
}
