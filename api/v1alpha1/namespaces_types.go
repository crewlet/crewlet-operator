package v1alpha1

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// CompanyNamespaces is whether the operator creates and guards two
// namespaces for each company of a class (ADR-0009).
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="self.mode == 'PerCompany' ? has(self.perCompany) : !has(self.perCompany)",message="perCompany is required with mode PerCompany, and applies to it only"
// +kubebuilder:validation:XValidation:rule="self.mode == oldSelf.mode",message="namespaces.mode is immutable: the namespaces of the class's companies would be left behind or adopted"
type CompanyNamespaces struct {
	// mode is whether the operator creates and guards each company's
	// namespaces. It cannot change once the class exists.
	// +optional
	// +default="Shared"
	Mode CompanyNamespacesMode `json:"mode,omitempty"`

	// perCompany is the namespaces the operator creates for each company
	// under mode PerCompany, and the guards it keeps on them.
	// +optional
	PerCompany PerCompanyNamespaces `json:"perCompany,omitzero"`
}

// CompanyNamespacesMode is whether the operator creates and guards each
// company's namespaces.
// +kubebuilder:validation:Enum=Shared;PerCompany
type CompanyNamespacesMode string

// The company namespace modes.
const (
	// CompanyNamespacesShared creates no namespace: a company's engine runs
	// in the namespace of its Company, which whoever writes the Company
	// created.
	CompanyNamespacesShared CompanyNamespacesMode = "Shared"
	// CompanyNamespacesPerCompany makes the operator create a workload and a
	// boxes namespace for each company and keep Pod Security, a quota,
	// limits and network rules on both. The operator runs the engine, and
	// keeps everything it makes for it, in the workload namespace; the
	// Company and what a person writes for it stay in the Company's
	// namespace. Boxes run in the engine pod unless the class's boxPods
	// starts them in the boxes namespace (ADR-0014).
	CompanyNamespacesPerCompany CompanyNamespacesMode = "PerCompany"
)

