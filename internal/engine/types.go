package engine

import (
	"encoding/json"
	"slices"
	"time"
)

// tokenLoginPrefix is the class of a Tier A token's login.
const tokenLoginPrefix = "token:"

// TokenLogin is the login a Tier A token (one of the engine's
// api.auth.tokens) acts under, "token:<id>" (Crewlet's iam.TokenLogin). It is
// what Crewlet records as the author of every write made with the token: a
// revision's created_by, a stored secret's updated_by, a seat pause's
// paused_by. A caller compares an author with it rather than spelling the
// prefix, so the one place that knows the engine's grammar is here.
func TokenLogin(id string) string { return tokenLoginPrefix + id }

// ActiveConfig is the fleet's company document: the revision the fleet's
// activation pointer names, which every node answers the same. A node runs it
// once it has applied it, and a node that refused it runs the revision it ran
// before (FleetNode.Apply.Serving).
type ActiveConfig struct {
	// RevisionID is the fleet's revision, the id an ApplyRequest.IfMatch
	// names to make the next write conditional on it.
	RevisionID string

	// Document is the fleet's company document as YAML, REDACTED: every
	// credential the engine holds is "__redacted__", except one written as a
	// whole ${VAR} reference, which names a credential without carrying it.
	// It is a document to compare and show, not one to apply back.
	Document []byte
}

// Revision is one stored revision of the company document (Client.Revision).
type Revision struct {
	// ID is the revision's id.
	ID string

	// Document is the revision's company document as JSON, which is YAML,
	// REDACTED as ActiveConfig.Document is: every reference written as a
	// whole ${VAR} stays as it is written.
	Document []byte
}

// Health is what an engine's /health says about the node that answered.
type Health struct {
	// Status is the engine's one-word verdict on the node. Until the node
	// serves it is "starting" (with "shutting_down" for one stopped before
	// then), answered 200 once the node has recovered what it holds and its
	// company's part of the boot is under way, and 503, which this client
	// reports as an *APIError, before that. Once the node serves it is, in
	// its order of precedence, "shutting_down", a diverged posture ("shed",
	// "stuck" or "isolated"), "unconfigured", or "ok". A newer engine may
	// add one.
	Status string

	// Configured is whether a company revision is active on the node.
	Configured bool

	// Posture is what the node concluded about the activation epoch it
	// has applied against the fleet's, empty from an engine that has not
	// decided yet.
	Posture Posture

	// AppliedEpoch is the activation epoch the node has applied. The engine
	// applies a revision asynchronously after the write that activates it,
	// so it runs a revision written at epoch N once this has reached N.
	AppliedEpoch int64

	// Identity is whether the company has its first person:
	// IdentityReady once anybody is enrolled, IdentityUnclaimed while
	// nobody is, IdentityUnknown when the node could not read its identity
	// directory. Empty from an engine that did not say. A service account
	// enrolls nobody: it signs no one in with a password.
	Identity string
}

// The answers Health.Identity carries (Crewlet's internal/api, the
// Identity* constants of /health). The engine never reads a directory it
// could not read as empty, so unknown is never unclaimed.
const (
	IdentityReady     = "ready"
	IdentityUnclaimed = "unclaimed"
	IdentityUnknown   = "unknown"
)

// Posture is an engine node's config posture: what it does about an
// activation epoch it has not applied (crewlet's docs/concepts/control-plane.md,
// "Posture: what a lagging node does").
type Posture string

// The postures the engine reports.
const (
	// PostureServe is a node that has applied the current epoch.
	PostureServe Posture = "serve"

	// PostureWait is a node behind the current epoch for an ordinary
	// reason: it is applying the epoch, it has not polled the activation
	// pointer yet, or it has been behind longer than the engine's grace
	// with no peer reporting either way and no attempt of its own that
	// failed, which the engine takes as no evidence.
	PostureWait Posture = "wait"

	// PostureShed is a node that cannot apply an epoch its peers have, and
	// refuses new work.
	PostureShed Posture = "shed"

	// PostureIsolated is a node that failed to apply the epoch while no
	// peer has applied it, and keeps serving the epoch it applied last. A
	// single-node engine that cannot apply a revision ends here.
	PostureIsolated Posture = "isolated"

	// PostureStuck is a node that cannot apply an epoch its peers have and
	// has exhausted its retries: it needs a corrected revision.
	PostureStuck Posture = "stuck"
)

