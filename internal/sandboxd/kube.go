package sandboxd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// Kube is the Cluster of a real cluster: a box is a pod in its account's
// boxes namespace, its environment a Secret the pod owns, and an operation
// an exec of the agent through the API server.
type Kube struct {
	Client kubernetes.Interface
	Config *rest.Config
	// AgentImage is the service's own image, whose agent every box runs.
	AgentImage string
	// ReadyWithin bounds how long a box may take to start before the
	// service gives it up: within the minute the engine waits for a create.
	ReadyWithin time.Duration
}

// readyPoll is how often MakeBox reads whether a box has started.
const readyPoll = 500 * time.Millisecond

// boxSelector selects the service's boxes.
var boxSelector = labels.SelectorFromSet(labels.Set{managedByLabel: ManagedBy, BoxLabel: boxValue}).String()

// MakeBox implements Cluster.
func (k *Kube) MakeBox(ctx context.Context, account *boxaccount.Account, id string, req *boxproto.CreateBox) (*Box, error) {
	namespace := account.Settings.BoxesNamespace
	pod, err := k.Client.CoreV1().Pods(namespace).Create(ctx, boxPod(account, id, req, k.AgentImage), metav1.CreateOptions{})
	if apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota") {
		return nil, ErrNoRoom
	}
	if err != nil {
		return nil, fmt.Errorf("creating box %s/%s: %w", namespace, id, err)
	}
	discard := func() { _ = k.RemoveBox(context.WithoutCancel(ctx), namespace, id) }
	secret, err := envSecret(namespace, id, req.Env)
	if err != nil {
		discard()
		return nil, err
	}
	// Owned by the pod, so it goes with the box whoever removes it.
	secret.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID,
	}}
	if _, err := k.Client.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		discard()
		return nil, fmt.Errorf("creating box %s/%s's environment: %w", namespace, id, err)
	}
	box, err := k.awaitStarted(ctx, namespace, id)
	if err != nil {
		discard()
		return nil, err
	}
	return box, nil
}

// awaitStarted waits for box id's container to run: ErrNoRoom where no node
// will take it, an error where it cannot start or does not within
// ReadyWithin.
func (k *Kube) awaitStarted(ctx context.Context, namespace, id string) (*Box, error) {
	ctx, cancel := context.WithTimeout(ctx, k.ReadyWithin)
	defer cancel()
	for {
		pod, err := k.Client.CoreV1().Pods(namespace).Get(ctx, id, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("reading box %s/%s as it starts: %w", namespace, id, err)
		}
		if why, failed := startFailure(pod); failed {
			if why == "" {
				return nil, ErrNoRoom
			}
			return nil, fmt.Errorf("box %s/%s cannot start: %s", namespace, id, why)
		}
		for i := range pod.Status.ContainerStatuses {
			if c := &pod.Status.ContainerStatuses[i]; c.Name == boxContainer && c.State.Running != nil {
				box, ok := boxOf(pod)
				if !ok {
					return nil, ErrGone
				}
				return box, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("box %s/%s did not start within %s", namespace, id, k.ReadyWithin)
		case <-time.After(readyPoll):
		}
	}
}

// startFailure says why pod cannot start, "" with true where no node has
// room for it, which a wait may clear; false while it may yet start.
func startFailure(pod *corev1.Pod) (string, bool) {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason == corev1.PodReasonUnschedulable {
			return "", true
		}
	}
	if pod.Status.Phase == corev1.PodFailed {
		return "its pod failed: " + pod.Status.Reason, true
	}
	for _, statuses := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		for i := range statuses {
			c := &statuses[i]
			if w := c.State.Waiting; w != nil {
				switch w.Reason {
				case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "CreateContainerConfigError", "CreateContainerError":
					return c.Name + ": " + w.Reason, true
				}
			}
			if t := c.State.Terminated; t != nil && (c.Name == boxContainer || t.ExitCode != 0) {
				return fmt.Sprintf("%s ended with exit %d", c.Name, t.ExitCode), true
			}
		}
	}
	return "", false
}

// Box implements Cluster.
func (k *Kube) Box(ctx context.Context, namespace, id string) (*Box, error) {
	pod, err := k.Client.CoreV1().Pods(namespace).Get(ctx, id, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrGone
	}
	if err != nil {
		return nil, err
	}
	box, ok := boxOf(pod)
	if !ok {
		return nil, ErrGone
	}
	return box, nil
}

// Boxes implements Cluster.
func (k *Kube) Boxes(ctx context.Context, namespace string) ([]Box, error) {
	pods, err := k.Client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: boxSelector})
	if err != nil {
		return nil, err
	}
	out := make([]Box, 0, len(pods.Items))
	for i := range pods.Items {
		if box, ok := boxOf(&pods.Items[i]); ok {
			out = append(out, *box)
		}
	}
	return out, nil
}