// PerCompanyNamespaces is the two namespaces the operator creates for each
// company of a class, a workload namespace the engine runs in and a boxes
// namespace meant for its boxes alone, and their guards. Everything here is
// the class's: a Company cannot name its namespaces or widen their guards.
type PerCompanyNamespaces struct {
	// namePrefix starts the name of both namespaces the operator creates for
	// a company of the class: the workload namespace <namePrefix><company>,
	// the boxes namespace <namePrefix><company>-box, both within 63
	// characters since a Company's name is at most 47. A Company that moves
	// to the class from another with namespaces mode PerCompany keeps the
	// namespaces it has, named with that class's prefix. So that no two
	// Companies share a namespace, a Company whose name ends in -box is
	// refused (NameReserved), one name in several namespaces of the class
	// stays with the Company holding its namespaces, or goes to the oldest
	// Company the class admits that holds none (the others report
	// NamespaceTaken), and a class whose prefix starts, or is started by, an
	// older PerCompany class's is refused (PrefixConflict). It cannot change
	// once the class exists.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=12
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*)?$`
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('kube-') && !'kube-'.startsWith(self)",message="namePrefix may not start with kube-, or be a start of it: Kubernetes reserves those namespaces"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="namePrefix is immutable: the namespaces of the class's companies would be left behind"
	NamePrefix string `json:"namePrefix,omitempty"`

	// labels are added to both namespaces, for a Gateway's allowedRoutes, a
	// class's allowedNamespaces or the platform's own policies to select
	// them. The operator sets the Pod Security labels and its own; those
	// prefixes are refused here.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	// +kubebuilder:validation:XValidation:rule="self.all(k, !k.startsWith('crewlet.ai/') && !k.startsWith('pod-security.kubernetes.io/') && !k.startsWith('app.kubernetes.io/') && !k.matches('(^|[.])(kubernetes[.]io|k8s[.]io)/'))",message="labels may not use the crewlet.ai/, pod-security.kubernetes.io/ or app.kubernetes.io/ prefixes, nor a kubernetes.io or k8s.io domain: the operator and Kubernetes set those"
	Labels map[string]string `json:"labels,omitempty"`

	// workload is the guards of the namespace the engine runs in.
	// +required
	Workload NamespaceGuards `json:"workload,omitzero"`

	// boxes is the guards of the namespace meant for the company's boxes.
	// +required
	Boxes BoxNamespaceGuards `json:"boxes,omitzero"`
}

// NamespaceGuards is the ResourceQuota and the LimitRange the operator keeps
// in a namespace it created. A quota on CPU or memory refuses every pod that
// does not state them, so the limits give each container defaults.
type NamespaceGuards struct {
	// quota is the namespace's ResourceQuota, spec.hard.
	// +required
	// +kubebuilder:validation:XValidation:rule="self.size() > 0",message="quota must name at least one resource"
	Quota corev1.ResourceList `json:"quota,omitempty"`

	// containers is the namespace's LimitRange for each container.
	// +required
	Containers ContainerLimits `json:"containers,omitzero"`

	// objects are applied in the namespace beside its quota and limits, for what
	// the cluster needs in every tenant namespace and the operator does not know
	// about, such as a network or pod security policy of a custom kind. Each
	// manifest is a whole namespaced object without metadata.namespace: the
	// operator applies it into the namespace with server-side apply and its own
	// labels (the Company's name and namespace among them) over the object's,
	// again whenever it reconciles the Company, and deletes one the class no
	// longer lists. The schema refuses a kind that runs pods, grants rights or
	// that the operator keeps in the namespace itself; the operator refuses an
	// object that names a namespace, repeats another's kind and name, or is of a
	// cluster-scoped kind or one the cluster does not serve, on the class's
	// Accepted condition and its Companies' NamespacesReady (ObjectRefused). The
	// manager needs rights to each kind named.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Objects []NamespaceObject `json:"objects,omitempty"`
}

// BoxNamespaceGuards is the guards of a company's boxes namespace: those of
// every namespace the operator creates, and where its boxes may connect to.
type BoxNamespaceGuards struct {
	// quota is the namespace's ResourceQuota, spec.hard.
	// +required
	// +kubebuilder:validation:XValidation:rule="self.size() > 0",message="quota must name at least one resource"
	Quota corev1.ResourceList `json:"quota,omitempty"`

	// containers is the namespace's LimitRange for each container. Under
	// boxPods, where it names no ephemeral-storage, every box requests 2Gi of
	// it and is limited at 10Gi (docs/reference/box-pods.md).
	// +required
	Containers ContainerLimits `json:"containers,omitzero"`

	// egress narrows where a box may connect to besides the cluster's DNS
	// and its engine's public port. A box may reach addresses outside the
	// cluster except the cloud metadata endpoints,
	// networkPolicy.egress.exceptCIDRs and these exceptCIDRs, in each
	// address family those lists name a block of, and the pods of
	// egress.to; never another box or the class's networkPolicy.egress.to.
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

	// objects are applied in the namespace beside its quota, limits and network
	// rules, for what the cluster needs in every tenant namespace and the
	// operator does not know about, such as a network or pod security policy of
	// a custom kind. Each manifest is a whole namespaced object without
	// metadata.namespace: the operator applies it into the namespace with
	// server-side apply and its own labels (the Company's name and namespace
	// among them) over the object's, again whenever it reconciles the Company,
	// and deletes one the class no longer lists. The schema refuses a kind that
	// runs pods, grants rights or that the operator keeps in the namespace
	// itself; the operator refuses an object that names a namespace, repeats
	// another's kind and name, or is of a cluster-scoped kind or one the cluster
	// does not serve, on the class's Accepted condition and its Companies'
	// NamespacesReady (ObjectRefused). The manager needs rights to each kind
	// named.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Objects []NamespaceObject `json:"objects,omitempty"`
}

// ContainerLimits is a LimitRange item of type Container.
// +kubebuilder:validation:MinProperties=1
type ContainerLimits struct {
	// default is the limits of a container that states none.
	// +optional
	Default corev1.ResourceList `json:"default,omitempty"`

	// defaultRequest is the requests of a container that states none.
	// +optional
	DefaultRequest corev1.ResourceList `json:"defaultRequest,omitempty"`

	// max is the most a container may ask for.
	// +optional
	Max corev1.ResourceList `json:"max,omitempty"`
}

// CompanyNamespacesStatus is the namespaces the operator created for a
// company under its class's namespaces mode PerCompany, read from the
// namespaces that carry the Company's UID and never cleared while they exist;
// NamespacesReady says whether they are guarded.
// +kubebuilder:validation:MinProperties=1
type CompanyNamespacesStatus struct {
	// workload is the namespace the engine runs in, with its Secrets,
	// volumes, Services, routes and network policies.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Workload string `json:"workload,omitempty"`

	// boxes is the namespace for the company's boxes. The engine starts its
	// boxes as pods there when the class sets boxPods; otherwise they run in
	// the engine pod.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Boxes string `json:"boxes,omitempty"`
}

// CompanyNamespaceLabel is the label, with the namespace of the Company as
// its value, beside CompanyLabel on everything the operator creates outside
// that namespace, which no owner reference can tie to the Company.
const CompanyNamespaceLabel = "crewlet.ai/company-namespace"

// CompanyUIDLabel is the label, with the Company's UID as its value, on each
// namespace the operator creates for it. Only the operator may set it, so a
// namespace is the Company's when it carries the Company's UID, and a
// Company created again under the same name never inherits the namespaces of
// the one before it.
const CompanyUIDLabel = "crewlet.ai/company-uid"

// The app.kubernetes.io/component of the namespaces the operator creates.
const (
	NamespaceComponentWorkload = "workload"
	NamespaceComponentBoxes    = "boxes"
)

// ConditionNamespacesReady reports whether the namespaces a Company's class
// has the operator create for it (namespaces mode PerCompany) exist and carry
// their guards. It is set only under that mode; Ready waits on it, and the
// operator starts no engine for the Company until it is True.
const ConditionNamespacesReady = "NamespacesReady"

// The reasons of NamespacesReady.
const (
	// ReasonNamespacesGuarded is NamespacesReady=True: both namespaces exist
	// with Pod Security, the quota, the limits and the network rules.
	ReasonNamespacesGuarded = "Guarded"

	// ReasonNamespaceTaken is NamespacesReady=False: a namespace of the name
	// exists that the operator did not create for this Company, and it is
	// never adopted.
	ReasonNamespaceTaken = "NamespaceTaken"

	// ReasonNamespaceRetained is NamespacesReady=False: the workload
	// namespace a deleted Company of the same name and namespace kept under
	// deletionPolicy Retain exists. It is never adopted on its own: an
	// administrator deletes it, or labels it with this Company's UID.
	ReasonNamespaceRetained = "NamespaceRetained"

	// ReasonNamespaceTerminating is NamespacesReady=False: a namespace of
	// the name is still being deleted, and is created again once it is gone.
	ReasonNamespaceTerminating = "NamespaceTerminating"

	// ReasonGuardsNotApplied is NamespacesReady=False: the API server did
	// not take a namespace or one of its guards; the message says why.
	ReasonGuardsNotApplied = "GuardsNotApplied"

	// ReasonNamespacesNotDeleted is NamespacesReady=False on a deleted
	// Company whose namespaces, or the box pods in its boxes namespace, the
	// operator may not delete, which holds the Company until it may: its
	// rights to them were taken away.
	ReasonNamespacesNotDeleted = "NamespacesNotDeleted"
)

// The reasons that a Company or a class may not have namespaces of their
// names under namespaces mode PerCompany.
const (
	// ReasonNameReserved is NamespacesReady=False on a Company whose name
	// ends in -box, as every boxes namespace's does, or would give one of its
	// engine's objects the name of a guard in its namespaces.
	ReasonNameReserved = "NameReserved"

	// ReasonPrefixConflict is NamespacesReady=False on a Company, and
	// Accepted=False on its class, when the class's namePrefix starts, or is
	// started by, an older PerCompany class's prefix.
	ReasonPrefixConflict = "PrefixConflict"
)

// NamespaceObject is one object a class applies in each company's namespace.
type NamespaceObject struct {
	// manifest is the whole object, as it would be applied with kubectl and
	// kept as it was written. The API server checks its apiVersion, kind and
	// metadata as an embedded resource's.
	// +required
	// +kubebuilder:validation:EmbeddedResource
	// +kubebuilder:validation:Type=object
	// +kubebuilder:validation:MinProperties=1
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:XValidation:rule="has(self.metadata) && has(self.metadata.name)",message="an object needs metadata.name: the operator applies it by its name in each company's namespace"
	// +kubebuilder:validation:XValidation:rule="!has(self.metadata) || !has(self.metadata.generateName)",message="metadata.generateName would make a new object on every reconcile: name the object"
	// +kubebuilder:validation:XValidation:rule="!((self.apiVersion == 'v1' && self.kind in ['Pod', 'ReplicationController', 'Secret', 'ServiceAccount', 'Service', 'Endpoints', 'PersistentVolumeClaim', 'ResourceQuota', 'LimitRange']) || self.apiVersion.startsWith('apps/') || self.apiVersion.startsWith('batch/') || self.apiVersion.startsWith('autoscaling/') || self.apiVersion.startsWith('rbac.authorization.k8s.io/') || (self.apiVersion.startsWith('discovery.k8s.io/') && self.kind == 'EndpointSlice') || (self.apiVersion.startsWith('policy/') && self.kind == 'PodDisruptionBudget') || (self.apiVersion.startsWith('networking.k8s.io/') && self.kind in ['Ingress', 'NetworkPolicy']) || (self.apiVersion.startsWith('gateway.networking.k8s.io/') && self.kind == 'HTTPRoute'))",message="an object may not be of a kind that runs, scales or reroutes pods or grants rights (Pod, ReplicationController, Endpoints, EndpointSlice, the apps, batch, autoscaling and rbac.authorization.k8s.io groups), nor one the operator keeps in a company's namespaces itself (Secret, ServiceAccount, Service, PersistentVolumeClaim, ResourceQuota, LimitRange, PodDisruptionBudget, Ingress, NetworkPolicy, HTTPRoute)"
	Manifest runtime.RawExtension `json:"manifest,omitempty"`
}

// ReasonObjectRefused is Accepted=False on a class, and NamespacesReady=False
// on each of its Companies, when an object of namespaces.perCompany's
// workload or boxes objects names a namespace, repeats another's kind and
// name, sets owner references, finalizers or a status, is larger than the
// operator takes, or is of a kind the cluster does not serve or that is not
// namespaced. The class's condition names each object; a Company's names
// the class. No namespace is created, nor an engine started, until the class
// is corrected; a Company whose namespaces exist keeps them guarded, with
// the class's other objects applied and none pruned, and an engine that
// already runs runs on.
const ReasonObjectRefused = "ObjectRefused"

// ReasonObjectNameTaken is NamespacesReady=False on a Company when an object
// of a name its class's objects give exists in one of its namespaces and is
// not one the operator applied for the class: it is never adopted. The
// message names it; the class's other objects are applied, the namespaces stay
// guarded, an engine that already runs runs on, and none is started.
const ReasonObjectNameTaken = "ObjectNameTaken"

// NamespaceObjectKindRefused reports whether namespaces.perCompany's objects
// may not be of a kind: one that runs, scales or reroutes pods, grants rights, or that the
// operator keeps in a company's namespaces itself. The schema refuses the same
// kinds; the operator checks again because it prunes what it applied by kind.
func NamespaceObjectKindRefused(group, kind string) bool {
	switch group {
	case "apps", "batch", "autoscaling", "rbac.authorization.k8s.io":
		return true
	case "":
		return slices.Contains([]string{
			"Pod", "ReplicationController", "Secret", "ServiceAccount", "Service", "Endpoints", "PersistentVolumeClaim",
			"ResourceQuota", "LimitRange",
		}, kind)
	case "discovery.k8s.io":
		return kind == "EndpointSlice"
	case "policy":
		return kind == "PodDisruptionBudget"
	case "networking.k8s.io":
		return kind == "Ingress" || kind == "NetworkPolicy"
	case "gateway.networking.k8s.io":
		return kind == "HTTPRoute"
	}
	return false
}

// ReasonNamespacesModeChanged is Accepted=False on a Company whose engine
// ran under a class of the other namespaces mode: in its own namespace
// before its class created namespaces for it, or in the workload namespace
// before its class stopped. Its engine and data stay where they are; it
// names a class of that mode again, or is created again to move. A class of
// the same mode keeps the namespaces the Company owns, whatever their prefix.
const ReasonNamespacesModeChanged = "NamespacesModeChanged"

// ReasonNamespacesAmbiguous is Accepted=False on a Company whose namespaces,
// found by its UID, name no one place for its engine and boxes: more than one
// workload or boxes namespace carries its UID, or its boxes namespace is not
// its workload namespace's name with -box. Only relabelling by an
// administrator makes either; the engine is left as it is until the UID label
// is taken off the namespaces that are not the Company's.
const ReasonNamespacesAmbiguous = "NamespacesAmbiguous"

// RoleLabel says what an object the operator keeps in a namespace it created
// for a company is: one of the engine's (RoleEngine), one of the namespace's
// guards (RoleGuard), or one of its class's objects (RoleObject). None is ever
// taken for another, so pruning a class's objects never reaches a guard.
const RoleLabel = "crewlet.ai/role"

// The values of RoleLabel.
const (
	RoleEngine = "engine"
	RoleGuard  = "guard"
	RoleObject = "object"
)