// Diverged reports whether the posture says the node has failed to apply
// the current epoch rather than only not reached it yet. The engine concludes
// that only from an attempt at the epoch that ended in failure, or from a lag
// on it past its grace while a peer has applied it: an apply still running
// reads wait.
func (p Posture) Diverged() bool {
	return p == PostureShed || p == PostureIsolated || p == PostureStuck
}

// ApplyStatus is how a node's last attempt to apply an activation epoch
// ended, as it recorded it for its peers.
type ApplyStatus string

// The outcomes the engine records.
const (
	// ApplyOK is an epoch applied cleanly.
	ApplyOK ApplyStatus = "ok"

	// ApplyError is an epoch the node refused: it changed nothing, and
	// keeps serving the epoch it applied before.
	ApplyError ApplyStatus = "error"

	// ApplyDegraded is an apply that failed after a subsystem it cannot
	// undo had changed; the node needs a restart.
	ApplyDegraded ApplyStatus = "degraded"
)

// Failed reports whether the attempt did not apply the epoch.
func (s ApplyStatus) Failed() bool { return s == ApplyError || s == ApplyDegraded }

// ApplyRecord is what a node recorded about its last attempt to apply an
// activation epoch, the revision it runs, and the one it would start on: the
// config_* fields of its row in the engine's /fleet. The zero value is a node
// that has recorded no attempt.
type ApplyRecord struct {
	// Epoch is the activation epoch the attempt was for.
	Epoch int64

	// RevisionID is the revision that epoch activated: the one the node last
	// attempted, which it runs only where the attempt succeeded (Serving).
	RevisionID string

	// Status is how the attempt ended.
	Status ApplyStatus

	// Error is the engine's own account of a failed attempt, empty for
	// one that succeeded. The engine shows it on its dashboard and caps it
	// at 2000 bytes; it names configuration, never a credential's value,
	// which the engine resolves only where a provider is constructed.
	Error string

	// Serving is the revision the node RUNS (config_serving_revision_id):
	// the one its last successful apply installed, or the one it booted on;
	// empty while it runs none. It differs from RevisionID exactly when the
	// node refused the revision it last attempted, and that node goes on
	// running Serving, resolving its references from the secret snapshot
	// every attempt reads from the store again, so every value Serving's
	// document references has to stay in the secret store for as long as
	// the node runs it. It says nothing of what the node starts on, which
	// is Boots.
	Serving string

	// Boots is the revision the node would START ON if it restarted now
	// (config_boot_revision_id). On a node whose store outlives a restart,
	// as a data pod's does on its volume, that is the revision the boot row
	// in its store names, which the engine moves only once an apply has
	// succeeded, as a local write it retries on every tick until it lands:
	// so on such a node it is Serving except while that write is being
	// retried, when the node runs a revision it would not start on, and a
	// value only the revision it starts on references is what it needs to
	// start at all.
	//
	// Empty beside an attempt (Status) is a node that starts on nothing and
	// applies the fleet's revision from scratch, whatever it runs: one whose
	// store is scratch, as every seat pod's is (render.SeatPodBootstrap),
	// which the engine reports empty whatever the boot row it writes there
	// holds, since that store is discarded at every start and no start reads
	// the row; or a data node on a fresh volume, whose boot row names no
	// revision until its first write lands, its first apply refused or that
	// write still being retried. The engine reads the boot row before the
	// node records anything, and a read of it that fails later leaves its
	// last answer standing, so empty is never a row the engine could not
	// read. Empty in the zero record says nothing: that node has not
	// reported. With Serving empty too, beside an attempt, it is a node that
	// runs no company and starts on none: it started on nothing and refused
	// the fleet's revision, and needs nothing of the secret store beyond
	// that revision.
	Boots string
}

// FleetAlarm is one alarm firing, as the alarm table of a node found it: the
// kind, such as backup_age or objective_burn, and when the node raised it, on
// its own clock.
type FleetAlarm struct {
	Kind string

	// Name is what an alarm of the whole engine is about, such as the tool
	// server that is down (Fleet.Alarms). Empty for one a node has.
	Name  string
	Since time.Time
}

