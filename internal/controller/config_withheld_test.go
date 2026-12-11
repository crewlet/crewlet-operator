package controller

import (
	"context"
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// withheldRun is a reconcile of a running Company at generation, asking for
// features withheld and page, whose engine served its operate routes this
// reconcile with its features.
func withheldRun(e *recordEngine, r *CompanyConfigReconciler, generation int64, page string,
	features ...crewletaiv1alpha1.WithheldFeature) *configRun {
	run := limitsRun(e, r, generation)
	run.company.Spec.Withheld, run.company.Spec.PlanPage = features, page
	return run
}

// lookAtWithheld looks at run's Company's limits record once and returns
// WithheldApplied, status.withheld and status.planPage as its patch would
// write them.
func lookAtWithheld(t *testing.T, run *configRun) (*metav1.Condition, []string, string) {
	t.Helper()
	run.keepLimits(context.Background())
	if !run.withheldRecorded {
		t.Fatalf("the look recorded no status.withheld (%+v)", run.withheldApplied)
	}
	return run.withheldApplied, run.withheldStatus, run.planPageStatus
}

// TestTheWithheldFeaturesFollowTheSpec: features and page are written in one
// write, others' notices and the limits kept; a record as asked, in any
// order, is not written; changed they are replaced, removed cleared.
func TestTheWithheldFeaturesFollowTheSpec(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	e.record[recordNotices] = []byte(`[{"id":"maint","kind":"maintenance","severity":"info","title":"Window"}]`)
	r := &CompanyConfigReconciler{}
	const page = "https://console.example.com/companies/c1/plan"

	c, withheld, shown := lookAtWithheld(t, withheldRun(e, r, 1, page, crewletaiv1alpha1.WithheldAuditExport,
		crewletaiv1alpha1.WithheldApprovals))
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonWithheld ||
		!strings.Contains(c.Message, "Approvals, AuditExport") || !strings.Contains(c.Message, "spec.planPage") {
		t.Fatalf("set: %+v, want WithheldApplied True Withheld naming both and the plan page", c)
	}
	if !slices.Equal(withheld, []string{string(crewletaiv1alpha1.WithheldApprovals),
		string(crewletaiv1alpha1.WithheldAuditExport)}) || shown != page {
		t.Errorf("set: status.withheld %v, status.planPage %q; want the engine's order and the page", withheld, shown)
	}
	if len(e.puts) != 1 || string(e.puts[0][recordWithheld]) != `["audit_export","approvals"]` ||
		string(e.puts[0][recordPlanPage]) != `"`+page+`"` || string(e.puts[0][recordPeople]) != "7" {
		t.Fatalf("set: wrote %v, want one write of both features and the page, the people limit kept", e.puts)
	}
	if _, hold := e.puts[0][recordHold]; hold {
		t.Errorf("set: wrote the hold %s, want it left out where none is asked or held", e.puts[0][recordHold])
	}

	writes := len(e.puts)
	c, _, _ = lookAtWithheld(t, withheldRun(e, r, 2, page, crewletaiv1alpha1.WithheldApprovals,
		crewletaiv1alpha1.WithheldAuditExport))
	if c.Reason != crewletaiv1alpha1.ReasonWithheld || len(e.puts) != writes {
		t.Errorf("the same features in another order: %+v after %d writes, want Withheld and no write", c,
			len(e.puts)-writes)
	}

	c, withheld, shown = lookAtWithheld(t, withheldRun(e, r, 3, "", crewletaiv1alpha1.WithheldTeamBudgets))
	if c.Reason != crewletaiv1alpha1.ReasonWithheld || !strings.Contains(c.Message, "no plan page") ||
		!slices.Equal(withheld, []string{"TeamBudgets"}) || shown != "" {
		t.Errorf("changed: %+v, status %v and %q; want TeamBudgets alone and no page", c, withheld, shown)
	}
	if last := e.puts[len(e.puts)-1]; string(last[recordWithheld]) != `["team_budgets"]` ||
		string(last[recordPlanPage]) != jsonNull {
		t.Errorf("changed: wrote %v, want team_budgets and the page cleared", last)
	}

	c, withheld, shown = lookAtWithheld(t, withheldRun(e, r, 4, ""))
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonNoneWithheld ||
		withheld != nil || shown != "" {
		t.Errorf("cleared: %+v, status %v and %q; want NoneWithheld and no status", c, withheld, shown)
	}
	if last := e.puts[len(e.puts)-1]; string(last[recordWithheld]) != "[]" || string(last[recordPlanPage]) != jsonNull {
		t.Errorf("cleared: wrote %v, want [] and null", last)
	}
	if notices := e.notices(); len(notices) != 1 || notices[0].ID != otherNotice {
		t.Errorf("the notices are %+v, want the other writer's kept", notices)
	}
}

// TestAPlanPageAloneIsWrittenAndBroughtBack: a plan page with nothing withheld
// is written, and features another writer withheld on the record are given
// back at the next look, since the Company is the record.
func TestAPlanPageAloneIsWrittenAndBroughtBack(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	e.withheld = []string{"audit_log"}
	const page = "https://console.example.com/plan?company=c1&tab=plans"
	c, withheld, shown := lookAtWithheld(t, withheldRun(e, &CompanyConfigReconciler{}, 1, page))
	if c.Reason != crewletaiv1alpha1.ReasonNoneWithheld || !strings.Contains(c.Message, "would link") ||
		withheld != nil || shown != page {
		t.Errorf("%+v, status %v and %q; want NoneWithheld with the page", c, withheld, shown)
	}
	if len(e.withheld) != 0 || e.planPage == nil || *e.planPage != page {
		t.Errorf("the record withholds %v with the page %v, want nothing withheld and the page", e.withheld, e.planPage)
	}
}

// TestWithheldFeaturesThatCannotBeCarriedAreNeverDropped: an engine without
// operate.withheld takes the hold and never the features, False naming the
// feature; without the grant nothing is asked; asked for nothing, no condition.
func TestWithheldFeaturesThatCannotBeCarriedAreNeverDropped(t *testing.T) {
	older := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold)
	run := withheldRun(older, &CompanyConfigReconciler{}, 1, "https://console.example.com/plan",
		crewletaiv1alpha1.WithheldAuditLog)
	run.company.Spec.Hold = crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldGeneral}
	c, withheld, shown := lookAtWithheld(t, run)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonWithheldUnserved ||
		!strings.Contains(c.Message, engine.FeatureWithheld) ||
		!strings.HasPrefix(c.Message, "spec.withheld and spec.planPage are set") || withheld != nil || shown != "" {
		t.Errorf("an engine without the feature: %+v, status %v and %q; want WithheldUnserved naming it", c,
			withheld, shown)
	}
	if run.holdApplied == nil || run.holdApplied.Reason != crewletaiv1alpha1.ReasonHeld || len(older.puts) != 1 {
		t.Errorf("an engine without the feature: HoldApplied %+v after %d writes, want the hold written once",
			run.holdApplied, len(older.puts))
	}
	quiet := withheldRun(older, &CompanyConfigReconciler{}, 1, "")
	if quiet.keepLimits(context.Background()); quiet.withheldApplied != nil || !quiet.withheldRemoved {
		t.Errorf("an engine without the feature, nothing asked: %+v, want no condition", quiet.withheldApplied)
	}

	ungranted := withheldRun(older, &CompanyConfigReconciler{}, 1, "", crewletaiv1alpha1.WithheldApprovals)
	ungranted.operateUngranted = true
	older.asked = 0
	ungranted.keepLimits(context.Background())
	if c = ungranted.withheldApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonWithheldUnserved ||
		!strings.HasPrefix(c.Message, "spec.withheld is set") || !strings.Contains(c.Message, "spec.operate") ||
		ungranted.withheldRecorded || older.asked != 0 {
		t.Errorf("a class without the grant: %+v after %d requests, want WithheldUnserved, status kept and none",
			c, older.asked)
	}
}

