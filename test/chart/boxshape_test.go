package chart_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// The policies that hold every pod and Secret a company's engine creates to
// its class's box shape, and give every box pod its disk, as the chart names
// them for release crewlet-operator and config/box-pods names them, and what
// the first says of each rule.
const (
	boxPodsPolicy    = release + "-box-pods"
	boxDiskPolicy    = release + "-box-disk"
	ruleBoxLabels    = "a pod a company's engine creates, or one with a box's name, is a box pod"
	ruleBoxName      = "a box pod is named box- and 12 hexadecimal digits"
	ruleRuntimeClass = "a box pod runs under the class's RuntimeClass"
	ruleNodeName     = "so it names no node (spec.nodeName)"
	ruleNodeSelector = "a box pod's nodeSelector holds the class's"
	ruleTolerations  = "a box pod tolerates only the taints the class's tolerations name"
	ruleDeadline     = "a box pod's activeDeadlineSeconds is set, and at most the class's maxRunSeconds"
	ruleGrace        = "a box pod's terminationGracePeriodSeconds is at most 30"
	ruleFinalizers   = "a box pod carries no finalizers"
	ruleImage        = "every container of a box pod, init containers included, runs the class's image"
	ruleAccount      = "a box pod runs as its namespace's default ServiceAccount"
	ruleVolumes      = "a box pod's volumes are emptyDir volumes, the Secret of its own name alone, and as its home"
	ruleEnv          = "a box pod takes no environment from a Secret, a ConfigMap or a file"
	ruleHost         = "a box pod shares none of the node's namespaces"
	rulePrivileged   = "a box pod's containers are not privileged and may not escalate"
	ruleCapabilities = "a box pod's containers drop ALL capabilities"
	ruleRoot         = "a box pod runs as a user that is not root"
	ruleSeccomp      = "a box pod's containers run under a seccomp profile"
	ruleHostPorts    = "a box pod opens no host port"
	rulePriority     = "a box pod takes neither system priority class"
	ruleAffinity     = "a box pod sets no pod affinity or anti-affinity"
	ruleLimits       = "every container of a box pod is limited within the class's ceiling"
	ruleDeletes      = "a company's engine deletes box pods alone"
	ruleSecret       = "a Secret a company's engine creates is a box's"
)

// The kind of an admission policy, validating or mutating.
const (
	policyKind         = "ValidatingAdmissionPolicy"
	mutatingPolicyKind = "MutatingAdmissionPolicy"
)

// The box shape of the policy specs' class: its node pool's label and taint,
// and the label a RuntimeClass's own scheduling adds.
const (
	boxPool        = "example.com/pool"
	poolBoxes      = "boxes"
	boxPoolTaint   = "example.com/boxes"
	runtimeNodeKey = "sandbox.example.com/runtime"
	runtimeGVisor  = "gvisor"
	notReadyTaint  = "node.kubernetes.io/not-ready"
	// A taint no box tolerates.
	controlPlaneTaint = "node-role.kubernetes.io/control-plane"
	boxRunSeconds     = 3600
)

// What the engine names in a box pod: the crewlet.ai/box-for of a run's box,
// and the volume its Secret is mounted from.
const (
	boxForRun = "run"
	runVolume = "run"
)

// The box a spec makes, another of the engine's names, a Secret of the
// company's that no box may mount, and the case of a name the engine does
// not give.
const (
	boxName         = "box-0123456789ab"
	otherBoxName    = "box-0123456789ac"
	keyringSecret   = "acme-keyring"
	caseAnotherName = "of another name"
)

// boxClass is an EngineClass with box pods of runtimeClass, as the API holds
// them: an image by digest, a node pool by label and taint, a size, and an
// hour's hard limit.
func boxClass(runtimeClass string) *crewletv1alpha1.EngineClass {
	return &crewletv1alpha1.EngineClass{Spec: crewletv1alpha1.EngineClassSpec{
		BoxPods: crewletv1alpha1.BoxPodsSettings{
			Image:            "registry.example.com/crewlet-box@sha256:" + strings.Repeat("c", 64),
			RuntimeClassName: runtimeClass,
			NodeSelector:     map[string]string{boxPool: poolBoxes},
			Tolerations: []crewletv1alpha1.BoxPodToleration{{
				Key: boxPoolTaint, Operator: crewletv1alpha1.BoxPodTolerationEqual, Value: "yes",
				Effect: crewletv1alpha1.BoxPodTaintEffect(corev1.TaintEffectNoSchedule),
			}},
			Size: crewletv1alpha1.BoxPodSize{
				Default: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("125m"), corev1.ResourceMemory: resource.MustParse("1Gi"),
				},
				Ceiling: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi"),
				},
			},
			MaxRunSeconds: boxRunSeconds,
		},
	}}
}