// ApplyRequest is one write of the whole company document.
type ApplyRequest struct {
	// Document is the company document, YAML (or JSON, which is YAML). It
	// replaces the active document whole.
	Document []byte

	// Summary is the audit sentence the engine records on the revision.
	// Required unless DryRun: the engine refuses a write without one.
	Summary string

	// IfMatch makes the write conditional on the active revision being this
	// one: a stale one fails with ErrRevisionAdvanced, a 412, before anything
	// is stored; a write another activated past once it was stored fails
	// with it too. Empty is unconditional. Mutually exclusive with
	// CreateOnly.
	IfMatch string

	// CreateOnly makes the write land only on an engine, and a fleet, with no
	// company yet; otherwise it fails with ErrAlreadyConfigured. Mutually
	// exclusive with IfMatch.
	CreateOnly bool

	// DryRun validates the write exactly as the engine would perform it, and
	// stores and activates nothing.
	DryRun bool
}

// ApplyResult is what a write produced.
type ApplyResult struct {
	// RevisionID is the revision the write stored and activated. Empty for a
	// dry run, which stores nothing.
	RevisionID string

	// Epoch is the fleet's activation epoch for RevisionID: every engine has
	// applied the revision once its applied epoch reaches this. Zero for a
	// dry run.
	Epoch int64

	// BaseRevisionID is, for a dry run, the revision the check was built on,
	// empty when nothing was active; one stored without a seal, which the
	// write replaces having read nothing from it (Unsealed), included. A
	// caller that dry-runs and then applies with IfMatch set to it applies
	// exactly what it checked.
	BaseRevisionID string

	// Warnings are what the engine will run but a person should know about,
	// such as a reference that resolves to nothing, each as the engine's own
	// sentence. Never nil.
	Warnings []string
}

// SecretInfo describes one value in the engine's encrypted secret store. The
// engine never returns the value itself.
type SecretInfo struct {
	// Name is the environment-variable name a ${NAME} in the company
	// document resolves through.
	Name string

	// KeyID is the company's own key that the value is sealed under.
	KeyID string

	// UpdatedAt is when the value was last written.
	UpdatedAt time.Time

	// UpdatedBy is who wrote it, as Crewlet records the author of a write:
	// TokenLogin(id) for a Tier A token, the operator's included, and the
	// seat of a person.
	UpdatedBy string

	// OperatorID is the credential the write authenticated with, which
	// Crewlet takes from the request's authentication and never from the
	// request: TokenLogin(id) for a Tier A token, "session:…" for a signed-in
	// person, "pat:…" for a personal token. Unlike UpdatedBy, it stays the
	// token's login when the token is bound to a seat, so it is what tells
	// the operator's own writes from anyone else's.
	OperatorID string

	// Source is the surface the value arrived by, as the engine names it:
	// "api" for every write through PUT /secrets, "setup" or "provision" for
	// the engine's own, and "cli", "llm-login" or "provision" for a crewlet
	// command that wrote the store directly while its node's engine was
	// stopped. It says how, not who.
	Source string
}

// SecretsWritten is what one write into the engine's secret store
// (Client.PutSecrets, Client.WriteSecret) did: the values it sealed, and what
// that did to the running company.
type SecretsWritten struct {
	// Names are the names written, sorted.
	Names []string

	// ReadBy are, by name, the paths of the active revision's document that
	// read it, an empty list for a name nothing reads.
	ReadBy map[string][]string

	// Reload is the re-activation the write made of the active revision
	// because that revision reads one of the names: nil when it reads none,
	// so that nothing was re-activated.
	Reload *Reload
}

// SecretRemoved is what one removal from the engine's secret store
// (Client.DeleteSecret) did.
type SecretRemoved struct {
	// Removed is whether there was a value to remove.
	Removed bool

	// ReadBy are the paths of the active revision's document that read the
	// name, empty when nothing reads it.
	ReadBy []string

	// Reload is the re-activation the removal made of the active revision
	// because that revision reads the name: nil when it reads it not, or
	// nothing was removed, so that nothing was re-activated.
	Reload *Reload
}

// Reload is the engine's answer on the re-activation a write through
// /secrets made of the active revision, after it had sealed every value
// (Crewlet's ADR-0070). The engine answers 200 whatever the re-activation
// did, so a write that sealed its values and could not re-activate says so
// here rather than in an error.
type Reload struct {
	// RevisionID and Epoch are the revision the re-activation stored and
	// activated, and its activation epoch, set when it landed.
	RevisionID string
	Epoch      int64

	// Error is the engine's code for a re-activation that did not land:
	// revision_advanced, validation_error, unavailable, no_active_revision
	// or internal_error. Detail is its sentence.
	Error  string
	Detail string

	// StoredRevisionID and Node name the revision a re-activation stored
	// whose activation was lost or went unanswered, and the node whose
	// history alone holds it.
	StoredRevisionID string
	Node             string

	// Deferred is a write that asked the engine to re-activate nothing
	// (defer_reload, Client.PutSecrets and Client.WriteSecret with
	// deferReload): the values are sealed and not active yet.
	Deferred bool
}

