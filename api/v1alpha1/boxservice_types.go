package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BoxServiceSettings names the box service a class's companies run their
// executor boxes on, in each company's boxes namespace, and the size of
// those boxes (ADR-0014). The service runs in the cluster and answers
// Crewlet's remote box protocol; crewlet-sandboxd, which ships with the
// operator, is one.
type BoxServiceSettings struct {
	// namespace is the box service's namespace. The operator keeps one
	// Secret there for each company of the class, named <company
	// namespace>.<company name> and labelled
	// crewlet.ai/box-service-account=true: the company's account, which
	// holds the SHA-256 digest of every token the service accepts from the
	// company's engine, never a token, with the company's boxes namespace
	// and the limits below. It deletes the Secret with the Company.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Namespace string `json:"namespace,omitempty"`

	// serviceName is the box service's Service in namespace. Each company's
	// engine dials it at https://<serviceName>.<namespace>.svc:<port>,
	// Crewlet's providers.sandbox.remote.url, with its company's token.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	ServiceName string `json:"serviceName,omitempty"`

	// port is the Service's port that serves the protocol over https.
	// Unset is 8443.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port,omitempty"`

	// image is the image every box of the class's companies runs, by tag or
	// by digest. It holds sh and the harnesses its seats' executors run on,
	// and runs as user 10001, the engine image's user: an image built from
	// the engine image, as the harness images are, is one. A box's home,
	// /home/user, and /tmp are volumes of its own.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string `json:"image,omitempty"`

	// runtimeClassName is the RuntimeClass every box runs under: a sandboxed
	// runtime such as gVisor, whose nodes the RuntimeClass's own scheduling
	// selects. Unset runs boxes under the nodes' default runtime. The
	// operator only names it: the RuntimeClass and its nodes are the
	// platform's.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="runtimeClassName must be a RuntimeClass's name: lowercase letters, digits, '-' and '.'"
	RuntimeClassName string `json:"runtimeClassName,omitempty"`

	// box is the size of each box: what it requests and is limited to.
	// +optional
	Box BoxSize `json:"box,omitzero"`

	// maxBoxesPerCompany is how many boxes each company of the class may
	// have at once, running or paused: a company's size is its class. The
	// service refuses a box past it as at capacity, which holds the run
	// until a box of the company goes. Unset is 2.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=64
	MaxBoxesPerCompany int32 `json:"maxBoxesPerCompany,omitempty"`

	// tokenRotationSeconds is how long a company's engine presents one token
	// before the operator rotates it. A rotation adds the new token's
	// digest to the company's account, gives the engine the token once the
	// service reports holding it (a minute later at the latest), through its
	// secret store and without a restart, and removes the old digest an hour
	// after that. Unset is 2592000 (30 days).
	// +optional
	// +kubebuilder:validation:Minimum=86400
	TokenRotationSeconds int32 `json:"tokenRotationSeconds,omitempty"`
}

// BoxSize is what one box requests and is limited to: the same value for
// both, so a box gets what it was sized for wherever it is placed.
// +kubebuilder:validation:MinProperties=1
type BoxSize struct {
	// cpu is each box's CPU. Unset is 1.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('100m'))",message="box.cpu must be at least 100m: a harness's own runtime does not start in less"
	CPU *resource.Quantity `json:"cpu,omitempty"`

	// memory is each box's memory. Unset is 2Gi.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('512Mi'))",message="box.memory must be at least 512Mi: a harness's own runtime and a git checkout do not fit in less"
	Memory *resource.Quantity `json:"memory,omitempty"`

	// ephemeralStorage bounds what each box writes: its home, /tmp and its
	// container's own layer together. A box that writes more is evicted,
	// and its run carried on in a fresh box. Unset is 10Gi.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('1Gi'))",message="box.ephemeralStorage must be at least 1Gi: a box holds a checkout of the seat's repository and its harness's home"
	EphemeralStorage *resource.Quantity `json:"ephemeralStorage,omitempty"`
}

// ReasonBoxServiceAccountNotPublished is RuntimeReady=False when the API
// server refused the operator's write of a Company's box service account,
// in the namespace of its class's spec.boxService, or of its engine's token
// beside the engine: the engine is given no token its box service does not
// accept, so the pods are held as they are.
const ReasonBoxServiceAccountNotPublished = "BoxServiceAccountNotPublished"

// BoxServiceStatus is the company's account on its class's box service, as
// the service last reported it: its boxes now, and its running totals.
// +kubebuilder:validation:MinProperties=1
type BoxServiceStatus struct {
	// reportedAt is when the service wrote the report. A report that stops
	// moving is a service that stopped serving the company
	// (BoxServiceReported says so).
	// +required
	ReportedAt *metav1.Time `json:"reportedAt,omitempty"`

	// boxes is how many boxes the company has, running or paused.
	// +required
	// +kubebuilder:validation:Minimum=0
	Boxes *int32 `json:"boxes,omitempty"`

	// paused is how many of them are paused.
	// +required
	// +kubebuilder:validation:Minimum=0
	Paused *int32 `json:"paused,omitempty"`

	// maxBoxes is how many boxes the company may have at once.
	// +required
	// +kubebuilder:validation:Minimum=0
	MaxBoxes *int32 `json:"maxBoxes,omitempty"`

	// boxesMade counts the boxes the service has made for the company.
	// +required
	// +kubebuilder:validation:Minimum=0
	BoxesMade *int64 `json:"boxesMade,omitempty"`

	// atCapacity counts the boxes the service refused the company because a
	// limit was reached: the company's, the service's or the cluster's.
	// +required
	// +kubebuilder:validation:Minimum=0
	AtCapacity *int64 `json:"atCapacity,omitempty"`

	// boxSeconds sums the seconds every box of the company has existed.
	// +required
	// +kubebuilder:validation:Minimum=0
	BoxSeconds *int64 `json:"boxSeconds,omitempty"`
}

// ConditionBoxServiceReported reports whether the company's class's box
// service serves it: True while its report is fresh, False where the service
// has not reported it lately or the operator could not grant the service its
// boxes namespace. A Company reports it only while its class names a box
// service, and after that until what the service was granted and made in
// the company's boxes namespace is gone. It does not count towards Ready.
const ConditionBoxServiceReported = "BoxServiceReported"

// The reasons of BoxServiceReported.
const (
	// ReasonBoxServiceReporting is BoxServiceReported=True: the service
	// reported the company within the last few minutes.
	ReasonBoxServiceReporting = "BoxServiceReporting"
	// ReasonBoxServiceNotReporting is BoxServiceReported=False: the service
	// wrote no report of the company, or none lately.
	ReasonBoxServiceNotReporting = "BoxServiceNotReporting"
	// ReasonBoxServiceNotBound is BoxServiceReported=False: the operator
	// could not grant the service the company's boxes namespace.
	ReasonBoxServiceNotBound = "BoxServiceNotBound"
	// ReasonBoxServiceNotWithdrawn is BoxServiceReported=False once the
	// class names no box service: what the one it named was granted and made
	// in the company's boxes namespace is not all gone yet, or the operator
	// may not remove it.
	ReasonBoxServiceNotWithdrawn = "BoxServiceNotWithdrawn"
)
