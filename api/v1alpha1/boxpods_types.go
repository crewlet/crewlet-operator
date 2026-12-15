package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BoxPodsSettings has each company's engine start its executor boxes as pods
// in the Company's own namespace, Crewlet's kubernetes cell, inside guards
// the operator owns (ADR-0016, docs/reference/box-pods.md). Each field maps
// onto one field of the engine's providers.sandbox.kubernetes, named in its
// comment, or onto a guard the operator keeps around the box pods: their
// quota, their network policy and the shape admission holds them to.
// +kubebuilder:validation:XValidation:rule="!has(self.homes) || (has(self.quota) && 'pods' in self.quota)",message="homes needs quota.pods: the boxes' homes are counted against it, one claim for each box that runs at once"
type BoxPodsSettings struct {
	// image is every box pod's image, pinned by digest (name@sha256:<64 hex
	// digits>), so every box runs exactly the image that was reviewed. It
	// holds sh, cat, dd, wc, mv, mkdir, rm, sleep, stat and the harnesses the seats
	// run, and runs as user 10001: the engine runs every command in a box
	// over pods/exec, so nothing of Crewlet goes in it. For a seat with a
	// browser (a Seat's spec.sandbox.browser) it also holds Node.js 22 or
	// later, npm and a Chromium, and each box's npm installs Playwright MCP
	// into its empty home, from a registry or mirror the boxes reach unless
	// the image carries the whole locked npm cache. Crewlet's
	// providers.sandbox.kubernetes.image.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:XValidation:rule="self.matches('^[^@\\\\s]+@sha256:[0-9a-f]{64}$')",message="image must be pinned by digest: name@sha256:<64 lowercase hex digits>"
	Image string `json:"image,omitempty"`

	// runtimeClassName is the RuntimeClass every box pod runs under: a
	// sandboxed runtime such as gVisor, since a box runs code the company's
	// people and agents supply. The RuntimeClass and its nodes are the
	// platform's; the operator only names it. Crewlet's
	// providers.sandbox.kubernetes.runtime_class.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?([.][a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*$')",message="runtimeClassName must be a RuntimeClass's name: DNS labels of lowercase letters, digits and '-', joined by '.'"
	RuntimeClassName string `json:"runtimeClassName,omitempty"`

	// nodeSelector places every box pod on the nodes with these labels. The
	// engine refuses a key or value that is not a label's, and with it the
	// company's document (ConfigApplied). Crewlet's
	// providers.sandbox.kubernetes.node_selector.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// tolerations are the taints of the box nodes every box pod tolerates.
	// Crewlet's providers.sandbox.kubernetes.tolerations.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Tolerations []BoxPodToleration `json:"tolerations,omitempty"`

	// maxRunSeconds is every box pod's hard time limit, its
	// activeDeadlineSeconds, paused or not: the most one box can use is
	// known when it starts. Crewlet's
	// providers.sandbox.kubernetes.max_run_seconds.
	// +optional
	// +default=86400
	// +kubebuilder:validation:Minimum=600
	MaxRunSeconds int32 `json:"maxRunSeconds,omitempty"`

	// chromiumSandbox is Chromium's own sandbox in the box of a seat with a
	// browser: Required, the default, or Waived, which runs Chromium with
	// --no-sandbox, for a RuntimeClass under which Chromium's own sandbox
	// cannot start. Waived, a page that exploits Chromium's renderer runs as
	// the box's user, beside the run's credentials and workspace, and the
	// RuntimeClass only keeps it off the node. Waive it only where
	// runtimeClassName names a sandboxed runtime: boxPods always names a
	// RuntimeClass, but the operator cannot tell what it isolates. Required,
	// where the runtime's default seccomp profile refuses Chromium's sandbox,
	// Crewlet withholds the browser from each run and the run goes on without
	// it. Written into a company's document only while one of its seats has a
	// browser and launches a box (a seat on a fleet with no member launches
	// none), since Crewlet refuses it otherwise. Crewlet's
	// providers.sandbox.kubernetes.chromium_sandbox.
	// +optional
	ChromiumSandbox BoxChromiumSandbox `json:"chromiumSandbox,omitempty"`

	// apiServer is where the engine pods reach the Kubernetes API server,
	// which their NetworkPolicy admits: the engine starts its boxes through
	// it. Unlike the engine's other addresses this is not in the engine's
	// document: the engine finds the API server through the
	// KUBERNETES_SERVICE_HOST the kubelet gives every pod.
	// +required
	APIServer BoxPodsAPIServer `json:"apiServer,omitzero"`

	// size is every box pod's size: the default size it requests at least
	// and the ceiling it is limited at, for CPU, memory and disk. Crewlet's
	// providers.sandbox.kubernetes.default_size and ceiling, for CPU and
	// memory; the disk is the operator's, set on each box pod as it is
	// admitted.
	// +required
	Size BoxPodSize `json:"size,omitzero"`

	// quota bounds the company's box pods together: the spec.hard of a
	// ResourceQuota the operator keeps in the Company's namespace, scoped
	// to pods with activeDeadlineSeconds (Terminating), which every box pod
	// has and no engine pod does, so it counts the box pods and nothing the
	// engine runs. A box limit narrows its pods. A scoped
	// quota bounds pods, CPU and memory alone.
	// +required
	// +kubebuilder:validation:XValidation:rule="self.all(k, k in ['pods', 'cpu', 'memory', 'requests.cpu', 'requests.memory', 'limits.cpu', 'limits.memory'])",message="quota may name pods, cpu, memory, requests.cpu, requests.memory, limits.cpu and limits.memory alone: a quota scoped to the box pods bounds nothing else"
	Quota corev1.ResourceList `json:"quota,omitempty"`

	// egress narrows where a box may connect to besides the cluster's DNS
	// and its engine's public port. A box may reach addresses outside the
	// cluster except the cloud metadata endpoints,
	// networkPolicy.egress.exceptCIDRs, apiServer.cidrs and these
	// exceptCIDRs, in each address family those lists name a block of, and
	// the pods of egress.to; never another box, an engine pod or the
	// class's networkPolicy.egress.to.
	// +optional
	Egress NetworkPolicyEgress `json:"egress,omitzero"`

	// dns is where the cluster's DNS resolver pods run, which a box may
	// reach on port 53 and no other DNS server. Unset, the pods labelled
	// k8s-app=kube-dns in kube-system.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	DNS []NetworkPolicyPeer `json:"dns,omitempty"`

	// homes keeps each conversation's box home on a PersistentVolumeClaim,
	// so the conversation's next turn continues in it on any node (Crewlet's
	// ADR-0204). Unset, every box home is its pod's own and goes with it.
	// The boxes' room is quota.pods homes of homes.size each: every box
	// running at once has its home, and the room they leave holds the homes
	// waiting for a next turn (BoxHomes).
	// +optional
	Homes BoxHomes `json:"homes,omitzero"`
}