// Landed reports whether r is a re-activation that stored and activated a
// revision. A nil Reload is none.
func (r *Reload) Landed() bool {
	return r != nil && r.RevisionID != "" && r.Error == ""
}

// IntegrationState is one tool's standing as the engine judges it.
type IntegrationState string

// The states the engine reports. They are the engine's own vocabulary; a newer
// engine may add one, which a caller should treat as not working.
const (
	// IntegrationConnected is a tool whose every configured surface works.
	IntegrationConnected IntegrationState = "connected"

	// IntegrationAttention is a tool a person has to act on: a credential
	// that is missing or expiring, or a surface nothing can deliver to.
	IntegrationAttention IntegrationState = "attention"

	// IntegrationNotConnected is a configured tool that does not work yet
	// and that nobody has to act on, or whose status the engine cannot read.
	IntegrationNotConnected IntegrationState = "not_connected"

	// IntegrationNotInUse is a tool the company does not use: no block, or
	// every block switched off.
	IntegrationNotInUse IntegrationState = "not_in_use"
)

// Invitation is one invitation the engine's identity directory holds, as GET
// /iam/invitations?all=true lists it: never its address or link.
type Invitation struct {
	// ID is the invitation's id, the <id> of its link.
	ID string
	// Seat is the handle of the human seat it binds.
	Seat string
	// State is InvitationOpen, InvitationExpired or InvitationRedeemed.
	State string
	// ExpiresAt is when an open invitation stops being redeemable.
	ExpiresAt time.Time
}

// The states of an invitation (Crewlet's iamapi invitationState).
const (
	InvitationOpen     = "open"
	InvitationExpired  = "expired"
	InvitationRedeemed = "redeemed"
)

// IntegrationStatus is the engine's verdict on one
// connection, with the surfaces of it the company document turns on.
type IntegrationStatus struct {
	// Key is the connection's name.
	Key string

	// State is the engine's verdict.
	State IntegrationState

	// Label is the state in a reader's words.
	Label string

	// Reason is one sentence on why, empty for a tool that works or is not in
	// use.
	Reason string

	// Surface names the surface the state was taken from, empty for a tool
	// with nothing configured.
	Surface string

	// Surfaces are the tool's surfaces the company document turns on, in the
	// order the engine lists them. Empty for a tool not in use.
	Surfaces []IntegrationSurface
}

// IntegrationSurface is how one inbound surface of a tool is wired.
//
// The three pointers are the engine's three-valued answers: nil means the
// question does not apply to the surface, or the engine cannot say.
type IntegrationSurface struct {
	// Key names the surface.
	Key string

	// Enabled is false for a block the document keeps switched off.
	Enabled bool

	// SecretPresent says whether the document names the secret a delivery is
	// verified with.
	SecretPresent *bool

	// SecretUsable says whether that secret resolved to a usable value in the
	// engine: present and unusable is a route refusing every delivery.
	SecretUsable *bool

	// Routes says whether a verified delivery would reach a seat.
	Routes *bool

	// InboundPath is the engine path the vendor delivers to, empty for a
	// surface that receives nothing over HTTP.
	InboundPath string
}

// OperateCapabilities is what an engine serves on its operate routes, as GET
// /operate/capabilities answers it to the holder of its operate grant. A
// caller switches a behaviour on by a feature, never by Version.
type OperateCapabilities struct {
	// Schema is the document's own version, which only gains fields.
	Schema int
	// Version is the engine's version, for a person reading it.
	Version string
	// Versions are the operate versions served, such as v1, oldest first.
	Versions []string
	// Features are the features served, such as operate.backup.
	Features []string
}

// FeatureBackup is the operate feature an engine announces when it serves
// POST /operate/v1/backup.
const FeatureBackup = "operate.backup"

// CodeInvalidInput is what the engine answers a credential it does not take for
// a connected module (SaveSeatCredentials): with 502 where the app gave it no
// answer, and with another status where the credential is at fault.
const CodeInvalidInput = "invalid_input"

