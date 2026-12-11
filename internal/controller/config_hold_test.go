package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// holdRun is a reconcile of a running Company at generation, asking for hold,
// whose engine served its operate routes this reconcile with its features.
func holdRun(e *recordEngine, r *CompanyConfigReconciler, generation int64, hold crewletaiv1alpha1.CompanyHold) *configRun {
	run := limitsRun(e, r, generation)
	run.company.Spec.Hold = hold
	return run
}

// lookAtHold looks at run's Company's limits record once and returns
// HoldApplied and status.hold as its patch would write them.
func lookAtHold(t *testing.T, run *configRun) (*metav1.Condition, crewletaiv1alpha1.CompanyHoldStatus) {
	t.Helper()
	run.keepLimits(context.Background())
	if !run.holdRecorded {
		t.Fatalf("the look recorded no status.hold (%+v)", run.holdApplied)
	}
	return run.holdApplied, run.holdStatus
}

// TestTheHoldFollowsTheSpec: a hold is written with its notice in one write,
// others' notices and the limits kept; a new reason keeps since; a record as
// asked is not written; removed, the hold and its notice are lifted.
func TestTheHoldFollowsTheSpec(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.record[recordNotices] = json.RawMessage(`[{"id":"maint","kind":"maintenance","severity":"info","title":"Window"}]`)
	r := &CompanyConfigReconciler{}

	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling, Message: "A payment was declined."}
	c, status := lookAtHold(t, holdRun(e, r, 1, billing))
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonHeld ||
		!strings.Contains(c.Message, "notice "+holdNoticeID) {
		t.Fatalf("set: %+v, want HoldApplied True Held naming the notice", c)
	}
	since := e.clock
	if status.Reason != "Billing" || status.Since == nil || !status.Since.Time.Equal(since) {
		t.Errorf("set: status.hold = %+v, want Billing since %s", status, since)
	}
	if len(e.puts) != 1 || string(e.puts[0]["hold"]) != `{"reason":"billing"}` || string(e.puts[0][recordPeople]) != "7" {
		t.Fatalf("set: wrote %v, want one write of the billing hold, the people limit kept", e.puts)
	}
	notices := e.notices()
	if len(notices) != 2 || notices[0].ID != otherNotice || notices[1].ID != holdNoticeID ||
		notices[1].Kind != engine.NoticeBilling || notices[1].Body != billing.Message {
		t.Fatalf("set: the record's notices are %+v, want the other writer's and the hold's with its message", notices)
	}

	e.clock = since.Add(time.Hour)
	maintenance := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldMaintenance}
	c, status = lookAtHold(t, holdRun(e, r, 2, maintenance))
	if c.Reason != crewletaiv1alpha1.ReasonHeld || status.Reason != "Maintenance" || !status.Since.Time.Equal(since) {
		t.Errorf("a new reason: %+v, status.hold %+v; want Maintenance, still since %s", c, status, since)
	}
	if notices := e.notices(); len(notices) != 2 || notices[1].Kind != engine.NoticeMaintenance ||
		notices[1].Body != holdNoticeBody {
		t.Errorf("a new reason: the notices are %+v, want the hold's rewritten with its own words", notices)
	}

	writes := len(e.puts)
	if c, _ = lookAtHold(t, holdRun(e, r, 3, maintenance)); c.Reason != crewletaiv1alpha1.ReasonHeld || len(e.puts) != writes {
		t.Errorf("a look at a record as asked: %+v after %d writes, want Held and no write", c, len(e.puts)-writes)
	}

	expectLifted(t, e, r, 4)
}

