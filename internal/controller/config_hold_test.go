package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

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

// TestTheHoldFollowsTheSpec pins a hold's life on the engine's limits record:
// set, it is written by reason with the members' notice in the same write,
// the people limit and another writer's notice kept, and status.hold is the
// engine's; a new reason keeps when it began and rewrites the notice; removed,
// it is lifted with the notice; and a look that finds the record as asked
// writes nothing.
//
// Mutation: write the hold and the notice apart, drop another writer's
// notice, leave the notice behind on a lift, or write since, and this fails.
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
// or a class that grants no operate routes, leaves a hold asked for False,
// writing nothing; asked for nothing, there is no condition. A record full of
// other writers' notices still takes the hold, and says the members are not
// told.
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
	if c, _ = lookAtHold(t, ungranted); c.Reason != crewletaiv1alpha1.ReasonHoldUnserved ||
		!strings.Contains(c.Message, "spec.operate") || old.asked != 0 {
		t.Errorf("a class without the grant: %+v after %d requests, want HoldUnserved and none", c, old.asked)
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