// The codes of POST /operate/v1/backup's refusals a caller acts on.
const (
	// CodeBackupRunning is a backup asked for while another runs on the node.
	CodeBackupRunning = "backup_running"

	// CodeBackupLimit is a backup refused because the operate backup
	// directory holds its limit of backups not yet moved away.
	CodeBackupLimit = "backup_limit"
)

// BackupTaken is what the manifest of a backup the engine took says of it.
type BackupTaken struct {
	// TakenAt is when the backup started: nothing in it is older than the
	// state at this instant.
	TakenAt time.Time
	// TakenAtRFC3339 is taken_at verbatim as the engine wrote it, to its
	// fraction of a second: what names the backup to its shipper.
	TakenAtRFC3339 string
	// FinishedAt is when its manifest was written.
	FinishedAt time.Time
	// NodeID is the node that took it.
	NodeID string
}

// FeatureUsageTotals is the operate feature an engine announces when it
// serves GET /operate/v1/usage/totals.
const FeatureUsageTotals = "operate.usage_totals"

// UsageTotals is the company's cumulative usage as GET
// /operate/v1/usage/totals answers it: totals that never decrease within one
// Source and Epoch, observed on the answering node's clock at ObservedAt.
type UsageTotals struct {
	// Source names the company's estate; Epoch the series its totals count
	// in, which changes only when they go back (a restore).
	Source, Epoch string
	// ObservedAt is when the answering node answered.
	ObservedAt time.Time
	// Meters are every meter the engine counts, sorted by name.
	Meters []UsageMeter
	// Agents are each agent's busy seconds, sorted by id, at most
	// MaxUsageAgents; none from an engine that counts no busy time per
	// agent. AgentsElided is how many more agents the engine counts and
	// left out, whose seconds only the busy_seconds meter holds.
	Agents       []UsageAgent
	AgentsElided int64
}

// UsageMeter is one meter's total.
type UsageMeter struct {
	Name  string
	Total int64
}

// UsageAgent is one agent's busy seconds since the epoch began. ID is its
// seat's id, which the engine derives, never a person or a display name.
type UsageAgent struct {
	ID          string
	BusySeconds int64
}

// The bounds GET /operate/v1/usage/totals holds its agents to: at most
// MaxUsageAgents listed, the largest totals kept, each id 1 to
// MaxUsageAgentID bytes.
const (
	MaxUsageAgents  = 4096
	MaxUsageAgentID = 36
)

// FeatureGauges is the operate feature an engine announces when it serves
// GET /operate/v1/gauges.
const FeatureGauges = "operate.gauges"

// Gauges is what the company holds and does now, the whole fleet's, as GET
// /operate/v1/gauges answers it, observed on the answering node's clock at
// ObservedAt.
type Gauges struct {
	ObservedAt time.Time
	// RunningTurns is the agent turns running now, AgentSeats the agent
	// seats the active revision declares, and People every person in the
	// directory but a retired one.
	RunningTurns, AgentSeats, People int64
}

// FeatureNotices is the operate feature an engine announces when its limits
// record, GET and PUT /operate/v1/limits, carries notices to the company's
// members.
const FeatureNotices = "operate.notices"

// MaxNotices is the most notices the limits record holds: a write past it is
// refused 400 invalid.
const MaxNotices = 6

// Limits is the company's limits record as far as the operator reads and
// writes it back (Client.Limits, Client.SetLimits): the people and agent
// seat limits, nil where none is set, which a write must carry as read,
// every notice, whoever wrote it, the company's hold, and the features
// withheld from it with its plan page, at Version, 0 before any write.
type Limits struct {
	MaxPeople, MaxAgentSeats *int64
	Notices                  []Notice
	// Hold is the company's hold as read, nil where none is set or the
	// engine does not announce FeatureHold.
	Hold *Hold
	// WriteHold has SetLimits write Hold, nil lifting it. Unset, the write
	// leaves hold out and the engine keeps the one it holds: an engine
	// without FeatureHold refuses the member, so only a caller that read
	// the feature sets it.
	WriteHold bool
	// Withheld is the features withheld as read, in the engine's order, and
	// PlanPage the page a refusal links to: empty for none, and where the
	// engine does not announce FeatureWithheld.
	Withheld []WithheldFeature
	PlanPage string
	// WriteWithheld has SetLimits write Withheld and PlanPage, empty clearing
	// each; unset, the engine keeps them. Set it only for FeatureWithheld.
	WriteWithheld bool
	Version       uint64
}