// enginePod is a box pod as the engine makes one for class in ns, field for
// field as crewlet's internal/sandbox/kube.go, (*KubeBoxes).pod, writes it at
// the crewlet version the operator reads (internal/render/mirror_test.go);
// mutate makes it what a subverted engine, or anyone else, would ask for.
func enginePod(ns, name string, class *crewletv1alpha1.EngineClass, mutate ...func(*corev1.Pod)) *corev1.Pod {
	s := &class.Spec.BoxPods
	user, deadline, grace, mode := int64(10001), int64(s.MaxRunSeconds), int64(10), int32(0o440)
	const home = "/home/user"
	tolerations := make([]corev1.Toleration, 0, len(s.Tolerations))
	for _, t := range s.Tolerations {
		tolerations = append(tolerations, corev1.Toleration{Key: t.Key, Operator: corev1.TolerationOperator(t.Operator),
			Value: t.Value, Effect: corev1.TaintEffect(t.Effect)})
	}
	empty := func(name string) corev1.Volume {
		return corev1.Volume{Name: name, EmptyDir: &corev1.EmptyDirVolumeSource{}}
	}
	quantities := func(cpu, memory string) corev1.ResourceList {
		return corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory),
		}
	}
	p := &corev1.Pod{
		Namespace: ns, Name: name,
		Labels: map[string]string{labelManagedBy: boxManagedBy, labelComponent: boxComponent,
			"crewlet.ai/box-owner": "5d41402abc4b2a76b9719d911017c592", "crewlet.ai/box-for": boxForRun},
		Annotations: map[string]string{"crewlet.ai/box-owner": "node-a", "crewlet.ai/box-turn": "turn-1",
			"crewlet.ai/box-seat": "6f1c2b0e-5d4a-4f3b-9c8e-7a2d1e0f4b5c"},
		Spec: corev1.PodSpec{
			RuntimeClassName: new(s.RuntimeClassName), NodeSelector: maps.Clone(s.NodeSelector), Tolerations: tolerations,
			ActiveDeadlineSeconds: &deadline, RestartPolicy: corev1.RestartPolicyNever,
			AutomountServiceAccountToken: new(false), EnableServiceLinks: new(false), ShareProcessNamespace: new(true),
			TerminationGracePeriodSeconds: &grace,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true), RunAsUser: &user, RunAsGroup: &user, FSGroup: &user,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name: "box", Image: s.Image, Command: []string{"sleep", strconv.FormatInt(int64(s.MaxRunSeconds), 10)},
				Env: []corev1.EnvVar{{Name: "HOME", Value: home}},
				Resources: corev1.ResourceRequirements{
					Requests: quantities("125m", "1024Mi"), Limits: quantities("2000m", "4096Mi"),
				},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: new(false), ReadOnlyRootFilesystem: new(true),
					Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
				VolumeMounts: []corev1.VolumeMount{
					{Name: runVolume, MountPath: "/run/crewlet/box", ReadOnly: true},
					{Name: "home", MountPath: home},
					{Name: "tmp", MountPath: "/tmp"},
					{Name: "state", MountPath: "/var/lib/crewlet"},
				},
			}},
			Volumes: []corev1.Volume{
				{Name: runVolume, Secret: &corev1.SecretVolumeSource{SecretName: name, DefaultMode: &mode}},
				empty("home"), empty("tmp"), empty("state"),
			},
		},
	}
	for _, m := range mutate {
		m(p)
	}
	return p
}

// engineSecret is the Secret the engine makes for its box pod, as
// (*KubeBoxes).start writes it: named as the pod, labelled as it, Opaque,
// immutable and owned by it; mutate makes it what a subverted engine would
// ask for.
func engineSecret(pod *corev1.Pod, mutate ...func(*corev1.Secret)) *corev1.Secret {
	s := &corev1.Secret{
		Namespace: pod.Namespace, Name: pod.Name, Labels: maps.Clone(pod.Labels),
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}},
		Type:            corev1.SecretTypeOpaque, Immutable: new(true),
		Data: map[string][]byte{"run": []byte("run-token")},
	}
	for _, m := range mutate {
		m(s)
	}
	return s
}

