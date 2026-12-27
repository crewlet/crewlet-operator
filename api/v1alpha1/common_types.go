package v1alpha1

// This file holds the small types every kind shares: references to other
// objects and to Secrets, environment variables, and the condition vocabulary.
//
// References are always typed structs, never bare strings, so that a later
// field (a kind, a namespace) can be added without changing the shape of every
// object that already uses the reference.

// CompanyReference names the Company a namespaced object belongs to. The
// Company is always in the referring object's own namespace: an object can be
// part of exactly one company, and a reference across namespaces would let one
// tenant attach objects to another's company.
type CompanyReference struct {
	// name is the metadata.name of a Company in this object's namespace.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`
}

// LocalObjectReference names another object of the kind the referring field
// documents, in the referring object's own namespace.
type LocalObjectReference struct {
	// name is the metadata.name of the referenced object.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`
}

// SecretKeyReference selects one key of a Secret in the referring object's
// namespace. The operator reads the value when it renders the company and
// pushes it into the engine's encrypted secret store; the value itself never
// appears in the company document, in a pod template or in any status.
type SecretKeyReference struct {
	// name is the metadata.name of the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`

	// key is the key within the Secret's data.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[-._a-zA-Z0-9]+$`
	Key string `json:"key,omitempty"`
}

// SecretReference names a whole Secret in the referring object's namespace.
// It is used where one credential is several values that are always issued
// together (a Slack app's bot token and signing secret, for example); the
// field that holds the reference documents the keys the Secret must carry.
type SecretReference struct {
	// name is the metadata.name of the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`
}

// NamespacedSecretKeyReference selects one key of a Secret in a named
// namespace. Only the cluster-scoped EngineClass uses it: a platform-owned
// value (a managed LLM key, telemetry headers) lives in a namespace the
// platform controls rather than in each tenant's. The value itself still
// reaches every tenant that runs with it (see the field that references
// it); the namespace keeps tenants from the platform's Secret, not from the
// value.
type NamespacedSecretKeyReference struct {
	// namespace is the namespace the Secret is in.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace,omitempty"`

	// name is the metadata.name of the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`

	// key is the key within the Secret's data.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[-._a-zA-Z0-9]+$`
	Key string `json:"key,omitempty"`
}

// NamespacedSecretReference names a whole Secret in a named namespace. Like
// NamespacedSecretKeyReference it is used only by the cluster-scoped
// EngineClass; the field that holds it documents the keys the Secret must
// carry.
type NamespacedSecretReference struct {
	// namespace is the namespace the Secret is in.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace,omitempty"`

	// name is the metadata.name of the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`
}

// SecretValueSource says where a credential's value comes from. It has one
// member today; it is a struct so that a second source can be added without
// reshaping every list that carries credentials.
type SecretValueSource struct {
	// secretKeyRef selects the Secret key that holds the value.
	// +required
	SecretKeyRef SecretKeyReference `json:"secretKeyRef,omitzero"`
}

// ProvisionedVendor is a vendor whose seat accounts the engine creates, under
// an Integration with provisioning Engine. It maps onto the vendor's name in
// the engine's own name for a credential it mints (GitLab is `gitlab`,
// Cloudflare `cloudflare`, DigitalOcean `digitalocean`,
// Scaleway `scaleway`, Atlassian `atlassian`).
// +kubebuilder:validation:Enum=GitLab;Cloudflare;DigitalOcean;Scaleway;Atlassian
type ProvisionedVendor string

// The provisioned vendors.
const (
	ProvisionedGitLab       ProvisionedVendor = "GitLab"
	ProvisionedCloudflare   ProvisionedVendor = "Cloudflare"
	ProvisionedDigitalOcean ProvisionedVendor = "DigitalOcean"
	ProvisionedScaleway     ProvisionedVendor = "Scaleway"
	ProvisionedAtlassian    ProvisionedVendor = "Atlassian"
)

// ProvisionedField is one credential the engine mints for a seat's account at
// a vendor. It maps onto the field in the engine's own name for it (Token is
// `TOKEN`, Email `EMAIL`, APIToken `API_TOKEN`, SecretKey `SECRET_KEY`,
// AccessKey `ACCESS_KEY`).
// +kubebuilder:validation:Enum=Token;Email;APIToken;SecretKey;AccessKey
type ProvisionedField string

// The provisioned fields.
const (
	ProvisionedToken    ProvisionedField = "Token"
	ProvisionedEmail    ProvisionedField = "Email"
	ProvisionedAPIToken ProvisionedField = "APIToken"
	// SecretKey is an API key's secret, and AccessKey the identifier that
	// names it: Scaleway's scw CLI reads both.
	ProvisionedSecretKey ProvisionedField = "SecretKey"
	ProvisionedAccessKey ProvisionedField = "AccessKey"
)

// ProvisionedCredential is one of a seat's credentials the engine mints: an
// Integration with provisioning Engine (GitLab, Cloudflare, Scaleway,
// Atlassian) makes the seat's account at the vendor, mints the account's
// credential, and seals it in the engine's own secret store under a name the
// engine gives it for the seat, `<VENDOR>_<FIELD>_<HANDLE>`, such as
// GITLAB_TOKEN_ANA. At DigitalOcean a person makes the seat's personal access
// token and pastes it; the engine checks it and seals it under the same kind of
// name. The engine hands it to the vendor's tool server itself;
// naming it here hands it to the seat's executor runs too, such as the GitLab
// token git uses in the seat's box. Nothing but the engine ever writes that
// store entry: the operator pushes no value into it and deletes none it finds
// there (ADR-0004).
// +kubebuilder:validation:XValidation:rule="self.vendor in ['GitLab', 'DigitalOcean'] ? self.field == 'Token' : self.vendor == 'Atlassian' ? self.field in ['Token', 'Email'] : self.vendor == 'Cloudflare' ? self.field == 'APIToken' : self.field in ['SecretKey', 'AccessKey']",message="the engine mints a GitLab account's Token, an Atlassian account's Token and Email, a Cloudflare seat's APIToken, a Scaleway seat's SecretKey and AccessKey and a DigitalOcean seat's Token"
type ProvisionedCredential struct {
	// vendor is the vendor whose account the credential is of.
	// +required
	Vendor ProvisionedVendor `json:"vendor,omitempty"`

	// field is which of the account's credentials.
	// +required
	Field ProvisionedField `json:"field,omitempty"`
}

// SeatCredentialSource says where one of a seat's own credentials comes from:
// a Secret key, or the engine, which provisions it (see
// ProvisionedCredential).
// +kubebuilder:validation:XValidation:rule="has(self.secretKeyRef) != has(self.provisioned)",message="exactly one of secretKeyRef and provisioned must be set"
// +kubebuilder:validation:MinProperties=1
type SeatCredentialSource struct {
	// secretKeyRef selects the Secret key that holds the value.
	// +optional
	SecretKeyRef SecretKeyReference `json:"secretKeyRef,omitzero"`

	// provisioned is a credential the engine mints for the seat's account
	// at a vendor, under that vendor's Integration with provisioning Engine.
	// +optional
	Provisioned ProvisionedCredential `json:"provisioned,omitzero"`
}

