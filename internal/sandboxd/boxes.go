package sandboxd

import (
	"crypto/rand"
	"encoding/json"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/boxagent"
	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// The labels and annotations of a box's pod. The labels select the service's
// boxes; the annotations hold what the protocol says of a box, which may be
// any printable ASCII and so no label value.
const (
	managedByLabel = "app.kubernetes.io/managed-by"
	// ManagedBy is managedByLabel's value on every object the service makes.
	ManagedBy  = boxaccount.ManagedBy
	nameLabel  = "app.kubernetes.io/name"
	boxName    = "crewlet-box"
	BoxLabel   = "crewlet.ai/box"
	boxValue   = "true"
	accountAnn = "crewlet.ai/box-account"
	ownerAnn   = "crewlet.ai/box-owner"
	turnAnn    = "crewlet.ai/box-turn"
	checkAnn   = "crewlet.ai/box-check"
	harnessAnn = "crewlet.ai/box-harness"
	stateAnn   = "crewlet.ai/box-state"
	leaseAnn   = "crewlet.ai/box-lease-seconds"
	pausedAnn  = "crewlet.ai/box-paused-lease-seconds"
)

// The box's paths. Its home is the protocol's; the agent and its records are
// on a volume of their own beside it, and the environment on a Secret's.
const (
	agentDir     = "/crewlet/bin"
	agentState   = "/crewlet/state"
	agentEnvDir  = "/crewlet/env"
	agentEnvFile = agentEnvDir + "/env.json"
	envKey       = "env.json"
	tmpDir       = "/tmp"
)

// The box's containers, the agent's copy and the box itself, and its
// volumes, the agent's named as its container.
const (
	agentContainer = "agent"
	boxContainer   = "box"
	volumeHome     = "home"
	volumeTmp      = "tmp"
	volumeState    = "state"
	volumeEnv      = "env"
)

// BoxUID is the user, and group, every box runs as: the engine image's, so an
// image built from it, as the harness images are, finds its harness's files
// its own.
const BoxUID int64 = 10001

// agentPath is the agent in a box.
const agentPath = agentDir + "/" + boxagent.Executable

// agentCommand runs one operation of the agent in a box.
var agentCommand = []string{agentPath, boxagent.Command, "op"}

// Box is one box as its pod states it.
type Box struct {
	boxproto.Box
	// Namespace is the box's: its account's boxes namespace.
	Namespace string
	// Lease and PausedLease are how long the box may go untouched running
	// and paused.
	Lease, PausedLease time.Duration
	// Created is when its pod was made.
	Created time.Time
}

// lease is how long b may go untouched in its state.
func (b *Box) lease() time.Duration {
	if b.State == boxproto.StatePaused {
		return b.PausedLease
	}
	return b.Lease
}

// boxID is a new box's id, its pod's name: a DNS label of a fixed prefix and
// twelve random characters.
func boxID() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "box-" + string(b)
}