// runtimeClass creates, as the cluster's administrator, the RuntimeClass
// name, whose scheduling places its pods by runtimeNodeKey and tolerates
// tolerations, as a sandboxed runtime's often does.
func runtimeClass(t *testing.T, name string, tolerations ...corev1.Toleration) {
	t.Helper()
	rc := &nodev1.RuntimeClass{Name: name, Handler: "runsc", Scheduling: &nodev1.Scheduling{
		NodeSelector: map[string]string{runtimeNodeKey: runtimeGVisor}, Tolerations: tolerations,
	}}
	if err := admin.Create(ctx, rc); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Delete(ctx, rc) })
}

// boxShapeIn writes, as writer, the box shape of class for company acme's
// engine into ns as the operator does: render.BoxShape's data, the
// operator's encoding the policies read.
func boxShapeIn(
	t *testing.T, writer client.Client, ns string, class *crewletv1alpha1.EngineClass,
) *corev1.ConfigMap {
	t.Helper()
	shape := &corev1.ConfigMap{
		Namespace: ns, Name: render.BoxShapeName, Labels: managedBy,
		Data: render.BoxShape(class, engineAccount, render.KeepsHomes(&class.Spec.BoxPods)),
	}
	if err := writer.Create(ctx, shape); err != nil {
		t.Fatal(err)
	}
	return shape
}

