package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
)

// CompanyNamespaces is where the engine of each company of a class runs
// (ADR-0009).
// +kubebuilder:validation:XValidation:rule="self.mode == 'PerCompany' ? has(self.perCompany) : !has(self.perCompany)",message="perCompany is required with mode PerCompany, and applies to it only"
// +kubebuilder:validation:MinProperties=1
type CompanyNamespaces struct {
	// mode is whether the operator creates each company's namespaces.
	// +optional
	// +default="Shared"
	Mode CompanyNamespacesMode `json:"mode,omitempty"`

	// perCompany is the namespaces the operator creates for each company
	// under mode PerCompany, and the guards it keeps on them.
	// +optional
	PerCompany PerCompanyNamespaces `json:"perCompany,omitzero"`
}

// CompanyNamespacesMode is whether the operator creates each company's
// namespaces.
// +kubebuilder:validation:Enum=Shared;PerCompany
type CompanyNamespacesMode string

// The company namespace modes.
const (
	// CompanyNamespacesShared runs a company's engine in the namespace of
	// its Company, which whoever writes the Company created.
	CompanyNamespacesShared CompanyNamespacesMode = "Shared"
	// CompanyNamespacesPerCompany makes the operator create two namespaces
	// for each company, one for its engine and one for its boxes, and keep
	// Pod Security, a quota, limits and network rules on both.
	CompanyNamespacesPerCompany CompanyNamespacesMode = "PerCompany"
)

// PerCompanyNamespaces is the two namespaces the operator creates for each
// company of a class: <namePrefix><company> for the engine, its Secrets,
// volumes, routes and policies, and <namePrefix><company>-box for its boxes
// alone. Everything here is the class's: a Company cannot widen its guards.
type PerCompanyNamespaces struct {
	// namePrefix starts the name of each namespace, before the Company's
	// name. A Company's name is at most 47 characters, so the prefix is at
	// most 12, which keeps <namePrefix><company>-box a DNS label. Use the
	// prefix to keep the operator's namespaces apart from every other; a
	// namespace of the name that the operator did not create for the
	// Company is never adopted.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=12
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*)?$`
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('kube-')",message="namePrefix may not start with kube-: Kubernetes reserves those namespaces"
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

	// boxes is the guards of the namespace the company's boxes run in.
	// +required
	Boxes BoxNamespaceGuards `json:"boxes,omitzero"`
}

// NamespaceGuards is the ResourceQuota and the LimitRange the operator keeps
// in a namespace it created. A quota on CPU or memory refuses every pod that
// does not state them, so the limits give each container defaults.
type NamespaceGuards struct {
	// quota is the namespace's ResourceQuota, spec.hard.
	// +required
	Quota corev1.ResourceList `json:"quota,omitempty"`

	// containers is the namespace's LimitRange for each container.
	// +required
	Containers ContainerLimits `json:"containers,omitzero"`
}

// BoxNamespaceGuards is the guards of a company's boxes namespace: those of
// every namespace the operator creates, and where its boxes may connect to.
type BoxNamespaceGuards struct {
	// quota is the namespace's ResourceQuota, spec.hard.
	// +required
	Quota corev1.ResourceList `json:"quota,omitempty"`

	// containers is the namespace's LimitRange for each container.
	// +required
	Containers ContainerLimits `json:"containers,omitzero"`

	// egress narrows where a box may connect to besides DNS and its
	// engine's public port, as networkPolicy.egress does for the engine.
	// Unset, a box may connect where the engine may, its namespace's pods
	// apart: every address outside the cluster but the cloud metadata
	// endpoints and networkPolicy.egress.exceptCIDRs, and egress.to.
	// +optional
	Egress NetworkPolicyEgress `json:"egress,omitzero"`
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
// company under its class's namespaces mode PerCompany.
// +kubebuilder:validation:MinProperties=1
type CompanyNamespacesStatus struct {
	// workload is the namespace the engine runs in.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Workload string `json:"workload,omitempty"`

	// boxes is the namespace the company's boxes run in.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Boxes string `json:"boxes,omitempty"`
}

// CompanyNamespaceLabel is the label, with the namespace of the Company as
// its value, beside CompanyLabel on everything the operator creates outside
// that namespace, which no owner reference can tie to the Company.
const CompanyNamespaceLabel = "crewlet.ai/company-namespace"

// The app.kubernetes.io/component of the namespaces the operator creates.
const (
	NamespaceComponentWorkload = "workload"
	NamespaceComponentBoxes    = "boxes"
)

// ConditionNamespacesReady reports whether the namespaces a Company's class
// has the operator create for it (namespaces mode PerCompany) exist and carry
// their guards. It is set only under that mode, and Ready waits on it.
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

	// ReasonNamespaceTerminating is NamespacesReady=False: a namespace of
	// the name is still being deleted, and is created again once it is gone.
	ReasonNamespaceTerminating = "NamespaceTerminating"
)