// boxPod is the pod of a box with id for account, made with req, running the
// agent the service's own image holds.
func boxPod(account *boxaccount.Account, id string, req *boxproto.CreateBox, agentImage string) *corev1.Pod {
	s := &account.Settings
	resources := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU: s.CPU, corev1.ResourceMemory: s.Memory, corev1.ResourceEphemeralStorage: s.EphemeralStorage,
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU: s.CPU, corev1.ResourceMemory: s.Memory, corev1.ResourceEphemeralStorage: s.EphemeralStorage,
		},
	}
	// The agent's copy asks for little and is bounded by the box: an init
	// container's resources count against the namespace's quota as well.
	small := corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi"),
		corev1.ResourceEphemeralStorage: resource.MustParse("64Mi"),
	}
	restricted := &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
	annotations := map[string]string{
		accountAnn: account.Name, ownerAnn: req.Owner, stateAnn: string(boxproto.StateRunning),
		leaseAnn: strconv.FormatFloat(req.LeaseSeconds, 'f', -1, 64), pausedAnn: strconv.FormatFloat(req.PausedLeaseSeconds, 'f', -1, 64),
	}
	for name, value := range map[string]string{turnAnn: req.Turn, checkAnn: req.Check, harnessAnn: req.Harness} {
		if value != "" {
			annotations[name] = value
		}
	}
	volumes := []corev1.Volume{
		{Name: volumeHome, EmptyDir: &corev1.EmptyDirVolumeSource{}},
		{Name: volumeTmp, EmptyDir: &corev1.EmptyDirVolumeSource{}},
		{Name: agentContainer, EmptyDir: &corev1.EmptyDirVolumeSource{}},
		{Name: volumeState, EmptyDir: &corev1.EmptyDirVolumeSource{}},
		{Name: volumeEnv, Secret: &corev1.SecretVolumeSource{SecretName: envSecretName(id), DefaultMode: new(int32(0o440))}},
	}
	return &corev1.Pod{
		Namespace: s.BoxesNamespace, Name: id,
		Labels:      map[string]string{managedByLabel: ManagedBy, nameLabel: boxName, BoxLabel: boxValue},
		Annotations: annotations,
		Spec: corev1.PodSpec{
			RuntimeClassName:             runtimeClass(s.RuntimeClassName),
			RestartPolicy:                corev1.RestartPolicyNever,
			AutomountServiceAccountToken: new(false),
			EnableServiceLinks:           new(false),
			// The box's processes take no grace: its files go with it.
			TerminationGracePeriodSeconds: new(int64(1)),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true), RunAsUser: new(BoxUID), RunAsGroup: new(BoxUID), FSGroup: new(BoxUID),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			InitContainers: []corev1.Container{{
				Name: agentContainer, Image: agentImage,
				Command:         []string{"/" + boxagent.Executable, boxagent.Command, "install", agentDir},
				SecurityContext: restricted,
				Resources:       corev1.ResourceRequirements{Requests: small, Limits: small},
				VolumeMounts:    []corev1.VolumeMount{{Name: agentContainer, MountPath: agentDir}},
			}},
			Containers: []corev1.Container{{
				Name: boxContainer, Image: s.Image,
				Command:         []string{agentPath, boxagent.Command, "init"},
				WorkingDir:      boxproto.Home + "/" + boxproto.Workspace,
				Env:             []corev1.EnvVar{{Name: "HOME", Value: boxproto.Home}},
				SecurityContext: restricted,
				Resources:       resources,
				VolumeMounts: []corev1.VolumeMount{
					{Name: volumeHome, MountPath: boxproto.Home},
					{Name: volumeTmp, MountPath: tmpDir},
					{Name: agentContainer, MountPath: agentDir, ReadOnly: true},
					{Name: volumeState, MountPath: agentState},
					{Name: volumeEnv, MountPath: agentEnvDir, ReadOnly: true},
				},
			}},
			Volumes: volumes,
		},
	}
}

func runtimeClass(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}

// envSecretName is the Secret holding box id's environment.
func envSecretName(id string) string { return id + "-env" }

// envSecret is the Secret holding a box's environment, which its agent reads
// for every command: in a Secret rather than the pod's spec, which anyone who
// may read pods would read the run's credentials in.
func envSecret(namespace, id string, env map[string]string) (*corev1.Secret, error) {
	if env == nil {
		env = map[string]string{}
	}
	data, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	return &corev1.Secret{
		Namespace: namespace, Name: envSecretName(id),
		Labels: map[string]string{managedByLabel: ManagedBy, nameLabel: boxName},
		Type:   corev1.SecretTypeOpaque,
		Data:   map[string][]byte{envKey: data},
	}, nil
}

// boxOf reads a box from its pod; false for a pod that is no box of the
// service's, or one on its way out, which is gone to the protocol.
func boxOf(pod *corev1.Pod) (*Box, bool) {
	if pod.Labels[managedByLabel] != ManagedBy || pod.Labels[BoxLabel] != boxValue || pod.DeletionTimestamp != nil {
		return nil, false
	}
	if pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
		return nil, false
	}
	a := pod.Annotations
	parse := func(name string) time.Duration {
		v, err := strconv.ParseFloat(a[name], 64)
		if err != nil {
			return 0
		}
		return time.Duration(v * float64(time.Second))
	}
	state := boxproto.StateRunning
	if a[stateAnn] == string(boxproto.StatePaused) {
		state = boxproto.StatePaused
	}
	return &Box{
		ID: pod.Name, State: state, Home: boxproto.Home, Owner: a[ownerAnn], Turn: a[turnAnn], Check: a[checkAnn],
		Namespace: pod.Namespace, Lease: parse(leaseAnn), PausedLease: parse(pausedAnn),
		Created: pod.CreationTimestamp.Time,
	}, true
}
