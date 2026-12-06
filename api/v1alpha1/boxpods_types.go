package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BoxPodsSettings has each company's engine start its executor boxes as pods
// in the company's boxes namespace, Crewlet's kubernetes cell, inside guards
// the operator owns (ADR-0014, docs/reference/box-pods.md). Each field maps
// onto one field of the engine's providers.sandbox.kubernetes, named in its
// comment; the boxes namespace's LimitRange gives the default size and the
// ceiling.
type BoxPodsSettings struct {
	// image is every box pod's image, pinned by digest (name@sha256:<64 hex
	// digits>), so every box runs exactly the image that was reviewed. It
	// holds crewlet on its PATH, sh and the harnesses the seats run, and runs
	// as user 10001: an image built from the engine image is one. For a seat
	// with a browser (a Seat's spec.sandbox.browser) it also holds Node.js 22
	// or later, npm and a Chromium, and each box's npm installs Playwright MCP
	// into its empty home, from a registry or mirror the boxes reach unless the
	// image carries the whole locked npm cache. Crewlet's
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

	// finalizers are set by the engine on every box pod it creates, and
	// removed by no one but the party that owns each: a usage meter's, say,
	// which the meter removes once it has recorded the pod. Neither the
	// engine nor the operator ever removes one, so a class that names a
	// meter's finalizer needs that meter running, or its box pods never
	// finish deleting. Each is a qualified name with a prefix of its own
	// (example.com/name). Crewlet's
	// providers.sandbox.kubernetes.finalizers.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:MaxLength=317
	// +kubebuilder:validation:XValidation:rule="self.all(f, f.matches('^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?([.][a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*/[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$') && f.indexOf('/') <= 253)",message="finalizers must be qualified names with a prefix of their own: a DNS subdomain, '/', and a name of at most 63 letters, digits, '-', '_' and '.'"
	Finalizers []string `json:"finalizers,omitempty"`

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

// BoxCeiling is a ceiling on one running total a meter in the boxes namespace
// counts and writes onto the Company's status.meter (ADR-0014): while the
// total reaches it, the operator lets no new box start. The operator reads it
// and never writes it; the engine reads it from the ConfigMap
// crewlet-box-limits the operator writes in the boxes namespace.
type BoxCeiling struct {
	// name is the total the ceiling holds, a status.meter.totals name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name,omitempty"`

	// limit is the ceiling, in whatever unit the meter counts the total in.
	// The ceiling is reached while the total's spent plus committed is at
	// least limit, so a limit of 0 closes the boxes as soon as the total is
	// written.
	// +required
	// +kubebuilder:validation:Minimum=0
	Limit *int64 `json:"limit,omitempty"`

	// window is the period the meter counts the total against this ceiling
	// for. The operator does not read it: a total counts against the
	// ceiling whatever window it was counted in.
	// +required
	Window BoxCeilingWindow `json:"window,omitzero"`
}

// BoxCeilingWindow is the period a meter counts a ceiling's total for.
// +kubebuilder:validation:XValidation:rule="self.end > self.start",message="window.end must be after window.start"
type BoxCeilingWindow struct {
	// start is when the window opens.
	// +required
	Start *metav1.Time `json:"start,omitempty"`

	// end is when the window closes.
	// +required
	End *metav1.Time `json:"end,omitempty"`
}

// BoxMeter is what a meter in the boxes namespace counted of the company's
// boxes, as it last wrote it. The meter writes it with server-side apply on
// the status subresource as the field manager usage-meter; the operator
// reads it and never writes it.
// +kubebuilder:validation:MinProperties=1
type BoxMeter struct {
	// observedAt is when the meter counted the totals. While a ceiling
	// has a total and observedAt is unset or more than five minutes old,
	// BoxesOpen reports MeterStale.
	// +optional
	ObservedAt *metav1.Time `json:"observedAt,omitempty"`

	// totals are the meter's running totals, by name. A total with no
	// ceiling of its name is the meter's own, which the operator ignores.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=8
	Totals []BoxMeterTotal `json:"totals,omitempty"`
}

// BoxMeterTotal is one of a meter's running totals.
type BoxMeterTotal struct {
	// name is the total's name, which a spec.boxCeilings entry of the same
	// name holds.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name,omitempty"`

	// windowStart is when the window the total counts in opened.
	// +required
	WindowStart *metav1.Time `json:"windowStart,omitempty"`

	// spent is what the boxes that ended used in the window.
	// +required
	// +kubebuilder:validation:Minimum=0
	Spent *int64 `json:"spent,omitempty"`

	// committed is the most the boxes still running can use, each to its
	// hard time limit.
	// +required
	// +kubebuilder:validation:Minimum=0
	Committed *int64 `json:"committed,omitempty"`

	// previous is the window before this one, as it closed; unset until the
	// meter first moves to a new window.
	// +optional
	Previous BoxMeterPreviousWindow `json:"previous,omitzero"`
}

// BoxMeterPreviousWindow is the total of a window that closed.
type BoxMeterPreviousWindow struct {
	// windowStart is when the window opened.
	// +required
	WindowStart *metav1.Time `json:"windowStart,omitempty"`

	// spent is what the boxes used in the window.
	// +required
	// +kubebuilder:validation:Minimum=0
	Spent *int64 `json:"spent,omitempty"`
}

// ConditionBoxesOpen reports whether the company's engine may start new box
// pods: True while no ceiling of spec.boxCeilings is reached, False while
// one is, when the operator closes the boxes namespace's quota, or while the
// operator cannot grant the engine its boxes namespace. A Company reports it
// only while its class sets spec.boxPods, and after that, or once it is
// deleted, until what the engine was granted and made in the boxes namespace
// is gone. It does not count towards Ready.
const ConditionBoxesOpen = "BoxesOpen"

// The reasons of BoxesOpen.
const (
	// ReasonNoCeilings is BoxesOpen=True: the Company sets no ceiling.
	ReasonNoCeilings = "NoCeilings"
	// ReasonWithinCeilings is BoxesOpen=True: every ceiling has a total of
	// its name below it.
	ReasonWithinCeilings = "WithinCeilings"
	// ReasonUnmetered is BoxesOpen=True: no ceiling is reached, and one at
	// least has no total of its name in status.meter, so it closes nothing.
	ReasonUnmetered = "Unmetered"
	// ReasonCeilingReached is BoxesOpen=False: a total reached its ceiling,
	// and the quota lets no new box pod start until the ceiling moves above
	// it or is removed. Boxes already running finish.
	ReasonCeilingReached = "CeilingReached"
	// ReasonMeterStale is BoxesOpen=True or False, as the totals decide:
	// a ceiling has a total, and status.meter.observedAt is unset or more
	// than five minutes old, so the totals may be behind what the boxes
	// used. The quota stays open or closed as they decide until the meter
	// writes again.
	ReasonMeterStale = "MeterStale"
	// ReasonBoxPodsNotWithdrawn is BoxesOpen=False once the class sets no
	// boxPods, or the Company is deleted: the engine's grant in the boxes
	// namespace, or the box pods and Secrets it made there, are not all gone
	// yet, or, once the class sets no boxPods, the operator may not remove
	// them. A deleted Company, and its boxes namespace, are kept until they
	// are gone; one whose boxes the operator may not remove reports
	// NamespacesNotDeleted.
	ReasonBoxPodsNotWithdrawn = "BoxPodsNotWithdrawn"
)

// ReasonBoxEngineNotBound is BoxesOpen=False, and RuntimeReady=False, when
// the API server refused the RoleBinding that grants the company's engine
// its boxes namespace: an engine that cannot start a box would hold every
// run, so the pods are held as they are until the binding is made.
const ReasonBoxEngineNotBound = "BoxEngineNotBound"