// RemoveEnded implements Cluster: a pod that failed or exited is a box
// gone to the protocol (boxOf), and would otherwise stay for the
// namespace's life.
func (k *Kube) RemoveEnded(ctx context.Context, namespace string) error {
	pods, err := k.Client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: boxSelector})
	if err != nil {
		return err
	}
	var failed []error
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.DeletionTimestamp == nil && (p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded) {
			failed = append(failed, k.RemoveBox(ctx, namespace, p.Name))
		}
	}
	return errors.Join(failed...)
}

// removeGrace is the grace a removed box's processes have. Never 0: a pod
// deleted with no grace is gone from the API server, and its share of the
// namespace's quota free, while its container may still run.
const removeGrace int64 = 1

// RemoveBox implements Cluster: within removeGrace, since a box's files go
// with it.
func (k *Kube) RemoveBox(ctx context.Context, namespace, id string) error {
	err := k.Client.CoreV1().Pods(namespace).Delete(ctx, id, metav1.DeleteOptions{GracePeriodSeconds: new(removeGrace)})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// SetState implements Cluster.
func (k *Kube) SetState(ctx context.Context, namespace, id string, state boxproto.BoxState) error {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{stateAnn: string(state)}}})
	if err != nil {
		return err
	}
	_, err = k.Client.CoreV1().Pods(namespace).Patch(ctx, id, types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return ErrGone
	}
	return err
}

// Run implements Cluster: an exec of the agent in the box's container, over
// a WebSocket to the API server, or SPDY where the API server takes none.
func (k *Kube) Run(ctx context.Context, namespace, id string, stdin io.Reader, stdout io.Writer) error {
	req := k.Client.CoreV1().RESTClient().Post().Resource("pods").Namespace(namespace).Name(id).
		SubResource("exec").VersionedParams(&corev1.PodExecOptions{
		Container: boxContainer, Command: agentCommand, Stdin: true, Stdout: true, Stderr: true,
	}, scheme.ParameterCodec)
	websocket, err := remotecommand.NewWebSocketExecutor(k.Config, "GET", req.URL().String())
	if err != nil {
		return err
	}
	spdy, err := remotecommand.NewSPDYExecutor(k.Config, "POST", req.URL())
	if err != nil {
		return err
	}
	exec, err := remotecommand.NewFallbackExecutor(websocket, spdy, func(err error) bool {
		return !errors.Is(err, context.Canceled)
	})
	if err != nil {
		return err
	}
	var stderr tally
	err = exec.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: &stderr})
	if err != nil {
		return fmt.Errorf("the agent in box %s/%s: %w (%d bytes on its stderr)", namespace, id, err, stderr)
	}
	return nil
}

// tally counts what is written to it and keeps none of it: code in a box runs
// as its agent's user and may write anything to the agent's stderr, which
// must neither grow the service's memory nor reach its logs.
type tally int64

func (t *tally) Write(p []byte) (int, error) {
	*t += tally(len(p))
	return len(p), nil
}

// ReportLabel marks the ConfigMap holding an account's report in the
// service's namespace, named as the account.
const ReportLabel = "crewlet.ai/box-service-report"

// ReportKey is the report's key in its ConfigMap, as JSON.
const ReportKey = "report.json"

// ConfigMapReporter keeps each account's report in a ConfigMap of the
// service's namespace, named as the account's Secret.
type ConfigMapReporter struct {
	Client    kubernetes.Interface
	Namespace string
}

// Reports implements Reporter.
func (c *ConfigMapReporter) Reports(ctx context.Context) (map[string]Report, error) {
	list, err := c.Client.CoreV1().ConfigMaps(c.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(labels.Set{ReportLabel: boxValue}).String(),
	})
	if err != nil {
		return nil, err
	}
	out := map[string]Report{}
	for i := range list.Items {
		var r Report
		if json.Unmarshal([]byte(list.Items[i].Data[ReportKey]), &r) == nil {
			out[list.Items[i].Name] = r
		}
	}
	return out, nil
}

// Remove implements Reporter.
func (c *ConfigMapReporter) Remove(ctx context.Context, account string) error {
	err := c.Client.CoreV1().ConfigMaps(c.Namespace).Delete(ctx, account, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// Report implements Reporter.
func (c *ConfigMapReporter) Report(ctx context.Context, account string, r *Report) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	cm := &corev1.ConfigMap{
		Namespace: c.Namespace, Name: account,
		Labels: map[string]string{managedByLabel: ManagedBy, ReportLabel: boxValue},
		Data:   map[string]string{ReportKey: string(data)},
	}
	_, err = c.Client.CoreV1().ConfigMaps(c.Namespace).Update(ctx, cm, metav1.UpdateOptions{})
	if apierrors.IsNotFound(err) {
		_, err = c.Client.CoreV1().ConfigMaps(c.Namespace).Create(ctx, cm, metav1.CreateOptions{})
	}
	return err
}
