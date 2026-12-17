package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// TrackerBackend is which work tracker a company runs. It maps onto Crewlet's
// tracker.backend (Worklet is `worklet`, Jira is `jira`, None is `none`).
// +kubebuilder:validation:Enum=Worklet;Jira;None
type TrackerBackend string

// The tracker backends.
const (
	// TrackerWorklet is Worklet, the engine's own tracker.
	TrackerWorklet TrackerBackend = "Worklet"
	// TrackerJira is Jira, connected by the company's Jira Integration.
	TrackerJira TrackerBackend = "Jira"
	// TrackerNone is a company with no tracker.
	TrackerNone TrackerBackend = "None"
)

// TrackerSettings is which work tracker a company runs. It maps onto
// Crewlet's tracker block.
// +kubebuilder:validation:MinProperties=1
type TrackerSettings struct {
	// backend is which tracker the company runs.
	// +optional
	// +default="Worklet"
	Backend TrackerBackend `json:"backend,omitempty"`
}

// KnowledgeBackend is which knowledge base a company runs. It maps onto
// Crewlet's knowledge.backend (Doclet is `doclet`, Confluence is
// `confluence`, None is `none`).
// +kubebuilder:validation:Enum=Doclet;Confluence;None
type KnowledgeBackend string

// The knowledge backends.
const (
	// KnowledgeDoclet is Doclet, the engine's own knowledge base.
	KnowledgeDoclet KnowledgeBackend = "Doclet"
	// KnowledgeConfluence is Confluence, connected by the company's
	// Confluence Integration.
	KnowledgeConfluence KnowledgeBackend = "Confluence"
	// KnowledgeNone is a company with no knowledge base.
	KnowledgeNone KnowledgeBackend = "None"
)

// KnowledgeSettings is which knowledge base a company runs and how it is
// searched. It maps onto Crewlet's knowledge block.
// +kubebuilder:validation:MinProperties=1
type KnowledgeSettings struct {
	// backend is which knowledge base the company runs.
	// +optional
	// +default="Doclet"
	Backend KnowledgeBackend `json:"backend,omitempty"`

	// scope narrows every knowledge search to these containers. Empty
	// searches the whole company. Each is a container key, which Crewlet
	// requires to be an upper-case letter followed by 1 to 9 upper-case
	// letters or digits, such as PLAT. Crewlet's `scope`.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=2
	// +kubebuilder:validation:items:MaxLength=10
	// +kubebuilder:validation:items:Pattern=`^[A-Z][A-Z0-9]{1,9}$`
	Scope []string `json:"scope,omitempty"`

	// skillsContainer is the container holding tool-skill pages, a container
	// key (see scope). Unset takes Crewlet's default container; an empty
	// string turns tool skills off. Crewlet's `skills_container`.
	// +optional
	// +kubebuilder:validation:MaxLength=10
	// +kubebuilder:validation:XValidation:rule="self == '' || self.matches('^[A-Z][A-Z0-9]{1,9}$')",message="skillsContainer must be empty or a container key: an upper-case letter followed by 1 to 9 upper-case letters or digits"
	SkillsContainer *string `json:"skillsContainer,omitempty"`

	// rootSpace is the container holding the company's own pages, a
	// container key (see scope). Unset takes Crewlet's default. Crewlet's
	// `root_space`.
	// +optional
	// +kubebuilder:validation:MinLength=2
	// +kubebuilder:validation:MaxLength=10
	// +kubebuilder:validation:Pattern=`^[A-Z][A-Z0-9]{1,9}$`
	RootSpace string `json:"rootSpace,omitempty"`

	// vectors fuses semantic recall into knowledge and work search; false
	// also stops embedding the corpus. Unset is on exactly when the company
	// has an embeddings provider; true requires one (spec.embeddings).
	// Crewlet's `vectors`.
	// +optional
	Vectors *bool `json:"vectors,omitempty"`
}

// InboxSettings is the company's policy over a person's inbox: the notices
// the engine writes to each person its work concerns. It maps onto
// Crewlet's inbox block.
//
// It is the company's rather than its tracker's, and applies whatever
// tracker the company runs: a person's inbox holds the notices of every part
// of the engine that writes them, Worklet's among them, and one horizon ages
// them all.
// +kubebuilder:validation:MinProperties=1
type InboxSettings struct {
	// retentionSeconds is how long a person's inbox keeps a notice; the
	// history the notice points at is kept regardless. Crewlet keeps the
	// horizon in whole days, so it is a whole number of days in seconds,
	// from 30 days (2592000) to 3650 days (315360000), such as 7776000 for
	// 90 days. Unset takes Crewlet's default of 365 days. Crewlet's
	// `inbox.retention_days`, which is this divided by 86400.
	// +optional
	// +kubebuilder:validation:Minimum=2592000
	// +kubebuilder:validation:Maximum=315360000
	// +kubebuilder:validation:XValidation:rule="self % 86400 == 0",message="retentionSeconds must be whole days, a multiple of 86400 such as 7776000 for 90 days: Crewlet keeps a person's inbox for whole days"
	RetentionSeconds int32 `json:"retentionSeconds,omitempty"`
}

// FounderSeed is a company's first person, seeded as an invitation to admin on
// a Human seat (Crewlet's api.auth.founder). The invitation's address, its
// link's id and the link's secret are in a Secret; only the secret's SHA-256
// reaches the engine. Delivering the link,
// <dashboardBaseURL>/dashboard#/invite/<invitationID>.<secret>, is the
// provisioner's.
type FounderSeed struct {
	// seat is the handle of the Human seat the first person holds. The engine
	// issues the invitation once the company it runs declares the seat.
	// Crewlet's api.auth.founder.seat.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9][a-z0-9-]*$`
	Seat string `json:"seat,omitempty"`

	// invitationSecretRef names the Secret, in the Company's namespace, that
	// holds the invitation: the first person's email address under email
	// (FounderEmailKey), the link's id, a lowercase UUIDv7 minted when the
	// seed is set, under invitationID (FounderInvitationIDKey), and the
	// link's secret, 32 random bytes in unpadded base64url, under secret
	// (FounderSecretKey). Crewlet's api.auth.founder email, invitation_id and
	// invitation_sha256.
	// +required
	InvitationSecretRef SecretReference `json:"invitationSecretRef,omitzero"`
}

// CompanySignInSettings is the company's sign-in policy, Crewlet's sign_in,
// held within its EngineClass's spec.signIn: a value past a limit is refused
// by the engine (ConfigApplied=False Invalid). Every value left out is
// Crewlet's default. Beside it, oidcClientID is the company's client at its
// class's issuer.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="!has(self.oidcClientID) || !has(self.sessionLifetimeSeconds) || self.sessionLifetimeSeconds <= 604800",message="with oidcClientID, sessionLifetimeSeconds may be at most 604800 (7 days): no sign-in through an issuer outlives a week without the person returning to it"
// +kubebuilder:validation:XValidation:rule="!has(self.issuerSecondFactor) || has(self.oidcClientID)",message="issuerSecondFactor needs oidcClientID: it decides who gives a second factor after signing in through the issuer, and a company with no client there signs nobody in through it"
// +kubebuilder:validation:XValidation:rule="!has(self.passwordSignIn) || has(self.oidcClientID)",message="passwordSignIn needs oidcClientID: it decides who may sign in with a password beside the issuer, and a company with no client there lets everyone sign in with one"
type CompanySignInSettings struct {
	// requireSecondFactor is whether a person signing in with a password
	// must also give a code from an authenticator app. Unset is true. false
	// needs a class whose spec.signIn.secondFactor is Optional. Crewlet's
	// `sign_in.require_second_factor`.
	// +optional
	RequireSecondFactor *bool `json:"requireSecondFactor,omitempty"`

	// minPasswordLength is the shortest password a person may set, from 12
	// to 256 characters. Unset is 12. Crewlet's
	// `sign_in.min_password_length`.
	// +optional
	// +kubebuilder:validation:Minimum=12
	// +kubebuilder:validation:Maximum=256
	MinPasswordLength int32 `json:"minPasswordLength,omitempty"`

	// sessionLifetimeSeconds is the longest a session lives from sign-in,
	// however it is used, from an hour (3600) to 30 days (2592000). Unset is
	// 7 days. A shorter value ends a live session at its next request; a
	// longer one reaches only sessions signed in after it. Crewlet's
	// `sign_in.session_lifetime_seconds`.
	// +optional
	// +kubebuilder:validation:Minimum=3600
	// +kubebuilder:validation:Maximum=2592000
	SessionLifetimeSeconds int32 `json:"sessionLifetimeSeconds,omitempty"`

	// idleTimeoutSeconds is how long a session lives unused before its
	// person signs in again, from 15 minutes (900) to 30 days (2592000).
	// Unset is 12 hours. Crewlet's `sign_in.idle_timeout_seconds`.
	// +optional
	// +kubebuilder:validation:Minimum=900
	// +kubebuilder:validation:Maximum=2592000
	IdleTimeoutSeconds int32 `json:"idleTimeoutSeconds,omitempty"`

	// stepUpSeconds is how long one proof of identity authorises sensitive
	// changes before it is asked for again, from 5 minutes (300) to a day
	// (86400). Unset is an hour. Crewlet's `sign_in.step_up_seconds`.
	// +optional
	// +kubebuilder:validation:Minimum=300
	// +kubebuilder:validation:Maximum=86400
	StepUpSeconds int32 `json:"stepUpSeconds,omitempty"`

	// oidcClientID is this company's client at the OpenID Connect issuer its
	// class names (EngineClass spec.signIn.oidcIssuer): a public client with
	// no secret, whose one redirect URI is the company's
	// status.endpoints.dashboardBaseURL followed by /auth/oidc/callback. Set,
	// people the company links to the issuer sign in through it; unset, nobody
	// does. Not the company document's: Crewlet's api.auth.oidc.client_id in
	// the data pod's crewlet.yaml, so a change restarts the data pod.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^[!-~]+$`
	OIDCClientID string `json:"oidcClientID,omitempty"`

	// issuerSecondFactor is who must also give the engine's own second
	// factor, a code from an authenticator app or a recovery code, after
	// signing in through the issuer: nobody (None), every person holding
	// admin (Admins) or everyone (Everyone). Unset is None. A person it asks
	// who holds no second factor here is refused until an administrator's
	// one-time link sets one up. At least the class's
	// spec.signIn.issuerSecondFactor: a value below it is refused by the
	// engine (ConfigApplied=False Invalid). Needs oidcClientID. Crewlet's
	// `sign_in.issuer_second_factor`, applied without a restart.
	// +optional
	IssuerSecondFactor IssuerSecondFactor `json:"issuerSecondFactor,omitempty"`

	// passwordSignIn is who may still sign in with a password beside the
	// issuer: everyone (Everyone), only the people holding admin, the way in
	// while the issuer is down (Admins), or nobody, single sign-on only
	// (Off). Unset is Admins. At most the class's spec.signIn.passwordSignIn:
	// a value past it is refused by the engine (ConfigApplied=False Invalid).
	// Needs oidcClientID. Crewlet's `sign_in.password_sign_in`, applied
	// without a restart.
	// +optional
	PasswordSignIn PasswordSignIn `json:"passwordSignIn,omitempty"`
}

// AtlasSettings is the company's policy over its atlas, the map and catalogue
// of what the company runs on: how long its history is kept, how often each
// connected integration's vendor is read whole for it, and whether its agents
// record in it. It maps onto Crewlet's atlas block. The atlas itself is never
// declared here.
// +kubebuilder:validation:MinProperties=1
type AtlasSettings struct {
	// retentionSeconds is how long the atlas keeps its history: a value
	// somebody replaced, and an entry a person retired that nothing has
	// reported since. What the atlas holds now never expires. Crewlet keeps
	// the horizon in whole days, so it is a whole number of days in seconds,
	// from 90 days (7776000) to 3650 days (315360000). Unset takes Crewlet's
	// default of 400 days. Crewlet's `atlas.retention_days`, which is this
	// divided by 86400.
	// +optional
	// +kubebuilder:validation:Minimum=7776000
	// +kubebuilder:validation:Maximum=315360000
	// +kubebuilder:validation:XValidation:rule="self % 86400 == 0",message="retentionSeconds must be whole days, a multiple of 86400 such as 34560000 for 400 days: Crewlet keeps the atlas's history for whole days"
	RetentionSeconds int32 `json:"retentionSeconds,omitempty"`

	// refreshIntervalSeconds is how often each connected integration's
	// vendor is read whole for the atlas, in seconds. Crewlet refuses an
	// interval under 300: a read shares the credential's rate-limit window
	// with the integration reconcile loop, and an unchanged read writes
	// nothing anyway. Unset takes Crewlet's default of 3600. Crewlet's
	// `atlas.refresh_interval_seconds`.
	// +optional
	// +kubebuilder:validation:Minimum=300
	RefreshIntervalSeconds int32 `json:"refreshIntervalSeconds,omitempty"`

	// agentRecords is whether the company's agents record in the atlas what
	// a tool call of their own turn showed them, and dispute what it holds.
	// false stops both; what agents recorded before stays until a person
	// retires it. Unset takes Crewlet's default, which is on. Crewlet's
	// `atlas.agent_records`.
	// +optional
	AgentRecords *bool `json:"agentRecords,omitempty"`

	// ownerWakes is whether the agent seat that owns an atlas entry is woken
	// when the entry drifts: its health turns to alerting, or its sources
	// come to disagree. Crewlet wakes a seat at most once an entry a day.
	// false wakes nobody; the entry still waits in the atlas's Review. Unset
	// takes Crewlet's default, which is on. Crewlet's `atlas.owner_wakes`.
	// +optional
	OwnerWakes *bool `json:"ownerWakes,omitempty"`
}

// DiagnosticsSettings is what the engine may say about its own defects outside
// the company. It maps onto Crewlet's diagnostics block.
// +kubebuilder:validation:MinProperties=1
type DiagnosticsSettings struct {
	// issueReports is whether the engine reports its own defects to the
	// project. Crewlet's `diagnostics.issue_reports`.
	// +optional
	IssueReports IssueReportsSettings `json:"issueReports,omitzero"`
}