// SeatEnvVar is a named credential of a seat delivered as an environment
// variable of its sandbox runs (a Seat's spec.sandbox.env): from a Secret, or
// provisioned by the engine.
type SeatEnvVar struct {
	// name is the variable's name. It may not be one Crewlet sets in a box
	// itself, which Crewlet refuses in every company document:
	// CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_WORKSPACE,
	// CREWLET_CHECK_REPO, CREWLET_CHECK_SHA, CREWLET_CHECK_BASE,
	// CREWLET_CHECK_NAME, CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API or
	// CREWLET_CHECK_SUMMARY (Crewlet's ReservedSandboxEnv). Nor may it be one bash or dash
	// keeps for itself, such as UID, RANDOM or SHLVL: not every box's shell
	// would hand a command the value (Crewlet's envref.Exported).
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:XValidation:rule="!(self in ['CREWLET_GIT_ACCESS_FILE', 'CREWLET_GIT_URL', 'CREWLET_WORKSPACE', 'CREWLET_CHECK_REPO', 'CREWLET_CHECK_SHA', 'CREWLET_CHECK_BASE', 'CREWLET_CHECK_NAME', 'CREWLET_CHECK_ATTEMPT', 'CREWLET_CHECK_API', 'CREWLET_CHECK_SUMMARY'])",message="CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_WORKSPACE, CREWLET_CHECK_REPO, CREWLET_CHECK_SHA, CREWLET_CHECK_BASE, CREWLET_CHECK_NAME, CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API and CREWLET_CHECK_SUMMARY are the engine's: Crewlet sets them in a box itself, as a box's credential on Gitlet (the engine's own git host) and the base its clones and pushes reach, the path of the box's workspace and what a check's box is told of the check it runs, and refuses a company document that sets one, since a value here would break a run's clones and pushes, have it look for its checkouts where they are not, or tell a check's command another check than the one it runs; remove it"
	// +kubebuilder:validation:XValidation:rule="!(self in ['BASHOPTS', 'BASHPID', 'BASH_ALIASES', 'BASH_ARGC', 'BASH_ARGV', 'BASH_CMDS', 'BASH_COMMAND', 'BASH_LINENO', 'BASH_SOURCE', 'BASH_SUBSHELL', 'BASH_VERSINFO', 'DIRSTACK', 'EPOCHREALTIME', 'EPOCHSECONDS', 'EUID', 'FUNCNAME', 'GROUPS', 'HISTCMD', 'LINENO', 'OPTIND', 'PPID', 'RANDOM', 'SECONDS', 'SHELLOPTS', 'SHLVL', 'SRANDOM', 'UID', '_'])",message="bash or dash keeps this name for itself, so a command in some boxes would not see the value set here, and Crewlet refuses a company document that sets it; give the variable another name"
	Name string `json:"name,omitempty"`

	// valueFrom is where the value comes from.
	// +required
	ValueFrom SeatCredentialSource `json:"valueFrom,omitzero"`
}

// SecretEnvVar is a named credential delivered as an environment variable,
// such as a harness's model key. Crewlet treats every value in the
// positions that use this type as a credential, so a literal value is not
// accepted: the value always comes from a Secret.
type SecretEnvVar struct {
	// name is the variable's name. It may not be one bash or dash keeps for
	// itself, such as UID, RANDOM or SHLVL: not every box's shell would hand
	// a run's commands the value (Crewlet's envref.Exported).
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:XValidation:rule="!(self in ['BASHOPTS', 'BASHPID', 'BASH_ALIASES', 'BASH_ARGC', 'BASH_ARGV', 'BASH_CMDS', 'BASH_COMMAND', 'BASH_LINENO', 'BASH_SOURCE', 'BASH_SUBSHELL', 'BASH_VERSINFO', 'DIRSTACK', 'EPOCHREALTIME', 'EPOCHSECONDS', 'EUID', 'FUNCNAME', 'GROUPS', 'HISTCMD', 'LINENO', 'OPTIND', 'PPID', 'RANDOM', 'SECONDS', 'SHELLOPTS', 'SHLVL', 'SRANDOM', 'UID', '_'])",message="bash or dash keeps this name for itself, so a command in some boxes would not see the value set here, and Crewlet refuses a company document that sets it; give the variable another name"
	Name string `json:"name,omitempty"`

	// valueFrom is the Secret key the value is read from.
	// +required
	ValueFrom SecretValueSource `json:"valueFrom,omitzero"`
}

// NamespacedSecretEnvVar is a named credential an EngineClass gives, delivered
// as an environment variable whose value is read from a Secret in a namespace
// the platform controls, such as a platform model provider's key. Like
// SecretEnvVar it takes no literal value, and like NamespacedSecretKeyReference
// it is used only by the cluster-scoped EngineClass.
type NamespacedSecretEnvVar struct {
	// name is the variable's name. It may not be one bash or dash keeps for
	// itself, such as UID, RANDOM or SHLVL: not every box's shell would hand
	// a run's commands the value (Crewlet's envref.Exported).
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:XValidation:rule="!(self in ['BASHOPTS', 'BASHPID', 'BASH_ALIASES', 'BASH_ARGC', 'BASH_ARGV', 'BASH_CMDS', 'BASH_COMMAND', 'BASH_LINENO', 'BASH_SOURCE', 'BASH_SUBSHELL', 'BASH_VERSINFO', 'DIRSTACK', 'EPOCHREALTIME', 'EPOCHSECONDS', 'EUID', 'FUNCNAME', 'GROUPS', 'HISTCMD', 'LINENO', 'OPTIND', 'PPID', 'RANDOM', 'SECONDS', 'SHELLOPTS', 'SHLVL', 'SRANDOM', 'UID', '_'])",message="bash or dash keeps this name for itself, so a command in some boxes would not see the value set here, and Crewlet refuses a company document that sets it; give the variable another name"
	Name string `json:"name,omitempty"`

	// valueFrom is the Secret key the value is read from.
	// +required
	ValueFrom NamespacedSecretValueSource `json:"valueFrom,omitzero"`
}

// EnvVar is an environment variable set on the engine's pods. Unlike
// SecretEnvVar it may carry a literal value, because it is not a Crewlet
// credential position but platform wiring (a feature flag, an endpoint); a
// sensitive value is referenced from a Secret with valueFrom, which Kubernetes
// resolves when it starts the container, so the value never appears in the pod
// template.
// +kubebuilder:validation:XValidation:rule="has(self.value) != has(self.valueFrom)",message="exactly one of value and valueFrom must be set"
type EnvVar struct {
	// name is the variable's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	Name string `json:"name,omitempty"`

	// value is the variable's literal value. An empty string is a valid
	// value, which is why the field is a pointer.
	// +optional
	// +kubebuilder:validation:MaxLength=4096
	Value *string `json:"value,omitempty"`

	// valueFrom reads the value from a Secret key in the Company's namespace.
	// +optional
	ValueFrom SecretValueSource `json:"valueFrom,omitzero"`
}

// NamespacedSecretValueSource says where a value set by the cluster-scoped
// EngineClass comes from: a Secret in a namespace the platform controls.
type NamespacedSecretValueSource struct {
	// secretKeyRef selects the Secret key that holds the value.
	// +required
	SecretKeyRef NamespacedSecretKeyReference `json:"secretKeyRef,omitzero"`
}

// ClassEnvVar is an environment variable an EngineClass sets on the engine
// pods of every Company of the class: platform wiring such as the address of
// the platform's own API. A value from a Secret is copied by the operator into
// a Secret it owns in each Company's namespace and referenced from the pod, as
// telemetry headers are, so the value never appears in the pod template and the
// platform's Secret never has to be readable from a tenant namespace. The
// value is in every tenant's engine pod all the same, where code the tenant
// runs can read it: put nothing here a tenant must not hold.
// +kubebuilder:validation:XValidation:rule="has(self.value) != has(self.valueFrom)",message="exactly one of value and valueFrom must be set"
type ClassEnvVar struct {
	// name is the variable's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	Name string `json:"name,omitempty"`

	// value is the variable's literal value. An empty string is a valid
	// value, which is why the field is a pointer.
	// +optional
	// +kubebuilder:validation:MaxLength=4096
	Value *string `json:"value,omitempty"`

	// valueFrom reads the value from a Secret key in a namespace the
	// platform controls.
	// +optional
	ValueFrom NamespacedSecretValueSource `json:"valueFrom,omitzero"`
}

// TokenBudget caps how many LLM tokens may be spent per calendar window on the
// company's clock (spec.timeZone of the Company). Every window is optional and
// independent; an absent window is uncapped. It maps onto Crewlet's
// token_budget block.
// +kubebuilder:validation:MinProperties=1
type TokenBudget struct {
	// day is the most tokens one local day, midnight to midnight, may spend.
	// +optional
	// +kubebuilder:validation:Minimum=1
	Day int64 `json:"day,omitempty"`

	// week is the most tokens one ISO week, starting on Monday, may spend.
	// +optional
	// +kubebuilder:validation:Minimum=1
	Week int64 `json:"week,omitempty"`

	// month is the most tokens one calendar month may spend.
	// +optional
	// +kubebuilder:validation:Minimum=1
	Month int64 `json:"month,omitempty"`
}