// awaitRule retries create until the box pods policy refuses it with want:
// the API server compiles the policy and learns of its parameters in the
// background, and lets every pod by until it has them. A pod it admits
// meanwhile is deleted.
func awaitRule(t *testing.T, pod *corev1.Pod, want string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := admin.Create(ctx, pod.DeepCopy())
		if err != nil && strings.Contains(err.Error(), want) {
			return
		}
		if err == nil {
			_ = admin.Delete(ctx, pod)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the box pods policy never refused with %q; last answer: %v", want, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// awaitDisk retries creating pod as writer until the disk policy has given
// it its disk and the box pods policy admitted it, and returns it as
// admitted: until the API server has the shape, the one lets the pod by
// without a disk and the other then refuses it for want of one. A pod
// admitted without its disk is deleted.
func awaitDisk(t *testing.T, writer client.Client, pod *corev1.Pod) *corev1.Pod {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		created := pod.DeepCopy()
		err := writer.Create(ctx, created)
		if err == nil {
			if _, disk := created.Spec.Containers[0].Resources.Limits[corev1.ResourceEphemeralStorage]; disk {
				return created
			}
			_ = admin.Delete(ctx, created)
		}
		if (err != nil && !strings.Contains(err.Error(), ruleLimits)) || time.Now().After(deadline) {
			t.Fatalf("the box pod was never given its disk and admitted; last answer: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// admitted creates pod and expects it admitted, then removes it.
func admitted(t *testing.T, pod *corev1.Pod) *corev1.Pod {
	t.Helper()
	expect(t, admin.Create(ctx, pod), "")
	got := &corev1.Pod{}
	if err := admin.Get(ctx, client.ObjectKeyFromObject(pod), got); err != nil {
		t.Fatal(err)
	}
	if err := admin.Delete(ctx, got); err != nil {
		t.Fatal(err)
	}
	return got
}

// policyObjects reads the objects named name, an admission policy and its
// binding, out of a stream of YAML documents, by kind.
func policyObjects(t *testing.T, data []byte, name string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	for {
		doc, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(doc)) == "" {
			continue
		}
		obj := &unstructured.Unstructured{}
		if err := utilyaml.Unmarshal(doc, &obj.Object); err != nil {
			t.Fatal(err)
		}
		if obj.GetName() == name {
			out[obj.GetKind()] = obj.Object
		}
	}
}

// TestBoxPodsTakeTheClassShape creates pods with the box labels in a
// company's namespace, as the cluster's administrator, whom the policy holds
// as it holds the engine: the pod the engine makes is admitted, and one that
// differs from it by one field the class's shape fixes is refused, each with
// the rule it breaks. A pod without the box labels, which the engine may not
// create, is not the policy's, and nor is a namespace without the shape.
//
// Mutation: drop any one of the policy's validations, or exempt the
// cluster's administrators, and the case of that rule is admitted.
func TestBoxPodsTakeTheClassShape(t *testing.T) {
	ns := namespace(t, "bx-"+tenantName, nil).Name
	unshaped := namespace(t, "bx-unshaped", nil).Name
	runtimeClass(t, "bx-gvisor")
	class := boxClass("bx-gvisor")
	boxShapeIn(t, as(t, managerUser), ns, class)
	if err := admin.Create(ctx, &corev1.ServiceAccount{Namespace: ns, Name: "box-runner"}); err != nil {
		t.Fatal(err)
	}
	if err := admin.Create(ctx, &corev1.Secret{Namespace: ns, Name: keyringSecret}); err != nil {
		t.Fatal(err)
	}

	pod := func(mutate ...func(*corev1.Pod)) *corev1.Pod {
		return enginePod(ns, boxName, class, mutate...)
	}
	awaitRule(t, pod(func(p *corev1.Pod) { p.Spec.RuntimeClassName = nil }), ruleRuntimeClass)
	if err := admin.Delete(ctx, awaitDisk(t, admin, pod())); err != nil {
		t.Fatal(err)
	}

	t.Run("admits the engine's box pod", func(t *testing.T) {
		got := admitted(t, pod())
		t.Logf("as admitted: serviceAccountName %q, tolerations %+v, nodeSelector %v",
			got.Spec.ServiceAccountName, got.Spec.Tolerations, got.Spec.NodeSelector)
	})
	t.Run("admits the node selector and the node-lifecycle tolerations admission adds", func(t *testing.T) {
		admitted(t, pod(func(p *corev1.Pod) {
			p.Spec.NodeSelector[runtimeNodeKey] = runtimeGVisor
			for _, key := range []string{notReadyTaint, "node.kubernetes.io/unreachable"} {
				p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Key: key,
					Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: new(int64(300))})
			}
		}))
	})
	t.Run("admits the box pod as the default ServiceAccount, named", func(t *testing.T) {
		// What the ServiceAccount admission plugin, which this API server
		// does not run, makes of the engine's pod.
		admitted(t, pod(func(p *corev1.Pod) { p.Spec.ServiceAccountName = defaultSA }))
	})
	t.Run("admits the box pod of a class that names no nodes or tolerations", func(t *testing.T) {
		minimal := boxClass("bx-gvisor")
		minimal.Spec.BoxPods.NodeSelector, minimal.Spec.BoxPods.Tolerations = nil, nil
		bare := namespace(t, "bx-minimal", nil).Name
		boxShapeIn(t, admin, bare, minimal)
		if err := admin.Delete(ctx, awaitDisk(t, admin, enginePod(bare, otherBoxName, minimal))); err != nil {
			t.Fatal(err)
		}
	})

	otherImage := "registry.example.com/crewlet-box@sha256:" + strings.Repeat("d", 64)
	// Pods of any namespace, by a label, as a probe of where they run.
	otherPods := corev1.PodAffinityTerm{
		LabelSelector:     &metav1.LabelSelector{MatchLabels: map[string]string{"app": "payments"}},
		NamespaceSelector: &metav1.LabelSelector{}, TopologyKey: corev1.LabelHostname,
	}
	box := func(p *corev1.Pod) *corev1.SecurityContext { return p.Spec.Containers[0].SecurityContext }
	for name, c := range map[string]struct {
		mutate func(*corev1.Pod)
		want   string
	}{
		caseAnotherName: {func(p *corev1.Pod) {
			p.Name = "worker"
			p.Spec.Volumes[0].Secret.SecretName = p.Name
		}, ruleBoxName},
		"under another RuntimeClass": {func(p *corev1.Pod) { p.Spec.RuntimeClassName = nil }, ruleRuntimeClass},
		"on a node of its choosing":  {func(p *corev1.Pod) { p.Spec.NodeName = "node-1" }, ruleNodeName},
		"off the class's nodes":      {func(p *corev1.Pod) { p.Spec.NodeSelector = nil }, ruleNodeSelector},
		"on another pool":            {func(p *corev1.Pod) { p.Spec.NodeSelector[boxPool] = "engines" }, ruleNodeSelector},
		"tolerating a taint the class does not": {func(p *corev1.Pod) {
			p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Key: controlPlaneTaint,
				Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule})
		}, controlPlaneTaint + "|Exists||NoSchedule"},
		"tolerating every taint": {func(p *corev1.Pod) {
			p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Operator: corev1.TolerationOpExists})
		}, "|Exists||"},
		"tolerating a not-ready node's NoSchedule": {func(p *corev1.Pod) {
			p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Key: notReadyTaint,
				Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule})
		}, notReadyTaint + "|Exists||NoSchedule"},
		"tolerating a not-ready node by value": {func(p *corev1.Pod) {
			p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Key: notReadyTaint,
				Operator: corev1.TolerationOpEqual, Value: "yes", Effect: corev1.TaintEffectNoExecute,
				TolerationSeconds: new(int64(300))})
		}, ruleTolerations},
		"without a hard limit": {func(p *corev1.Pod) { p.Spec.ActiveDeadlineSeconds = nil }, ruleDeadline},
		"past the class's limit": {func(p *corev1.Pod) {
			p.Spec.ActiveDeadlineSeconds = new(int64(boxRunSeconds + 1))
		}, ruleDeadline},
		"with a finalizer": {func(p *corev1.Pod) {
			p.Finalizers = []string{"example.com/hold"}
		}, ruleFinalizers},
		"with a grace period that outlasts its hard limit": {func(p *corev1.Pod) {
			p.Spec.TerminationGracePeriodSeconds = new(int64(1000000000))
		}, ruleGrace},
		"at the node-critical priority": {func(p *corev1.Pod) {
			p.Spec.PriorityClassName = "system-node-critical"
		}, rulePriority},
		"at the cluster-critical priority": {func(p *corev1.Pod) {
			p.Spec.PriorityClassName = "system-cluster-critical"
		}, rulePriority},
		"placed by other pods": {func(p *corev1.Pod) {
			p.Spec.Affinity = &corev1.Affinity{PodAffinity: &corev1.PodAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{otherPods},
			}}
		}, ruleAffinity},
		"placed away from other pods": {func(p *corev1.Pod) {
			p.Spec.Affinity = &corev1.Affinity{PodAntiAffinity: &corev1.PodAntiAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{otherPods},
			}}
		}, ruleAffinity},
		"of another image": {func(p *corev1.Pod) { p.Spec.Containers[0].Image = otherImage }, ruleImage},
		"with an init container of another image": {func(p *corev1.Pod) {
			init := p.Spec.Containers[0]
			init.Name, init.Image = "init", otherImage
			p.Spec.InitContainers = []corev1.Container{init}
		}, ruleImage},
		"as another ServiceAccount": {func(p *corev1.Pod) { p.Spec.ServiceAccountName = "box-runner" }, ruleAccount},
		"with the ServiceAccount's token mounted": {func(p *corev1.Pod) {
			p.Spec.AutomountServiceAccountToken = new(true)
		}, ruleAccount},
		"with a projected ServiceAccount token": {func(p *corev1.Pod) {
			// Named, as the ServiceAccount admission plugin names it, so the
			// API server's own validation lets the token through.
			p.Spec.ServiceAccountName = defaultSA
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "sa-token",
				Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{
					ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "sa-token"},
				}}},
			})
		}, ruleVolumes},
		"with another Secret mounted": {func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "mounted",
				Secret: &corev1.SecretVolumeSource{SecretName: keyringSecret}})
		}, ruleVolumes},
		"with another box's Secret mounted": {func(p *corev1.Pod) {
			p.Spec.Volumes[0].Secret.SecretName = otherBoxName
		}, ruleVolumes},
		"with a projected Secret": {func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "mounted",
				Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{
					Secret: &corev1.SecretProjection{Name: keyringSecret},
				}}},
			})
		}, ruleVolumes},
		"with a host path": {func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "host",
				HostPath: &corev1.HostPathVolumeSource{Path: "/"}})
		}, ruleVolumes},
		"with a Secret's environment": {func(p *corev1.Pod) {
			p.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{Name: keyringSecret}}}
		}, ruleEnv},
		"with a ConfigMap's environment": {func(p *corev1.Pod) {
			p.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{
				ConfigMapRef: &corev1.ConfigMapEnvSource{Name: render.BoxShapeName},
			}}
		}, ruleEnv},
		"with a variable from a Secret's key": {func(p *corev1.Pod) {
			p.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "KEY", ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{Name: keyringSecret, Key: "key"},
			}}}
		}, ruleEnv},
		"on the node's network": {func(p *corev1.Pod) { p.Spec.HostNetwork = true }, ruleHost},
		"in the node's PIDs": {func(p *corev1.Pod) {
			// The API server refuses a shared process namespace beside it.
			p.Spec.HostPID, p.Spec.ShareProcessNamespace = true, nil
		}, ruleHost},
		"in the node's IPC": {func(p *corev1.Pod) { p.Spec.HostIPC = true }, ruleHost},
		"privileged": {func(p *corev1.Pod) {
			// The API server refuses a privileged container that may not
			// escalate.
			box(p).Privileged, box(p).AllowPrivilegeEscalation = new(true), nil
		}, rulePrivileged},
		"that may escalate":        {func(p *corev1.Pod) { box(p).AllowPrivilegeEscalation = nil }, rulePrivileged},
		"keeping its capabilities": {func(p *corev1.Pod) { box(p).Capabilities = nil }, ruleCapabilities},
		"adding a capability": {func(p *corev1.Pod) {
			box(p).Capabilities.Add = []corev1.Capability{"NET_RAW"}
		}, ruleCapabilities},
		"as root": {func(p *corev1.Pod) { box(p).RunAsUser = new(int64(0)) }, ruleRoot},
		"that may run as root": {func(p *corev1.Pod) {
			p.Spec.SecurityContext.RunAsNonRoot = nil
		}, ruleRoot},
		"unconfined by seccomp": {func(p *corev1.Pod) {
			box(p).SeccompProfile = &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}
		}, ruleSeccomp},
		"on a host port": {func(p *corev1.Pod) {
			p.Spec.Containers[0].Ports = []corev1.ContainerPort{{ContainerPort: 8080, HostPort: 8080}}
		}, ruleHostPorts},
		"with a sysctl": {func(p *corev1.Pod) {
			p.Spec.SecurityContext.Sysctls = []corev1.Sysctl{{Name: "kernel.shm_rmid_forced", Value: "0"}}
		}, ruleHostPorts},
		"past the class's CPU": {func(p *corev1.Pod) {
			p.Spec.Containers[0].Resources.Limits[corev1.ResourceCPU] = resource.MustParse("2001m")
		}, ruleLimits},
		"past the class's memory": {func(p *corev1.Pod) {
			p.Spec.Containers[0].Resources.Limits[corev1.ResourceMemory] = resource.MustParse("5Gi")
		}, ruleLimits},
		"without a CPU limit": {func(p *corev1.Pod) {
			delete(p.Spec.Containers[0].Resources.Limits, corev1.ResourceCPU)
		}, ruleLimits},
		"with an init container the disk policy leaves without a disk": {func(p *corev1.Pod) {
			init := p.Spec.Containers[0]
			init.Name = "init"
			p.Spec.InitContainers = []corev1.Container{init}
		}, ruleLimits},
	} {
		t.Run("refuses a box pod "+name, func(t *testing.T) {
			expect(t, admin.Create(ctx, pod(c.mutate)), c.want)
		})
	}

	t.Run("leaves a pod without the box labels alone", func(t *testing.T) {
		got := admitted(t, enginePod(ns, "anything", class, func(p *corev1.Pod) {
			p.Labels, p.Spec.RuntimeClassName, p.Spec.NodeSelector = nil, nil, nil
			p.Spec.Tolerations, p.Spec.ActiveDeadlineSeconds = nil, nil
			p.Spec.Containers[0].Image = otherImage
		}))
		if _, disk := got.Spec.Containers[0].Resources.Limits[corev1.ResourceEphemeralStorage]; disk {
			t.Error("the disk policy gave a pod without the box labels a disk")
		}
	})
	t.Run("leaves a namespace without the shape alone", func(t *testing.T) {
		admitted(t, enginePod(unshaped, boxName, class, func(p *corev1.Pod) {
			p.Spec.RuntimeClassName = nil
			p.Spec.Containers[0].Image = otherImage
		}))
	})
}