// BoxHomes is where a company's engine keeps its conversations' box homes:
// one PersistentVolumeClaim per conversation's box, of storageClassName and
// size, in the Company's namespace (docs/reference/box-pods.md, "Kept
// homes", ADR-0019).
//
// The engine's role grants claim rights whatever the class: the one
// ClusterRole crewlet-box-engine is bound to every company's engine, and the
// box pods policy refuses every claim the engine makes while the box shape
// names no homes' class, and holds the rest to a home.
//
// The boxes' room is a count, not bytes: the ResourceQuota crewlet-box-homes
// admits quota.pods claims of the class beside every other claim of it in
// the namespace, and the box pods policy holds each to size, so the homes
// hold at most quota.pods times size. A count is the box budget the class
// already states (the most boxes that run at once, each with its home), and
// unlike a bound on bytes it leaves a data volume of the same class free to
// grow: the operator counts every other claim of the class at one claim each,
// so expanding one never meets the boxes' bound. A field of its own for the
// homes' count would state the same budget twice.
type BoxHomes struct {
	// storageClassName is the StorageClass each home's claim is made in. It
	// binds a claim at its first pod (volumeBindingMode
	// WaitForFirstConsumer), so the volume is made where the box runs, and
	// deletes a released claim's volume (reclaimPolicy Delete), so a home
	// that is let go frees its disk; the operator reads it every minute,
	// keeps no home while it does neither, and says why on the Company's
	// BoxHomesKept. The class must also encrypt its volumes at rest with a
	// key you control (your cloud's KMS key, say), because a kept home holds
	// the conversation's files in plaintext; the operator cannot tell that
	// from a StorageClass and does not check it. See
	// https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes.
	// Crewlet's providers.sandbox.kubernetes.storage_class.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?([.][a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*$')",message="homes.storageClassName must be a StorageClass's name: DNS labels of lowercase letters, digits and '-', joined by '.'"
	StorageClassName string `json:"storageClassName,omitempty"`

	// size is each home's claim. Unset, 10Gi: over twice the largest home a
	// turn left that Crewlet measured (4.08 GB, a cold Go build). From 1Gi,
	// below which a checkout and a harness's own files fill a home at its
	// first turn, to 1Ti. Crewlet's
	// providers.sandbox.kubernetes.home_bytes.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('1Gi')) && !quantity(string(self)).isGreaterThan(quantity('1Ti'))",message="homes.size must be from 1Gi to 1Ti: a smaller home fills at its first turn, and Crewlet refuses a larger one as a unit mistake"
	Size *resource.Quantity `json:"size,omitempty"`
}