// Condition types. Every kind reports a subset; each kind's status documents
// which.
const (
	// ConditionReady summarises a Company: True when it is Accepted, its
	// engine runs (RuntimeReady), its routes are in place (Exposed) and the
	// engine runs its document (ConfigApplied). When it is False its reason
	// is the reason of the first of those that is not True, in that order,
	// except that a suspended Company reports Suspended. Generic health
	// checks (kstatus, Argo CD, Flux) read this one.
	//
	// On an agent Seat, Ready reports whether the seat runs: LeaseHeld while
	// an engine node holds its lease, as the engine's GET /fleet reports,
	// naming the provider its executor runs on and the pod it runs in, and
	// Unplaced while none does, or PoolNotFound when none can, as the Company
	// does not declare the seat's pool.
	ConditionReady = "Ready"

	// ConditionRuntimeReady reports whether a Company's engine pods exist,
	// run the requested version and pass their readiness checks.
	ConditionRuntimeReady = "RuntimeReady"

	// ConditionSecretsSynced reports whether every Secret value the company
	// references has been pushed into the engine's secret store.
	ConditionSecretsSynced = "SecretsSynced"

	// ConditionConfigApplied reports whether the engine runs the company
	// document rendered from the Company and its children.
	ConditionConfigApplied = "ConfigApplied"

	// ConditionEngineHealthy reports whether the engine raises an alarm, on any
	// of its pods or of its own (read off GET /fleet), such as backup_age, which
	// says the engine has no recent verified backup and so trims none of its
	// logs. It does not count towards Ready: an engine with an alarm still runs
	// the company, but one whose logs reach their ceiling refuses ordinary
	// writes.
	ConditionEngineHealthy = "EngineHealthy"

	// ConditionIdentityClaimed reports whether anybody has joined the
	// company: whether the engine's identity directory holds a person, who
	// signs in to its dashboard as themselves on a Human seat. A company
	// starts with nobody, and its first person is invited or added with the
	// access token the operator publishes. It does not count towards Ready:
	// a company nobody has joined runs its agent seats all the same.
	ConditionIdentityClaimed = "IdentityClaimed"

	// ConditionOperateServed reports whether the engine serves its operate
	// routes to the operator with the credential the operator minted, read
	// through GET /operate/capabilities. A Company reports it only while its
	// class sets spec.operate. It does not count towards Ready: the operate
	// routes run the deployment, not the company.
	ConditionOperateServed = "OperateServed"

	// ConditionUsageTotalsReported reports whether status.usageTotals holds
	// what the engine last answered GET /operate/v1/usage/totals, read with
	// the operate credential every few minutes. A Company reports it only
	// while its class sets spec.operate. It does not count towards Ready.
	ConditionUsageTotalsReported = "UsageTotalsReported"

	// ConditionGaugesReported reports whether status.gauges holds what the
	// engine answers GET /operate/v1/gauges, read with the operate
	// credential every minute. A Company reports it only while its class
	// sets spec.operate. It does not count towards Ready.
	ConditionGaugesReported = "GaugesReported"

	// ConditionCredentialsPlaced is False while a Secret the operator did not make sits where the
	// class's other accessToken mode keeps its credentials; the operator neither reads nor deletes
	// it. Reported only while one is there; not part of Ready.
	ConditionCredentialsPlaced = "CredentialsPlaced"

	// ConditionExposed reports whether the routes the EngineClass asks for
	// exist and were accepted.
	ConditionExposed = "Exposed"

	// ConditionAccepted reports whether an object's spec is one the
	// operator can act on (for a child: whether its Company exists).
	ConditionAccepted = "Accepted"

	// ConditionResolvedRefs reports whether every object and Secret a child
	// references exists and has the keys it needs, and is what it must be
	// (an Agent seat where the engine runs a turn, an Integration that
	// provisions a provisioned credential). False holds the company's
	// document, and the part reports it on Applied too, except for the
	// findings the operator applies and reports only, because only the part
	// at fault suffers them: a Seat's PoolNotFound, NoProvisioner and
	// NotAnAccountID, and a value a tool server or a seat's executor run is
	// started with that a Secret holds empty (SecretValueEmpty). Applied
	// says which. True names, in its message, every value the child gives a
	// tool server or an executor run under a key an optionalKeys list lets
	// go without it whose Secret or key does not exist, or holds nothing.
	ConditionResolvedRefs = "ResolvedRefs"

	// ConditionApplied reports whether a child is part of the revision the
	// engine runs.
	ConditionApplied = "Applied"

	// ConditionPaused reports whether the engine holds an agent seat
	// paused: True while it does, whoever paused it.
	ConditionPaused = "Paused"

	// ConditionSignedIn reports whether the engine took every credential a
	// Seat gives a connected module (a secretKeyRef under
	// spec.integrations.modules). A Seat that gives none has no such
	// condition, and neither has one under the Observe or the Seed policy,
	// where the operator hands none over.
	ConditionSignedIn = "SignedIn"

	// ConditionHealthy reports what the engine says about an integration:
	// whether its credentials work and its webhooks are registered.
	ConditionHealthy = "Healthy"

	// ConditionSeatsPlaced reports whether every pool a Company's agent
	// seats are placed in, data included, exists and has a ready pod to run
	// them, and whether the seat pools run what the Company and its class ask
	// for. It does not count towards Ready: a Shared pool scaled to zero
	// parks its seats on purpose.
	ConditionSeatsPlaced = "SeatsPlaced"
)

