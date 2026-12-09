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

// BoxBudget is a limit on what the company's box pods may cost, priced from
// the engine's usage totals (status.usageTotals) at the budget's rates. The
// operator closes the boxes namespace's quota to new box pods once the
// cost reaches the limit, counting what running box pods can still cost
// and what the quota could have let start since the totals were read; boxes
// already running finish. A budget narrows what the class's quota allows
// and can never widen it. Whatever writes it keeps limit, rates and
// remaining in step: the operator reads them as one.
type BoxBudget struct {
	// limit is the most the box pods may cost, in the unit the rates price
	// in. A limit of 0 closes the boxes.
	// +required
	// +kubebuilder:validation:Minimum=0
	Limit *int64 `json:"limit,omitempty"`

	// rates price the engine's usage totals, one rate per meter. A meter
	// with no rate costs nothing.
	// +required
	// +listType=map
	// +listMapKey=meter
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Rates []BoxBudgetRate `json:"rates,omitempty"`

	// remaining is what was left of limit at a reading of the engine's
	// usage totals, from which the operator counts what the totals add
	// since. Unset, every total of the current series counts against
	// limit from zero. A reading of another source or epoch counts the
	// current series from zero too, so whatever writes the budget rewrites
	// remaining from status.usageTotals whenever its source or epoch moves.
	// +optional
	Remaining BoxBudgetRemaining `json:"remaining,omitzero"`
}

// BoxBudgetRate is what one meter of the engine's usage totals costs: amount
// for every per units of the meter, rounded up.
type BoxBudgetRate struct {
	// meter is the meter priced: a name of status.usageTotals.meters.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9_]*$`
	Meter string `json:"meter,omitempty"`

	// amount is the cost of per units of the meter, in the unit limit is in.
	// +required
	// +kubebuilder:validation:Minimum=0
	Amount *int64 `json:"amount,omitempty"`

	// per is how many units of the meter amount prices. Unset, 1.
	// +optional
	// +default=1
	// +kubebuilder:validation:Minimum=1
	Per int64 `json:"per,omitempty"`
}

// BoxBudgetRemaining is what was left of a budget's limit at one reading of
// the engine's usage totals. A reading of another source or epoch than the
// current totals' counts nothing: the current series then counts from zero.
type BoxBudgetRemaining struct {
	// amount is what was left of limit after the totals below were priced.
	// Zero or less closes the boxes.
	// +required
	Amount *int64 `json:"amount,omitempty"`

	// source is the totals' source, as status.usageTotals.source gave it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Source string `json:"source,omitempty"`

	// epoch is the totals' epoch, as status.usageTotals.epoch gave it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9._-]+$`
	Epoch string `json:"epoch,omitempty"`

	// totals are the meters' totals amount was left at. A priced meter
	// missing here counts from zero.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	Totals []UsageMeter `json:"totals,omitempty"`
}

// BoxLimit is a cap on a company's box pods that another controller sets
// and renews, for whatever it counts: the operator holds the boxes quota to
// it and names its ceilings to the company's members, and judges nothing
// itself. A limit holds only until expiresAt, so a writer that stops
// renewing it closes the boxes rather than leaving them open. Boxes already
// running finish.
type BoxLimit struct {
	// pods is the most box pods the boxes namespace's quota admits at once,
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

// BoxBudgetStatus is how a Company's box budget stood when the operator last
// judged it. Each figure is in the unit the budget's limit is in.
// +kubebuilder:validation:MinProperties=1
type BoxBudgetStatus struct {
	// judgedAt is when the operator judged the budget.
	// +required
	JudgedAt *metav1.Time `json:"judgedAt,omitempty"`

	// charged is what the engine's usage totals add, at the rates, since
	// spec.boxBudget.remaining (from zero in a new series).
	// +required
	Charged *int64 `json:"charged,omitempty"`

	// committed is the most the box pods not yet ended can still cost, each
	// at its limits to its hard time limit and grace period.
	// +required
	Committed *int64 `json:"committed,omitempty"`

	// unread is the most the quota could have let box pods cost since the
	// engine's totals were read.
	// +required
	Unread *int64 `json:"unread,omitempty"`

	// available is remaining less charged, committed and unread: the
	// boxes quota admits as many new box pods as it pays a whole run at the
	// ceiling for, and none while that is less than one.
	// +required
	Available *int64 `json:"available,omitempty"`
}

// ConditionBoxesOpen reports whether the company's engine may start new box
// pods: True while spec.boxBudget, if set, has some left and spec.boxLimit,
// if set, is current and admits box pods, False while either does not, when
// the operator closes the boxes namespace's quota, or while the operator
// cannot grant the engine its boxes namespace.
// A Company reports it only while its class sets spec.boxPods, and after
// that, or once it is deleted, until what the engine was granted and made in
// the boxes namespace is gone. It does not count towards Ready.
const ConditionBoxesOpen = "BoxesOpen"

// The reasons of BoxesOpen.
const (
	// ReasonNoBudget is BoxesOpen=True: the Company sets neither a box
	// budget nor a box limit.
	ReasonNoBudget = "NoBudget"
	// ReasonWithinBudget is BoxesOpen=True: the budget pays for at least
	// one more box pod, and the quota admits as many as it pays for; where
	// it prices no box meter, some of it is left.
	ReasonWithinBudget = "WithinBudget"
	// ReasonBudgetSpent is BoxesOpen=False: the budget cannot pay for one
	// more box pod, and the quota lets no new one start until running boxes
	// end, the budget moves or it is removed. Boxes already running finish.
	ReasonBudgetSpent = "BudgetSpent"
	// ReasonBudgetUnjudged is BoxesOpen=False: the budget cannot be judged,
	// since status.usageTotals holds no totals or totals read on a clock
	// far ahead or long ago, a priced meter is missing from them, the box
	// pods cannot be listed, the boxes quota bounds no number of box pods,
	// or a cost overflows. The quota stays closed until it can be.
	ReasonBudgetUnjudged = "BudgetUnjudged"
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
	// boxPods, or the Company is deleted: the engine's grant in the boxes
	// namespace, the box pods and Secrets it made there, or the operator's
	// notice on the engine's limits record, are not all gone yet, or, once
	// the class sets no boxPods, the operator may not remove them. A deleted Company, and its boxes namespace, are kept until they
	// are gone; one whose boxes the operator may not remove reports
	// NamespacesNotDeleted.
	ReasonBoxPodsNotWithdrawn = "BoxPodsNotWithdrawn"
)

// ReasonBoxEngineNotBound is BoxesOpen=False, and RuntimeReady=False, when
// the API server refused the RoleBinding that grants the company's engine
// its boxes namespace: an engine that cannot start a box would hold every
// run, so the pods are held as they are until the binding is made.
const ReasonBoxEngineNotBound = "BoxEngineNotBound"