// TestWithheldStatusSpellsTheEngine: each API feature is the engine's and back,
// a later one is spelled in PascalCase, and a name this API cannot spell is
// outside the contract.
func TestWithheldStatusSpellsTheEngine(t *testing.T) {
	for api, word := range engineWithheld {
		spelled, err := withheldStatusOf(&engine.Limits{Withheld: []engine.WithheldFeature{word}})
		if err != nil || !slices.Equal(spelled, []string{string(api)}) {
			t.Errorf("%s is the engine's %s, which reads back as %v, %v", api, word, spelled, err)
		}
	}
	if len(engineWithheld) != 4 {
		t.Errorf("the API names %d features, want the engine's four", len(engineWithheld))
	}
	later, err := withheldStatusOf(&engine.Limits{Withheld: []engine.WithheldFeature{"later_feature"}})
	if err != nil || !slices.Equal(later, []string{"LaterFeature"}) {
		t.Errorf("a later feature reads %v, %v; want LaterFeature", later, err)
	}
	for _, answered := range [][]engine.WithheldFeature{{"Audit_Log"}, {"audit__log"}, {"audit_1"}, {""},
		{"approvals", "approvals"}} {
		if spelled, err := withheldStatusOf(&engine.Limits{Withheld: answered}); err == nil {
			t.Errorf("the engine's %q reads %v, want it outside the contract", answered, spelled)
		}
	}
}

