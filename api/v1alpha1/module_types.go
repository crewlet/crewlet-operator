package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// CompanyModule is one integration the company installs beside Crewlet's own:
// a package its author publishes, which every engine pod runs by its digest.
// Installing one connects nothing: an Integration with a module member does.
type CompanyModule struct {
	// name is what the company calls the module: small letters, digits and
	// single underscores, beginning with a letter. An Integration names it
	// under module.name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Name string `json:"name,omitempty"`

	// source is the address the module was published to, in a public registry
	// and without a version, such as ghcr.io/acme/crewlet-stripe. Unset is a
	// module somebody added to the company as a file, whose package the
	// engine must hold already: it has nowhere to fetch it from.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=320
	Source string `json:"source,omitempty"`

	// version is the module's version, as its author numbers it (2.1.0). The
	// package has to say the same.
	// +required
	// +kubebuilder:validation:MinLength=5
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.-]+)?$`
	Version string `json:"version,omitempty"`

	// digest is the SHA-256 of the module's package, as sha256: and 64 hex
	// digits. The engine runs the package with this digest and no other.
	// +required
	// +kubebuilder:validation:MinLength=71
	// +kubebuilder:validation:MaxLength=71
	// +kubebuilder:validation:Pattern=`^sha256:[a-f0-9]{64}$`
	Digest string `json:"digest,omitempty"`
}

// ModuleSetting is the answer to one question of a module's form. The module
// says which there are and what each may hold: the engine's dry run refuses an
// answer that doesn't fit, at the object that gives it.
// +kubebuilder:validation:XValidation:rule="[has(self.text), has(self.toggle), has(self.list), has(self.seatRef), has(self.secretKeyRef)].filter(x, x).size() == 1",message="exactly one of text, toggle, list, seatRef or secretKeyRef must be set"
type ModuleSetting struct {
	// name is the setting's name, as the module's form has it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Name string `json:"name,omitempty"`

	// text answers a question for words, an address or one of the module's
	// choices. A ${NAME} in it, or in list, keeps the object from being
	// applied: name a credential through secretKeyRef.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4096
	Text string `json:"text,omitempty"`

	// toggle answers a question that is on or off.
	// +optional
	Toggle *bool `json:"toggle,omitempty"`

	// list answers a question for several texts.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=200
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=512
	List []string `json:"list,omitempty"`

	// seatRef answers a question for one of the company's agents with an
	// Agent Seat.
	// +optional
	SeatRef LocalObjectReference `json:"seatRef,omitzero"`

	// secretKeyRef answers a question for a credential with a Secret key.
	// +optional
	SecretKeyRef SecretKeyReference `json:"secretKeyRef,omitzero"`
}

// ModuleIntegration connects one of the company's modules to an account at its
// app, or one of a module's products at the account that the module is
// connected to.
// +kubebuilder:validation:XValidation:rule="!has(self.base) || has(self.product)",message="base is the connection that a product rests on: set product too, or leave base out"
// +kubebuilder:validation:XValidation:rule="(has(self.connection) ? self.connection : (has(self.product) ? self.product : self.name)) == (has(oldSelf.connection) ? oldSelf.connection : (has(oldSelf.product) ? oldSelf.product : oldSelf.name))",message="the connection's name (connection, else product, else name) is immutable: what the engine keeps for a connection is under it"
type ModuleIntegration struct {
	// name is the module this connects, by its name in the Company's
	// spec.modules. With product it is the module that has the product.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Name string `json:"name,omitempty"`

	// product connects one of the module's products, for a module that has
	// several, each with settings, tools and agents of its own. It works
	// with what the company gave the module itself, which an Integration
	// without a product connects. Crewlet's `product`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Product string `json:"product,omitempty"`

	// base is the connection to the module itself that the product rests on.
	// Unset is the one with the module's own name. Crewlet's `base`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Base string `json:"base,omitempty"`

	// connection is what the company calls this connection. Unset is the
	// product's name, and the module's own without one. A second account at
	// the same app is a second Integration with a connection of its own.
	// Seats name it under spec.integrations.modules, its events arrive at
	// /webhooks/<connection>, and its tools are called <connection>_<tool>.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Connection string `json:"connection,omitempty"`

	// settings are the answers to the module's form. One that is still
	// missing is no fault: some apps show their key only once they have the
	// connection's address.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	Settings []ModuleSetting `json:"settings,omitempty"`

	// approverRefs name the Human Seats asked first about a call the module
	// holds for an administrator's yes. Only an administrator answers one;
	// unset asks every administrator. Crewlet's `approvers`.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	ApproverRefs []LocalObjectReference `json:"approverRefs,omitempty"`

	// spend caps what the module's agents may ask to spend on each account
	// at its app, in the account's own currency. An account without both caps
	// refuses every spend call, while reading and pausing go on. The engine's
	// dry run refuses caps for a module with no tool that spends. Crewlet's
	// `spend`.
	// +optional
	Spend GrowthSpend `json:"spend,omitzero"`
}

// ModulePermissionLevel is how much of one of an app's permissions a seat
// holds: Crewlet's `read` and `write`, which the dashboard calls Read-only and
// Read and write.
// +kubebuilder:validation:Enum=Read;Write
type ModulePermissionLevel string

// The levels of a permission.
const (
	ModulePermissionRead  ModulePermissionLevel = "Read"
	ModulePermissionWrite ModulePermissionLevel = "Write"
)

// ModulePermission is one of an app's permissions, as a seat holds it.
type ModulePermission struct {
	// name is the permission's name, as the module has it, such as contents.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Name string `json:"name,omitempty"`

	// level is how much of it the seat holds. Write includes reading.
	// +required
	Level ModulePermissionLevel `json:"level,omitempty"`
}

// ModuleIdentity is whose account an agent works with at a module's app: its
// own, which Crewlet makes, or the company's. Crewlet's `own` and `company`.
// +kubebuilder:validation:Enum=Own;Company
type ModuleIdentity string

// The identities of an agent at a module's app.
const (
	ModuleIdentityOwn     ModuleIdentity = "Own"
	ModuleIdentityCompany ModuleIdentity = "Company"
)

// ModuleSeatIntegration is one agent's part in a connected module.
type ModuleSeatIntegration struct {
	// connection is the connection's name: the Integration's
	// module.connection, or where it gives none its module.product, else its
	// module.name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Connection string `json:"connection,omitempty"`

	// enabled turns the agent on or off there.
	// +required
	Enabled *bool `json:"enabled,omitempty"`

	// identity is whose account the agent works with there, where the module
	// leaves the company that choice. Own is an account Crewlet makes the
	// agent; until it is ready, each of the agent's calls is refused. Company
	// is the company's; an account the agent had of its own is turned off and
	// kept. Unset is what the module says, which another version of it may say
	// differently.
	// +optional
	Identity ModuleIdentity `json:"identity,omitempty"`

	// level is what the agent may do there: one of the levels the module
	// has. Unset is the module's first, which is the least.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=200
	Level string `json:"level,omitempty"`

	// permissions are what the agent holds one by one, where the module has
	// permissions in place of levels. One that is not listed is No access.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=40
	Permissions []ModulePermission `json:"permissions,omitempty"`

	// scope is what the agent is narrowed to, where the module has a scope,
	// such as the projects it may work on. Unset is what the module says an
	// agent without one reaches.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=500
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	Scope []string `json:"scope,omitempty"`

	// settings answer what the module asks about each agent. A secretKeyRef
	// here is the agent's own credential: it is never in the company
	// document. The operator hands it to the engine, which checks at the app
	// whose it is before it keeps it, and the Seat says what the engine
	// answered.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	Settings []ModuleSetting `json:"settings,omitempty"`
}

// SeatModuleAccount is a person's account at one connected module's app.
type SeatModuleAccount struct {
	// connection is the connection's name: the Integration's
	// module.connection, or where it gives none its module.product, else its
	// module.name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`
	Connection string `json:"connection,omitempty"`

	// account is the person's account there, as the module asks for it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^\S(.*\S)?$`
	// +kubebuilder:validation:XValidation:rule="!self.contains('${')",message="account may not hold ${: the engine reads a ${NAME} there as a reference, resolved from its own secret store and environment, which hold credentials that are not this object's to name"
	Account string `json:"account,omitempty"`
}

// ModuleSeatStatus is the last answer the engine gave about the credentials a
// Seat gives one connected module.
type ModuleSeatStatus struct {
	// connection is the connection's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	Connection string `json:"connection,omitempty"`

	// observed identifies the Secrets' versions that were handed over: a hash
	// of their names, keys, UIDs and resource versions, and of no value.
	// +optional
	// +kubebuilder:validation:MinLength=64
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
	Observed string `json:"observed,omitempty"`

	// observedGeneration is the Seat's metadata.generation then.
	// +optional
	// +kubebuilder:validation:Minimum=1
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// askedAt is when the engine answered.
	// +optional
	AskedAt *metav1.Time `json:"askedAt,omitempty"`

	// storedAs are the names the engine keeps the credentials under, once it
	// took them.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=512
	StoredAs []string `json:"storedAs,omitempty"`

	// reason is why it did not: CredentialRefused or AppUnanswered.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	Reason string `json:"reason,omitempty"`

	// message is the engine's account of it.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	Message string `json:"message,omitempty"`
}