// expectLifted looks at a Company whose spec.hold was removed at generation
// and expects the hold lifted with its notice, the other writer's kept.
func expectLifted(t *testing.T, e *recordEngine, r *CompanyConfigReconciler, generation int64) {
	t.Helper()
	c, status := lookAtHold(t, holdRun(e, r, generation, crewletaiv1alpha1.CompanyHold{}))
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewletaiv1alpha1.ReasonNotHeld ||
		status != (crewletaiv1alpha1.CompanyHoldStatus{}) {
		t.Errorf("lifted: %+v, status.hold %+v; want NotHeld and no status.hold", c, status)
	}
	if last := e.puts[len(e.puts)-1]; string(last[recordHold]) != jsonNull {
		t.Errorf("lifted: wrote the hold %s, want null", last["hold"])
	}
	if notices := e.notices(); len(notices) != 1 || notices[0].ID != otherNotice {
		t.Errorf("lifted: the notices are %+v, want the other writer's alone", notices)
	}
}

// TestAHoldThatCannotBeCarriedIsNeverDropped: an engine without operate.hold,
// or a class without the grant, leaves a hold asked for False, writing
// nothing. A record full of others' notices still takes the hold.
func TestAHoldThatCannotBeCarriedIsNeverDropped(t *testing.T) {
	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}

	old := newRecordEngine(t, engine.FeatureNotices)
	c, _ := lookAtHold(t, holdRun(old, &CompanyConfigReconciler{}, 1, billing))
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, engine.FeatureHold) || len(old.puts) != 0 {
		t.Errorf("an engine without the feature: %+v after %d writes, want HoldUnserved naming it and no write",
			c, len(old.puts))
	}
	quiet := holdRun(old, &CompanyConfigReconciler{}, 1, crewletaiv1alpha1.CompanyHold{})
	if quiet.keepLimits(context.Background()); quiet.holdApplied != nil || !quiet.holdRemoved {
		t.Errorf("an engine without the feature, no hold asked: %+v, want no condition", quiet.holdApplied)
	}

	ungranted := holdRun(old, &CompanyConfigReconciler{}, 1, billing)
	ungranted.operateUngranted = true
	old.asked = 0
	ungranted.keepLimits(context.Background())
	if c = ungranted.holdApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, "spec.operate") || ungranted.holdRecorded || old.asked != 0 {
		t.Errorf("a class without the grant: %+v after %d requests, want HoldUnserved, status kept and none",
			c, old.asked)
	}

	full := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold)
	others := make([]string, 0, engine.MaxNotices)
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		others = append(others, `{"id":"`+id+`","kind":"general","severity":"info","title":"T"}`)
	}
	full.record[recordNotices] = json.RawMessage("[" + strings.Join(others, ",") + "]")
	c, status := lookAtHold(t, holdRun(full, &CompanyConfigReconciler{}, 1, billing))
	if c.Reason != crewletaiv1alpha1.ReasonHeld || status.Reason != "Billing" ||
		!strings.Contains(c.Message, "not told why") || len(full.notices()) != engine.MaxNotices {
		t.Errorf("a full record: %+v, status.hold %+v; want Held, the members not told, the notices as they were",
			c, status)
	}
}

// TestAHoldTheOperatorCanNoLongerLiftIsReported: a held company whose class
// drops the operate grant keeps status.hold, False while spec.hold or
// status.hold names the hold; with the engine down, the lift is Unknown.
//
// Mutation: clear status.hold without the grant, or drop the condition once
// spec.hold is removed, and this fails.
func TestAHoldTheOperatorCanNoLongerLiftIsReported(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold)
	billing := crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldBilling}
	_, held := lookAtHold(t, holdRun(e, &CompanyConfigReconciler{}, 1, billing))

	look := func(hold crewletaiv1alpha1.CompanyHold, ungranted, running bool) *configRun {
		t.Helper()
		run := holdRun(e, &CompanyConfigReconciler{}, 2, hold)
		run.company.Status.Hold, run.operateUngranted = held, ungranted
		if !running {
			run.class = nil
		}
		run.keepLimits(context.Background())
		if run.holdRecorded {
			t.Errorf("status.hold was recorded as %+v, want the last report kept", run.holdStatus)
		}
		return run
	}
	if c := look(billing, true, true).holdApplied; c == nil || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		strings.Contains(c.Message, "not held") {
		t.Errorf("held, then ungranted: %+v, want HoldUnserved without saying the company is not held", c)
	}
	if c := look(crewletaiv1alpha1.CompanyHold{}, true, true).holdApplied; c == nil ||
		c.Status != metav1.ConditionFalse || c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, "can no longer write or lift") {
		t.Errorf("then spec.hold removed: %+v, want HoldUnserved naming the hold the operator cannot lift", c)
	}
	if c := look(crewletaiv1alpha1.CompanyHold{}, false, false).holdApplied; c == nil ||
		c.Status != metav1.ConditionUnknown || !strings.Contains(c.Message, "has not lifted yet") {
		t.Errorf("a lift while the engine does not run: %+v, want HoldPending", c)
	}

	failing := holdRun(e, &CompanyConfigReconciler{}, 3, crewletaiv1alpha1.CompanyHold{})
	failing.company.Status.Hold = held
	failing.capabilitiesRead = false
	failing.Engines = resolverFailing{}
	failing.keepLimits(context.Background())
	if c := failing.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || failing.holdRecorded {
		t.Errorf("a lift the engine does not answer: %+v, want HoldPending and status.hold kept", c)
	}
	if e.hold == nil || len(e.puts) != 1 {
		t.Errorf("the engine holds %+v after %d writes, want the hold untouched", e.hold, len(e.puts))
	}
}