// FeatureHold is the operate feature an engine announces when its limits
// record carries the company's hold: while it is set, no node starts a new
// turn, and running turns finish.
const FeatureHold = "operate.hold"

// FeatureWithheld is the operate feature an engine announces when its limits
// record carries withheld features, each use refused 409 feature_withheld,
// and the plan page a refusal links to.
const FeatureWithheld = "operate.withheld"

// WithheldFeature is a feature the engine can withhold, by the name its
// limits record and its refusals give it.
type WithheldFeature string

// MaxPlanPageBytes bounds the plan page in bytes as the engine stores it:
// JSON, where each `&` takes six. A longer page is refused 400 invalid.
const MaxPlanPageBytes = 1024

// The features the engine names, in the order its limits record holds them.
const (
	WithheldApprovals   WithheldFeature = "approvals"
	WithheldTeamBudgets WithheldFeature = "team_budgets"
	WithheldAuditLog    WithheldFeature = "audit_log"
	WithheldAuditExport WithheldFeature = "audit_export"
)

// Hold is the company's hold on the limits record. A write names only
// Reason; Since is the engine's, when the company was first held, kept by
// every write that keeps the hold whatever its reason becomes.
type Hold struct {
	// Reason is one of the notice kinds (NoticeKind): maintenance, limit,
	// billing or general.
	Reason NoticeKind
	Since  time.Time
}

// NoticeKind is what a notice is about.
type NoticeKind string

// NoticeSeverity is how strongly the dashboard draws a notice.
type NoticeSeverity string

// The kinds and the severity the operator writes. The engine takes the
// kinds maintenance, limit, billing and general, and the severities info,
// warning and critical; another writer's are kept as they are (Notice).
const (
	NoticeMaintenance NoticeKind     = "maintenance"
	NoticeLimit       NoticeKind     = "limit"
	NoticeBilling     NoticeKind     = "billing"
	NoticeGeneral     NoticeKind     = "general"
	SeverityWarning   NoticeSeverity = "warning"
)

// The bounds of a notice, in bytes as the engine stores it: JSON, where `<`,
// `>`, `&` and a control byte each take six.
const (
	MaxNoticeTitleBytes = 200
	MaxNoticeBodyBytes  = 1000
)

// Notice is one notice of the limits record, which every member of the
// company sees on the dashboard until EndsAt or a write removes it. ID is its
// writer's key: 1 to 64 of a-z, 0-9, `_` and `-`, once per record.
type Notice struct {
	ID       string
	Kind     NoticeKind
	Severity NoticeSeverity
	Title    string
	Body     string
	EndsAt   *time.Time

	// raw is the notice as the engine answered it, written back verbatim, so
	// a write keeps another writer's notice whole, members this client does
	// not know included.
	raw json.RawMessage
}

// noticeJSON is a notice's members on the wire.
type noticeJSON struct {
	ID       string         `json:"id"`
	Kind     NoticeKind     `json:"kind"`
	Severity NoticeSeverity `json:"severity"`
	Title    string         `json:"title"`
	Body     string         `json:"body,omitempty"`
	EndsAt   *time.Time     `json:"ends_at,omitempty"`
}

// MarshalJSON writes a notice the engine answered as it answered it, and one
// built here from its fields.
func (n *Notice) MarshalJSON() ([]byte, error) {
	if n.raw != nil {
		return n.raw, nil
	}
	return json.Marshal(noticeJSON{ID: n.ID, Kind: n.Kind, Severity: n.Severity, Title: n.Title, Body: n.Body,
		EndsAt: n.EndsAt})
}

// UnmarshalJSON reads a notice's fields and keeps it whole for MarshalJSON.
func (n *Notice) UnmarshalJSON(data []byte) error {
	var fields noticeJSON
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*n = Notice{ID: fields.ID, Kind: fields.Kind, Severity: fields.Severity, Title: fields.Title, Body: fields.Body,
		EndsAt: fields.EndsAt, raw: slices.Clone(data)}
	return nil
}