// Condition reasons. A reason is a CamelCase word or phrase that a program can
// switch on; the condition's message is for people.
const (
	// ReasonAvailable is Ready=True on a Company whose engine runs the
	// current revision.
	ReasonAvailable = "Available"

	// ReasonSuspended is Ready=False, RuntimeReady=False and
	// SeatsPlaced=False on a Company with spec.suspend set, once its pods
	// are stopped (RuntimeReady) or are being stopped (Ready, SeatsPlaced),
	// and Ready=False on each of its agent Seats.
	ReasonSuspended = "Suspended"

	// ReasonSuspending is RuntimeReady=False on a suspended Company whose
	// seat pods are still stopping. Its data pods stop once they have: a
	// stopping seat pod hands its last records to a data pod, the only kind
	// that keeps them.
	ReasonSuspending = "Suspending"

	// ReasonConfigPending is Ready=False on a Company whose engine runs
	// and is exposed while ConfigApplied has not been reported for the
	// Company's current generation yet.
	ReasonConfigPending = "ConfigPending"

	// ReasonPodsReady is RuntimeReady=True.
	ReasonPodsReady = "PodsReady"

	// ReasonPodsNotReady is RuntimeReady=False while pods are missing,
	// starting or failing their readiness checks.
	ReasonPodsNotReady = "PodsNotReady"

	// ReasonPreflightRunning is RuntimeReady=False while an engine image
	// validates a Company's configuration before its pods start with it: with
	// another image (engine.preflight Required), or with other engine settings
	// (engine.settings). The pods are held as they are meanwhile.
	ReasonPreflightRunning = "PreflightRunning"

	// ReasonPreflightFailed is RuntimeReady=False when that image refused the
	// configuration; the pods keep what they run, and the message carries what
	// the image said.
	ReasonPreflightFailed = "PreflightFailed"

	// ReasonDowngradeRefused is RuntimeReady=False when the requested engine
	// version is older than the one the data was last written by.
	ReasonDowngradeRefused = "DowngradeRefused"

	// ReasonVersionOverrideNotAllowed is RuntimeReady=False when a Company
	// sets spec.runtime.version and its EngineClass does not allow it.
	ReasonVersionOverrideNotAllowed = "VersionOverrideNotAllowed"

	// ReasonKeyringInvalid is RuntimeReady=False when the company's keyring
	// Secret cannot be read as a keyring: it holds no key, or its active key
	// is not one of them. The operator never rewrites a keyring, because
	// every value the engine has sealed depends on it; the message says
	// what to repair.
	ReasonKeyringInvalid = "KeyringInvalid"

	// ReasonInsecureSignInNotAcknowledged is RuntimeReady=False when the
	// Company's EngineClass lets its companies allow sign-in with a password alone
	// (spec.signIn.secondFactor Optional) and the engine is told people
	// reach it at an address that is not on loopback, without the class's
	// acknowledgement (spec.signIn.acceptInsecure): Crewlet refuses to start
	// on that, so the operator holds the pods back as they are rather than
	// start an engine that cannot boot. The message names the address and
	// the field.
	ReasonInsecureSignInNotAcknowledged = "InsecureSignInNotAcknowledged"

	// ReasonIssuerSignInRefused is RuntimeReady=False when the Company names
	// its client at an OpenID Connect issuer (spec.signIn.oidcClientID) and
	// its EngineClass names no issuer (spec.signIn.oidcIssuer), or the
	// engine is told people reach it at an address that is not https:
	// Crewlet refuses to start so, so the operator holds the pods back as
	// they are. The message names the field or the address.
	ReasonIssuerSignInRefused = "IssuerSignInRefused"

	// ReasonAddressRefused is RuntimeReady=False when an address the
	// operator would tell the engine it is reached at (api.external_url,
	// api.public.external_url, api.artifacts.external_url or an
	// api.auth.allowed_origins entry of the data pod's crewlet.yaml) is one
	// Crewlet refuses to start on. The API refuses such an address where a
	// Company or its class states it, so what reaches this is in practice an
	// artifact origin that meets the dashboard's, or one the operator derives: the host of
	// the class's API route, expanded for a Company whose namespace makes
	// its last label a number (4711, 0x1f), or whose namespace or name does
	// with the template's own characters beside it (0x{{name}} for a Company
	// named cafe), which a browser reads as an IPv4 address. The operator
	// holds the pods back as they are rather than start an engine that
	// cannot boot; the message names the address, where it comes from and
	// what to change.
	ReasonAddressRefused = "AddressRefused"

	// ReasonDataVolumeTooSmall is RuntimeReady=False when the company's data
	// volume gives the engine an event stream (three quarters of it, Crewlet's
	// stream.store_max_bytes) under what a fresh node of Crewlet reserves on
	// it: its thirteen state logs at their floors, 8388608000 bytes, and with
	// the files in the stream's own bucket that bucket beside them, 11184810666
	// bytes in all. The EngineClass API admits no data.storage.size under
	// 11Gi, or 14Gi with the files in the bucket, so what reaches this is a
	// volume claimed under an older floor: a running company's, whose claim
	// template cannot change, or one a class stored before the floor rose
	// stamps on a new company. Crewlet refuses to boot on such a stream
	// wherever it has a state log to create, a fresh node's every log and the
	// logs an engine adds to a stream made before them, so the operator
	// holds the pods back as they are rather than roll an engine that cannot
	// boot; an engine whose image has already moved still cannot run on the
	// volume, and what the hold changes is that the cause is named. The
	// message names the volume, the stream it gives, what a fresh node
	// reserves and the least volume that holds it, and what clears it:
	// growing the claim (docs/concepts/runtime.md, "Growing a company's data
	// volume"), or, for a new company with no claim yet, raising its class's
	// data.storage.size, at which the operator then creates its volume.
	ReasonDataVolumeTooSmall = "DataVolumeTooSmall"

	// ReasonNoAlarms is EngineHealthy=True: the engine raises no alarm.
	ReasonNoAlarms = "NoAlarms"

	// ReasonAlarms is EngineHealthy=False: the engine raises alarms; the
	// message says how many on how many pods and how many of its own, such as
	// one about a tool server that is down, and names the one standing longest
	// with its pod or what it is about.
	ReasonAlarms = "Alarms"

	// ReasonAlarmsNotReported is EngineHealthy=Unknown: a pod has not
	// evaluated its alarms yet, or the engine's fleet could not be read.
	ReasonAlarmsNotReported = "AlarmsNotReported"

	// ReasonPersonEnrolled is IdentityClaimed=True: a person is in the
	// company's identity directory. They may not have chosen a password yet.
	ReasonPersonEnrolled = "PersonEnrolled"

	// ReasonUnclaimed is IdentityClaimed=False: nobody has joined the company
	// yet. The message names its Human seats and how to bring the first
	// person in.
	ReasonUnclaimed = "Unclaimed"

	// ReasonNoHumanSeat is IdentityClaimed=False: nobody has joined the
	// company, and nobody can, because the company the engine runs has no
	// Human seat to put them on.
	ReasonNoHumanSeat = "NoHumanSeat"

	// ReasonIdentityNotReported is IdentityClaimed=Unknown: the engine's
	// health could not be read, the engine could not read its identity
	// directory, or it did not say.
	ReasonIdentityNotReported = "IdentityNotReported"

	// ReasonOperateServed is OperateServed=True: the engine admits the
	// operator's credential on its operate routes. The message names the
	// versions and features it serves.
	ReasonOperateServed = "OperateServed"

	// ReasonOperateUnserved is OperateServed=False: the engine answers the
	// operator's operate request as a path it does not serve. Either the
	// address the operator calls from is outside the class's
	// spec.operate.allowedSources, or the data pod runs a crewlet.yaml without
	// the grant.
	ReasonOperateUnserved = "OperateUnserved"

	// ReasonOperateCredentialRefused is OperateServed=False: the engine
	// refuses the credential in the Secret <company>-operate, which the data
	// pod's crewlet.yaml does not hold the digest of.
	ReasonOperateCredentialRefused = "OperateCredentialRefused"

	// ReasonOperateNotReported is OperateServed=Unknown: the engine could not
	// be asked, or answered something else.
	ReasonOperateNotReported = "OperateNotReported"

	// ReasonUsageTotalsReported is UsageTotalsReported=True: status.usageTotals
	// is the engine's latest answer.
	ReasonUsageTotalsReported = "UsageTotalsReported"

	// ReasonUsageTotalsNotReported is UsageTotalsReported=Unknown: a read was
	// due and could not be made (the engine does not run, is rolling out, or
	// does not serve its operate routes to the operator), or it failed. The
	// message says why; status.usageTotals keeps the last answer read, with
	// its observedAt.
	ReasonUsageTotalsNotReported = "UsageTotalsNotReported"

	// ReasonUsageTotalsUnserved is UsageTotalsReported=False: the engine does
	// not announce the operate.usage_totals feature, so it serves no totals.
	ReasonUsageTotalsUnserved = "UsageTotalsUnserved"

	// ReasonUsageTotalsWentBack is UsageTotalsReported=False: under the source
	// and epoch status.usageTotals holds, the engine answered a total below
	// the one held, or no longer lists a meter held, which it never does
	// within a series. The answer is not recorded, and none is until the
	// engine lists every meter held at least as high again or begins a new
	// epoch; status.usageTotals keeps every total it holds.
	ReasonUsageTotalsWentBack = "UsageTotalsWentBack"

	// ReasonGaugesReported is GaugesReported=True: status.gauges is what the
	// engine answers.
	ReasonGaugesReported = "GaugesReported"

	// ReasonGaugesNotReported is GaugesReported=Unknown: a read was due and
	// could not be made (the engine does not run, is rolling out, or does not
	// serve its operate routes to the operator), or it failed, a 503 from a
	// node that cannot read a gauge among them. The message says why;
	// status.gauges keeps the last answer read, with its observedAt.
	ReasonGaugesNotReported = "GaugesNotReported"

	// ReasonGaugesUnserved is GaugesReported=False: the engine does not
	// announce the operate.gauges feature, so it serves no gauges.
	ReasonGaugesUnserved = "GaugesUnserved"

	// ReasonOperateReadFailed is EngineHealthy, IdentityClaimed,
	// OperateServed and each Integration's Healthy at Unknown: a class that
	// publishes no access token reads them through the operate routes, and a
	// read failed. The message names the route and what it answered.
	ReasonOperateReadFailed = "OperateReadFailed"

	// ReasonAPITokensInvalid is RuntimeReady=False when the company's API
	// tokens Secret, as another controller supplies it, lacks a token or
	// holds one shorter than 43 characters (32 random bytes in base64url)
	// or with characters outside base64, base64url and hex. The operator
	// never rewrites the Secret; the message says what to repair.
	ReasonAPITokensInvalid = "APITokensInvalid"

	// ReasonFounderSeedInvalid is RuntimeReady=False when the Secret a
	// Company's spec.founder.invitationSecretRef names holds an invitation
	// the engine would refuse to start on or never admit: an address that is
	// not a bare email address, a link id that is not a lowercase UUIDv7, or
	// a link secret that is not 32 random bytes in unpadded base64url or is
	// the company's operate credential. The message says which.
	ReasonFounderSeedInvalid = "FounderSeedInvalid"

	// ReasonOperateCredentialInvalid is RuntimeReady=False when the
	// company's operate credential Secret, as another controller supplies
	// it, lacks the credential, holds one shorter than 43 characters or with
	// characters outside base64, base64url and hex, or holds one of the
	// engine's API tokens. The operator never rewrites the Secret; the
	// message says what to repair.
	ReasonOperateCredentialInvalid = "OperateCredentialInvalid"

	// ReasonAccessTokenWithdrawn is RuntimeReady=False while the data pods' template still admits a
	// token the class withdrew (status.apiTokens) and something keeps the operator from writing one
	// without it: the engine is stopped until it can. The message names what.
	ReasonAccessTokenWithdrawn = "AccessTokenWithdrawn"

	// ReasonAccessTokenModeUnsupported is RuntimeReady=False while the class publishes no access token
	// and the image the data pods would run is tagged older than v1.1.0 (v1.0 reads as v1.0.0, and
	// v1.1.0-rc.1 is older): the engine is not run. A tag that is no version (main, a digest) is taken as able.
	ReasonAccessTokenModeUnsupported = "AccessTokenModeUnsupported"

	// ReasonTokenRecordFull is RuntimeReady=False while a rollout that has not finished would leave more
	// earlier tokens than status.apiTokens.previous holds: the engine is stopped until no data pod runs
	// an earlier crewlet.yaml, and none is dropped from the record meanwhile.
	ReasonTokenRecordFull = "TokenRecordFull"

	// ConditionAccessTokenModeSupported, on an EngineClass whose accessToken is None, is False while
	// its engine image is tagged older than v1.1.0 or it allows spec.runtime.version, with which a
	// Company may name one: such a Company's engine is not run. Absent on a class that publishes one.
	ConditionAccessTokenModeSupported = "AccessTokenModeSupported"

	// ReasonEngineVersionsSupported is AccessTokenModeSupported=True.
	ReasonEngineVersionsSupported = "EngineVersionsSupported"

	// ReasonEngineVersionsUnsupported is AccessTokenModeSupported=False; the message says which.
	ReasonEngineVersionsUnsupported = "EngineVersionsUnsupported"

	// ReasonCredentialsLeftBehind is CredentialsPlaced=False: the message
	// names the Secret the operator did not make, which it neither reads
	// nor deletes.
	ReasonCredentialsLeftBehind = "CredentialsLeftBehind"

	// ReasonObjectCredentialsInvalid is RuntimeReady=False when a key of the
	// Company's spec.objects.credentialsSecretRef holds a ${NAME} reference.
	// The operator writes both keys into the engine's crewlet.yaml as they
	// are, and Crewlet replaces every such reference there with a value of
	// the pod's environment, so the engine would reach the bucket with
	// another key than the Secret's. The message names the Secret and the
	// key, never the value.
	ReasonObjectCredentialsInvalid = "ObjectCredentialsInvalid" //nolint:gosec // G101: a condition reason, which holds no credential.

	// ReasonBackupCredentialsInvalid is RuntimeReady=False when a key of the
	// Company's spec.engineBackup.credentialsSecretRef holds a ${NAME} reference,
	// as ReasonObjectCredentialsInvalid is of spec.objects.credentialsSecretRef.
	ReasonBackupCredentialsInvalid = "BackupCredentialsInvalid" //nolint:gosec // G101: a condition reason, which holds no credential.

	// ReasonKeyringMissing is RuntimeReady=False when the company's keyring
	// Secret does not exist while its data StatefulSet or data volume claims
	// do. A new keyring could not open the secrets sealed on the volumes, so
	// the operator generates none and holds the pods back until the Secret
	// is restored from a backup, or the claims are deleted to discard the
	// data.
	ReasonKeyringMissing = "KeyringMissing"

	// ReasonKeyringUnavailable is RuntimeReady=False when the class keeps
	// keyrings in Vault (spec.keyring.source Vault) and the operator could
	// not obtain a new company's wrapped keyring from it: Vault unreachable,
	// or the login or data key refused. The pods are held back and the
	// operator retries; the message names the role and mount.
	ReasonKeyringUnavailable = "KeyringUnavailable"

	// ReasonKeyringNamesRefused is RuntimeReady=False when the class keeps
	// keyrings in Vault and a role or transit key name of its
	// spec.keyring.vault, expanded for the Company, is longer than Crewlet
	// takes. The pods are held back rather than started on a crewlet.yaml
	// the engine refuses; the message names the field.
	ReasonKeyringNamesRefused = "KeyringNamesRefused"

	// ReasonPlatformMailKeysNotPublished is RuntimeReady=False when the
	// operator could not write the Secret that gives the class's mail relay
	// the company's platform mail keys (spec.platformMail.keysNamespace):
	// the engine is given no key the relay does not know, so the data pods
	// are held back as they are. The message says why.
	ReasonPlatformMailKeysNotPublished = "PlatformMailKeysNotPublished"

	// ReasonPlatformMailLinksNotHTTPS is RuntimeReady=False when the class
	// hands the company's platform mail to a relay and the engine is told
	// people reach it at an address that is not https on the default port:
	// every link a mail carries is built on it, which the relay refuses, and
	// Crewlet refuses to start so. The pods are held back as they are.
	ReasonPlatformMailLinksNotHTTPS = "PlatformMailLinksNotHTTPS"

	// ReasonPlatformMailLinkHostRefused is RuntimeReady=False when the class
	// hands the company's platform mail to a relay and the host people reach
	// the company at is one the relay may not accept links to: outside the
	// class's spec.platformMail allowedLinkDomains, or written with a final
	// dot. The operator publishes no key for it, and the pods are held back as
	// they are. The message names the host and why.
	ReasonPlatformMailLinkHostRefused = "PlatformMailLinkHostRefused"

	// ReasonPreviousCompanyObjects is RuntimeReady=False while the keyring
	// or API tokens Secret of an earlier Company of the same name, deleted
	// with deletionPolicy Delete, still exists: the garbage collector is
	// about to delete it, and the pods wait until it has rather than start
	// on keys that are going away.
	ReasonPreviousCompanyObjects = "PreviousCompanyObjects"

	// ReasonEngineClassNotFound is Accepted=False on a Company whose class
	// does not exist, or that names none while no class, or more than one,
	// is the default.
	ReasonEngineClassNotFound = "EngineClassNotFound"

	// ReasonClassNotAllowed is Accepted=False on a Company in a namespace
	// its EngineClass's spec.allowedNamespaces does not select.
	ReasonClassNotAllowed = "ClassNotAllowed"

	// ReasonLimitExceeded is Accepted=False on a Company whose children
	// exceed a limit of its EngineClass.
	ReasonLimitExceeded = "LimitExceeded"

	// ReasonSynced is SecretsSynced=True.
	ReasonSynced = "Synced"

	// ReasonApplied is ConfigApplied=True: the engine reports the epoch of
	// the revision the operator activated applied.
	ReasonApplied = "Applied"

	// ReasonApplying is ConfigApplied=False after the operator activated a
	// revision and before the engine reports it applied: the engine applies
	// a revision asynchronously, and runs the previous one meanwhile. It is
	// also Applied=False on each child whose current generation is in that
	// revision and not in the one the engine ran before.
	ReasonApplying = "Applying"

	// ReasonApplyFailed is ConfigApplied=False when the engine did not apply
	// the revision it was given: it recorded the attempt as failed, or did
	// not report the revision's epoch applied within a minute and twelve
	// seconds. The engine keeps running the revision it applied last; the
	// message carries its status, posture and own account of the failure,
	// and an ApplyFailed event is recorded. It is also Applied=False on
	// each child whose current generation is not in the revision the
	// engine runs.
	ReasonApplyFailed = "ApplyFailed"

	// ReasonDriftCorrected is ConfigApplied=True after the operator
	// overwrote a revision someone else made under the Enforce policy.
	ReasonDriftCorrected = "DriftCorrected"

	// ReasonDrifted is ConfigApplied=False under the Observe policy when the
	// engine runs a document other than the rendered one, and Applied=False
	// on each child whose part of the document differs; the messages name
	// the places that differ.
	ReasonDrifted = "Drifted"

	// ReasonInSync is ConfigApplied=True under the Observe policy when the
	// engine runs the rendered document, although the operator did not write
	// it.
	ReasonInSync = "InSync"

	// ReasonSeeded is ConfigApplied=True under the Seed policy once the
	// engine has a document, whether the operator wrote it or found one
	// there: the engine owns the document from then on.
	ReasonSeeded = "Seeded"

	// ReasonNotManaged is Applied=False on every child of a Company whose
	// document the engine owns (the Seed policy, once the engine has a
	// document), and SecretsSynced=Unknown on a Company whose policy keeps
	// the operator out of the engine's secret store (Observe, and Seed once
	// seeded): the operator does not write what the condition is about.
	ReasonNotManaged = "NotManaged"

	// ReasonEngineUnavailable is ConfigApplied=False while the operator
	// cannot reach the company's engine or its token: the data pod has not
	// started, does not answer, asks to be asked again later, or does not
	// know the operator's token. The message carries what failed. It is
	// also Ready=Unknown on an agent Seat when the engine's fleet could not
	// be read: whether a node holds the seat is not known then.
	ReasonEngineUnavailable = "EngineUnavailable"

	// ReasonWriteRefused is ConfigApplied=False when the engine refuses the
	// operator's token a change to the company document: the engine's Tier A
	// (api.auth.company_writers) names other tokens as the document's
	// writers. The operator renders that list itself, naming its own token
	// under Enforce, so the engine runs a crewlet.yaml the operator did not
	// write. The message names the writers the engine reported.
	ReasonWriteRefused = "WriteRefused"

	// ReasonNotGranted is ConfigApplied=False when the engine knows the
	// operator's token and will not let it make a request the operator
	// needs: the token holds none of the grants the request needs, or the
	// engine's identity directory binds it to a seat the company no longer
	// has. The operator renders its token with admin, which every request it
	// makes needs, so the first is an engine running a crewlet.yaml the
	// operator did not write; the second is undone by an admin of the
	// company. The message names the grants the engine asked for, or the
	// binding.
	ReasonNotGranted = "NotGranted"

	// ReasonSeatHeld is ConfigApplied=False when the engine refuses the
	// document because it takes a human seat out of the company, or makes
	// it an agent's, while a person, a service account or an open
	// invitation in the engine's identity directory holds it. The message
	// names each such seat and what holds it, never who; an admin of the
	// company frees the seat first. It is also Applied=False on a Seat that
	// still exists and is held: one whose kind turned from Human to Agent.
	ReasonSeatHeld = "SeatHeld"

	// ReasonRevisionUnreadable is ConfigApplied=False when the engine cannot
	// ReasonRevisionUnreadable is ConfigApplied=False when the engine cannot
	// open the fleet's revision of the company document (409
	// unreadable_revision or unsealed_revision, or crewlet#142's
	// unreadable_fleet_revision, unknown_seal_revision or
	// unsealed_fleet_revision): it is sealed under a key the keyring does not
	// hold, sealed in a form the engine's build does not read, or stored
	// without a seal. The engine then refuses to show the document and to take
	// any write built from it, and no wait changes that. A sealed revision is
	// replaced by no write, so the operator writes nothing, and somebody has
	// to give the engine what opens it: the key put back in the Secret
	// <company>-keyring, or the build that sealed it. A revision without a
	// seal is replaced by a whole document, which reads nothing from it: under
	// Enforce the operator replaces it with the rendered document as it reads
	// it, recording a Warning event of this reason, and reports this there
	// only for one that lands after that read, until its next look replaces
	// it, ten seconds on; while the rendered document is held, the hold's own
	// reason is reported and the revision stays. Under Seed and Observe, which
	// write no such document, this is reported for as long as the engine runs
	// it. The message names the revision and carries the engine's account and
	// remedy.
	ReasonRevisionUnreadable = "RevisionUnreadable"

	// ReasonInvalid is Applied=False (or ConfigApplied=False) when the
	// engine's dry run refuses the rendered document; the message carries
	// the engine's own words. It is ConfigApplied=False alone when the engine
	// refuses the document for its size (413 body_too_large), which no one
	// object is at fault for: the document, sealed as the activation's body
	// that carries it to every node, is past what one value of the engine's
	// coordination store holds, or it is past what the engine reads of one
	// request. The message names the sizes and says to
	// make the document smaller; the engine stores nothing, and the operator
	// writes again once an object changes.
	ReasonInvalid = "Invalid"

	// ReasonBlocked is Applied=False on a child that is valid but cannot be
	// applied because another object of its company is not, or because a
	// Secret the company references is missing: a document is applied whole
	// or not at all. A child whose current generation is already in the
	// revision the engine runs keeps Applied=True meanwhile.
	ReasonBlocked = "Blocked"

	// ReasonInRevision is Applied=True; the message names the revision, and
	// the condition's observedGeneration is the child's generation that
	// revision was rendered from.
	ReasonInRevision = "InRevision"

	// ReasonRouteAccepted is Exposed=True when every route the class asks
	// for exists and was accepted by its Gateway or Ingress controller.
	ReasonRouteAccepted = "RouteAccepted"

	// ReasonNoRoutes is Exposed=True when the class asks for no route at
	// all: webhooks None or External, the API ClusterInternal, and the
	// artifacts None. There is
	// nothing to wait for, so it does not hold Ready back.
	ReasonNoRoutes = "NoRoutes"

	// ReasonRouteNotAccepted is Exposed=False while a route the class asks
	// for has not been accepted: its Gateway has not attached it, or its
	// Ingress controller has not published an address for it. The message
	// carries what the controller reported.
	ReasonRouteNotAccepted = "RouteNotAccepted"

	// ReasonGatewayAPINotInstalled is Exposed=False, and Accepted=False on
	// the EngineClass, when the class routes through Gateways and the
	// cluster has no Gateway API (no HTTPRoute kind). The operator checks
	// once, when it starts: restart it after installing the Gateway API.
	ReasonGatewayAPINotInstalled = "GatewayAPINotInstalled"

	// ReasonNameConflict is RuntimeReady=False (or Exposed=False, for a
	// route) when an object the operator would write for a Company exists
	// and is not the Company's: a Service, Secret, ConfigMap, ServiceAccount,
	// StatefulSet, NetworkPolicy, HTTPRoute or Ingress of the derived name
	// that someone else created. The operator neither changes nor adopts it;
	// the message names it. Rename or delete it, or give the Company another
	// name. It is also SecretsSynced=False and ConfigApplied=False when the
	// Secret <company>-secret-sync, where the operator keeps what it pushed
	// into the engine's secret store, is someone else's.
	ReasonNameConflict = "NameConflict"

	// ReasonRouteNotHTTPS is Exposed=False when the artifacts route's Gateways
	// have no HTTPS listener for it: the data pod opens no artifact origin.
	ReasonRouteNotHTTPS = "RouteNotHTTPS"

	// ReasonPublicBaseURLMissing is Exposed=False when the class's
	// webhooks.mode is External and the Company does not state its address
	// in spec.exposure.publicBaseURL.
	ReasonPublicBaseURLMissing = "PublicBaseURLMissing"

	// ReasonArtifactsBaseURLMissing is Exposed=False when the class's
	// artifacts.mode is External and the Company does not state its address
	// in spec.exposure.artifactsBaseURL.
	ReasonArtifactsBaseURLMissing = "ArtifactsBaseURLMissing"

	// ReasonPublicBaseURLNotRouted is Exposed=False when the class's
	// webhooks.mode is APIHost and the Company's spec.exposure.publicBaseURL
	// is on the host the webhooks are routed on but under a path or on a port
	// other than 443, which the route does not send to the public listener.
	ReasonPublicBaseURLNotRouted = "PublicBaseURLNotRouted"

	// ReasonWebhooksHostInUse is Exposed=False when the class's webhooks.mode
	// is APIHost and another Company recorded the host this Company's
	// webhooks would be routed on first: they are routed nowhere, and the
	// Company has no public address of the class's.
	ReasonWebhooksHostInUse = "WebhooksHostInUse"

	// ReasonNotExposed is Healthy=False on an integration that needs inbound
	// delivery when the company has no public address
	// (status.endpoints.publicBaseURL).
	ReasonNotExposed = "NotExposed"

	// ReasonNoProvisioner is ResolvedRefs=False on a Seat that names a
	// provisioned credential while no Integration of its Company has
	// provisioning Engine: nothing creates the value, so the engine starts
	// none of the seat's tool servers that take it, unless the key the value
	// is written under is optional, when each starts without it; its chat
	// app, and its executor runs, run without it. The seat is applied, with
	// the reference the engine fills once an Integration provisions.
	ReasonNoProvisioner = "NoProvisioner"

	// ReasonNotAnAccountID is ResolvedRefs=False on a Seat whose
	// spec.contact.atlassianAccount is not in the form of an Atlassian
	// account id while its Company reaches Jira or Confluence on Atlassian
	// Cloud, which names a person by account id alone: an email address, or
	// a Data Center username. Nothing the person does there reaches the seat
	// as theirs, and an agent's mention of them names nobody. The seat is
	// applied with the value as written.
	ReasonNotAnAccountID = "NotAnAccountID"

	// ReasonValid is Accepted=True.
	ReasonValid = "Valid"

	// ReasonGatewayNotFound is Accepted=False on an EngineClass whose
	// Gateway route names a Gateway, with its namespace, that does not
	// exist.
	ReasonGatewayNotFound = "GatewayNotFound"

	// ReasonResolved is ResolvedRefs=True.
	ReasonResolved = "Resolved"

	// ReasonCompanyNotFound is Accepted=False on a child whose
	// spec.companyRef names no Company.
	ReasonCompanyNotFound = "CompanyNotFound"

	// ReasonCompanyNotAccepted is Accepted=False on a child whose Company
	// exists and is not accepted (its class is gone, or it is over its
	// class's limits): nothing of the company is applied meanwhile. The
	// message carries the Company's own Accepted reason and message.
	ReasonCompanyNotAccepted = "CompanyNotAccepted"

	// ReasonRefNotFound is ResolvedRefs=False when a referenced object does
	// not exist.
	ReasonRefNotFound = "RefNotFound"

	// ReasonSecretTooLarge is ResolvedRefs=False (and SecretsSynced=False)
	// when a referenced Secret key holds more than the 64 KiB the engine's
	// secret store accepts.
	ReasonSecretTooLarge = "SecretTooLarge"

	// ReasonSecretNotFound is ResolvedRefs=False (or SecretsSynced=False)
	// when a referenced Secret or Secret key does not exist, but for a value
	// a tool server or a seat's executor run is started with under a key an
	// optionalKeys list lets go without it, which holds nothing back; and
	// RuntimeReady=False when a Secret the engine's pods are given values
	// from does not: one the EngineClass references (telemetry.headersSecretRef,
	// a podTemplate.spec.env valueFrom) or the Company's
	// spec.objects.credentialsSecretRef. On an EngineClass it is
	// Accepted=False when a Secret or key the class references does not
	// exist.
	ReasonSecretNotFound = "SecretNotFound"

	// ReasonSecretValueEmpty is ResolvedRefs=False on an object that gives a
	// tool server or a seat's executor run a value from a Secret key that
	// holds nothing, under a key no optionalKeys list lets go without it,
	// where the value is the one the engine starts with: Crewlet starts no
	// tool server with a value that resolves to nothing, so the server it is
	// given to does not start, for a seat or for the company, and an executor
	// run starts without it, which the engine logs as a gap of the run
	// (sandbox_env_unresolved). The object is applied, and the value reaches
	// the engine once the Secret holds one. Listing the key in the
	// optionalKeys list that governs it has it left out instead: the
	// MCPServer's spec.optionalKeys for a value a tool server is started
	// with, the server's own or a Seat's or a Unit's, though a seat's own
	// credential, the identity its instance acts as, is not one to start
	// without; a Seat's spec.sandbox.optionalKeys, or the step's own, for an
	// executor run's, which is then left out quietly. An MCPServer's
	// spec.oauth.clientSecret is one too, under no list: Crewlet signs in
	// with it, a person's grant at every renewal and a service identity at
	// every access token it is issued, and starts the server only once it
	// holds a value.
	ReasonSecretValueEmpty = "SecretValueEmpty"

	// ReasonOptionalKeyUnused is ResolvedRefs=False on an MCPServer whose
	// spec.optionalKeys names a key no value read from a Secret, or
	// provisioned, is written under: not by its own env or headers, nor by
	// any Seat's or Unit's spec.mcp for it. Nothing is left out for the
	// entry, and the key it was meant for stays one the server is not
	// started without, so Crewlet refuses the document, which is held.
	ReasonOptionalKeyUnused = "OptionalKeyUnused"

	// ReasonConflict is Accepted=False when the object collides with
	// another of its company in a way Crewlet refuses: two Integrations for
	// one vendor (Jira, Confluence and Atlassian are three vendors); two
	// Seats with one handle, one displayName or one contact account (any
	// field of spec.contact); two Units that answer to one key (a
	// displayName or a name, compared without case); or an LLMProvider
	// whose name is also the name of one of the EngineClass's
	// platformLLMProviders the company uses, since both are keys of
	// Crewlet's one providers.llm mapping; or a Seat whose spec.mcp gives an
	// HTTP server a header its Unit's spec.mcp gives the server in another
	// case, since Crewlet lays a unit's values under its members' by the
	// name as written and would send either one; or a Seat whose
	// spec.sandbox.mcpServerRefs names an MCPServer that signs in with
	// OAuth (spec.oauth), since a box is handed a server's credentials once,
	// at its launch, and cannot renew the access token. The message names
	// the other object.
	ReasonConflict = "Conflict"

	// ReasonReferenceNotAllowed is ResolvedRefs=False on an object (or
	// ConfigApplied=False on a Company, for its own fields and engineConfig)
	// that holds a ${NAME} reference in a field the operator renders into the
	// company document. Crewlet resolves one from the engine's own secret
	// store and environment in many fields that hold no credential (an MCP
	// server's url, a provider's base_url), so it would name values that are
	// not the object's. The operator refuses one in every string it
	// renders, a string Crewlet passes on as written (a sandbox setup
	// command) included, except the references it writes itself, so a
	// field Crewlet starts expanding later names none either. A credential
	// is given with a Secret reference.
	//
	// It is also Accepted=False on an EngineClass, and RuntimeReady=False on
	// each of its Companies, whose pods are held as they are, while one of the
	// class's spec.engine.settings holds such a reference: Crewlet expands one
	// in crewlet.yaml from its pod's environment at every start.
	ReasonReferenceNotAllowed = "ReferenceNotAllowed"

	// ReasonCycle is ResolvedRefs=False on a Unit whose parentRef chain
	// leads back to itself.
	ReasonCycle = "Cycle"

	// ReasonHumanSeat is ResolvedRefs=False on a Schedule whose
	// target.seatRef names a Human seat: the engine runs no turn for a
	// person, so the schedule could never fire, and refuses it. Target an
	// Agent seat, or the person's unit with fanOut Each. It is also
	// ResolvedRefs=False on an MCPServer whose access.seatRefs or
	// access.exceptSeatRefs names one, which the engine refuses as well: a
	// person runs no tools.
	ReasonHumanSeat = "HumanSeat"

	// ReasonAgentSeat is ResolvedRefs=False on an Integration whose
	// approverRefs names an Agent seat, as a Google Analytics, Google Ads,
	// Search Console, Google Play, AdMob or AdSense Integration's may: only a
	// person is asked to approve an agent's held acts, so the engine refuses
	// it. Name Human seats alone.
	ReasonAgentSeat = "AgentSeat"

	// ReasonSeatPaused is Paused=True: the engine holds the seat paused, as
	// spec.paused asks or, with spec.paused unset, because a person paused
	// it. The message and status.pause say who paused it, when and why.
	ReasonSeatPaused = "SeatPaused"

	// ReasonSeatRunning is Paused=False: the engine runs the seat, as
	// spec.paused asks or, with it unset, because nobody has it paused.
	ReasonSeatRunning = "SeatRunning"

	// ReasonCredentialsTaken is SignedIn=True: the engine checked each of the
	// seat's credentials at its app, and keeps it sealed.
	ReasonCredentialsTaken = "CredentialsTaken"

	// ReasonCredentialRefused is SignedIn=False when a credential can't be
	// used: the app refuses it, another agent or the company signs in with
	// it, its account has other access than the seat, or the Secret holds
	// nothing or a ${NAME} reference. The message is the engine's where the
	// engine refused it. The operator asks again once the Seat or the Secret
	// changes, and every hour, since access can change at the app alone.
	ReasonCredentialRefused = "CredentialRefused" //nolint:gosec // G101: a condition reason, which holds no credential.

	// ReasonAppUnanswered is SignedIn=False when the app gave the engine no
	// answer about a credential. The operator asks again every five minutes.
	ReasonAppUnanswered = "AppUnanswered"

	// ReasonCredentialsWaiting is SignedIn=Unknown while the operator has not
	// handed over the seat's credentials: the engine does not run the
	// connection yet, or did not answer.
	ReasonCredentialsWaiting = "CredentialsWaiting"

	// ReasonPauseNotManaged is Paused=True or False when the seat's pause
	// differs from spec.paused and the Company's management policy is
	// Observe or Seed, under which the operator changes no pause; the
	// condition's status is the engine's.
	ReasonPauseNotManaged = "PauseNotManaged"

	// ReasonPauseUnknown is Paused=Unknown after the engine answered that it
	// may or may not have recorded the operator's pause or resume. The
	// operator asks again shortly; a second call changes nothing if the
	// first was recorded.
	ReasonPauseUnknown = "PauseUnknown"

	// ReasonPauseRefused is Paused=Unknown when the engine refused the
	// operator's pause or resume; the message is the engine's.
	ReasonPauseRefused = "PauseRefused"

	// ReasonCheckPassed is Healthy=True.
	ReasonCheckPassed = "CheckPassed"

	// ReasonCheckFailed is Healthy=False; the message carries what the
	// engine's integration check found.
	ReasonCheckFailed = "CheckFailed"

	// ReasonAllPoolsServing is SeatsPlaced=True: every pool an agent seat
	// is placed in has a ready pod.
	ReasonAllPoolsServing = "AllPoolsServing"

	// ReasonPoolEmpty is SeatsPlaced=False while a pool an agent seat is
	// placed in has no ready pod: a Shared pool at zero replicas, or a
	// PerSeat seat's pods down. Its seats run nowhere meanwhile; their
	// messages wait. The message names the pools.
	ReasonPoolEmpty = "PoolEmpty"

	// ReasonRolloutBlocked is SeatsPlaced=False while the seat pools keep
	// their previous pod template because the data pods have not finished
	// rolling to the current one: seat pods follow the data pods, never
	// lead them.
	ReasonRolloutBlocked = "RolloutBlocked"

	// ReasonUnplaced is Ready=False on an agent Seat that no engine node
	// holds: its pool has no pod running the engine, the seat is not in the
	// revision the engine runs, or the engine has not placed it yet. Its
	// messages wait for a node.
	ReasonUnplaced = "Unplaced"

	// ReasonLeaseHeld is Ready=True on an agent Seat whose lease an engine
	// node holds, which therefore runs it; status.placement.node names the
	// node, a pod's name.
	ReasonLeaseHeld = "LeaseHeld"

	// ReasonPoolNotFound is ResolvedRefs=False on a Seat whose
	// spec.placement.pool is neither data nor the name of one of its
	// Company's spec.topology.seatPools. The seat is applied, pinned to the
	// label crewlet.ai/undeclared-pool, which no pod carries: it is
	// Ready=False with the reason while no engine node holds it, a seat that
	// ran elsewhere keeps running there (Applied=False, PlacementPending),
	// and the Company reports SeatsPlaced=False with the reason.
	ReasonPoolNotFound = "PoolNotFound"

	// ReasonSeatPoolsNotAllowed is ConfigApplied=False and
	// SeatsPlaced=False on a Company that declares spec.topology.seatPools
	// while its EngineClass's spec.seatPools.policy is not Allowed: the
	// class's data pods open no listener for seat pods to join through, so
	// the operator runs none.
	ReasonSeatPoolsNotAllowed = "SeatPoolsNotAllowed"

	// ReasonPerSeatNotAllowed is Applied=False on a Seat placed in a
	// PerSeat pool while its EngineClass does not set
	// spec.seatPools.allowPerSeat.
	ReasonPerSeatNotAllowed = "PerSeatNotAllowed"

	// ReasonPoolCapacityExceeded is Applied=False on each Seat placed in a
	// PerSeat pool that the company's seat pods cannot admit within its
	// EngineClass's spec.seatPools.maxPods (the seats already running in
	// pods of their own are admitted first, then the older ones), and
	// ConfigApplied=False and SeatsPlaced=False on a Company whose Shared
	// pools alone run more: the operator then keeps the pools' pods as
	// they are and starts no other.
	ReasonPoolCapacityExceeded = "PoolCapacityExceeded"

	// ReasonHarnessAuthNotPortable is Applied=False on a Seat placed in a seat
	// pool that runs on an LLMProvider signed in with a credential
	// bundle. A seat pod keeps the harness's login on its scratch volume, so the
	// bundle is restored at every start, and every pod refreshes the one
	// login on its own: a vendor that rotates refresh tokens then logs the
	// whole company out.
	ReasonHarnessAuthNotPortable = "HarnessAuthNotPortable"

	// ReasonPlacementPending is Applied=False on an agent Seat placed in a
	// pool other than the one the revision the engine runs pins it to,
	// while that pool's StatefulSet has no ready pod, or the Company does
	// not declare the pool: the operator keeps the seat pinned where it
	// runs, so that it is never pinned to pods that are not there, and
	// moves the pin with the first revision after one is.
	ReasonPlacementPending = "PlacementPending"
)