// BoxPodSize is a box pod's size. Each list names cpu and memory, and may
// name ephemeral-storage, the box's disk: its home, /tmp and state, which it
// writes on its node since its root filesystem is read-only. Named in
// neither, every box requests 2Gi of disk and is limited at 10Gi.
// +kubebuilder:validation:XValidation:rule="('ephemeral-storage' in self.default) == ('ephemeral-storage' in self.ceiling)",message="size names ephemeral-storage in both default and ceiling, or in neither, where every box requests 2Gi of disk and is limited at 10Gi"
// +kubebuilder:validation:XValidation:rule="['cpu', 'memory', 'ephemeral-storage'].all(r, !(r in self.default) || !(r in self.ceiling) || !quantity(string(self.ceiling[r])).isLessThan(quantity(string(self.default[r]))))",message="size.ceiling is at least size.default for each resource: every box is limited at the ceiling and requests at least the default"
type BoxPodSize struct {
	// default is the least every box requests: a seat's first box asks for
	// this, a later one what the seat's last boxes used, up to the ceiling.
	// Crewlet's providers.sandbox.kubernetes.default_size, CPU in millicores
	// and memory in whole MiB, rounded down.
	// +required
	// +kubebuilder:validation:XValidation:rule="['cpu', 'memory'].all(r, r in self)",message="size.default gives cpu and memory: every box requests at least them"
	// +kubebuilder:validation:XValidation:rule="self.all(k, k in ['cpu', 'memory', 'ephemeral-storage'])",message="size.default may name cpu, memory and ephemeral-storage alone"
	// +kubebuilder:validation:XValidation:rule="!('cpu' in self) || quantity(string(self['cpu'])).isGreaterThan(quantity('0'))",message="size.default.cpu is above 0: the engine refuses a box with no CPU"
	// +kubebuilder:validation:XValidation:rule="!('memory' in self) || !quantity(string(self['memory'])).isLessThan(quantity('512Mi'))",message="size.default.memory is at least 512Mi: the engine refuses a smaller box, since a harness's runtime and a checkout do not fit in less"
	Default corev1.ResourceList `json:"default,omitempty"`

	// ceiling is what every box is limited at, and the most any box asks
	// for. Crewlet's providers.sandbox.kubernetes.ceiling, CPU in millicores
	// and memory in whole MiB, rounded down.
	// +required
	// +kubebuilder:validation:XValidation:rule="['cpu', 'memory'].all(r, r in self)",message="size.ceiling gives cpu and memory: every box is limited at them"
	// +kubebuilder:validation:XValidation:rule="self.all(k, k in ['cpu', 'memory', 'ephemeral-storage'])",message="size.ceiling may name cpu, memory and ephemeral-storage alone"
	Ceiling corev1.ResourceList `json:"ceiling,omitempty"`
}

// BoxChromiumSandbox is whether Chromium runs with its own sandbox in a
// seat's box.
// +kubebuilder:validation:Enum=Required;Waived
type BoxChromiumSandbox string

// The Chromium sandbox settings.
const (
	// BoxChromiumSandboxRequired runs Chromium with its own sandbox.
	BoxChromiumSandboxRequired BoxChromiumSandbox = "Required"
	// BoxChromiumSandboxWaived runs Chromium with --no-sandbox.
	BoxChromiumSandboxWaived BoxChromiumSandbox = "Waived"
)