// Same reports whether n and other say the same thing: their fields, however
// either was spelled on the wire.
func (n *Notice) Same(other *Notice) bool {
	sameEnd := n.EndsAt == nil && other.EndsAt == nil ||
		n.EndsAt != nil && other.EndsAt != nil && n.EndsAt.Equal(*other.EndsAt)
	return n.ID == other.ID && n.Kind == other.Kind && n.Severity == other.Severity && n.Title == other.Title &&
		n.Body == other.Body && sameEnd
}

// Fleet is the engine's view of its fleet: the live nodes, the seat leases and
// the agent seats no live node may run, read from the coordination store's
// lease table, so every node of the fleet answers the same.
type Fleet struct {
	// ThisNode is the id of the node that answered.
	ThisNode string

	// Nodes are the live nodes, by id.
	Nodes []FleetNode

	// Alarms are the alarms firing that are no node's: each is about what it
	// names, such as a model, a tool server or a node that is down, which every
	// data node judges, and is here once, the longest-standing first. Nil where
	// no node has judged them yet, which is not the same as no alarm.
	Alarms []FleetAlarm

	// MoreAlarms is how many more of them fire than the engine names.
	MoreAlarms int

	// Seats are the agent seats some live node holds the lease of, by
	// handle. A seat that is not here is held by no node: its messages wait
	// for one.
	Seats []SeatLease

	// Unplaceable are the agent seats no live node takes, and why. An agent
	// seat that is neither held nor unplaceable is one a node may take and
	// has not yet: the engine claims a few seats every five seconds.
	Unplaceable []UnplaceableSeat

	// UnmannedRoles are the node roles the company needs that no live node
	// runs: data, ingress, seats and workers always, and gitlet only for a
	// company that hosts its repositories on Gitlet (code.backend: gitlet).
	// No pod the operator runs holds the gitlet role.
	UnmannedRoles []string

	// TargetEpoch is the activation epoch the fleet converges on, zero when
	// nothing has been activated or the engine could not read it.
	TargetEpoch int64

	// Activation is the fleet's activation pointer as the engine read it:
	// the revision it names and that revision's activation epoch, read in
	// one read with TargetEpoch. Nil when nothing has been activated or the
	// engine could not read the pointer, which it does not tell apart.
	//
	// It is the one answer to which epoch a revision the operator did not
	// activate itself, such as a reload of its document, activated as:
	// GET /config names the revision and not its epoch, and /health the
	// epoch a node has applied, which may be another revision's.
	// And it is the one answer to whether a write the engine could not
	// confirm activated (ErrUnavailable naming a StoredRevisionID): the
	// pointer names that revision or it does not.
	Activation *Activation
}

// Activation is one activation of the fleet's company document.
type Activation struct {
	// RevisionID is the revision the activation made active.
	RevisionID string

	// Epoch is the activation's epoch: every engine has applied the
	// revision once its applied epoch reaches it.
	Epoch int64
}

// Holder returns the lease of the seat with handle and the id the engine
// derives for it, and whether a node holds it.
//
// Crewlet names a seat's lease by the seat's id and resolves it to the handle
// through the company the answering node runs; a node that runs no company,
// or one that does not have the seat yet (it has not applied the revision that
// added it), names the lease by the id instead (Crewlet's
// internal/api/queries, seatHandleOf). Matching the handle alone would read
// a held seat as held by nobody for as long as that lasts.
func (f *Fleet) Holder(handle, id string) (SeatLease, bool) {
	for i := range f.Seats {
		if named := f.Seats[i].Handle; named == handle || named == id {
			return f.Seats[i], true
		}
	}
	return SeatLease{}, false
}

// Unplaced returns the seat of handle where no live node takes it, and whether
// that is so.
func (f *Fleet) Unplaced(handle string) (UnplaceableSeat, bool) {
	for i := range f.Unplaceable {
		if f.Unplaceable[i].Handle == handle {
			return f.Unplaceable[i], true
		}
	}
	return UnplaceableSeat{}, false
}

// Node returns the live node with id, and whether there is one.
func (f *Fleet) Node(id string) (FleetNode, bool) {
	for i := range f.Nodes {
		if f.Nodes[i].ID == id {
			return f.Nodes[i], true
		}
	}
	return FleetNode{}, false
}

// UnplaceableSeat is an agent seat no live node takes. With none of Missing,
// WaitsFor and Closed, no live node that runs seats has the labels its placement
// asks for.
type UnplaceableSeat struct {
	Handle string `json:"handle"`

	// Missing is what keeps it from each live node its placement matches.
	Missing []NodeLacks `json:"missing"`

	// WaitsFor is the node that ran the seat last, which is down or cannot run
	// it now, where no other is signed in for the seat's model.
	WaitsFor string `json:"waits_for"`

	// Closed are the live nodes that could run it, where none of them takes a
	// seat now, as one that is behind on the company's state does not.
	Closed []string `json:"closed"`
}

