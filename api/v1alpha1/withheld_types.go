package v1alpha1

// WithheldFeature is a feature of the engine a host can withhold from a
// company: one of Crewlet's withheld features (operate.withheld), which the
// engine refuses wherever it is used, linking the refusal to the plan page.
// Withholding one never deletes what the company holds of it.
// +kubebuilder:validation:Enum=Approvals;TeamBudgets;AuditLog;AuditExport
type WithheldFeature string

// The features a host can withhold, each one of Crewlet's.
const (
	// WithheldApprovals is delegated decisions, agent seats deciding
	// requests in a person's place: Crewlet's approvals. Withheld, every
	// request goes to people and the rules already set are kept.
	WithheldApprovals WithheldFeature = "Approvals"
	// WithheldTeamBudgets is the seat and per-person token ceilings beneath
	// the company's own: Crewlet's team_budgets. Withheld, a ceiling already
	// set still holds, and none is added or changed.
	WithheldTeamBudgets WithheldFeature = "TeamBudgets"
	// WithheldAuditLog is the identity trail and the company trail of every
	// artifact: Crewlet's audit_log. Withheld, every entry is still written,
	// and neither trail is read.
	WithheldAuditLog WithheldFeature = "AuditLog"
	// WithheldAuditExport is the dashboard's download of the audit rows:
	// Crewlet's audit_export.
	WithheldAuditExport WithheldFeature = "AuditExport"
)

// ConditionWithheldApplied reports whether the engine withholds the features
// spec.withheld lists, and links its refusals to spec.planPage, no more and
// no fewer. A Company reports it while spec.withheld or spec.planPage is set,
// and while its class sets spec.operate and the engine announces the
// operate.withheld feature. It does not count towards Ready: a company with a
// feature withheld runs.
const ConditionWithheldApplied = "WithheldApplied"

// The reasons of WithheldApplied.
const (
	// ReasonWithheld is WithheldApplied=True: the engine withholds the
	// features spec.withheld lists (status.withheld), and links a refusal to
	// spec.planPage where it is set.
	ReasonWithheld = "Withheld"
	// ReasonNoneWithheld is WithheldApplied=True: spec.withheld is not set
	// and the engine withholds nothing; its plan page is spec.planPage's.
	ReasonNoneWithheld = "NoneWithheld"
	// ReasonWithheldUnserved is WithheldApplied=False: spec.withheld or
	// spec.planPage is set and cannot be carried, since the class grants the
	// operator no operate routes or the engine does not announce
	// operate.withheld. Nothing is withheld through the operator.
	ReasonWithheldUnserved = "WithheldUnserved"
	// ReasonWithheldPending is WithheldApplied=Unknown: the features could
	// not be written or read yet (the engine does not run, its operate routes
	// did not answer, or other writers changed the record before every
	// write). The message says why; the operator tries again within a minute.
	ReasonWithheldPending = "WithheldPending"
)