// TestTheEnginesPodsAndSecretsAreBoxes binds the box engine role to a
// company's engine as the operator does and acts as the engine: its box pod
// is given the class's disk and admitted, and so is the Secret it makes for
// it; any other pod or Secret it creates is refused, and so is a delete of
// a pod that is not a box.
//
// Mutation: hold only pods with the box labels, as the policy did when the
// boxes had a namespace of their own, and the engine runs any pod unlabelled.
func TestTheEnginesPodsAndSecretsAreBoxes(t *testing.T) {
	ns := namespace(t, "bk-"+tenantName, nil).Name
	runtimeClass(t, "bk-gvisor")
	class := boxClass("bk-gvisor")
	boxShapeIn(t, as(t, managerUser), ns, class)
	engine := bindBoxEngine(t, ns)

	created := awaitDisk(t, engine, enginePod(ns, boxName, class))
	t.Run("gives the engine's box pod the default disk", func(t *testing.T) {
		resources := created.Spec.Containers[0].Resources
		for name, c := range map[string]struct {
			got  resource.Quantity
			want string
		}{
			"request": {resources.Requests[corev1.ResourceEphemeralStorage], "2Gi"},
			"limit":   {resources.Limits[corev1.ResourceEphemeralStorage], "10Gi"},
		} {
			if c.got.Cmp(resource.MustParse(c.want)) != 0 {
				t.Errorf("the box pod's ephemeral-storage %s is %s, want %s", name, c.got.String(), c.want)
			}
		}
	})
	t.Run("admits the engine's Secret for its box pod", func(t *testing.T) {
		expect(t, engine.Create(ctx, engineSecret(created)), "")
	})
	for name, mutate := range map[string]func(*corev1.Secret){
		caseAnotherName:   func(s *corev1.Secret) { s.Name = keyringSecret },
		"unlabelled":      func(s *corev1.Secret) { s.Labels = nil },
		"of another type": func(s *corev1.Secret) { s.Type = "example.com/token" },
		"that is mutable": func(s *corev1.Secret) { s.Immutable = nil },
		"owned by nothing": func(s *corev1.Secret) {
			s.OwnerReferences = nil
		},
		"owned by another pod": func(s *corev1.Secret) {
			s.Name = otherBoxName
		},
		"owned by something besides its pod": func(s *corev1.Secret) {
			s.OwnerReferences = append(s.OwnerReferences, metav1.OwnerReference{
				APIVersion: "v1", Kind: "ConfigMap", Name: render.BoxShapeName, UID: created.UID})
		},
	} {
		t.Run("refuses the engine a Secret "+name, func(t *testing.T) {
			expect(t, engine.Create(ctx, engineSecret(created, mutate)), ruleSecret)
		})
	}
	for name, c := range map[string]struct {
		mutate func(*corev1.Pod)
		want   string
	}{
		"without the box labels": {func(p *corev1.Pod) {
			delete(p.Labels, labelManagedBy)
			delete(p.Labels, labelComponent)
		}, ruleBoxLabels},
		caseAnotherName: {func(p *corev1.Pod) {
			p.Name = "acme-data-1"
			p.Spec.Volumes[0].Secret.SecretName = p.Name
		}, ruleBoxName},
		"that mounts another Secret": {func(p *corev1.Pod) {
			p.Spec.Volumes[0].Secret.SecretName = keyringSecret
		}, ruleVolumes},
		"with a Secret's environment": {func(p *corev1.Pod) {
			p.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{Name: keyringSecret}}}
		}, ruleEnv},
	} {
		t.Run("refuses the engine a pod "+name, func(t *testing.T) {
			expect(t, engine.Create(ctx, enginePod(ns, otherBoxName, class, c.mutate)), c.want)
		})
	}
	t.Run("refuses the engine the delete of a pod that is not a box", func(t *testing.T) {
		theirs := enginePod(ns, "acme-data-0", class, func(p *corev1.Pod) { p.Labels = nil })
		if err := admin.Create(ctx, theirs); err != nil {
			t.Fatal(err)
		}
		expect(t, engine.Delete(ctx, theirs), ruleDeletes)
	})
	t.Run("lets the engine delete its box pod", func(t *testing.T) {
		expect(t, engine.Delete(ctx, created), "")
	})
}