// BoxPodToleration is one taint every box pod tolerates, as Kubernetes
// spells it.
// +kubebuilder:validation:XValidation:rule="self.operator == 'Exists' || has(self.key)",message="a toleration with operator Equal tolerates one taint, named by its key"
// +kubebuilder:validation:XValidation:rule="self.operator != 'Exists' || !has(self.value)",message="a toleration with operator Exists tolerates any value, so it takes none"
type BoxPodToleration struct {
	// key is the taint's key. Unset with operator Exists tolerates every
	// taint.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=317
	// +kubebuilder:validation:XValidation:rule="self.matches('^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?([.][a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$')",message="key must be a label key"
	Key string `json:"key,omitempty"`

	// operator is Equal, which tolerates the taint of key and value, or
	// Exists, which tolerates any value of key.
	// +required
	Operator BoxPodTolerationOperator `json:"operator,omitempty"`

	// value is the taint's value, for operator Equal.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`
	Value string `json:"value,omitempty"`

	// effect is the taint's effect. Unset tolerates every effect.
	// +optional
	Effect BoxPodTaintEffect `json:"effect,omitempty"`
}

// BoxPodTolerationOperator is how a toleration matches a taint.
// +kubebuilder:validation:Enum=Equal;Exists
type BoxPodTolerationOperator string

// The toleration operators.
const (
	BoxPodTolerationEqual  BoxPodTolerationOperator = "Equal"
	BoxPodTolerationExists BoxPodTolerationOperator = "Exists"
)

// BoxPodTaintEffect is the effect of a taint a toleration matches.
// +kubebuilder:validation:Enum=NoSchedule;PreferNoSchedule;NoExecute
type BoxPodTaintEffect string

// BoxPodsAPIServer is the Kubernetes API server's endpoints as the engine
// pods' packets reach them, after the kubernetes Service's address is
// translated: the addresses its EndpointSlice in the default namespace lists
// (kubectl get endpointslices -n default -l
// kubernetes.io/service-name=kubernetes), and their port.
type BoxPodsAPIServer struct {
	// cidrs are the blocks that hold the API server's endpoints, a /32 or
	// /128 for each address, which the engine pods may reach on port alone.
	// A NetworkPolicy names them by address because they are host-network
	// pods or lie outside the cluster, which no pod selector matches, and
	// networkPolicy.egress.exceptCIDRs otherwise keeps the engine off them.
	// Each is a canonical IPv4 or IPv6 CIDR, narrower than the whole
	// address space.
	// +required
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(c, isCIDR(c) && cidr(c).prefixLength() > 0 && string(cidr(c).masked()) == c)",message="apiServer.cidrs must be canonical CIDRs such as 10.0.0.1/32 or fd00::1/128, narrower than /0"
	CIDRs []string `json:"cidrs,omitempty"`

	// port is the endpoints' port: 6443 on a kubeadm or kind cluster, 443 on
	// many managed ones. It is the endpoints' port and not the Service's,
	// which a NetworkPolicy never sees.
	// +optional
	// +default=443
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port,omitempty"`
}

// BoxLimit is a cap on a company's box pods that another controller sets
// and renews, for whatever it counts: the operator holds the boxes quota to
// it and names its ceilings to the company's members, and judges nothing
// itself. A limit holds only until expiresAt, so a writer that stops
// renewing it closes the boxes rather than leaving them open. Boxes already
// running finish.
type BoxLimit struct {
	// pods is the most box pods the box pods' quota admits at once,
	// those not yet ended included. 0 closes the boxes. Unset, the class's
	// quota alone bounds how many run until the limit expires.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Pods *int64 `json:"pods,omitempty"`

	// expiresAt is when the limit lapses: from then the quota admits no new
	// box pod until whoever set the limit renews it. It is read on the
	// operator's clock, within a minute.
	// +required
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// ceilings say why the limit stands, for the company's members: the
	// operator names them, as they are, in its notice of why the boxes are
	// closed, and enforces nothing from them.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=8
	Ceilings []BoxLimitCeiling `json:"ceilings,omitempty"`

	// observedAt is when the figures in ceilings were read, on the clock of
	// whatever read them.
	// +optional
	ObservedAt *metav1.Time `json:"observedAt,omitempty"`
}

// BoxLimitCeiling is one ceiling a box limit reports to the company's
// members, in whatever unit its writer counts in. Amounts are base-10
// integers.
type BoxLimitCeiling struct {
	// name names the ceiling in the members' notice.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9_-]*$`
	Name string `json:"name,omitempty"`

	// limit is the ceiling.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:Pattern=`^-?[0-9]{1,19}$`
	Limit string `json:"limit,omitempty"`

	// spent is what has been counted against it.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:Pattern=`^-?[0-9]{1,19}$`
	Spent string `json:"spent,omitempty"`

	// committed is what is held against it but not yet counted.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:Pattern=`^-?[0-9]{1,19}$`
	Committed string `json:"committed,omitempty"`

	// reached is whether the ceiling lets no new box start. Unset, false.
	// +optional
	Reached *bool `json:"reached,omitempty"`
}

