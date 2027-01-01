package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CompanyHold stops new work across a company while the work already running
// finishes: Crewlet's hold on the engine's limits record (operate.hold),
// which the operator writes through the operate grant (the class's
// spec.operate), with a notice that tells every member why in the same write.
// While it is set no node starts a new turn: a seat's mail waits on its inbox,
// a scheduled run that comes due is skipped, and the Dashboard Assistant
// answers no new question. Removing it lifts the hold, and the work that
// waited starts.
// +kubebuilder:validation:MinProperties=1
type CompanyHold struct {
	// reason is why the company is held, which the engine names in its
	// refusals and the notice's kind carries: the hold's reason
	// (maintenance, limit, billing or general). Changing it keeps when the
	// company was first held.
	// +required
	Reason CompanyHoldReason `json:"reason,omitempty"`

	// message is what the company's members read on the dashboard while
	// the company is held: the body of the operator's notice beside the
	// hold. Unset, the notice says that running work finishes and nothing
	// new starts until the hold is lifted. At most 160 characters, which
	// the engine stores within a notice's 1000 bytes however they are
	// escaped.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=160
	// +kubebuilder:validation:XValidation:rule="self.trim() != ''",message="message must say something: leave it out for the notice's own words"
	Message string `json:"message,omitempty"`
}

// CompanyHoldReason is why a company is held.
// +kubebuilder:validation:Enum=Maintenance;Limit;Billing;General
type CompanyHoldReason string

// The reasons a company is held, each one of Crewlet's notice kinds.
const (
	// HoldMaintenance is maintenance of whatever runs the engine.
	HoldMaintenance CompanyHoldReason = "Maintenance"
	// HoldLimit is a limit the company reached, such as a spending limit.
	HoldLimit CompanyHoldReason = "Limit"
	// HoldBilling is a billing problem, such as a declined payment.
	HoldBilling CompanyHoldReason = "Billing"
	// HoldGeneral is any other reason.
	HoldGeneral CompanyHoldReason = "General"
)

// CompanyHoldStatus is the hold the engine reports on its limits record.
// +kubebuilder:validation:MinProperties=1
type CompanyHoldStatus struct {
	// reason is the engine's hold reason in this API's spelling: Maintenance,
	// Limit, Billing or General, or the engine's own word, capitalized, for
	// a reason a later engine adds.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[A-Z][a-z0-9_]*$`
	Reason string `json:"reason,omitempty"`

	// since is when the company was first held: the hold's since, which
	// the engine keeps while a hold stays, whatever its reason becomes.
	// +required
	Since *metav1.Time `json:"since,omitempty"`
}

// ConditionHoldApplied reports whether the engine holds the company as
// spec.hold asks: held with its reason where it is set, not held where it is
// not. A Company reports it while spec.hold or status.hold names a hold, or
// the engine serves operate.hold. It does not count towards Ready: a held
// company runs, and only starts no new work.
const ConditionHoldApplied = "HoldApplied"

// The reasons of HoldApplied.
const (
	// ReasonHeld is HoldApplied=True: the engine holds the company with
	// spec.hold's reason (status.hold).
	ReasonHeld = "Held"
	// ReasonNotHeld is HoldApplied=True: spec.hold is not set and the engine
	// holds nothing.
	ReasonNotHeld = "NotHeld"
	// ReasonHoldUnserved is HoldApplied=False: the operator cannot write
	// spec.hold or lift the hold status.hold reports (no operate grant, or an
	// engine without operate.hold). The message says which.
	ReasonHoldUnserved = "HoldUnserved"
	// ReasonHoldPending is HoldApplied=Unknown: the hold could not be
	// written or lifted yet (the engine does not run, its operate routes did
	// not answer or answered outside the contract, or other writers changed
	// the record before every write); status.hold keeps the last report. The
	// message says why; the operator tries again within a minute, or five
	// minutes after a look at a slow engine.
	ReasonHoldPending = "HoldPending"
)