// The keys a Secret must carry where a field references the whole Secret
// (a SecretReference or a NamespacedSecretReference), and the keys of the
// Secrets the operator writes. A program that writes or reads these Secrets
// uses the constants rather than repeating the strings.
const (
	// SlackBotTokenKey holds a seat's Slack bot token, in the Secret named by
	// a Seat's spec.integrations.slack.credentialsSecretRef.
	SlackBotTokenKey = "botToken"
	// SlackSigningSecretKey holds the signing secret of a seat's Slack app,
	// in the same Secret.
	SlackSigningSecretKey = "signingSecret"

	// GitHubAppPrivateKeyKey holds a seat's GitHub App private key (PEM), in
	// the Secret named by a Seat's
	// spec.integrations.github.app.credentialsSecretRef.
	GitHubAppPrivateKeyKey = "privateKey"
	// GitHubAppWebhookSecretKey holds the secret that verifies the app's own
	// webhook deliveries, in the same Secret.
	GitHubAppWebhookSecretKey = "webhookSecret"

	// S3AccessKeyIDKey holds the access key id, in the Secret named by a
	// Company's spec.objects.credentialsSecretRef or
	// spec.engineBackup.credentialsSecretRef.
	S3AccessKeyIDKey = "accessKeyID"
	// S3SecretAccessKeyKey holds the secret access key, in the same Secret.
	S3SecretAccessKeyKey = "secretAccessKey"

	// APIAccessTokenKey holds the bearer token for a company's engine API,
	// in the Secret the operator names in a Company's
	// status.apiAccessSecretRef.
	APIAccessTokenKey = "token"
	// APIAccessURLKey holds the in-cluster base URL of the company's engine
	// API, the same as its status.endpoints.api, in the same Secret, so a
	// consumer that mounts the Secret needs nothing else.
	APIAccessURLKey = "url"

	// FounderEmailKey holds the founder's email address, in the Secret a
	// Company's spec.founder.invitationSecretRef names.
	FounderEmailKey = "email"
	// FounderInvitationIDKey holds the founder's invitation link's id, a
	// lowercase UUIDv7, in the same Secret.
	FounderInvitationIDKey = "invitationID"
	// FounderSecretKey holds the founder's invitation link's secret, 32
	// random bytes in unpadded base64url, in the same Secret.
	FounderSecretKey = "secret"

	// OperateCredentialKey holds a company's operate credential, in the
	// Secret <company>-operate the operator mints while the company's class
	// sets spec.operate.
	OperateCredentialKey = "credential"
)

// CompanyLabel is the label, with the Company's name as its value, on every
// object the operator creates for a Company. Several companies may share a
// namespace, so selectors (the Services', the NetworkPolicy's) match on it
// rather than on the namespace.
const CompanyLabel = "crewlet.ai/company"

// CompanyNamespaceLabel is the label, with the namespace of the Company as
// its value, beside CompanyLabel on what the operator keeps outside that
// namespace for a Company (in its own namespace, say), which no owner
// reference can tie to the Company.
const CompanyNamespaceLabel = "crewlet.ai/company-namespace"

// CompanyUIDLabel is the label, with the Company's UID as its value, on what
// the operator keeps for a Company where an earlier Company of the same name
// may have left one of its own: a Company created again under the name never
// inherits it.
const CompanyUIDLabel = "crewlet.ai/company-uid"

// CompanyFinalizer is the finalizer the operator puts on every Company. It
// holds the Company's deletion until the engine has drained and stopped and
// the data volumes have been kept or deleted as spec.deletionPolicy says.
const CompanyFinalizer = "crewlet.ai/company"
