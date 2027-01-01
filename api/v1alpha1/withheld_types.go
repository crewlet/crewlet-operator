package v1alpha1

// WithheldFeature is a feature the engine refuses wherever it is used while a
// host withholds it (operate.withheld), linking the refusal to the plan page.
// +kubebuilder:validation:Enum=Approvals;TeamBudgets;AuditLog;AuditExport
type WithheldFeature string

// The features a host can withhold, each one of Crewlet's.
const (
	// WithheldApprovals is delegated decisions: Crewlet's approvals.
	// Withheld, every request goes to people; the rules are kept.
	WithheldApprovals WithheldFeature = "Approvals"
	// WithheldTeamBudgets is the seat and per-person token ceilings:
	// Crewlet's team_budgets. Withheld, set ones hold and none changes.
	WithheldTeamBudgets WithheldFeature = "TeamBudgets"
	// WithheldAuditLog is the identity and artifact trails: Crewlet's
	// audit_log. Withheld, entries are still written and not read.
	WithheldAuditLog WithheldFeature = "AuditLog"
	// WithheldAuditExport is the dashboard's audit download: Crewlet's
	// audit_export.
	WithheldAuditExport WithheldFeature = "AuditExport"
)

// ConditionWithheldApplied reports whether the engine withholds what
// spec.withheld and spec.planPage ask, while spec or status names either, or
// the engine serves operate.withheld. It does not count towards Ready.
const ConditionWithheldApplied = "WithheldApplied"

// The reasons of WithheldApplied.
const (
	// ReasonWithheld is WithheldApplied=True: the engine withholds the
	// features spec.withheld lists, linking refusals to spec.planPage.
	ReasonWithheld = "Withheld"
	// ReasonNoneWithheld is WithheldApplied=True: spec.withheld is not set
	// and the engine withholds nothing; its plan page is spec.planPage's.
	ReasonNoneWithheld = "NoneWithheld"
	// ReasonWithheldUnserved is WithheldApplied=False: the operator cannot
	// write what the Company asks or clear what status reports (no operate
	// grant, or an engine without operate.withheld). The message says which.
	ReasonWithheldUnserved = "WithheldUnserved"
	// ReasonWithheldPending is WithheldApplied=Unknown: the record could not
	// be written or read yet; status keeps the last report and the operator
	// tries again within a minute, or five minutes after a look at a slow
	// engine.
	ReasonWithheldPending = "WithheldPending"
)