// ConditionBoxesOpen reports whether the company's engine may start new box
// pods: True while spec.boxLimit, if set, is current and admits box pods,
// False while it does not, when the operator closes the box pods' quota, or
// while the operator cannot grant the engine its box pods.
// A Company reports it only while its class sets spec.boxPods, and after
// that, or once it is deleted, until what the engine was granted and made for
// its boxes is gone. It does not count towards Ready.
const ConditionBoxesOpen = "BoxesOpen"

// The reasons of BoxesOpen.
const (
	// ReasonNoLimit is BoxesOpen=True: the Company sets no box limit, and
	// the class's quota alone bounds its box pods.
	ReasonNoLimit = "NoLimit"
	// ReasonWithinLimit is BoxesOpen=True: spec.boxLimit is current and
	// admits box pods, and the quota admits no more than it does.
	ReasonWithinLimit = "WithinLimit"
	// ReasonLimitReached is BoxesOpen=False: spec.boxLimit admits no box
	// pod (pods 0), and the quota lets no new one start until it does.
	ReasonLimitReached = "LimitReached"
	// ReasonLimitExpired is BoxesOpen=False: spec.boxLimit was not renewed
	// before its expiresAt, and the quota lets no new box pod start until it
	// is renewed or removed.
	ReasonLimitExpired = "LimitExpired"
	// ReasonBoxPodsNotWithdrawn is BoxesOpen=False once the class sets no
	// boxPods, or the Company is deleted: the engine's grant, the box pods
	// and Secrets it made, or the operator's notice on the engine's limits
	// record, are not all gone yet, or the operator may not remove them. A
	// deleted Company is kept until they are gone.
	ReasonBoxPodsNotWithdrawn = "BoxPodsNotWithdrawn"
)

// ReasonBoxEngineNotBound is BoxesOpen=False, and RuntimeReady=False, when
// the company's engine cannot be granted its box pods: the API server
// refused the RoleBinding that grants them, or another Company of the
// namespace runs box pods there, since one Company of a namespace may. An
// engine that cannot start a box would hold every run, so the pods are held
// as they are until it can be granted them.
const ReasonBoxEngineNotBound = "BoxEngineNotBound"

// ReasonBoxGuardsSettling is BoxesOpen=False, and RuntimeReady=False, while
// the company's engine waits for its first grant of box pods: the operator
// wrote the box shape less than ten seconds ago, and binds the engine only
// once the API server's admission policies have had that long to read it.
// The pods are held as they are until then; a grant already made never
// waits again.
const ReasonBoxGuardsSettling = "BoxGuardsSettling"

// ConditionBoxHomesKept reports whether the company's engine keeps its
// conversations' box homes on claims of the class's boxPods.homes
// storageClassName: True while that StorageClass binds a claim at its first
// pod (WaitForFirstConsumer) and deletes a released claim's volume (Delete),
// and the company's document names it; False, keeping no home, while the
// operator finds it missing, unfit or unreadable. The operator reads the class
// every minute, so a class fixed or created clears it. A Company reports it
// only while its class sets boxPods.homes; it does not count towards Ready.
const ConditionBoxHomesKept = "BoxHomesKept"

// The reasons of BoxHomesKept.
const (
	// ReasonStorageClassFits is BoxHomesKept=True: the class binds at its
	// claim's first pod and deletes what it releases.
	ReasonStorageClassFits = "StorageClassFits"
	// ReasonStorageClassNotFound is BoxHomesKept=False: no StorageClass of
	// the name exists.
	ReasonStorageClassNotFound = "StorageClassNotFound"
	// ReasonStorageClassBindsEarly is BoxHomesKept=False: the class binds a
	// claim when it is made (volumeBindingMode Immediate), so a home's
	// volume could be made on a node its box cannot run on.
	ReasonStorageClassBindsEarly = "StorageClassBindsEarly"
	// ReasonStorageClassKeepsVolumes is BoxHomesKept=False: the class keeps
	// a released claim's volume (reclaimPolicy Retain), so every home let
	// go would keep its disk.
	ReasonStorageClassKeepsVolumes = "StorageClassKeepsVolumes"
	// ReasonStorageClassUnread is BoxHomesKept=False: the operator may not
	// read StorageClasses, a right its box pods rights hold.
	ReasonStorageClassUnread = "StorageClassUnread"
)