// NodeLacks is what a seat's runs need that one node is without.
type NodeLacks struct {
	Node  string         `json:"node"`
	Lacks []MachineThing `json:"lacks"`
}

// MachineThing is something a seat's runs need of the machine they run on.
type MachineThing struct {
	Kind MachineThingKind `json:"kind"`
	Name string           `json:"name"`
}

// MachineThingKind is what kind of thing it is. One this client does not name is
// a newer engine's, and is kept as the engine wrote it.
type MachineThingKind string

// The kinds of it.
const (
	// MachineCell is a place a run starts in, by the engine's name for it:
	// direct, container or kubernetes.
	MachineCell MachineThingKind = "cell"

	// MachineProgram is a program the engine finds on its PATH, such as a
	// harness's, and MachineBoxProgram one a Direct run finds on its own.
	MachineProgram    MachineThingKind = "program"
	MachineBoxProgram MachineThingKind = "box-program"
)

// LastApply is what the answering node recorded about its last attempt to
// apply an activation epoch: the epoch, its revision and how the attempt
// ended, with the engine's own account of a failure. /health's posture says
// whether the node has concluded that an apply failed; this record is the
// only place that says which epoch failed and why. A node writes it once
// the attempt has ended, just after it moves its own posture, and a node
// that has recorded no attempt, or that the fleet does not list yet, is the
// zero ApplyRecord.
func (f *Fleet) LastApply() ApplyRecord {
	n, _ := f.Node(f.ThisNode)
	return n.Apply
}

// FleetNode is one live node of a fleet, as its presence lease describes it.
type FleetNode struct {
	// ID is the node's id: Tier A's node.id, which the operator sets to
	// the pod's name.
	ID string

	// Roles are the node's roles, of the engine's data, ingress, seats,
	// workers, mail and gitlet: a data pod the operator runs holds the first
	// four, and mail where its class offers email, and a seat pod seats alone.
	Roles []string

	// Broker is how the node's broker takes part in the fleet's.
	Broker BrokerKind

	// Labels are the node's Tier A node.labels, which a seat's
	// role.placement matches.
	Labels map[string]string

	// Seats is how many seats the node holds.
	Seats int

	// StateLogs is how many state logs the node runs, one replication loop
	// each (Crewlet's appliers_total): every domain of the engine's register
	// on a data node, and zero on a node without data, which runs none. The
	// node reports it from its heartbeat, so a node that has not beaten
	// since its logs started reports zero too.
	StateLogs int

	// Apply is the node's record of its last attempt to apply an epoch.
	Apply ApplyRecord

	// Alarms are the alarms firing on the node, the longest-standing first,
	// as its own table last found them; one about a model, a tool server or
	// another node is the engine's (Fleet.Alarms). Nil where the node has not
	// evaluated a table yet, which is not the same as no alarm.
	Alarms []FleetAlarm
}

// BrokerKind is how a node's broker takes part in the fleet's.
type BrokerKind string

// The broker kinds the engine reports. A newer engine may report one this
// client does not know, which the engine itself calls "unknown".
const (
	// BrokerMember is an embedded broker that holds the streams and votes
	// in the JetStream cluster: a data pod.
	BrokerMember BrokerKind = "member"

	// BrokerLeaf is an embedded broker that joins the members as a leaf
	// and holds nothing: a seat pod.
	BrokerLeaf BrokerKind = "leaf"

	// BrokerClient is a node on an external NATS cluster.
	BrokerClient BrokerKind = "client"
)

// SeatLease is which node holds a seat's lease, and so runs the seat.
type SeatLease struct {
	// Handle is the seat's handle, or the seat's id when the answering node
	// does not have the seat in the company it runs (see Fleet.Holder).
	Handle string

	// Node is the id of the node that holds the lease.
	Node string

	// Epoch is the lease's fencing epoch, which moves when the seat
	// changes hands.
	Epoch int64

	// AcquiredAt is when the node took the seat, on the coordination
	// store's clock: it moves with Epoch, never with a renewal. Zero when
	// the engine did not say.
	AcquiredAt time.Time
}
