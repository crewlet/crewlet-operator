package controller

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// THE COMPANY'S HOLD (spec.hold). The engine's hold lives on its limits
// record beside the notices (operate.hold), so the operator writes both in
// one write (keepLimits): the hold, and its own notice that tells the members
// why. The engine owns when the hold began, so a write names only its reason.

// holdNoticeID is the operator's notice beside the hold.
const holdNoticeID = "crewlet-operator-hold"

// holdNoticeBody is the notice's body where spec.hold sets no message.
const holdNoticeBody = "Work already running finishes. Nothing new starts until the hold is lifted."

// holdReasonWord matches an engine's hold reason this API can spell.
var holdReasonWord = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// holdNotice is the notice the members read while the company is held as h
// asks.
func holdNotice(h crewletaiv1alpha1.CompanyHold) *engine.Notice {
	var title string
	switch h.Reason {
	case crewletaiv1alpha1.HoldMaintenance:
		title = "New work is on hold for maintenance"
	case crewletaiv1alpha1.HoldLimit:
		title = "New work is on hold: a limit was reached"
	case crewletaiv1alpha1.HoldBilling:
		title = "New work is on hold: a billing problem"
	default:
		title = "New work is on hold"
	}
	body := h.Message
	if body == "" {
		body = holdNoticeBody
	}
	return &engine.Notice{ID: holdNoticeID, Kind: holdKind(h.Reason), Severity: engine.SeverityWarning,
		Title: title, Body: body}
}

// holdKind is reason as the engine spells it, a notice kind.
func holdKind(reason crewletaiv1alpha1.CompanyHoldReason) engine.NoticeKind {
	return engine.NoticeKind(strings.ToLower(string(reason)))
}

// holdStatusOf is the engine's hold in this API's spelling, the zero value
// for none.
func holdStatusOf(h *engine.Hold) (crewletaiv1alpha1.CompanyHoldStatus, error) {
	if h == nil {
		return crewletaiv1alpha1.CompanyHoldStatus{}, nil
	}
	word := string(h.Reason)
	if !holdReasonWord.MatchString(word) || h.Since.IsZero() {
		return crewletaiv1alpha1.CompanyHoldStatus{}, fmt.Errorf("the engine answered the hold %q since %s, "+
			"outside the operate contract", word, h.Since.UTC().Format(time.RFC3339))
	}
	since := metav1.NewTime(h.Since)
	return crewletaiv1alpha1.CompanyHoldStatus{Reason: strings.ToUpper(word[:1]) + word[1:], Since: &since}, nil
}

// holdPending is HoldApplied while the hold could not be written or read yet,
// for why: Unknown while spec.hold asks for a hold, as it was while it does
// not.
func (run *configRun) holdPending(why string) {
	run.holdRemoved = false
	if run.company.Spec.Hold.Reason != "" {
		run.holdApplied = &metav1.Condition{Type: crewletaiv1alpha1.ConditionHoldApplied,
			Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonHoldPending, Message: why}
	}
}

// holdUnserved is HoldApplied where the engine cannot be held, for why: False
// while spec.hold asks for a hold, and no condition while it does not. The
// engine reports no hold to the operator, so status.hold is cleared.
func (run *configRun) holdUnserved(why string) {
	run.holdRecorded, run.holdStatus = true, crewletaiv1alpha1.CompanyHoldStatus{}
	if run.company.Spec.Hold.Reason == "" {
		run.holdApplied, run.holdRemoved = nil, true
		return
	}
	run.holdRemoved = false
	run.holdApplied = &metav1.Condition{Type: crewletaiv1alpha1.ConditionHoldApplied,
		Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonHoldUnserved,
		Message: "spec.hold is set and cannot be carried: " + ended(why) + " The company is not held."}
}

// heldAs is status.hold and HoldApplied once the engine's record holds held,
// as spec.hold asks; untold is why the members are not told, empty where they
// are.
func (run *configRun) heldAs(held crewletaiv1alpha1.CompanyHoldStatus, untold string) {
	run.holdRecorded, run.holdStatus, run.holdRemoved = true, held, false
	condition := &metav1.Condition{Type: crewletaiv1alpha1.ConditionHoldApplied, Status: metav1.ConditionTrue,
		Reason: crewletaiv1alpha1.ReasonNotHeld, Message: "spec.hold is not set and the engine holds nothing."}
	if run.company.Spec.Hold.Reason != "" {
		condition.Reason = crewletaiv1alpha1.ReasonHeld
		condition.Message = fmt.Sprintf("The engine holds the company (%s) since %s: no new work starts, and work "+
			"already running finishes.", held.Reason, held.Since.UTC().Format(time.RFC3339))
		if untold == "" {
			condition.Message += fmt.Sprintf(" The members are shown why on the dashboard (notice %s).", holdNoticeID)
		} else {
			condition.Message += " The members are not told why: " + ended(untold)
		}
	}
	run.holdApplied = condition
}

// sameHold reports whether the record's hold, either nil, has want's reason.
func sameHold(on, want *engine.Hold) bool {
	if on == nil || want == nil {
		return on == nil && want == nil
	}
	return on.Reason == want.Reason
}

// holdNoticeOn is the hold's notice to write on limits for want (nil where no
// hold is asked) and, where it cannot be shown, why: a record already holding
// the most notices of other writers takes the hold without it.
func holdNoticeOn(limits *engine.Limits, want *engine.Notice) (*engine.Notice, string) {
	if want == nil || noticeOn(limits, holdNoticeID) != nil || len(limits.Notices) < engine.MaxNotices {
		return want, ""
	}
	return nil, fmt.Sprintf("the engine's limits record holds %d notices of other writers, the most it takes",
		len(limits.Notices))
}