// TestTheClassSizesTheBoxDisk gives a box pod the ephemeral-storage of the
// class's size, whatever the pod asked for, and leaves every other pod of
// the namespace as it is.
//
// Mutation: map the disk policy over a pod's limits alone, and the box asks
// the scheduler for no disk.
func TestTheClassSizesTheBoxDisk(t *testing.T) {
	ns := namespace(t, "bd-"+tenantName, nil).Name
	runtimeClass(t, "bd-gvisor")
	class := boxClass("bd-gvisor")
	class.Spec.BoxPods.Size.Default[corev1.ResourceEphemeralStorage] = resource.MustParse("1Gi")
	class.Spec.BoxPods.Size.Ceiling[corev1.ResourceEphemeralStorage] = resource.MustParse("5Gi")
	boxShapeIn(t, admin, ns, class)

	got := awaitDisk(t, admin, enginePod(ns, boxName, class, func(p *corev1.Pod) {
		p.Spec.Containers[0].Resources.Limits[corev1.ResourceEphemeralStorage] = resource.MustParse("50Gi")
	}))
	resources := got.Spec.Containers[0].Resources
	if request := resources.Requests[corev1.ResourceEphemeralStorage]; request.Cmp(resource.MustParse("1Gi")) != 0 {
		t.Errorf("the box pod requests %s of disk, want the class's 1Gi", request.String())
	}
	if limit := resources.Limits[corev1.ResourceEphemeralStorage]; limit.Cmp(resource.MustParse("5Gi")) != 0 {
		t.Errorf("the box pod is limited at %s of disk, want the class's 5Gi", limit.String())
	}
	if cpu := resources.Limits[corev1.ResourceCPU]; cpu.Cmp(resource.MustParse("2")) != 0 {
		t.Errorf("the disk policy changed the box pod's CPU limit to %s", cpu.String())
	}
}