// TestWithheldFeaturesTheOperatorCanNoLongerClearAreReported: features the
// engine reported stay in status once the class drops the operate grant,
// False while spec or status names them; with the engine down, Unknown.
func TestWithheldFeaturesTheOperatorCanNoLongerClearAreReported(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold, engine.FeatureWithheld)
	const page = planPageExample
	_, withheld, shown := lookAtWithheld(t, withheldRun(e, &CompanyConfigReconciler{}, 1, page,
		crewletaiv1alpha1.WithheldAuditLog))

	look := func(ungranted, running bool, features ...crewletaiv1alpha1.WithheldFeature) *configRun {
		t.Helper()
		run := withheldRun(e, &CompanyConfigReconciler{}, 2, "", features...)
		run.company.Status.Withheld, run.company.Status.PlanPage = withheld, shown
		run.operateUngranted = ungranted
		if !running {
			run.class = nil
		}
		run.keepLimits(context.Background())
		if run.withheldRecorded {
			t.Errorf("status was recorded as %v and %q, want the last report kept", run.withheldStatus,
				run.planPageStatus)
		}
		return run
	}
	if c := look(true, true, crewletaiv1alpha1.WithheldAuditLog).withheldApplied; c == nil ||
		c.Reason != crewletaiv1alpha1.ReasonWithheldUnserved || strings.Contains(c.Message, "withholds nothing") {
		t.Errorf("withheld, then ungranted: %+v, want WithheldUnserved without saying nothing is withheld", c)
	}
	if c := look(true, true).withheldApplied; c == nil || c.Status != metav1.ConditionFalse ||
		!strings.Contains(c.Message, "can no longer write or clear") {
		t.Errorf("then spec.withheld removed: %+v, want WithheldUnserved naming what cannot be cleared", c)
	}
	if c := look(false, false).withheldApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		!strings.Contains(c.Message, "has not cleared yet") {
		t.Errorf("a clear while the engine does not run: %+v, want WithheldPending", c)
	}
	if !slices.Equal(e.withheld, []string{"audit_log"}) || len(e.puts) != 1 {
		t.Errorf("the engine withholds %v after %d writes, want audit_log untouched", e.withheld, len(e.puts))
	}
}

// TestAWithheldAnswerOtherThanWrittenIsOutsideTheContract: an engine that
// answers a write of features and a plan page with neither is Pending and
// recorded as nothing, never Withheld.
//
// Mutation: drop the withheld half of the answer's check, and the look
// reports NoneWithheld for features the Company asks to withhold.
func TestAWithheldAnswerOtherThanWrittenIsOutsideTheContract(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureWithheld)
	e.answersNothingWithheld = true
	run := limitsRun(e, &CompanyConfigReconciler{}, 1)
	run.company.Spec.Withheld = []crewletaiv1alpha1.WithheldFeature{crewletaiv1alpha1.WithheldAuditLog}
	run.company.Spec.PlanPage = planPageExample
	run.keepLimits(context.Background())
	if c := run.withheldApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonWithheldPending || !strings.Contains(c.Message, "outside the operate contract") ||
		run.withheldRecorded {
		t.Errorf("%+v, status recorded %t; want WithheldPending outside the contract and status kept", c,
			run.withheldRecorded)
	}
	if next := run.limitsLookResync(ctrl.Result{}).RequeueAfter; next <= 0 || next > limitsRetry {
		t.Errorf("brought back after %s, want within %s", next, limitsRetry)
	}
}
