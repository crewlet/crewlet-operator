package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// GrowthSpendCap is one account's two spending caps, each a decimal amount
// in the account's own currency. It maps onto one entry of Crewlet's
// spend.accounts. An account without both caps refuses every spend call;
// reads, operate calls and pausing still work. Crewlet refuses a perChange
// above daily, which the engine's dry run reports as Invalid on the
// Integration.
type GrowthSpendCap struct {
	// account names the account by its ID, as the vendor writes it. Crewlet's
	// `account`.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[0-9A-Za-z][0-9A-Za-z_.:/-]*$`
	Account string `json:"account,omitempty"`

	// currency is the account's currency as an ISO 4217 code, such as EUR.
	// It must equal the account's own currency, which the engine reads
	// live, or every spend call on the account is refused. Crewlet's
	// `currency`.
	// +optional
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=3
	// +kubebuilder:validation:Pattern=`^[A-Z]{3}$`
	Currency string `json:"currency,omitempty"`

	// perChange is the most one approved change may add to the account's
	// daily capacity, such as 50.00. Crewlet's `per_change`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=19
	// +kubebuilder:validation:Pattern=`^[0-9]{1,12}(\.[0-9]{1,6})?$`
	PerChange string `json:"perChange,omitempty"`

	// daily is the ceiling on the account's daily capacity after any
	// approved change, such as 200.00. It limits the budgets agents may
	// set, not what the vendor delivers on one day. Crewlet's `daily`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=19
	// +kubebuilder:validation:Pattern=`^[0-9]{1,12}(\.[0-9]{1,6})?$`
	Daily string `json:"daily,omitempty"`
}

// GrowthSpend is the caps of a module whose agents may spend, per account. It
// maps onto Crewlet's spend block of the connection.
// +kubebuilder:validation:MinProperties=1
type GrowthSpend struct {
	// accounts are the caps of each account agents may ask to spend on.
	// Crewlet's `accounts`.
	// +optional
	// +listType=map
	// +listMapKey=account
	// +kubebuilder:validation:MaxItems=200
	Accounts []GrowthSpendCap `json:"accounts,omitempty"`
}

// IntegrationSpec connects a company to a module it installed: the app the
// module is for, and the settings and credentials the module asks for. Who
// makes the seats' accounts at the app is the module's to say.
type IntegrationSpec struct {
	// companyRef names the Company this integration belongs to. Immutable.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="companyRef is immutable"
	CompanyRef CompanyReference `json:"companyRef,omitzero"`

	// module connects an integration the company installed, one its
	// Company's spec.modules lists.
	// +required
	Module ModuleIntegration `json:"module,omitzero"`
}

// IntegrationStatus is what the operator observed about an Integration.
// +kubebuilder:validation:MinProperties=1
type IntegrationStatus struct {
	// conditions are Accepted (the Company exists and has no other
	// Integration for the connection), ResolvedRefs (every Secret key exists),
	// Applied (the integration is in the revision the engine runs) and
	// Healthy (the engine's own check of the connection passes).
	// +optional
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=8
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// observedGeneration is the metadata.generation this status describes.
	// +optional
	// +kubebuilder:validation:Minimum=1
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// webhookURL is the company-wide URL the app delivers webhooks to, when
	// the company is exposed: <publicBaseURL>/webhooks/<connection>, if the
	// module takes events at all. One that gives each agent an address of its
	// own takes them at <webhookURL>/<handle>.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	WebhookURL string `json:"webhookURL,omitempty"`
}

// Integration connects a company to a module it installed: the company-wide
// settings and the credentials the module works with. Credentials that belong
// to one seat are on the Seat.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=intg,categories=crewlet
// +kubebuilder:printcolumn:name="Company",type=string,JSONPath=`.spec.companyRef.name`
// +kubebuilder:printcolumn:name="Applied",type=string,JSONPath=`.status.conditions[?(@.type=="Applied")].status`
// +kubebuilder:printcolumn:name="Healthy",type=string,JSONPath=`.status.conditions[?(@.type=="Healthy")].status`
// +kubebuilder:printcolumn:name="Webhook",type=string,JSONPath=`.status.webhookURL`,priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Integration struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is the standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the integration's desired state.
	// +required
	Spec IntegrationSpec `json:"spec,omitzero"`

	// status is the integration's observed state.
	// +optional
	Status IntegrationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// IntegrationList contains a list of Integration.
type IntegrationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Integration `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Integration{}, &IntegrationList{})
		return nil
	})
}
