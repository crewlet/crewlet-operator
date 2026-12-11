package controller

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// THE FEATURES WITHHELD FROM THE COMPANY (spec.withheld) and the plan page a
// refusal of one links to (spec.planPage). They live on the engine's limits
// record beside the hold (operate.withheld), so the operator writes them in
// the hold's write (keepLimits), both at once: the engine takes them as one.

// engineWithheld is each feature as the engine names it.
var engineWithheld = map[crewletaiv1alpha1.WithheldFeature]engine.WithheldFeature{
	crewletaiv1alpha1.WithheldApprovals:   engine.WithheldApprovals,
	crewletaiv1alpha1.WithheldTeamBudgets: engine.WithheldTeamBudgets,
	crewletaiv1alpha1.WithheldAuditLog:    engine.WithheldAuditLog,
	crewletaiv1alpha1.WithheldAuditExport: engine.WithheldAuditExport,
}

// engineFeatures is features as the engine names them, nil for none.
func engineFeatures(features []crewletaiv1alpha1.WithheldFeature) []engine.WithheldFeature {
	if len(features) == 0 {
		return nil
	}
	out := make([]engine.WithheldFeature, 0, len(features))
	for _, f := range features {
		out = append(out, engineWithheld[f])
	}
	return out
}

// withheldWord matches a feature name the engine may answer that this API
// can spell, one PascalCase word for each of its snake_case parts, and back.
var withheldWord = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$`)

// The bounds of status.withheld, past which an answer is outside the operate
// contract, as is a plan page past engine.MaxPlanPageBytes.
const (
	maxWithheldStatus    = 16
	maxWithheldWordBytes = 63
)

// withheldStatusOf is what l withholds in this API's spelling, nil for none:
// status.withheld. Its plan page is status.planPage as it is.
func withheldStatusOf(l *engine.Limits) ([]string, error) {
	if len(l.Withheld) > maxWithheldStatus || len(l.PlanPage) > engine.MaxPlanPageBytes {
		return nil, fmt.Errorf("the engine answered %d withheld features and a plan page of %d bytes, outside the "+
			"operate contract", len(l.Withheld), len(l.PlanPage))
	}
	var out []string
	for _, f := range l.Withheld {
		word := string(f)
		if len(word) > maxWithheldWordBytes || !withheldWord.MatchString(word) {
			return nil, fmt.Errorf("the engine answered the withheld feature %q, outside the operate contract", word)
		}
		var spelled strings.Builder
		for part := range strings.SplitSeq(word, "_") {
			spelled.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
		if slices.Contains(out, spelled.String()) {
			return nil, fmt.Errorf("the engine answered the withheld feature %q twice", word)
		}
		out = append(out, spelled.String())
	}
	return out, nil
}

// sameWithheld reports whether l withholds features, in any order, and links
// to page.
func sameWithheld(l *engine.Limits, features []engine.WithheldFeature, page string) bool {
	return l.PlanPage == page &&
		slices.Equal(slices.Sorted(slices.Values(l.Withheld)), slices.Sorted(slices.Values(features)))
}

// withheldAsked is what of spec.withheld and spec.planPage the Company sets,
// as a message's subject, empty where it sets neither.
func (run *configRun) withheldAsked() string {
	spec := run.company.Spec
	switch {
	case len(spec.Withheld) > 0 && spec.PlanPage != "":
		return "spec.withheld and spec.planPage are"
	case len(spec.Withheld) > 0:
		return "spec.withheld is"
	case spec.PlanPage != "":
		return "spec.planPage is"
	}
	return ""
}

// withheldPending is WithheldApplied while the features could not be written
// or read yet, for why: Unknown while spec.withheld or spec.planPage is set,
// as it was while neither is.
func (run *configRun) withheldPending(why string) {
	run.withheldRemoved = false
	if run.withheldAsked() != "" {
		run.withheldApplied = &metav1.Condition{Type: crewletaiv1alpha1.ConditionWithheldApplied,
			Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonWithheldPending, Message: why}
	}
}

// withheldUnserved is WithheldApplied where the engine cannot be told what is
// withheld, for why: False while spec.withheld or spec.planPage is set, never
// dropped, and no condition while neither is. The engine reports nothing
// withheld to the operator, so status.withheld and status.planPage are
// cleared.
func (run *configRun) withheldUnserved(why string) {
	run.withheldRecorded, run.withheldStatus, run.planPageStatus = true, nil, ""
	asked := run.withheldAsked()
	if asked == "" {
		run.withheldApplied, run.withheldRemoved = nil, true
		return
	}
	run.withheldRemoved = false
	run.withheldApplied = &metav1.Condition{Type: crewletaiv1alpha1.ConditionWithheldApplied,
		Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonWithheldUnserved,
		Message: asked + " set and cannot be carried: " + ended(why) + " The engine is not told to withhold anything."}
}

// withheldAs is status.withheld, status.planPage and WithheldApplied once the
// engine's record withholds features and links to page, as the Company asks.
func (run *configRun) withheldAs(features []string, page string) {
	run.withheldRecorded, run.withheldStatus, run.planPageStatus = true, features, page
	run.withheldRemoved = false
	condition := &metav1.Condition{Type: crewletaiv1alpha1.ConditionWithheldApplied, Status: metav1.ConditionTrue,
		Reason: crewletaiv1alpha1.ReasonNoneWithheld}
	switch {
	case len(features) > 0 && page != "":
		condition.Reason = crewletaiv1alpha1.ReasonWithheld
		condition.Message = fmt.Sprintf("The engine withholds %s from the company: each use is refused, linking to "+
			"spec.planPage with the feature asked for.", strings.Join(features, ", "))
	case len(features) > 0:
		condition.Reason = crewletaiv1alpha1.ReasonWithheld
		condition.Message = fmt.Sprintf("The engine withholds %s from the company: each use is refused, with no "+
			"plan page to link to (spec.planPage is not set).", strings.Join(features, ", "))
	case page != "":
		condition.Message = "spec.withheld is not set and the engine withholds nothing; a refusal would link to " +
			"spec.planPage."
	default:
		condition.Message = "spec.withheld and spec.planPage are not set, and the engine withholds nothing."
	}
	run.withheldApplied = condition
}