// TestAHoldAnswerOutsideTheContractIsRefused: a hold reason this API cannot
// spell, or one with no since, is refused rather than recorded.
func TestAHoldAnswerOutsideTheContractIsRefused(t *testing.T) {
	for _, h := range []*engine.Hold{
		{Reason: engine.NoticeKind(crewletaiv1alpha1.HoldBilling), Since: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
		{Reason: "billing"},
	} {
		if got, err := holdStatusOf(h); err == nil {
			t.Errorf("the hold %+v was recorded as %+v, want refused", h, got)
		}
	}
}

// TestAHoldAnswerWithoutTheHoldIsOutsideTheContract: an engine that answers a
// write of a hold with none is Pending and recorded as nothing, never Held.
//
// Mutation: drop the answer's check, and the look reports Held with no since.
func TestAHoldAnswerWithoutTheHoldIsOutsideTheContract(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.answersNoHold = true
	run := holdRun(e, &CompanyConfigReconciler{}, 1, crewletaiv1alpha1.CompanyHold{Reason: crewletaiv1alpha1.HoldLimit})
	run.keepLimits(context.Background())
	if c := run.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || !strings.Contains(c.Message, "outside the operate contract") ||
		run.holdRecorded {
		t.Errorf("%+v, status recorded %t; want HoldPending outside the contract and status kept", c, run.holdRecorded)
	}
	if next := run.limitsLookResync(ctrl.Result{}).RequeueAfter; next <= 0 || next > limitsRetry {
		t.Errorf("brought back after %s, want within %s", next, limitsRetry)
	}
}

// TestALiftThatFailsReportsTheHoldItRead: a hold the operator never recorded
// (written by other means, or brought back by a restore) whose lift cannot be
// written is recorded as read and reported Pending, never left NotHeld.
//
// Mutation: drop the record of what a read answered before a failed write,
// and the look leaves HoldApplied as it was.
func TestALiftThatFailsReportsTheHoldItRead(t *testing.T) {
	e := newRecordEngine(t, engine.FeatureNotices, engine.FeatureHold)
	e.hold = &holdOnRecord{Reason: "billing", Since: e.clock}
	e.failPuts = true
	run := holdRun(e, &CompanyConfigReconciler{}, 1, crewletaiv1alpha1.CompanyHold{})
	run.keepLimits(context.Background())
	if c := run.holdApplied; c == nil || c.Status != metav1.ConditionUnknown ||
		c.Reason != crewletaiv1alpha1.ReasonHoldPending || !strings.Contains(c.Message, "has not lifted yet") {
		t.Errorf("a failed lift of a hold never recorded: %+v, want HoldPending", c)
	}
	if !run.holdRecorded || run.holdStatus.Reason != string(crewletaiv1alpha1.HoldBilling) {
		t.Errorf("status.hold recorded %t as %+v, want the hold read", run.holdRecorded, run.holdStatus)
	}
}