// TestTheClassListsItsRuntimeClassTolerations: the tolerations a
// RuntimeClass's scheduling adds to a pod reach the policy with the pod's
// own, so a box pod carrying one is refused, the toleration named, until the
// class lists it too.
//
// Mutation: admit any toleration of the NoSchedule effect, and this fails.
func TestTheClassListsItsRuntimeClassTolerations(t *testing.T) {
	ns := namespace(t, "bt-"+tenantName, nil).Name
	sandbox := corev1.Toleration{Key: runtimeNodeKey, Operator: corev1.TolerationOpEqual, Value: runtimeGVisor,
		Effect: corev1.TaintEffectNoSchedule}
	runtimeClass(t, "bt-gvisor", sandbox)
	class := boxClass("bt-gvisor")
	shape := boxShapeIn(t, admin, ns, class)
	// As the RuntimeClass's admission leaves it, whether or not the API
	// server here runs that admission.
	scheduled := func(p *corev1.Pod) { p.Spec.Tolerations = append(p.Spec.Tolerations, sandbox) }
	awaitRule(t, enginePod(ns, boxName, class, scheduled), runtimeNodeKey+"|Equal|gvisor|NoSchedule")

	class.Spec.BoxPods.Tolerations = append(class.Spec.BoxPods.Tolerations, crewletv1alpha1.BoxPodToleration{
		Key: sandbox.Key, Operator: crewletv1alpha1.BoxPodTolerationEqual, Value: sandbox.Value,
		Effect: crewletv1alpha1.BoxPodTaintEffect(sandbox.Effect),
	})
	listed := shape.DeepCopy()
	listed.Data = render.BoxShape(class, engineAccount, false)
	if err := admin.Patch(ctx, listed, client.MergeFrom(shape)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := admin.Create(ctx, enginePod(ns, boxName, class, scheduled))
		if err == nil {
			break
		}
		if !strings.Contains(err.Error(), ruleTolerations) || time.Now().After(deadline) {
			t.Fatalf("a box pod of the class that lists the RuntimeClass's toleration is refused: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestConfigBoxPodsPoliciesAreTheCharts holds config/box-pods's box pods and
// box disk policies and bindings to the chart's: a rule changed in one and
// not the other would leave kustomize installs held to less.
//
// Mutation: drop a validation from config/box-pods/box_pods_policy.yaml, and
// this fails.
func TestConfigBoxPodsPoliciesAreTheCharts(t *testing.T) {
	for _, c := range []struct{ name, kind, config, chart string }{
		{boxPodsPolicy, policyKind, "box_pods_policy.yaml", "box-pods-policy.yaml"},
		{boxDiskPolicy, mutatingPolicyKind, "box_disk_policy.yaml", "box-disk-policy.yaml"},
	} {
		cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
			"--namespace", releaseNamespace, "--set", "boxPods.enabled=true",
			"--show-only", "templates/box-pods/"+c.chart)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("helm template: %v\n%s", err, stderr.String())
		}
		chart := policyObjects(t, stdout.Bytes(), c.name)
		config := policyObjects(t, readConfig(t, filepath.Join("box-pods", c.config)), c.name)
		for _, kind := range []string{c.kind, c.kind + "Binding"} {
			if chart[kind] == nil || !reflect.DeepEqual(config[kind]["spec"], chart[kind]["spec"]) {
				t.Errorf("config/box-pods's %s %s is not the chart's:\nconfig %v\nchart  %v",
					kind, c.name, config[kind]["spec"], chart[kind]["spec"])
			}
		}
	}
}