// IssueReportsSettings is the company's choice to report the engine's own
// defects to the project, as anonymous GitHub issues filed by a relay. Each is a
// typed record that holds nothing of the company's, and only a released or clean
// module build of the engine sends one. Where the reports go is the engine's
// constant, and nothing here names it.
// +kubebuilder:validation:MinProperties=1
type IssueReportsSettings struct {
	// enabled turns the reports on. Unset is off. Crewlet's
	// `diagnostics.issue_reports.enabled`.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// ChatBackend is which chat surface a company runs. It maps onto Crewlet's
// chat.backend (Chatlet is `chatlet`, Vendor is `vendor`, None is `none`).
// +kubebuilder:validation:Enum=Chatlet;Vendor;None
type ChatBackend string

// The chat backends.
const (
	// ChatChatlet is Chatlet, Crewlet's own chat: rooms the engine keeps, a
	// room for each unit's channel, read on the dashboard.
	ChatChatlet ChatBackend = "Chatlet"
	// ChatVendor is the Slack the company's Slack Integration (or a seat's
	// Slack app) connects it to.
	ChatVendor ChatBackend = "Vendor"
	// ChatNone is a company with no chat.
	ChatNone ChatBackend = "None"
)

// ChatletSettings is the policy of Chatlet. It maps onto Crewlet's
// chat.chatlet.
// +kubebuilder:validation:MinProperties=1
type ChatletSettings struct {
	// messageRetentionDays is how long a message lives before the engine
	// prunes it: 0 keeps messages for ever, and a horizon is 30 to 3650
	// days, since under a month somebody away could miss a decision before
	// reading it. Unset takes Crewlet's default of 365. Crewlet's
	// `message_retention_days`.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=3650
	// +kubebuilder:validation:XValidation:rule="self == 0 || self >= 30",message="messageRetentionDays must be 0, which keeps messages for ever, or 30 to 3650"
	MessageRetentionDays *int32 `json:"messageRetentionDays,omitempty"`

	// defaultChannelPrivate makes a room created without a stated
	// visibility private; unset, such a room is public, readable by the
	// company's seats. A room created with a visibility keeps it. Crewlet's
	// `default_channel_private`.
	// +optional
	DefaultChannelPrivate *bool `json:"defaultChannelPrivate,omitempty"`

	// typingStatus is when a seat shows in a room that it is working on a
	// message. Unset takes Crewlet's default, Always. Crewlet's
	// `typing_status`.
	// +optional
	TypingStatus WorkingStatus `json:"typingStatus,omitempty"`
}

// ChatSettings is which chat surface a company runs and the policy of
// Chatlet. It maps onto Crewlet's chat block.
// +kubebuilder:validation:XValidation:rule="!has(self.chatlet) || !has(self.backend) || self.backend == 'Chatlet'",message="chatlet applies to backend Chatlet only, or to no backend, which Crewlet derives Chatlet for a company with no Slack"
// +kubebuilder:validation:MinProperties=1
type ChatSettings struct {
	// backend is which chat surface the company runs. Unset derives it, as
	// Crewlet does: Vendor for a company with a Slack Integration or a seat
	// with a Slack app, Chatlet for every other. So
	// there is no default here: a Chatlet written beside such an
	// Integration, or a Vendor without one, is refused by the engine's dry
	// run, reported on the Company, since a company's conversations cannot
	// live in two places.
	// +optional
	Backend ChatBackend `json:"backend,omitempty"`

	// chatlet is the policy of Chatlet: for backend Chatlet, or for no
	// backend on a company Crewlet derives Chatlet for. On a company whose
	// chat is a vendor's nothing would read it, so the engine's dry run
	// refuses it there, reported on the Company.
	// +optional
	Chatlet ChatletSettings `json:"chatlet,omitzero"`
}

// LLMProviderKind is the kind of model provider a reference names.
// +kubebuilder:validation:Enum=LLMProvider;PlatformLLMProvider;LLMFleet
type LLMProviderKind string

// The model provider kinds.
const (
	// LLMProviderKindLLMProvider is an LLMProvider in the referring object's
	// namespace.
	LLMProviderKindLLMProvider LLMProviderKind = "LLMProvider"
	// LLMProviderKindPlatform is an entry of the Company's EngineClass
	// spec.platformLLMProviders; the Company must set
	// spec.llm.usePlatformProviders.
	LLMProviderKindPlatform LLMProviderKind = "PlatformLLMProvider"
	// LLMProviderKindFleet is an entry of the Company's spec.llm.fleets, or
	// default-fleet, which every company has. It stands alone: a chain naming
	// one names nothing else.
	LLMProviderKindFleet LLMProviderKind = "LLMFleet"
)

// LLMProviderReference names a model provider: an LLMProvider in the
// referring object's namespace, a provider the EngineClass offers, or a fleet
// of the Company's, rendered fleet:<name>.
type LLMProviderReference struct {
	// kind is the kind of provider named.
	// +optional
	// +default="LLMProvider"
	Kind LLMProviderKind `json:"kind,omitempty"`

	// name is the LLMProvider's metadata.name, the platform provider's
	// name, or the fleet's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`
}

// CompanyLLMSettings is how a company chooses among its model providers.
// +kubebuilder:validation:MinProperties=1
type CompanyLLMSettings struct {
	// order is the providers' precedence. A seat with no default chain runs
	// on the first provider here, and on it alone, while default-fleet has
	// no member: Crewlet tries no other provider of the order when its keys
	// are all cooling down, so give a seat a chain or a fleet for a fallback. The providers the order leaves out follow
	// it: the company's LLMProviders by name, then the platform providers by
	// name. Crewlet's providers.llm_order.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(a, self.exists_one(b, b.kind == a.kind && b.name == a.name))",message="order must name each provider once"
	// +kubebuilder:validation:XValidation:rule="self.all(a, a.kind != 'LLMFleet')",message="order names providers only: a fleet is not a provider of the order"
	Order []LLMProviderReference `json:"order,omitempty"`

	// fleets are named sets of model providers of one model class on one
	// harness. A seat's chain or the assistant's model naming one runs on
	// whichever member has room for each new piece of work, Crewlet
	// balancing them on their usage. default-fleet exists without being
	// listed, with no members; list it to give it some. A fleet with no
	// members is valid: what runs on it waits until one joins. Crewlet's
	// providers.llm_fleets.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(a, self.exists_one(b, (has(b.displayName) ? b.displayName : b.name).lowerAscii() == (has(a.displayName) ? a.displayName : a.name).lowerAscii()))",message="each fleet needs its own displayName, ignoring case: a person picks a fleet by it"
	Fleets []LLMFleet `json:"fleets,omitempty"`

	// usePlatformProviders adds the EngineClass's platformLLMProviders to the
	// company, so seats can run on models the platform provides. Their keys
	// are pushed into the company's engine, where the tenant can read them
	// (see the class's platformLLMProviders).
	// +optional
	UsePlatformProviders *bool `json:"usePlatformProviders,omitempty"`
}

// LLMFleetStrategy is how a fleet spreads new work across its members.
// +kubebuilder:validation:Enum=Balanced;Sequential
type LLMFleetStrategy string

// The fleet strategies.
const (
	// LLMFleetBalanced keeps every member at a similar share of its limits,
	// plans before keys.
	LLMFleetBalanced LLMFleetStrategy = "Balanced"
	// LLMFleetSequential fills the members in list order, moving to the next
	// as one nears its limit.
	LLMFleetSequential LLMFleetStrategy = "Sequential"
)

// DefaultLLMFleet is the fleet every company has, empty until listed.
const DefaultLLMFleet = "default-fleet"

// LLMFleet is one fleet of the Company's model providers. It maps onto one
// entry of Crewlet's providers.llm_fleets.
// +kubebuilder:validation:XValidation:rule="self.name != 'default-fleet' || !has(self.displayName) || self.displayName == 'default-fleet'",message="default-fleet cannot be renamed: leave displayName unset",fieldPath=".displayName"
type LLMFleet struct {
	// name is the fleet's key, which a reference of kind LLMFleet names. It
	// never changes: rename a fleet with displayName. The key under
	// Crewlet's providers.llm_fleets.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name,omitempty"`

	// displayName is what a person reads; unset, the name. Crewlet's `name`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=60
	// +kubebuilder:validation:XValidation:rule="self.trim() != ''",message="displayName must not be blank"
	DisplayName string `json:"displayName,omitempty"`

	// strategy is how new work is spread across the members; unset,
	// Balanced. Crewlet's `strategy`.
	// +optional
	Strategy LLMFleetStrategy `json:"strategy,omitempty"`

	// members are the providers the fleet runs on, of one model class on one
	// harness, which Crewlet's dry run holds them to; their order is the
	// Sequential order. Crewlet's `members`.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(a, self.exists_one(b, b.kind == a.kind && b.name == a.name))",message="a provider may be a member of a fleet only once"
	// +kubebuilder:validation:XValidation:rule="self.all(a, a.kind != 'LLMFleet')",message="a fleet's members are providers: a fleet cannot be a member of one"
	Members []LLMProviderReference `json:"members,omitempty"`

	// thresholdPoints is how many points of usage above the least used
	// member a seat's work may stay on the member it last ran on, for its
	// cache; unset, 5. Crewlet's `threshold_points`.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=50
	ThresholdPoints int32 `json:"thresholdPoints,omitempty"`
}

// CompanyAssistant is Ask Crewlet: the model it runs on, each person's token
// ceilings and the company's instructions on how it writes. It maps onto
// Crewlet's `assistant` block, each field onto the field it names.
//
// Ask Crewlet answers a signed-in person's questions about the company and
// prepares changes for that person to approve, acting only as them: every
// read is a request of theirs, and nothing is written until they approve. It
// is off until model names the provider it runs on. The bounds of a turn
// (its steps, its time, how long a proposed change waits, how long a
// conversation is kept) are fixed in Crewlet, and so is its web: the engine
// reads any public https page for it, and it searches through its model's
// harness where that harness has a web search of its own (ClaudeCode does,
// Pi does not).
// +kubebuilder:validation:MinProperties=1
type CompanyAssistant struct {
	// model is the provider Ask Crewlet runs on, an LLMProvider, a
	// platform provider or a fleet, named as a Seat's chain names one. Unset, Ask
	// Crewlet is off. It may be any provider driving ClaudeCode or Pi, one
	// the seats run on included: Crewlet runs it for Ask Crewlet in the
	// engine's pod with no tool of its own and its web tools off, whatever
	// the provider's webTools says, which the seats on it keep. Codex keeps
	// a shell its sandbox only confines, OpenCode's tools have not been
	// measured to go, and no other harness has a measured way to turn its
	// web off, so Crewlet refuses a provider of any of them in the dry run
	// before every apply, reported on the Company, since the rule turns on
	// the provider's own spec. Crewlet's `model`.
	// +optional
	Model LLMProviderReference `json:"model,omitzero"`

	// tokenBudget caps the tokens Ask Crewlet may spend for each person per
	// window, charged on top of the company's own spec.tokenBudget.
	// Crewlet's `token_budget`.
	// +optional
	TokenBudget TokenBudget `json:"tokenBudget,omitzero"`

	// instructions are how Ask Crewlet writes for everybody in the company:
	// answer length, layout and free text on tone and style. Each person
	// may add their own on the engine's dashboard, which win where the two
	// differ. They never change what Ask Crewlet may read, propose or do.
	// Crewlet's `instructions`.
	// +optional
	Instructions AssistantInstructions `json:"instructions,omitzero"`
}

// AssistantInstructions is standing guidance on how Ask Crewlet writes. It
// shapes tone, length and layout only: Crewlet places it below its own rules,
// and enforces every permission and approval whatever it says. It maps onto
// Crewlet's assistant.instructions, each field onto the field it names.
// +kubebuilder:validation:MinProperties=1
type AssistantInstructions struct {
	// length is how long answers run: Brief (a few sentences), Balanced (a
	// short paragraph or list) or Detailed (the reasons and relevant detail
	// too). Unset, answers are as short as each question allows. Crewlet's
	// `length`.
	// +optional
	Length AnswerLength `json:"length,omitempty"`

	// format is how answers are laid out: Lead (the answer first, in plain
	// sentences), Lists (bullets and tables where they help) or TLDR (a
	// one-line TL;DR first). Unset, the answer comes first, with lists and
	// tables only where they carry structure. Crewlet's `format`.
	// +optional
	Format AnswerFormat `json:"format,omitempty"`

	// text is anything else about how Ask Crewlet writes, in the company's
	// own words: tone, terms to use or avoid, structure. At most 1000
	// characters. It reaches the prompt of every answer, so Crewlet refuses
	// a text holding what looks like a credential in the dry run before
	// every apply, reported on the Company, without repeating it. Crewlet's
	// `text`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1000
	Text string `json:"text,omitempty"`
}

// AnswerLength is how long Ask Crewlet's answers run. It maps onto Crewlet's
// assistant.instructions.length (Brief is `brief`, Balanced `balanced`,
// Detailed `detailed`).
// +kubebuilder:validation:Enum=Brief;Balanced;Detailed
type AnswerLength string

// The answer lengths.
const (
	// AnswerLengthBrief is a few sentences.
	AnswerLengthBrief AnswerLength = "Brief"
	// AnswerLengthBalanced is a short paragraph or list.
	AnswerLengthBalanced AnswerLength = "Balanced"
	// AnswerLengthDetailed adds the reasons and relevant detail.
	AnswerLengthDetailed AnswerLength = "Detailed"
)

// AnswerFormat is how Ask Crewlet lays an answer out. It maps onto Crewlet's
// assistant.instructions.format (Lead is `lead`, Lists `lists`, TLDR `tldr`).
// +kubebuilder:validation:Enum=Lead;Lists;TLDR
type AnswerFormat string

// The answer formats.
const (
	// AnswerFormatLead puts the answer first, in plain sentences.
	AnswerFormatLead AnswerFormat = "Lead"
	// AnswerFormatLists uses bullets and tables where they help.
	AnswerFormatLists AnswerFormat = "Lists"
	// AnswerFormatTLDR opens with a one-line TL;DR.
	AnswerFormatTLDR AnswerFormat = "TLDR"
)

// EmbeddingProviderType is which embeddings API a company uses. It maps onto
// Crewlet's providers.embeddings.type (OpenAI is `openai`, OpenAICompatible
// is `openai-compatible`).
// +kubebuilder:validation:Enum=OpenAI;OpenAICompatible
type EmbeddingProviderType string

// The embedding provider types.
const (
	// EmbeddingProviderOpenAI is OpenAI's embeddings API.
	EmbeddingProviderOpenAI EmbeddingProviderType = "OpenAI"
	// EmbeddingProviderOpenAICompatible is any endpoint that speaks it.
	EmbeddingProviderOpenAICompatible EmbeddingProviderType = "OpenAICompatible"
)

// EmbeddingSettings is the provider a company computes vectors with, for
// semantic knowledge search and for recall of a seat's memory. Each field maps
// onto the same-named field of Crewlet's providers.embeddings.
// +kubebuilder:validation:XValidation:rule="self.type != 'OpenAICompatible' || has(self.baseURL)",message="baseURL is required for type OpenAICompatible"
// +kubebuilder:validation:XValidation:rule="self.type != 'OpenAI' || has(self.apiKeySecretRef)",message="apiKeySecretRef is required for type OpenAI"
type EmbeddingSettings struct {
	// type is which embeddings API the provider speaks.
	// +optional
	// +default="OpenAI"
	Type EmbeddingProviderType `json:"type,omitempty"`

	// model is the embedding model id. Crewlet's `model`. Crewlet trims it of
	// white space and refuses an embeddings provider with nothing left, as
	// naming no model.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:XValidation:rule="self.trim().size() > 0",message="model may not be white space alone: Crewlet trims it, and refuses an embeddings provider that names no model"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="model may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	Model string `json:"model,omitempty"`

	// apiKeySecretRef is the Secret key holding the API key. Crewlet's
	// `api_key`, a credential position. Required for type OpenAI: Crewlet
	// reads OPENAI_API_KEY from the environment when it is unset, and the
	// engine's environment never carries one (see spec.runtime.env). An
	// OpenAICompatible endpoint that needs no key may omit it.
	// +optional
	APIKeySecretRef SecretKeyReference `json:"apiKeySecretRef,omitzero"`

	// baseURL is the endpoint of an OpenAI-compatible service. Crewlet's
	// `base_url`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() in ['http', 'https']",message="baseURL must be an absolute http or https URL"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="baseURL may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="baseURL may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	BaseURL string `json:"baseURL,omitempty"`

	// dimensions is the vector width. Unset takes the model's own width,
	// which Crewlet knows for the models it names; any other model needs it
	// stated, and it must match what the model produces.
	// +optional
	// +kubebuilder:validation:Minimum=64
	// +kubebuilder:validation:Maximum=4096
	Dimensions int32 `json:"dimensions,omitempty"`

	// maxInputTokens is the most tokens one input may hold. Unset takes the
	// model's documented window; it may only lower it.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxInputTokens int32 `json:"maxInputTokens,omitempty"`

	// maxBatchInputs is the most inputs one request may carry. Unset takes
	// the model's documented limit; it may only lower it.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxBatchInputs int32 `json:"maxBatchInputs,omitempty"`

	// maxBatchTokens is the most tokens one request may carry, summed over
	// its inputs. Unset takes the model's documented limit; it may only
	// lower it.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxBatchTokens int32 `json:"maxBatchTokens,omitempty"`
}

// SandboxFile is a file written into a seat's executor box before its
// commands run. Its content is a credential position in Crewlet (it typically
// holds a git or registry login), so it always comes from a Secret.
type SandboxFile struct {
	// path is where the file is written in a seat's executor box. A box is a
	// directory Crewlet mints for each run on the engine pod that holds the
	// seat, and writes a setup file only inside its own home: a relative
	// path, such as .npmrc, and one starting ~/ are joined onto that home.
	// An absolute path, one that climbs out with .., and one naming the home
	// itself are refused, since no document can name a home minted per box,
	// and so is a path starting ~ and a name, such as ~root/.npmrc, since a
	// box does not expand another account's home, or ~ and a backslash, which
	// a box reads as part of a file name, not a separator. Crewlet's `files`
	// key.
	//
	// The API refuses white space alone, an absolute path, and a leading ~
	// followed by anything but a /. How .. and repeated separators resolve is
	// left to Crewlet, which refuses a company document that gives a seat's
	// box a path its home cannot hold: that is reported on the Company as
	// ConfigApplied=False Invalid for a step of the Company's own, and on the
	// Seat as Applied=False Invalid for a step of a Seat's. Either way the
	// document is held and the running revision stays.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:XValidation:rule="self.trim().size() > 0",message="path may not be white space alone: Crewlet refuses a setup file whose path names nothing"
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('/')",message="path may not be absolute: a box is a directory Crewlet mints for each run, and writes a setup file only inside its own home, which no document can name; write the path relative to the box's home, such as .npmrc or ~/.npmrc"
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('~') || size(self) == 1 || self.substring(1, 2) == '/'",message="path may not start with ~ followed by anything but a /, such as ~root or a backslash: a box does not expand another account's home, and reads a backslash after the ~ as part of a file name, not a separator, so write the file relative to its own home, or under ~/"
	Path string `json:"path,omitempty"`

	// valueFrom is the Secret key holding the file's content.
	// +required
	ValueFrom SecretValueSource `json:"valueFrom,omitzero"`
}

// SandboxEnvVar has SecretEnvVar's shape and is a type of its own for the rule
// on its name: Crewlet reserves the variables it sets in a box itself in each
// env a box's environment is assembled from (a setup step's, and a Seat's
// spec.sandbox.env, whose SeatEnvVar holds the same rule), and nowhere else,
// so an LLMProvider's env, which SecretEnvVar types, may hold them.

// SandboxEnvVar is a variable a sandbox setup step merges into the
// environment of its commands and of a coding run. Crewlet treats every value
// there as a credential, so a literal value is not accepted: the value always
// comes from a Secret.
type SandboxEnvVar struct {
	// name is the variable's name. It may not be one Crewlet sets in a box
	// itself, which Crewlet refuses in every company document:
	// CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_CHECK_REPO,
	// CREWLET_CHECK_SHA, CREWLET_CHECK_BASE, CREWLET_CHECK_NAME,
	// CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API or CREWLET_CHECK_SUMMARY
	// (Crewlet's ReservedSandboxEnv).
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:XValidation:rule="!(self in ['CREWLET_GIT_ACCESS_FILE', 'CREWLET_GIT_URL', 'CREWLET_CHECK_REPO', 'CREWLET_CHECK_SHA', 'CREWLET_CHECK_BASE', 'CREWLET_CHECK_NAME', 'CREWLET_CHECK_ATTEMPT', 'CREWLET_CHECK_API', 'CREWLET_CHECK_SUMMARY'])",message="CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_CHECK_REPO, CREWLET_CHECK_SHA, CREWLET_CHECK_BASE, CREWLET_CHECK_NAME, CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API and CREWLET_CHECK_SUMMARY are the engine's: Crewlet sets them in a box itself, as a box's credential on Gitlet (the engine's own git host) and the base its clones and pushes reach and what a check's box is told of the check it runs, and refuses a company document that sets one, since a value here would break a run's clones and pushes or tell a check's command another check than the one it runs; remove it"
	Name string `json:"name,omitempty"`

	// valueFrom is the Secret key the value is read from.
	// +required
	ValueFrom SecretValueSource `json:"valueFrom,omitzero"`
}

// The optionalKeys rule of SandboxSetupStep compares every entry with every
// variable of env and every path of files, and the API server sums its
// estimated cost over every step a Company's or a Seat's spec.sandbox.setup
// may hold: 411,413 per step, 6,582,608 for the sixteen, two thirds of the
// 10,000,000 a rule may cost before the API server refuses the CRD. Raising
// setup's, env's, files' or optionalKeys' MaxItems, or a path's or an
// entry's MaxLength, can take it over, and the CRDs no longer install, which
// every test/crd case is the first to say.

// SandboxSetupStep is one provisioning step applied to a seat's executor box
// before its harness starts. It maps onto a Crewlet sandbox setup step,
// which Crewlet refuses when it does nothing (no files, commands, env or
// brief): that is almost always an unfinished edit, which would otherwise
// apply cleanly for ever and look like it was working.
// +kubebuilder:validation:XValidation:rule="(has(self.files) && size(self.files) > 0) || (has(self.commands) && size(self.commands) > 0) || (has(self.env) && size(self.env) > 0) || has(self.brief)",message="a setup step must give files, commands, env or a brief: Crewlet refuses a step that does nothing"
// +kubebuilder:validation:XValidation:rule="!has(self.optionalKeys) || self.optionalKeys.all(k, (has(self.env) && self.env.exists(e, e.name == k)) || (has(self.files) && self.files.exists(f, f.path == k)))",message="optionalKeys may name only a variable of this step's env or a path of its files: an entry naming anything else leaves nothing out",fieldPath=".optionalKeys"
type SandboxSetupStep struct {
	// name identifies the step in logs and failure messages, so Crewlet
	// refuses one of white space alone, and so does the API.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:XValidation:rule="self.trim().size() > 0",message="name may not be white space alone: Crewlet refuses a setup step with no name, since it is what a failure message points at"
	Name string `json:"name,omitempty"`

	// files are written into the box before the commands run. Crewlet's
	// `files`, a credential position.
	// +optional
	// +listType=map
	// +listMapKey=path
	// +kubebuilder:validation:MaxItems=16
	Files []SandboxFile `json:"files,omitempty"`

	// commands are shell commands run in order; one that exits non-zero
	// fails the box. Crewlet's `commands`. Crewlet resolves nothing in a
	// command: the box's shell expands $NAME and ${NAME} from the box's own
	// environment (its HOME and PATH among it) and the run's, never from the
	// engine's. The run's is the steps' env, the Seat's sandbox env, and
	// what Crewlet adds: the agent's handle and, when it has one, its email,
	// and the variables that sign the executor's harness in to the provider it
	// runs on (docs/guides/credentials.md says which, and when the seat's
	// own env leaves them out). The API refuses ${NAME} (NAME an identifier)
	// all the same, as the operator refuses every ${NAME} it did not write
	// in a string it renders: write a box variable as $NAME. Parameter
	// expansions such as ${1:-x} are allowed.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=4096
	// +kubebuilder:validation:XValidation:rule="self.all(x, !x.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]'))",message="commands may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name; write a box variable as $NAME"
	Commands []string `json:"commands,omitempty"`

	// env is merged into the environment of the commands and of the run.
	// It may not set a variable Crewlet sets in a box itself, which Crewlet
	// refuses in every company document, as a Seat's spec.sandbox.env may
	// not: CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL and the seven CREWLET_CHECK_
	// variables a check's box is told of its check: REPO, SHA, BASE, NAME,
	// ATTEMPT, API and SUMMARY (Crewlet's ReservedSandboxEnv).
	// Crewlet's `env`, a credential position.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	Env []SandboxEnvVar `json:"env,omitempty"`

	// optionalKeys names variables of env, and paths of files, whose value
	// may go missing. A seat's executor run starts without a value that does
	// not resolve, a Secret that does not exist, holds no such key or holds
	// an empty value, whether or not it is listed here: the run is the
	// seat's turn itself, and refusing it would fail every message the seat
	// could answer meanwhile. Unlisted, the engine logs each such value as a
	// gap of the run (sandbox_env_unresolved), and the operator reports an
	// empty one on the object that gives it; listed, the variable is left
	// out of the run and the file is not written, quietly, as an absence
	// that is expected. A missing Secret or key under one is then no failure
	// of the object's references and holds nothing back. Under the Enforce
	// policy the operator also takes the value it pushed for it out of the
	// engine's secret store, and has the engine read the store again whether
	// or not the document can be applied, so no run starts with a deleted
	// Secret's value, but in a revision the engine runs that reads the key as
	// required (one from before the key was listed) or whose reading the
	// operator does not know (another document somebody else activated),
	// which keeps the value until the next document runs, and that one is
	// activated once with it and at once again without it; a Secret key that
	// is also read where it is required holds the document while it is
	// missing, and keeps the value it had in a revision the engine runs that
	// requires it too until the document applies. A later step's variable of
	// the same name wins over this one's, and the Seat's spec.sandbox.env
	// over every step's, and the list beside the value that wins is the one
	// that counts for it; a file is the step's own. Crewlet's
	// `optional_keys`.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=48
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=1024
	OptionalKeys []string `json:"optionalKeys,omitempty"`

	// brief tells the executor's harness what this step made true about its
	// box.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	Brief string `json:"brief,omitempty"`

	// timeoutSeconds caps each command of the step.
	// +optional
	// +kubebuilder:validation:Minimum=1
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

// SandboxSettings tunes the boxes a company's agent seats' executors run
// in. It maps onto Crewlet's providers.sandbox, which the operator writes for
// every company whether or not this is set: every agent seat's executor is
// its harness's own run in a box, and Crewlet refuses a company with an agent
// seat and a model provider whose document configures none.
//
// Every executor run is Crewlet's `direct` cell (default_run_in), a process
// tree of the engine pod that holds the seat, a data pod or a seat pod, in a
// box of its own on the pod's sandboxes volume (local.state_dir), with its
// HOME, XDG and temporary directories inside the box and an allowlisted
// environment. That isolates the run's state, as Crewlet puts it, but not the
// host: the harness runs as the engine's user, with the pod's network, CPU
// and memory, and reads what the engine reads, the keyring in its
// crewlet.yaml and the store among it, and on a data pod the data volume. A
// box is seeded with its provider's login, a credential bundle's included,
// and calls the seat's tools back on the pod's own listener, on loopback,
// with or without a public address. A run dies with its pod: a restart or a
// rolling update ends the runs in flight on it, and Crewlet carries each
// run's round on in a fresh run, at most twice a round. Crewlet's
// `container` cell is not offered, as an engine pod has no container runtime.
// +kubebuilder:validation:MinProperties=1
type SandboxSettings struct {
	// hostGraceSeconds is how long an engine pod that launched boxes may be
	// gone from the fleet, or its store silent, before the runs it launched
	// are found lost (launch_node_gone) and the pod that holds each run's
	// seat next carries its round on in a fresh run; it is also how old a
	// box left on a pod's sandboxes volume must be before the pod reclaims
	// it. It never stops a running job. Unset takes Crewlet's default of
	// 900. Crewlet's `host_grace_seconds`.
	// +optional
	// +kubebuilder:validation:Minimum=1
	HostGraceSeconds int32 `json:"hostGraceSeconds,omitempty"`

	// defaultPauseTTLSeconds is how long a box waiting on a person's
	// answer stays paused before it is reclaimed. Unset takes Crewlet's
	// default of 1800; 0 never pauses. Crewlet's
	// `default_pause_ttl_seconds`.
	// +optional
	// +kubebuilder:validation:Minimum=0
	DefaultPauseTTLSeconds *int32 `json:"defaultPauseTTLSeconds,omitempty"`

	// defaultMaxTurns caps the agentic rounds of one executor run on seats
	// that name none. Unset or 0 leaves runs uncapped: how many rounds a task
	// takes is its harness's to judge, and an executor run is never stopped
	// on a clock. A cap may be any size. Crewlet's `default_max_turns`.
	// +optional
	// +kubebuilder:validation:Minimum=0
	DefaultMaxTurns *int32 `json:"defaultMaxTurns,omitempty"`

	// commitAttribution credits Crewlet on every commit an executor run
	// makes as itself, `Co-authored-by: Crewlet <noreply@crewlet.com>`, and
	// names what the commit was made for: `Crewlet-Seat:` the seat's handle,
	// `Crewlet-Run:` the run's turn and `Crewlet-Work-Item:` the item its
	// turn is charged to, or none. Git adds them, through a hook the run's
	// box is given, and a person's commit the run amends, cherry-picks or
	// rebases keeps no credit. Unset takes Crewlet's default, on; false
	// writes none of the four. Crewlet's `commit_attribution`.
	// +optional
	CommitAttribution *bool `json:"commitAttribution,omitempty"`

	// setup is applied to every executor box before each seat's own steps.
	// Crewlet's `setup`.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	Setup []SandboxSetupStep `json:"setup,omitempty"`
}

// CompanyMCPRegistry names a community registry of MCP servers. It maps onto
// Crewlet's mcp_registry. A block naming no registry says nothing, so it is
// refused rather than read as none.
// +kubebuilder:validation:MinProperties=1
type CompanyMCPRegistry struct {
	// url is the address of a registry that speaks the MCP Registry v0.1 API;
	// Crewlet appends /v0.1/servers to it. An https address with no
	// credentials, query or fragment, a private host included: what the
	// registry answers is drafted into launch lines, so a plain http answer
	// would be one any network peer could rewrite. A result is only ever a
	// draft in Crewlet's add flow, marked as not reviewed, and Crewlet dials
	// nothing a listing names. Crewlet's `url`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() == 'https' && url(self).getHostname() != ''",message="url must be an absolute https URL: what the registry answers is drafted into launch lines, so a plain http answer could be rewritten on its way"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="url may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.contains('?') && !self.contains('#')",message="url may not hold a query or a fragment: Crewlet appends the registry's /v0.1/servers path to it"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="url may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	URL string `json:"url,omitempty"`
}

// CompanyIntegrationSettings is company-wide behaviour of the integration
// reconcile loop. The vendors themselves are Integration objects.
// +kubebuilder:validation:MinProperties=1
type CompanyIntegrationSettings struct {
	// checkIntervalSeconds is how long a working integration is trusted
	// before the engine reads it back, and so how long access revoked at the
	// vendor goes unnoticed. Unset takes Crewlet's default of 600. Crewlet's
	// integrations.check_interval_seconds.
	// +optional
	// +kubebuilder:validation:Minimum=60
	CheckIntervalSeconds int32 `json:"checkIntervalSeconds,omitempty"`
}

// ManagementPolicy says who owns a company's live document.
// +kubebuilder:validation:Enum=Enforce;Observe;Seed
type ManagementPolicy string

// The management policies.
const (
	// ManagementPolicyEnforce makes the operator the document's only
	// writer. The engine refuses every other credential a change to the
	// document (403 config_managed), the published access token and a person
	// signed in at its dashboard included, and its dashboard shows the
	// document read-only; a revision made some other way all the same (the
	// engine's own writes, or one made before the data pod restarted onto the
	// policy) is reported and overwritten.
	ManagementPolicyEnforce ManagementPolicy = "Enforce"
	// ManagementPolicyObserve renders and compares, and never writes; a
	// difference is reported only. The engine's own users may change the
	// document.
	ManagementPolicyObserve ManagementPolicy = "Observe"
	// ManagementPolicySeed writes the document once, into an engine that
	// has none, and then leaves it to the engine and its dashboard, whose
	// users may change it. Changes to the Company's children are ignored
	// afterwards and say so in their status.
	ManagementPolicySeed ManagementPolicy = "Seed"
)

// ConfigSettings is how the operator manages a company's document.
// +kubebuilder:validation:MinProperties=1
type ConfigSettings struct {
	// managementPolicy says who owns the document. Under Enforce the data
	// pod's crewlet.yaml sets Crewlet's api.auth.company_writers to the
	// operator's own token, so the engine refuses every other credential a
	// change to the document; under Observe and Seed it sets none, and
	// Crewlet's authority table decides who may. The engine reads
	// crewlet.yaml only at start, so changing the policy to or from Enforce
	// restarts the data pod.
	// +optional
	// +default="Enforce"
	ManagementPolicy ManagementPolicy `json:"managementPolicy,omitempty"`
}

// DataTopology is the pods that hold a company's estate.
// +kubebuilder:validation:MinProperties=1
type DataTopology struct {
	// replicas is the number of data pods. It must be one of the class's
	// spec.data.allowedReplicas. v1alpha1 runs exactly one data pod, so 1 is
	// the only value admitted. A highly available estate of 3 or 5 is a
	// later addition, and it comes with a rule that the count cannot change
	// once set, because the event stream's replication is fixed when the
	// estate is created: admitting 3 or 5 before the operator can run them
	// would leave Companies that could never be corrected.
	// +optional
	// +default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Enum=1
	Replicas int32 `json:"replicas,omitempty"`
}

// DataPool is the name of the pool of a company's data pods. A seat placed in
// it runs on the data pods; no seat pool may take the name.
const DataPool = "data"

// SeatPoolMode is how a seat pool runs the seats placed in it.
// +kubebuilder:validation:Enum=Shared;PerSeat
type SeatPoolMode string

// The seat pool modes.
const (
	// SeatPoolShared runs replicas pods that share the pool's seats between
	// them: each takes an even share, and a pod that stops hands its seats
	// to the others.
	SeatPoolShared SeatPoolMode = "Shared"
	// SeatPoolPerSeat runs replicas pods for each seat placed in the pool,
	// each holding that seat alone. It needs the class's
	// seatPools.allowPerSeat.
	SeatPoolPerSeat SeatPoolMode = "PerSeat"
)

// SeatPool is a set of stateless pods that run seats: they hold no data, join
// the company's event stream through the data pods, and keep a scratch store
// they delete at every start. A seat runs in it when its Seat's
// spec.placement.pool names it, or when it is the Company's defaultSeatPool
// and the Seat names no pool. The class's spec.seatPools.policy must be
// Allowed.
//
// The operator runs a Shared pool as the StatefulSet
// <company>-seats-<name>-<hash>, and each seat of a PerSeat pool as
// <company>-seat-<handle>-<hash> (the hash keeps the name the Company's own
// in a namespace another Company shares), started only
// once the data pods are ready and rolled only after them. The pods serve
// their probes alone, on the engine's port: a pod is ready once its engine
// has joined the company's fleet and may claim seats, and a rollout replaces
// the next pod only then.
// +kubebuilder:validation:XValidation:rule="!has(self.mode) || self.mode != 'PerSeat' || !has(self.replicas) || (self.replicas >= 1 && self.replicas <= 2)",message="a PerSeat pool runs 1 or 2 replicas for each seat: a second pod is a warm standby, and the seat is never held by more than one"
type SeatPool struct {
	// name identifies the pool: a DNS label of at most 20 characters, other
	// than data, which is the data pods' pool. It names the pool's pods and
	// is the value of the crewlet.ai/pool label a Shared pool's seats are
	// pinned to.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self != 'data'",message="data is the pool of the data pods, which spec.topology.data sizes: name the pool something else"
	Name string `json:"name,omitempty"`

	// mode is how the pool runs its seats.
	// +optional
	// +default="Shared"
	Mode SeatPoolMode `json:"mode,omitempty"`

	// replicas is, for a Shared pool, how many pods it runs, 0 to 100: at 0
	// its seats run nowhere, and their messages wait for a pod. For a
	// PerSeat pool it is how many pods it runs for each of its seats, 1 or
	// 2.
	// +optional
	// +default=1
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	Replicas *int32 `json:"replicas,omitempty"`

	// maxConcurrentTurns is how many turn segments one of the pool's pods
	// runs at once in the engine (the launch of a seat's executor, the
	// collection of its run and the review): Crewlet's
	// node.max_concurrent. An executor run is not one: its turn gives the
	// place back while the run works, and a seat runs one at a time, so the
	// seats a pod holds bound the Direct runs it has running, beside those
	// parked on a person's question, whose processes are stopped. Unset
	// takes the class's seatPools.defaults.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxConcurrentTurns int32 `json:"maxConcurrentTurns,omitempty"`

	// maxBoxRuns is how many Direct executor runs one of the pool's pods
	// keeps its container's memory for: Crewlet's node.max_box_runs. Unset
	// takes the class's seatPools.defaults.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxBoxRuns int32 `json:"maxBoxRuns,omitempty"`

	// terminationGracePeriodSeconds is how long one of the pool's pods may
	// take to stop, finishing the turn segments the engine runs in its own
	// process (a seat's launch, the collection of its run, the review): the
	// engine puts no bound of its own on that drain, so it must cover the
	// longest of them, and 150 s beside it for the engine's own stop after
	// the drain, which can take about 145 s on a pod that runs seats. Beside its wait for turns the drain saves the session
	// of each Direct run whose session moved, for at most 30 s, which the
	// longest segment holds wherever it is 30 s or more. A seat's executor
	// run is not waited for: a Direct one on the pod ends with it, and its
	// box with the pod's sandboxes volume, and Crewlet carries its round on
	// in a fresh run, continuing its newest save where one landed, once a
	// pod of the same name is back or once the pod has been gone for
	// spec.sandbox.hostGraceSeconds (launch_node_gone). Unset takes the
	// class's seatPools.defaults, else 450, a five-minute segment's.
	// +optional
	// +kubebuilder:validation:Minimum=30
	// +kubebuilder:validation:Maximum=3600
	TerminationGracePeriodSeconds int64 `json:"terminationGracePeriodSeconds,omitempty"`
}

// CompanyTopology is how a company's engine is laid out in pods: one data pod
// that holds the estate, serves the API and runs the background workers, and
// the seat pools, stateless pods that run the seats placed in them. Without
// seat pools every seat runs on the data pod.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="!has(self.defaultSeatPool) || self.defaultSeatPool == 'data' || (has(self.seatPools) && self.seatPools.exists(p, p.name == self.defaultSeatPool && (!has(p.mode) || p.mode == 'Shared')))",message="defaultSeatPool must be data or the name of a Shared pool of seatPools: every seat that names no pool runs there, and a PerSeat default would give each of them a pod of its own"
type CompanyTopology struct {
	// data is the pods that hold the estate.
	// +optional
	// +default={"replicas": 1}
	Data DataTopology `json:"data,omitzero"`

	// defaultSeatPool is the pool of every agent seat whose Seat names no
	// spec.placement.pool: data, or the name of a Shared pool of seatPools.
	// +optional
	// +default="data"
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	DefaultSeatPool string `json:"defaultSeatPool,omitempty"`

	// seatPools are stateless pods that run seats. They need the class's
	// spec.seatPools.policy Allowed, and together run at most its maxPods
	// pods.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=8
	SeatPools []SeatPool `json:"seatPools,omitempty"`
}

// CompanyExposure overrides how a company is reached.
// +kubebuilder:validation:MinProperties=1
type CompanyExposure struct {
	// publicBaseURL is the HTTPS address vendors deliver webhooks to,
	// overriding the one the class's routes derive: https://<hostname> of
	// webhooks.hostname, or under webhooks.mode APIHost
	// https://<status.endpoints.webhooksHost>. A seat's
	// executor run never dials it: its box, on a data pod or a seat pod,
	// calls the seat's tools and exports its traces on its own pod's
	// listener, on loopback. Required when the class's webhooks.mode is
	// External, where something outside the operator (a relay, an API
	// gateway) forwards it to the engine's public listener. A trailing '/'
	// is dropped, as Crewlet drops it. Crewlet's api.public.external_url, in
	// the data pod's crewlet.yaml, which the engine reads only at start.
	//
	// It is immutable once set, and cannot be removed: every vendor keeps
	// the webhook addresses the engine built on it, so a new address would
	// need every hook registered again. Set it when the Company is created,
	// or leave it unset for the class's routes to derive it.
	// Its host is a name, an IPv4
	// address or an IPv6 address in brackets, followed by at most one port,
	// 1 to 65535: Crewlet refuses to start on any other, but for an IPv6
	// address whose zone holds a ']' (https://[fe80::1%25eth0]]/), which it
	// starts on and no vendor reaches. The API judges the host and the port
	// itself rather than leaving them to the API server's URL parser, which
	// is Go's net/url as the API server was built and is run: it takes such
	// a zone, and under Go's GODEBUG setting urlstrictcolons=0
	// https://h.example:80:80 too.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && self.startsWith('https://') && url(self).getHostname() != ''",message="publicBaseURL must be an absolute URL starting with https://"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !self.matches('^https?://[^/]*:(0+|0*([1-9][0-9]{5,}|[7-9][0-9]{4}|6[6-9][0-9]{3}|65[6-9][0-9]{2}|655[4-9][0-9]|6553[6-9]))(/|$)')",message="publicBaseURL's port must be 1 to 65535: Crewlet refuses to start on any other; leave the port out for https's own, 443"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://') || self.matches('^[^:/?#]+://([^/?#]*@)?([[](([0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,7}:|:(:[0-9A-Fa-f]{1,4}){1,7}|::|([0-9A-Fa-f]{1,4}:)(:[0-9A-Fa-f]{1,4}){1,6}|([0-9A-Fa-f]{1,4}:){2}(:[0-9A-Fa-f]{1,4}){1,5}|([0-9A-Fa-f]{1,4}:){3}(:[0-9A-Fa-f]{1,4}){1,4}|([0-9A-Fa-f]{1,4}:){4}(:[0-9A-Fa-f]{1,4}){1,3}|([0-9A-Fa-f]{1,4}:){5}(:[0-9A-Fa-f]{1,4}){1,2}|([0-9A-Fa-f]{1,4}:){6}(:[0-9A-Fa-f]{1,4})|(([0-9A-Fa-f]{1,4}:){6}|:(:[0-9A-Fa-f]{1,4}){0,5}:|([0-9A-Fa-f]{1,4}:){5}:|([0-9A-Fa-f]{1,4}:)(:[0-9A-Fa-f]{1,4}){0,4}:|([0-9A-Fa-f]{1,4}:){2}(:[0-9A-Fa-f]{1,4}){0,3}:|([0-9A-Fa-f]{1,4}:){3}(:[0-9A-Fa-f]{1,4}){0,2}:|([0-9A-Fa-f]{1,4}:){4}(:[0-9A-Fa-f]{1,4}){0,1}:)(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3})(%25[^]/?#]+)?[]]|[^/?#:[]*)(:[0-9]*)?([/?#]|$)')",message="publicBaseURL's host must be a name, an IPv4 address or an IPv6 address in brackets, and at most one ':' and a port may follow it: Crewlet refuses to start on any other address, or starts on one no vendor reaches (write https://[2001:db8::1]:8443, not https://2001:db8::1:8443)"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="publicBaseURL may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.contains('?') && !self.contains('#')",message="publicBaseURL may not have a query or a fragment: Crewlet builds every webhook address by appending a path to it"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="publicBaseURL may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="publicBaseURL is immutable once set: vendors keep every webhook address the engine built on it"
	PublicBaseURL string `json:"publicBaseURL,omitempty"`

	// dashboardBaseURL is where a browser reaches the engine: its dashboard,
	// and the sign-in of the company's people. It overrides the address of
	// the class's API route: set it when the class routes no API, or people
	// reach it through something in front of the route (a single sign-on
	// proxy, say). Crewlet's api.external_url, in the data pod's
	// crewlet.yaml, which the engine reads only at start: changing it
	// restarts the data pod. The engine takes from it the origin a person's
	// write must come from, whether the session cookie is Secure (https)
	// and its scope, and the base of every link a person follows: a link an
	// agent composes, an invitation (/dashboard#/invite/...), a password
	// link. An address other than the route's must serve the engine, its
	// /dashboard and its /auth routes included. The route, when the class
	// has one, stays an origin the engine accepts. It is never the public
	// address: the public listener serves no dashboard. A trailing '/' is
	// dropped.
	//
	// Crewlet compares the origin of a person's write with this address as a
	// browser spells it, and refuses to start on an address whose host a
	// browser rewrites before it sends it, so the API refuses it too: a host
	// outside ASCII, as it is or percent-encoded (write its xn-- form,
	// https://xn--bcher-kva.example for https://bücher.example), a host
	// whose last label is a number and that is not an IPv4 address of four
	// decimal octets (127.1, 2130706433, 0x7f.0.0.1, 192.168.010.1,
	// crewlet.123: write 127.0.0.1, or a name that ends in a word), and an
	// IPv6 address with a zone ([fe80::1%25eth0]). Its host is a name, an
	// IPv4 address or an IPv6 address in brackets, followed by at most one
	// port, 1 to 65535 (http://[::1]:8080, not http://::1:8080), which the
	// API judges itself, as for publicBaseURL.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && (self.startsWith('http://') || self.startsWith('https://')) && url(self).getHostname() != ''",message="dashboardBaseURL must be an absolute URL starting with http:// or https://"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !self.matches('^https?://[^/]*:(0+|0*([1-9][0-9]{5,}|[7-9][0-9]{4}|6[6-9][0-9]{3}|65[6-9][0-9]{2}|655[4-9][0-9]|6553[6-9]))(/|$)')",message="dashboardBaseURL's port must be 1 to 65535: Crewlet refuses to start on any other; leave the port out for the scheme's own"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://') || self.matches('^[^:/?#]+://([^/?#]*@)?([[](([0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,7}:|:(:[0-9A-Fa-f]{1,4}){1,7}|::|([0-9A-Fa-f]{1,4}:)(:[0-9A-Fa-f]{1,4}){1,6}|([0-9A-Fa-f]{1,4}:){2}(:[0-9A-Fa-f]{1,4}){1,5}|([0-9A-Fa-f]{1,4}:){3}(:[0-9A-Fa-f]{1,4}){1,4}|([0-9A-Fa-f]{1,4}:){4}(:[0-9A-Fa-f]{1,4}){1,3}|([0-9A-Fa-f]{1,4}:){5}(:[0-9A-Fa-f]{1,4}){1,2}|([0-9A-Fa-f]{1,4}:){6}(:[0-9A-Fa-f]{1,4})|(([0-9A-Fa-f]{1,4}:){6}|:(:[0-9A-Fa-f]{1,4}){0,5}:|([0-9A-Fa-f]{1,4}:){5}:|([0-9A-Fa-f]{1,4}:)(:[0-9A-Fa-f]{1,4}){0,4}:|([0-9A-Fa-f]{1,4}:){2}(:[0-9A-Fa-f]{1,4}){0,3}:|([0-9A-Fa-f]{1,4}:){3}(:[0-9A-Fa-f]{1,4}){0,2}:|([0-9A-Fa-f]{1,4}:){4}(:[0-9A-Fa-f]{1,4}){0,1}:)(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3})(%25[^]/?#]+)?[]]|[^/?#:[]*)(:[0-9]*)?([/?#]|$)')",message="dashboardBaseURL's host must be a name, an IPv4 address or an IPv6 address in brackets, and at most one ':' and a port may follow it: Crewlet refuses to start on any other address (write http://[::1]:8080, not http://::1:8080)"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !self.matches('^https?://[^/]*[^[:ascii:]]')",message="dashboardBaseURL's host must be ASCII: a browser sends a host outside ASCII in its xn-- form, which Crewlet cannot compare it with, so write that form (https://xn--bcher-kva.example for https://bücher.example)"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !self.matches('^https?://[^/]*%')",message="dashboardBaseURL's host may not hold a '%': Crewlet cannot compare a browser's origin with a percent-encoded host, nor can a browser reach an IPv6 zone (%25eth0), so write the host as a browser sends it, in ASCII (its xn-- form) and without a zone"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !self.matches('^https?://([^/:]*[.])?([0-9]+|0[xX][0-9a-fA-F]*)[.]?(:[0-9]*)?(/|$)') || self.matches('^https?://((25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])[.]){3}(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])(:[0-9]*)?(/|$)')",message="dashboardBaseURL's host ends in a number, which a browser reads as an IPv4 address and rewrites before it sends it: write an IPv4 address as four decimal octets, such as 127.0.0.1, and a host name whose last label is not a number"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="dashboardBaseURL may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.contains('?') && !self.contains('#')",message="dashboardBaseURL may not have a query or a fragment: Crewlet builds every link a person follows, an invitation and a password link included, by appending a path to it"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="dashboardBaseURL may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	DashboardBaseURL string `json:"dashboardBaseURL,omitempty"`

	// artifactsBaseURL is where a browser reaches the artifact origin,
	// ahead of the class's artifacts route: a tunnel, or http://localhost:8082
	// for a browser that port-forwards it. Crewlet's api.artifacts.external_url;
	// changing it restarts the data pod. https, or http on localhost or
	// 127.x.x.x; {artifact} at the start of the host gives each artifact a host
	// of its own. It may not be the dashboard's or the public listener's
	// origin, nor a parent of either's host (RuntimeReady=False AddressRefused).
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.matches('^https?://([{]artifact[}][a-z0-9-]*[.])?[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*(:[0-9]+)?/?$')",message="artifactsBaseURL must be a scheme and a lowercase host name, with at most a port and a '/' after it, and {artifact} only at the start of its first label, such as https://{artifact}.artifacts.example.net or https://artifacts.example.com: Crewlet serves artifacts from the root of their host"
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('http://') || self.matches('^http://([^/:]+[.])?localhost(:[0-9]+)?/?$') || self.matches('^http://127([.][0-9]{1,3}){3}(:[0-9]+)?/?$')",message="artifactsBaseURL may use plain http only on localhost, a name under it or a 127.x.x.x address: Crewlet refuses an artifact origin reached over plain http on a routable host, since every byte a page loads would travel in the clear"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^https?://[^/]*:(0+|0*([1-9][0-9]{5,}|[7-9][0-9]{4}|6[6-9][0-9]{3}|65[6-9][0-9]{2}|655[4-9][0-9]|6553[6-9]))(/|$)')",message="artifactsBaseURL's port must be 1 to 65535: Crewlet refuses to start on any other; leave the port out for the scheme's own"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^https?://[{]artifact[}][a-z0-9-]{38,}[.]')",message="artifactsBaseURL may follow {artifact} with at most 37 characters of its label: every artifact's label is 26 characters and that suffix, and a DNS label holds 63"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^https?://([^/:]*[.])?([0-9]+|0x[0-9a-f]*)(:[0-9]+)?/?$') || self.matches('^https?://((25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])[.]){3}(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])(:[0-9]+)?/?$')",message="artifactsBaseURL's host ends in a number, which a browser reads as an IPv4 address and rewrites before it sends it: write an IPv4 address as four decimal octets, such as 127.0.0.1, and a host name whose last label is not a number"
	ArtifactsBaseURL string `json:"artifactsBaseURL,omitempty"`
}

// CompanyRuntime is a company's bounded overrides of its class.
// +kubebuilder:validation:MinProperties=1
type CompanyRuntime struct {
	// version replaces the tag of the class's engine image, for example
	// v1.2.4. It is honoured only when the class sets
	// engine.allowVersionOverride; the operator refuses a version older than
	// the one the company's data was last written by.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`
	Version string `json:"version,omitempty"`

	// env adds environment variables to the engine container, for platform
	// wiring the engine reads from its environment. They are merged over the
	// class's podTemplate.spec.env by name: a variable here replaces the
	// class's variable of the same name. They are the engine's environment,
	// not that of the processes it starts: a Stdio tool server is handed only
	// the part Crewlet's allowlist names, such as PATH and the TLS and proxy
	// variables, a harness that part and the variables its Crewlet profile
	// passes through, such as AntigravityCLI's GOOGLE_CLOUD_PROJECT, and a
	// seat's executor run that part alone
	// (the allowlist: PATH, the locale, TERM, TZ, the TLS trust and proxy
	// variables), its TZ set to the zone Crewlet reads a limit's reset in
	// (UTC where TZ names no zone it knows). So a variable a tool server
	// reads goes in its MCPServer's env (docs/guides/tool-servers.md), one a
	// harness reads in the engine's pod in its LLMProvider's spec.env,
	// and one a seat's executor run reads in the Seat's spec.sandbox.env.
	//
	// Names starting with CREWLET_ or OTEL_ are the operator's own.
	// ANTHROPIC_API_KEY and OPENAI_API_KEY are refused too: Crewlet reads them
	// as the key of a model provider in auth mode api-key, or an embeddings
	// provider, that names none, so a value here would be a credential outside
	// the engine's secret store; give the provider its key with
	// auth.apiKeySecretRef or apiKeySecretRef.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(e, !e.name.startsWith('CREWLET_') && !e.name.startsWith('OTEL_'))",message="variables starting with CREWLET_ or OTEL_ are set by the operator"
	// +kubebuilder:validation:XValidation:rule="self.all(e, !(e.name in ['ANTHROPIC_API_KEY', 'OPENAI_API_KEY']))",message="ANTHROPIC_API_KEY and OPENAI_API_KEY are model provider keys: give a provider its key with a Secret reference instead"
	Env []EnvVar `json:"env,omitempty"`
}

// engineConfig is a list of entries rather than one opaque object, which is how
// Crewlet would spell it, because the API server's rules can see a typed name
// but not the keys of an object that has no schema: the list is what lets the
// rule on engineConfig refuse a reserved key at admission, before a credential
// could ever be stored. A list keyed by name also lets server-side apply merge
// it entry by entry.

// EngineConfigEntry is one top-level key of the company document that
// spec.engineConfig passes through, and its value.
type EngineConfigEntry struct {
	// name is the key, as Crewlet spells it, such as turn_engine.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9_]*$`
	Name string `json:"name,omitempty"`

	// value is the key's value: an object, a list, a string, a number or a
	// boolean, kept as written.
	// +required
	Value *EngineConfigValue `json:"value,omitempty"`
}

// EngineConfigValue is a type of its own rather than runtime.RawExtension
// because a RawExtension's schema is an object, which would refuse a scalar
// setting such as notification_rate_limit; this type's schema has no type at
// all.

// EngineConfigValue is any JSON value, kept byte for byte as it was written.
// +kubebuilder:validation:Type=""
// +kubebuilder:pruning:PreserveUnknownFields
type EngineConfigValue struct {
	// Raw is the value's JSON encoding.
	Raw []byte `json:"-"`
}

// MarshalJSON returns the value as it was written.
func (v EngineConfigValue) MarshalJSON() ([]byte, error) {
	if v.Raw == nil {
		return []byte("null"), nil
	}
	return v.Raw, nil
}

// UnmarshalJSON keeps a copy of the value's encoding.
func (v *EngineConfigValue) UnmarshalJSON(data []byte) error {
	v.Raw = append(v.Raw[:0], data...)
	return nil
}

// DeletionPolicy is what happens to a company's data volumes when the Company
// is deleted.
// +kubebuilder:validation:Enum=Retain;Delete
type DeletionPolicy string

// The deletion policies.
const (
	// DeletionPolicyRetain keeps the data volumes and the keyring Secret
	// <name>-keyring that opens the secrets sealed on them. A Company created
	// again with the same name and namespace finds both and its estate again.
	DeletionPolicyRetain DeletionPolicy = "Retain"
	// DeletionPolicyDelete deletes them with the Company.
	DeletionPolicyDelete DeletionPolicy = "Delete"
)

// CompanyObjects is a company's own access to its class's object store.
// +kubebuilder:validation:MinProperties=1
type CompanyObjects struct {
	// credentialsSecretRef is a Secret, in the Company's namespace, holding
	// the keys accessKeyID and secretAccessKey (S3AccessKeyIDKey,
	// S3SecretAccessKeyKey) the engine reaches its class's S3 bucket with:
	// Crewlet's store.objects.s3.access_key_id and secret_access_key. Used
	// only while the class's objects.backend is S3.
	//
	// Issue them per company, with a policy that admits the company's own
	// prefix of the bucket only (the class's objects.s3.prefix, expanded):
	// they are written into the engine pod's crewlet.yaml, and code the
	// tenant runs in the pod (a stdio MCP server, a harness) can read
	// them. Unset uses the pod's own credentials through the SDK's
	// default chain: a workload identity bound through the class's
	// serviceAccount.annotations, which every company of the class shares
	// unless it is scoped per tenant.
	//
	// Neither key may hold a ${NAME} reference: they are written into the
	// crewlet.yaml as they are, where Crewlet replaces every one with a
	// value of the pod's environment, so the operator holds the pods back
	// (RuntimeReady=False ObjectCredentialsInvalid) until the key holds none.
	// +optional
	CredentialsSecretRef SecretReference `json:"credentialsSecretRef,omitzero"`
}

// CompanySpec is a company: the engine that runs it and the company-wide part
// of its document. Its units, seats, model providers, tool servers and
// integrations are objects of their own that name the Company in their
// spec.companyRef.
// +kubebuilder:validation:XValidation:rule="!has(self.knowledge) || !has(self.knowledge.vectors) || !self.knowledge.vectors || has(self.embeddings)",message="knowledge.vectors needs spec.embeddings: there is nothing to compute an embedding with"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.exposure) || !has(oldSelf.exposure.publicBaseURL) || (has(self.exposure) && has(self.exposure.publicBaseURL))",message="exposure.publicBaseURL cannot be removed once set: vendors keep every webhook address the engine built on it",fieldPath=".exposure.publicBaseURL"
type CompanySpec struct {
	// engineClassName is the EngineClass the company runs with. Unset uses
	// the class annotated crewlet.ai/is-default-class=true.
	//
	// Whoever may write a Company may name any class, including one that
	// offers platformLLMProviders or larger limits; a class admits only the
	// namespaces its spec.allowedNamespaces selects, and a Company in any
	// other is not accepted (ClassNotAllowed).
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	EngineClassName string `json:"engineClassName,omitempty"`

	// companyName is the company's name. Crewlet derives every seat's
	// identity from it and the seat's handle, so it cannot be changed: a new
	// name would orphan every seat's memory. Crewlet's `name`.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="companyName is immutable: every seat's identity is derived from it"
	CompanyName string `json:"companyName,omitempty"`

	// mission is one line on what the company is for; every seat's prompt
	// carries it. Crewlet's `mission`, held to its bounds: at most 1024
	// characters and one line, both judged with the space around it trimmed
	// (CEL's trim() is Go's strings.TrimSpace, which Crewlet trims with, and
	// size() counts characters as Crewlet does).
	//
	// Judged only when it CHANGES, as Crewlet judges a charter: a Company
	// written before these bounds keeps applying, and is refused only for a
	// mission it edits and leaves at fault. maxLength is the bound this field
	// had before them, kept so such a Company stays valid; it also bounds the
	// rules' cost.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.trim().size() <= 1024",message="mission can be at most 1024 characters: every seat reads it on every turn",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="oldSelf.trim() == self.trim() || self.trim().size() <= 1024",message="mission can be at most 1024 characters: every seat reads it on every turn"
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || !self.trim().matches('[\\n\\r\\v\\f\\u0085\\u2028\\u2029]')",message="mission is one line: every seat reads it inline",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="oldSelf.trim() == self.trim() || !self.trim().matches('[\\n\\r\\v\\f\\u0085\\u2028\\u2029]')",message="mission is one line: every seat reads it inline"
	Mission string `json:"mission,omitempty"`

	// vision is a longer statement of where the company is going, in
	// paragraphs if it needs them. Crewlet's `vision`, held to its bound: at
	// most 2048 characters with the space around it trimmed, judged only when
	// it changes, and with the bound it had before as maxLength, as on
	// mission.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=8192
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.trim().size() <= 2048",message="vision can be at most 2048 characters: every seat reads it on every turn",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="oldSelf.trim() == self.trim() || self.trim().size() <= 2048",message="vision can be at most 2048 characters: every seat reads it on every turn"
	Vision string `json:"vision,omitempty"`

	// policies are company-wide rules every seat's prompt carries, one item
	// of a list each. Crewlet's `policies`, held to its bounds: at most 25,
	// each with the space around it trimmed not blank, at most 1024
	// characters and one line, and none a repeat of another.
	//
	// Judged on what a change makes, as Crewlet judges it: a policy the
	// Company already held is not judged again, so reordering and removing
	// policies are never refused; the count only when it passes 25 and grows;
	// a repeat only when the change adds a copy. One difference is forced by
	// the API server's budget for a rule's cost: this API recognises a policy
	// it already held, and a repeat, by its exact text, where Crewlet compares
	// them trimmed. Two policies differing only in the space around them are
	// admitted here and refused by Crewlet's write, which the Company reports
	// as Applied=False. maxItems and items' maxLength are the bounds this
	// field had before, as on mission.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.size() <= 25",message="a company can keep at most 25 policies: every seat reads all of them on every turn",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="self.size() <= 25 || self.size() <= oldSelf.size()",message="a company can keep at most 25 policies: every seat reads all of them on every turn"
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.all(p, p.trim().size() > 0)",message="a policy cannot be blank",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="self.all(p, p.trim().size() > 0 || p in oldSelf)",message="a policy cannot be blank"
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.all(p, p.trim().size() <= 1024)",message="a policy can be at most 1024 characters: every seat reads it on every turn",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="self.all(p, p.trim().size() <= 1024 || p in oldSelf)",message="a policy can be at most 1024 characters: every seat reads it on every turn"
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.all(p, !p.trim().matches('[\\n\\r\\v\\f\\u0085\\u2028\\u2029]'))",message="a policy is one line: every seat reads each as one item of a list",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="self.all(p, !p.trim().matches('[\\n\\r\\v\\f\\u0085\\u2028\\u2029]') || p in oldSelf)",message="a policy is one line: every seat reads each as one item of a list"
	// +kubebuilder:validation:XValidation:rule="oldSelf.hasValue() || self.all(p, self.filter(q, q == p).size() == 1)",message="policies must not repeat one another",optionalOldSelf=true
	// +kubebuilder:validation:XValidation:rule="self.all(p, self.filter(q, q == p).size() <= (p in oldSelf ? oldSelf.filter(q, q == p).size() : 1))",message="policies must not repeat one another"
	Policies []string `json:"policies,omitempty"`

	// timeZone is the company's clock, an IANA time zone such as
	// Europe/Berlin: where its days begin for budgets, due dates and
	// schedules. Unset is UTC. Crewlet's `timezone`.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$`
	TimeZone string `json:"timeZone,omitempty"`

	// tracker is which work tracker the company runs.
	// +optional
	Tracker TrackerSettings `json:"tracker,omitzero"`

	// knowledge is which knowledge base the company runs.
	// +optional
	Knowledge KnowledgeSettings `json:"knowledge,omitzero"`

	// inbox is the company's policy over a person's inbox.
	// +optional
	Inbox InboxSettings `json:"inbox,omitzero"`

	// signIn is how the company's people sign in: whether a second factor is
	// required, the shortest password, how long a session and a proof of
	// identity last, and with a client at its class's issuer, who also gives
	// a second factor after it and who may still use a password. Crewlet's
	// `sign_in`.
	// +optional
	SignIn CompanySignInSettings `json:"signIn,omitzero"`

	// founder seeds the company's first person: an invitation to admin on a
	// Human seat, whose link whoever provisions the company mints and
	// delivers, issued while nobody has joined. Crewlet's api.auth.founder,
	// which the engine reads at start, so a change restarts the data pod.
	// +optional
	Founder FounderSeed `json:"founder,omitzero"`

	// atlas is the company's policy over its atlas, the map of what it runs
	// on: its history's horizon, how often its vendors are read for it, and
	// whether its agents record in it. Crewlet's `atlas`.
	// +optional
	Atlas AtlasSettings `json:"atlas,omitzero"`

	// diagnostics is what the engine may say about its own defects outside
	// the company. Crewlet's `diagnostics`.
	// +optional
	Diagnostics DiagnosticsSettings `json:"diagnostics,omitzero"`

	// chat is which chat surface the company runs: Chatlet, Crewlet's own,
	// unless it is connected to Slack. Crewlet's `chat`.
	// +optional
	Chat ChatSettings `json:"chat,omitzero"`

	// tokenBudget caps the tokens all seats together may spend per window.
	// Each window binds every agent seat, so Crewlet refuses one below
	// turn_engine.executor_min_budget_tokens (65000 unless spec.engineConfig
	// sets turn_engine): an executor launch needs that much of every window
	// left, and a seat under a smaller ceiling would never launch one. The
	// refusal comes from the engine's dry run, Invalid on the Company.
	// Crewlet's `token_budget`.
	// +optional
	TokenBudget TokenBudget `json:"tokenBudget,omitzero"`

	// llm is how the company chooses among its model providers.
	// +optional
	LLM CompanyLLMSettings `json:"llm,omitzero"`

	// assistant configures Ask Crewlet, which is off until its model is
	// set. Crewlet's `assistant`.
	// +optional
	Assistant CompanyAssistant `json:"assistant,omitzero"`

	// embeddings is the provider vectors are computed with. Unset leaves
	// search keyword-only. Crewlet's providers.embeddings.
	// +optional
	Embeddings EmbeddingSettings `json:"embeddings,omitzero"`

	// sandbox tunes the boxes the company's agent seats' executors run in,
	// on the engine pods that hold the seats. Unset takes Crewlet's defaults:
	// the operator writes Crewlet's providers.sandbox for every company.
	// +optional
	Sandbox SandboxSettings `json:"sandbox,omitzero"`

	// integrations is company-wide integration behaviour.
	// +optional
	Integrations CompanyIntegrationSettings `json:"integrations,omitzero"`

	// mcpRegistry is the community MCP registry Crewlet's Settings › MCP &
	// tools searches beside its curated catalogue when somebody adds a tool
	// server. Unset, there is no community search. Crewlet's `mcp_registry`.
	// +optional
	MCPRegistry CompanyMCPRegistry `json:"mcpRegistry,omitzero"`

	// engineConfig is passed through into the company document as written,
	// for the engine's tuning blocks that have no field here: turn_engine,
	// scheduling, skill_variables, artifacts and the
	// notification_* settings, spelled as Crewlet spells them. Each entry is
	// one top-level key of the document and its value. The operator does not
	// interpret it; the engine validates it in the dry run before every
	// apply, and a refusal is reported on the Company.
	//
	// It may not set what another field or object of this API owns: name,
	// mission, vision, policies, timezone, tracker, knowledge, inbox, atlas, diagnostics, chat,
	// token_budget, assistant, providers, integrations, mcp_registry,
	// mcp_servers, roles, units or seat_access_migrated, which the operator
	// writes with every integration kind so the engine acts on each Seat's
	// spec.integrations. Every position Crewlet holds a credential in lives
	// under one of those keys or under code, below, so engineConfig can never
	// carry a credential: the API server refuses a Company whose engineConfig
	// names one of them, before anything is stored.
	//
	// Nor may it set code, Gitlet's block. Gitlet, the engine's own git host,
	// keeps the company's git repositories in the engine, and v1alpha1 does
	// not offer it: Gitlet serves them only from a node with the gitlet role and
	// a cache of them on its volume, and no pod the operator runs has either,
	// so a document that set code would declare repositories nothing can
	// clone or push. The block also holds credentials: a repository's import
	// and mirror credentials (code.repos[].import, mirror_from and mirror_to)
	// and the secrets its checks are given (code.checks.env).
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:XValidation:rule="self.all(e, !(e.name in ['name', 'mission', 'vision', 'policies', 'timezone', 'tracker', 'knowledge', 'inbox', 'atlas', 'diagnostics', 'chat', 'token_budget', 'assistant', 'providers', 'integrations', 'mcp_registry', 'mcp_servers', 'roles', 'units', 'seat_access_migrated', 'sign_in']))",message="engineConfig may not set name, mission, vision, policies, timezone, tracker, knowledge, inbox, atlas, diagnostics, chat, token_budget, assistant, providers, integrations, mcp_registry, mcp_servers, roles, units, seat_access_migrated or sign_in: those are fields and objects of this API, among them every block that holds a credential"
	// +kubebuilder:validation:XValidation:rule="self.all(e, e.name != 'code')",message="engineConfig may not set code: Gitlet, the engine's own git host, is not offered in v1alpha1, since no pod the operator runs has the gitlet role or the cache that serves a company's repositories, which nothing could clone or push, and its block holds credentials; remove the entry"
	EngineConfig []EngineConfigEntry `json:"engineConfig,omitempty"`

	// config is how the operator manages the company's document.
	// +optional
	// +default={"managementPolicy": "Enforce"}
	Config ConfigSettings `json:"config,omitzero"`

	// topology is how the engine is laid out in pods.
	// +optional
	// +default={"data": {"replicas": 1}}
	Topology CompanyTopology `json:"topology,omitzero"`

	// exposure overrides how the company is reached.
	// +optional
	Exposure CompanyExposure `json:"exposure,omitzero"`

	// runtime is the company's bounded overrides of its class.
	// +optional
	Runtime CompanyRuntime `json:"runtime,omitzero"`

	// objects is the company's own access to its class's object store.
	// +optional
	Objects CompanyObjects `json:"objects,omitzero"`

	// boxLimit caps the company's box pods for as long as whoever sets it
	// renews it, where the class sets spec.boxPods: a number of box pods
	// the boxes quota admits at once, and a lease past which the quota
	// admits no new box pod (BoxesOpen). It narrows what the class's boxes
	// quota allows and can never widen it. Unset, the class's quota alone
	// bounds the boxes.
	// +optional
	BoxLimit BoxLimit `json:"boxLimit,omitzero"`

	// hold stops new work across the company while the work already running
	// finishes, and tells its members why on the dashboard, where the class
	// sets spec.operate and the engine announces operate.hold (HoldApplied).
	// Removing it lifts the hold. The operator owns the engine's hold: a
	// hold written on the engine's limits record by any other means is
	// brought back to this field.
	// +optional
	Hold CompanyHold `json:"hold,omitzero"`

	// withheld are the features the engine refuses the company's members,
	// linking each refusal to planPage, where the class sets spec.operate and
	// the engine announces operate.withheld (WithheldApplied): Crewlet's
	// withheld. Nothing the company holds is deleted; removing one gives it
	// back. The operator owns the engine's list and brings it back to this.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	Withheld []WithheldFeature `json:"withheld,omitempty"`

	// planPage is the https page where the company's plan is changed, which a
	// refusal links to with want set to the feature: Crewlet's plan_page. At
	// most 1024 bytes as stored, each '&' six. Unset, a refusal links nowhere.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() == 'https' && url(self).getHostname() != ''",message="planPage must be an absolute https URL with a host"
	// +kubebuilder:validation:XValidation:rule="self.matches(\"^[]A-Za-z0-9._~:/?#[@!$&'()*+,;=%-]+$\")",message="planPage may hold only the characters a URI may (RFC 3986): percent-encode any other"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="planPage may not carry user information: a member's browser would be sent it"
	// +kubebuilder:validation:XValidation:rule="!self.contains('#')",message="planPage may not carry a fragment: the engine adds want to its query, which a fragment would hide"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !('want' in url(self).getQuery())",message="planPage may not name want in its query: the engine sets it to the feature asked for"
	// +kubebuilder:validation:XValidation:rule="self.size() + 5 * (self.size() - self.replace('&', '').size()) <= 1024",message="planPage may take at most 1024 bytes as the engine stores it, where each '&' takes six"
	PlanPage string `json:"planPage,omitempty"`

	// suspend stops the engine and keeps its data volumes; setting it back
	// to false starts it again. It takes effect whatever else is wrong with
	// the Company, even while it is not Accepted. Meanwhile the Company
	// reports Ready=False with the reason Suspended, and vendors keep
	// delivering webhooks, some disabling a subscription after a long run of
	// failed deliveries.
	// +optional
	Suspend *bool `json:"suspend,omitempty"`

	// deletionPolicy is what happens to the data volumes when the Company is
	// deleted. With Retain the keyring Secret is kept as well, since the
	// volumes cannot be read without it.
	// +optional
	// +default="Retain"
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`
}

// EngineStatus is what runs a company.
// +kubebuilder:validation:MinProperties=1
type EngineStatus struct {
	// image is the engine image the data pods last ran on, recorded once
	// every data pod ran it and was ready. A rollout that has not finished
	// leaves the previous image here.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string `json:"image,omitempty"`

	// version is the tag of that image, such as v1.2.3; unset for an image
	// pinned by digest alone. The engine migrates its data forward only, so
	// the operator refuses to roll the data pods to an image whose tag is an
	// older semantic version than this one (RuntimeReady=False,
	// DowngradeRefused). The operator also records it on each data volume
	// claim (the annotation crewlet.ai/engine-version), which keeps the floor
	// when this status is lost. A version that never became ready is never
	// recorded, so a rollout that failed can still be taken back.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Version string `json:"version,omitempty"`
}

// DataTopologyStatus is the state of a company's data pods.
// +kubebuilder:validation:MinProperties=1
type DataTopologyStatus struct {
	// replicas is the number of data pods.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Replicas *int32 `json:"replicas,omitempty"`

	// readyReplicas is the number of data pods that are ready.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ReadyReplicas *int32 `json:"readyReplicas,omitempty"`

	// updatedReplicas is the number of data pods that run the current pod
	// template.
	// +optional
	// +kubebuilder:validation:Minimum=0
	UpdatedReplicas *int32 `json:"updatedReplicas,omitempty"`
}

// SeatPoolStatus is the state of one seat pool's pods.
type SeatPoolStatus struct {
	// name is the pool's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=20
	Name string `json:"name,omitempty"`

	// mode is how the pool runs its seats.
	// +optional
	Mode SeatPoolMode `json:"mode,omitempty"`

	// replicas is the number of the pool's pods, every seat's together for
	// a PerSeat pool.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Replicas *int32 `json:"replicas,omitempty"`

	// readyReplicas is the number of the pool's pods that are ready.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ReadyReplicas *int32 `json:"readyReplicas,omitempty"`

	// updatedReplicas is the number of the pool's pods that run the
	// current pod template.
	// +optional
	// +kubebuilder:validation:Minimum=0
	UpdatedReplicas *int32 `json:"updatedReplicas,omitempty"`

	// seats is the number of agent seats placed in the pool.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Seats *int32 `json:"seats,omitempty"`
}

// TopologyStatus is the state of a company's pods.
// +kubebuilder:validation:MinProperties=1
type TopologyStatus struct {
	// data is the state of the data pods.
	// +optional
	Data DataTopologyStatus `json:"data,omitzero"`

	// seatPools is the state of each seat pool's pods.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=8
	SeatPools []SeatPoolStatus `json:"seatPools,omitempty"`
}

// AppliedObjectCounts is how many objects of each kind the applied revision
// was rendered from.
// +kubebuilder:validation:MinProperties=1
type AppliedObjectCounts struct {
	// units is the number of Units.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Units *int32 `json:"units,omitempty"`

	// seats is the number of Seats.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Seats *int32 `json:"seats,omitempty"`

	// llmProviders is the number of model providers, platform providers
	// included.
	// +optional
	// +kubebuilder:validation:Minimum=0
	LLMProviders *int32 `json:"llmProviders,omitempty"`

	// mcpServers is the number of MCPServers.
	// +optional
	// +kubebuilder:validation:Minimum=0
	MCPServers *int32 `json:"mcpServers,omitempty"`

	// integrations is the number of Integrations.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Integrations *int32 `json:"integrations,omitempty"`

	// schedules is the number of Schedules.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Schedules *int32 `json:"schedules,omitempty"`
}

// ConfigStatus is the revision of the company document the engine runs.
// +kubebuilder:validation:MinProperties=1
type ConfigStatus struct {
	// revisionID is the engine's id of the last revision the operator saw
	// run the rendered document: the one it applied, one the engine
	// activated with the same content (a reload), or, under Observe, the
	// one it found in sync. Under Seed it is the revision the document was
	// seeded as.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	RevisionID string `json:"revisionID,omitempty"`

	// epoch is the engine's activation counter for that revision. The
	// engine applies a revision asynchronously; it runs it once the applied
	// epoch its /health reports has reached this.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Epoch *int64 `json:"epoch,omitempty"`

	// appliedHash is the hash of the rendered document and of the values
	// of the Secret keys it references, as the revision recorded runs
	// them: the operator's last write, or a revision it found running that
	// document after every value it wrote. The values enter it only as
	// keyed fingerprints, so it reveals nothing about them.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	AppliedHash string `json:"appliedHash,omitempty"`

	// appliedAt is when the operator activated the revision this records,
	// or found the engine running it where it adopted a revision of the
	// rendered document it did not write (a reload), or a write of its own
	// whose activation the engine could not confirm (unconfirmed), which may
	// have landed any time since it was written: what the operator's wait
	// for the engine to apply its epoch counts from.
	// +optional
	AppliedAt *metav1.Time `json:"appliedAt,omitempty"`

	// objects counts the objects the revision was rendered from.
	// +optional
	Objects AppliedObjectCounts `json:"objects,omitzero"`

	// unconfirmed are the revisions of the rendered document the operator
	// wrote, which the engine stored, and whose activation the engine sent
	// to its fleet and could not confirm (a 503 naming the revision it
	// stored): the fleet may run one of them or none. Before it writes
	// again, the operator reads which revision the engine runs. If it runs
	// one of these, that write landed: status.config records it as the
	// operator's write, as though the engine had confirmed it. If it runs the
	// revision one of them was built on, that one has not landed and still
	// may, so it stays, and the write is sent again on the same condition,
	// which the engine refuses once one of them lands. Any other can no
	// longer land, and goes, to overtaken where it was written into an
	// engine that ran no document. A reload the operator asks for, to
	// activate a revision of its own again, is recorded here too when the
	// engine stores it and cannot confirm activating it, as a write of that
	// revision's document, whether or not a read after it could say which
	// revision runs. They are oldest first, and a seventeenth drops the
	// oldest.
	// +optional
	// +listType=map
	// +listMapKey=revisionID
	// +kubebuilder:validation:MaxItems=16
	Unconfirmed []UnconfirmedRevision `json:"unconfirmed,omitempty"`

	// overtaken are writes from unconfirmed into an engine that ran no
	// document that another revision the engine activated has overtaken.
	// None of them can land any more, and under Seed one of them is taken as
	// the seed whatever revision runs now: the engine stored it while it had
	// none, so either it landed and was replaced since, or another writer's
	// create reached the engine first, which nothing the engine says tells
	// apart. Each is kept until a reconcile decides with it, and they go
	// once status.config records a revision of the rendered document in
	// sync, a write of it, or the seed. They are oldest first, and a
	// seventeenth drops the oldest.
	// +optional
	// +listType=map
	// +listMapKey=revisionID
	// +kubebuilder:validation:MaxItems=16
	Overtaken []UnconfirmedRevision `json:"overtaken,omitempty"`

	// placement is where the revision the engine runs pins its agent seats,
	// read from the engine's document under every management policy. The
	// operator keeps a seat pool's pods running while the running revision
	// pins a seat to them, even after the pool or the seat's placement is
	// gone from the spec: a pod stopped while its seat is still pinned to
	// it would leave the seat held by nobody, and a blocked document keeps
	// the last good revision running. Once a revision that pins nothing to
	// them runs, the pods are deleted.
	// +optional
	Placement RevisionPlacement `json:"placement,omitzero"`
}

// UnconfirmedRevision is a write of the company document whose activation the
// engine could not confirm.
type UnconfirmedRevision struct {
	// revisionID is the revision the engine stored for the write.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	RevisionID string `json:"revisionID,omitempty"`

	// baseRevisionID is the revision the write was built on, which its
	// activation was conditioned on. Empty for a write into an engine that
	// ran no document, conditioned on there being none.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	BaseRevisionID string `json:"baseRevisionID,omitempty"`

	// appliedHash is the appliedHash of the write: the rendered document's
	// and its values' hash as they were when it was written, which
	// status.config.appliedHash records once the engine is seen running the
	// revision.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	AppliedHash string `json:"appliedHash,omitempty"`

	// writtenAt is when the operator wrote it. A write the engine is seen
	// running is recorded as applied when the operator found it, since
	// nothing says when its activation landed; a seed taken from overtaken,
	// which nothing waits on, as applied when it was written.
	// +required
	WrittenAt *metav1.Time `json:"writtenAt,omitempty"`

	// objects counts the objects the revision was rendered from, which
	// status.config.objects records once the engine is seen running it.
	// +optional
	Objects AppliedObjectCounts `json:"objects,omitzero"`

	// replaced says what the write replaced where that was more than the
	// operator's own document, which ConfigApplied and a Warning event report
	// once the engine is seen running the revision, as they report a write the
	// engine confirmed: Unsealed, a revision the engine stores without a seal,
	// which the write replaces reading nothing from it; Drifted, a revision
	// the operator did not write whose document differed from the rendered
	// one, at driftedAt. Unset for any other base, and for a reload: its base
	// is a write of the operator's, and where that write is recorded here too,
	// the revision found running reports what that write replaced, once,
	// whichever of the two it is.
	// +optional
	Replaced ReplacedRevision `json:"replaced,omitempty"`

	// driftedAt names where the Drifted revision the write replaced differed
	// from the rendered document, as ConfigApplied names it: up to five
	// places, and how many more there were.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=32768
	DriftedAt string `json:"driftedAt,omitempty"`

	// documentSHA256 is set for a reload: the SHA-256, in hex, of the
	// document of the revision it activates again, as the engine answered
	// it. The engine activates again whichever revision is active when the
	// request lands, so the revision it stored is the operator's only where
	// its document is that one; one found running another document was a
	// reload of a revision somebody activated in between, and goes.
	// +optional
	// +kubebuilder:validation:MinLength=64
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	DocumentSHA256 string `json:"documentSHA256,omitempty"`
}

// ReplacedRevision is what a write of the company document replaced where
// that was more than the operator's own document.
// +kubebuilder:validation:Enum=Unsealed;Drifted
type ReplacedRevision string

const (
	// ReplacedUnsealed is a revision the engine stores without a seal, which
	// nobody can read and a whole document replaces.
	ReplacedUnsealed ReplacedRevision = "Unsealed"

	// ReplacedDrifted is a revision the operator did not write whose
	// document differed from the rendered one.
	ReplacedDrifted ReplacedRevision = "Drifted"
)

// RevisionPlacement is where a revision of the company document pins its
// agent seats: the values of the two placement labels its roles name. Only
// values that can name one of the company's pods are recorded: a pool name
// and a seat handle.
// +kubebuilder:validation:MinProperties=1
type RevisionPlacement struct {
	// pools are the values of the crewlet.ai/pool placement label: data,
	// and each Shared pool a seat is pinned to.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=20
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Pools []string `json:"pools,omitempty"`

	// seats are the values of the crewlet.ai/seat placement label: the
	// handle of each seat pinned to its own pods in a PerSeat pool. A
	// revision that pins more seats than the list holds records the first
	// in handle order; the pods of the others are kept only while their
	// seats stay in a PerSeat pool.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=1024
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9][a-z0-9-]*$`
	Seats []string `json:"seats,omitempty"`
}

// CompanyEndpoints is where a company is reached. Every address is a base URL
// with its scheme, so that a caller appends a path to it and never
// reconstructs one from the EngineClass's templates.
// +kubebuilder:validation:MinProperties=1
type CompanyEndpoints struct {
	// api is the in-cluster base URL of the engine's API: the company's
	// Service, for callers inside the cluster.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	API string `json:"api,omitempty"`

	// exposedAPI is the base URL of the engine's API through the class's
	// exposure.api, for callers outside the cluster: https://<hostname>
	// when the route terminates TLS (the Ingress has tls, or the Gateway
	// listener the route attaches to is HTTPS), http://<hostname> otherwise,
	// with the hostname template expanded. Set only while exposure.api.mode
	// is Gateway or Ingress and the route has been accepted.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	ExposedAPI string `json:"exposedAPI,omitempty"`

	// publicBaseURL is the address vendors deliver webhooks to, when the
	// company has one: spec.exposure.publicBaseURL, or https://<hostname>
	// from the class's webhooks.hostname, or under webhooks.mode APIHost
	// https://<webhooksHost>, which stays when the API's host moves. It
	// reaches the engine's public
	// listener, and every vendor route is a path under it, such as
	// /webhooks/forge for an Atlassian Forge relay. Unset while the class's
	// webhooks.mode is None, which exposes nothing, and under External
	// before the Company states its address: the engine is then told the
	// listener's address inside the cluster, http://<company>-engine.
	// <namespace>.svc:8081, which no vendor can reach.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	PublicBaseURL string `json:"publicBaseURL,omitempty"`

	// webhooksHost is the host a class whose webhooks.mode is APIHost takes
	// the vendors' webhooks on for this Company: the host of the API's route
	// when the operator first reconciled the Company under that mode, before
	// any route is accepted. It is kept when the API's host moves, as a
	// change of the class's api.hostname or of the Company's class moves it,
	// so the address vendors were given goes on reaching the engine for as
	// long as the Company exists. It is the operator's record, which the
	// routes are rebuilt from, and the operator never clears it: under
	// another mode it is kept and routed nowhere, and taken up again when the
	// Company returns to APIHost. Only an administrator clears it, with a
	// write to the status subresource. The operator records a host only while
	// no other Company's record holds it, whatever that Company's class, and
	// a field selector finds the Company that holds one.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	WebhooksHost string `json:"webhooksHost,omitempty"`

	// dashboardBaseURL is where a browser reaches the engine, its dashboard
	// and its people's sign-in: spec.exposure.dashboardBaseURL, else the
	// address of the class's API route, on the scheme exposedAPI takes, else
	// http://localhost:8080, the address kubectl port-forward serves the
	// engine Service's API port at. It does not wait for the route to be
	// accepted, as exposedAPI does: it is the engine's api.external_url,
	// which the engine reads only at start, and a flip of acceptance would
	// otherwise restart the data pod. The engine builds every link a person
	// follows on it, an invitation's included, so with the third these lead
	// to a localhost only a port-forwarding browser reaches.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	DashboardBaseURL string `json:"dashboardBaseURL,omitempty"`

	// artifactsBaseURL is where a browser reaches the artifact origin:
	// spec.exposure.artifactsBaseURL, else the class's artifacts route while it
	// serves https. Unset, the data pod opens no artifact listener.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	ArtifactsBaseURL string `json:"artifactsBaseURL,omitempty"`
}

// CompanyStatus is what the operator observed about a Company.
// +kubebuilder:validation:MinProperties=1
type CompanyStatus struct {
	// conditions are Ready (the summary), Accepted, RuntimeReady,
	// SecretsSynced, ConfigApplied and Exposed, which Ready summarizes, and
	// EngineHealthy, IdentityClaimed, OperateServed, SeatsPlaced,
	// UsageTotalsReported, GaugesReported, BackupCurrent, BoxesOpen,
	// CredentialsPlaced, HoldApplied and WithheldApplied, which it does not:
	// seventeen types, each at most once, and room for a few more.
	// +optional
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=24
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// observedGeneration is the metadata.generation this status describes.
	// +optional
	// +kubebuilder:validation:Minimum=1
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// engine is what runs the company.
	// +optional
	Engine EngineStatus `json:"engine,omitzero"`

	// topology is the state of the company's pods.
	// +optional
	Topology TopologyStatus `json:"topology,omitzero"`

	// config is the revision the engine runs.
	// +optional
	Config ConfigStatus `json:"config,omitzero"`

	// endpoints is where the company is reached.
	// +optional
	Endpoints CompanyEndpoints `json:"endpoints,omitzero"`

	// apiAccessSecretRef names the Secret, in the Company's namespace, that
	// holds a bearer token for the engine's API under the key token
	// (APIAccessTokenKey) and the API's in-cluster base URL under the key
	// url (APIAccessURLKey). It is for the company's consumers (a control
	// plane, a dashboard); the operator uses a token of its own, so revoking
	// this one never locks the operator out. Unset where the class's
	// spec.accessToken is None, which publishes no token.
	//
	// The token holds Crewlet's admin grant, which takes in every app, so
	// whoever holds it can rewrite the company document where the operator
	// does not manage it, reveal every value in the engine's secret store
	// (the class's platform model keys included: it is a deployment's own
	// token, not a person's machine token, which Crewlet refuses a reveal),
	// and invite or create the company's people. Grant read on this Secret
	// only to whoever may do that, by resourceNames: read on every Secret of
	// the namespace also exposes <company>-api-tokens, <company>-keyring and
	// <company>-bootstrap.
	// +optional
	APIAccessSecretRef SecretReference `json:"apiAccessSecretRef,omitzero"`

	// apiTokens are the API tokens the engine's data pods admit, by id and SHA-256, never the value.
	// Only the operator writes it, and it decides from it whether a withdrawn token still opens the
	// engine (RuntimeReady=False, AccessTokenWithdrawn).
	// +optional
	APITokens APITokensStatus `json:"apiTokens,omitzero"`

	// usageTotals is the company's cumulative usage, as the engine last
	// answered GET /operate/v1/usage/totals to the operator, so that a reader
	// gets it from the Company rather than from the engine. The operator asks
	// every few minutes, only where the class sets spec.operate and the engine
	// announces the operate.usage_totals feature, and copies the answer
	// whole but for an agent it leaves out, whose last figure in the series
	// stays; an answer it could not read leaves the last one here
	// (UsageTotalsReported says why). Within one source and epoch no total
	// here ever decreases, an agent's included.
	// +optional
	UsageTotals UsageTotalsStatus `json:"usageTotals,omitzero"`

	// gauges is what the company holds and does now, as the engine answered
	// GET /operate/v1/gauges to the operator. The operator asks every minute,
	// only where the class sets spec.operate and the engine announces the
	// operate.gauges feature, and writes an answer only when its gauges
	// differ from the ones here or GaugesReported was not True, so an idle
	// company costs no write. While GaugesReported is True these are the
	// engine's latest answer; otherwise they are the last one read.
	// +optional
	Gauges GaugesStatus `json:"gauges,omitzero"`

	// hold is the company's hold as the engine last reported it on its
	// limits record to the operator, where it holds the company; unset where
	// it holds nothing or the operator has not read a hold. HoldApplied says
	// whether it is the one spec.hold asks for.
	// +optional
	Hold CompanyHoldStatus `json:"hold,omitzero"`

	// withheld are the features the engine last reported withholding, in this
	// API's spelling (a later engine's own name in PascalCase), unset for none.
	// WithheldApplied says whether they are the ones spec.withheld asks for.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[A-Z][a-z0-9]*([A-Z][a-z0-9]*)*$`
	Withheld []string `json:"withheld,omitempty"`

	// planPage is the plan page the engine last reported linking refusals
	// to, unset for none.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	PlanPage string `json:"planPage,omitempty"`

	// backup is what became of the company's scheduled backups, where its
	// class sets spec.backup: when the operator last asked for one, when
	// the newest one taken and the newest one shipped were taken, and the
	// last failure.
	// +optional
	Backup BackupStatus `json:"backup,omitzero"`
}

// UsageTotalsStatus is one answer of the engine's GET /operate/v1/usage/totals.
// A reader keys a series by source and epoch: a new epoch is a new series,
// whose totals may start lower.
// +kubebuilder:validation:MinProperties=1
type UsageTotalsStatus struct {
	// source names the company's estate, minted by the engine and kept
	// across restarts, upgrades and changes of nodes: the engine's source.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Source string `json:"source,omitempty"`

	// epoch is the series the totals count in: the engine's epoch, which
	// changes only when the totals go back, as after a restore.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9._-]+$`
	Epoch string `json:"epoch,omitempty"`

	// observedAt is when the engine answered, on the answering node's clock,
	// to the microsecond: the engine's observed_at.
	// +required
	ObservedAt *metav1.MicroTime `json:"observedAt,omitempty"`

	// meters are every meter the engine counts, by name (the engine's
	// meters): agent_runs, busy_seconds, compute_seconds, llm_input_tokens,
	// llm_output_tokens, tool_calls and the box meters, and any a later
	// engine adds. busy_seconds holds every agent's busy seconds, those
	// agentsElided counts included.
	// +required
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	Meters []UsageMeter `json:"meters,omitempty"`

	// agents are each agent's busy seconds since the epoch began, sorted by
	// agentID (the engine's agents): at most 4,096, the engine's bound, the
	// largest kept. An agent the engine leaves out of a later answer in the
	// same series keeps its last figure here. Atomic, so the API server
	// tracks one field rather than one per agent, which at the bound would
	// add about 400 KiB of managed fields to the Company.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=4096
	Agents []UsageAgent `json:"agents,omitempty"`

	// agentsElided is how many agents the engine counts and left out of its
	// answer (the engine's agents_elided): unset for none. Set, agents is
	// incomplete, and only the busy_seconds meter holds every agent's
	// seconds.
	// +optional
	// +kubebuilder:validation:Minimum=1
	AgentsElided int64 `json:"agentsElided,omitempty"`
}

// UsageAgent is one agent's busy seconds.
type UsageAgent struct {
	// agentID is the agent's seat's id, which the engine derives from the
	// organisation's name and the seat's handle: never a person or a display
	// name. The engine's agents[].agent_id.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=36
	AgentID string `json:"agentID,omitempty"`

	// busySeconds is the time the agent's turns were in progress since the
	// epoch began, less their waits on a person, in whole seconds: the
	// engine's agents[].busy_seconds.
	// +required
	// +kubebuilder:validation:Minimum=0
	BusySeconds *int64 `json:"busySeconds,omitempty"`
}

// GaugesStatus is one answer of the engine's GET /operate/v1/gauges: counts
// only, naming no turn, seat or person.
// +kubebuilder:validation:MinProperties=1
type GaugesStatus struct {
	// observedAt is when the engine answered the gauges here, on the
	// answering node's clock, to the microsecond: the engine's observed_at.
	// An answer with the same gauges is not written again, so while
	// GaugesReported is True the engine has answered these gauges at every
	// read since.
	// +required
	ObservedAt *metav1.MicroTime `json:"observedAt,omitempty"`

	// runningTurns is the agent turns running now, on every node, not those
	// waiting on a person: the engine's running_turns.
	// +required
	// +kubebuilder:validation:Minimum=0
	RunningTurns *int64 `json:"runningTurns,omitempty"`

	// agentSeats is the agent seats the active revision declares, 0 before
	// the first: the engine's agent_seats.
	// +required
	// +kubebuilder:validation:Minimum=0
	AgentSeats *int64 `json:"agentSeats,omitempty"`

	// people is every person in the company's directory but a retired one:
	// the engine's people.
	// +required
	// +kubebuilder:validation:Minimum=0
	People *int64 `json:"people,omitempty"`
}

// UsageMeter is one meter's total.
type UsageMeter struct {
	// name is the meter: the engine's meters[].name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9_]*$`
	Name string `json:"name,omitempty"`

	// total is the meter's cumulative total since the epoch began: the
	// engine's meters[].total.
	// +required
	// +kubebuilder:validation:Minimum=0
	Total *int64 `json:"total,omitempty"`
}

// APITokensStatus is which API tokens the engine's data pods admit.
// +kubebuilder:validation:MinProperties=1
type APITokensStatus struct {
	// className is the EngineClass the template's crewlet.yaml was written
	// under. Withdrawal is judged by its mode while the Company is not
	// accepted, whatever spec.engineClassName names then.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	ClassName string `json:"className,omitempty"`

	// template are the tokens of the crewlet.yaml the operator last wrote
	// into the data pods' template.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=8
	Template []TokenDigest `json:"template,omitempty"`

	// previous are the tokens of an earlier crewlet.yaml that a data pod not
	// yet rolled onto the template may still admit. Empty once every data
	// pod runs the template; never cut short (RuntimeReady=False, TokenRecordFull).
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Previous []TokenDigest `json:"previous,omitempty"`
}

// TokenDigest names an API token by its id and the SHA-256 of its value.
type TokenDigest struct {
	// id is the token's id in api.auth.tokens, such as operator or access.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=58
	ID string `json:"id,omitempty"`

	// sha256 is the lowercase hex SHA-256 of the token's value.
	// +required
	// +kubebuilder:validation:MinLength=64
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	SHA256 string `json:"sha256,omitempty"`
}

// Company is one Crewlet company: the operator runs an engine for it and keeps
// the engine's company document equal to what the Company and the objects that
// name it declare.
//
// The Company's name becomes part of the names of the objects the operator
// creates for it (the data StatefulSet and the engine Service), so it must be
// a DNS label of at most 47 characters: a StatefulSet name longer than 52
// characters overflows its pods' controller-revision-hash label.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=cmp,categories=crewlet
// +kubebuilder:printcolumn:name="Class",type=string,JSONPath=`.spec.engineClassName`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Pods",type=integer,JSONPath=`.status.topology.data.readyReplicas`
// +kubebuilder:printcolumn:name="Seats",type=integer,JSONPath=`.status.config.objects.seats`
// +kubebuilder:printcolumn:name="Revision",type=string,JSONPath=`.status.config.revisionID`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:selectablefield:JSONPath=`.status.endpoints.webhooksHost`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 47",message="a Company's name must be a DNS label of at most 47 characters that starts with a letter, because it names the company's StatefulSet and Service"
type Company struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is the standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the company's desired state.
	// +required
	Spec CompanySpec `json:"spec,omitzero"`

	// status is the company's observed state.
	// +optional
	Status CompanyStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// CompanyList contains a list of Company.
type CompanyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Company `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Company{}, &CompanyList{})
		return nil
	})
}
