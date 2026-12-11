package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// THE ENGINE'S LIMITS RECORD AS A COMPANY ASKS OF IT: the hold and its notice,
// the withheld features and the plan page. One look writes every part that
// differs in one write, the limits and other writers' notices as read.
const (
	// limitsWrites is how many times one look writes the record when another
	// write lands between its read and its write (stale_version).
	limitsWrites = 3

	// limitsRetry is how soon a look that could not settle the record is
	// made again: the company's host is waiting on it.
	limitsRetry = 30 * time.Second
)

// limitsLooks are, per Company, when its limits record was last brought to
// the engine and for which generation: in memory, so an operator that
// restarts looks at each Company's record at its first reconcile.
type limitsLooks struct {
	mu   sync.Mutex
	last map[types.NamespacedName]limitsLook
}

type limitsLook struct {
	generation int64
	due        time.Time
}

// pending reports how long until key's next look at generation, zero when it
// is due: at once for a generation not looked at yet.
func (l *limitsLooks) pending(key types.NamespacedName, generation int64, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	look, ok := l.last[key]
	if !ok || look.generation != generation {
		return 0
	}
	return max(look.due.Sub(now), 0)
}

func (l *limitsLooks) after(key types.NamespacedName, generation int64, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[types.NamespacedName]limitsLook{}
	}
	l.last[key] = limitsLook{generation: generation, due: at}
}

// forget drops key's look, for a Company that is gone or whose engine cannot
// be reached, so the next look is made as soon as it can be.
func (l *limitsLooks) forget(key types.NamespacedName) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.last, key)
}

// limitsAsk is what one look brings the record to: each part the engine
// announces, as the Company asks it. A part left out is kept by the engine.
type limitsAsk struct {
	// hold is set where the engine announces operate.hold: holdWant then
	// is the hold to write, the zero value lifting it.
	hold     bool
	holdWant crewletaiv1alpha1.CompanyHold
	// withheld is set where the engine announces operate.withheld:
	// features and planPage then are what to write, empty clearing each.
	withheld bool
	features []engine.WithheldFeature
	planPage string
}

// keepLimits brings the engine's limits record to the Company's spec through
// the operate routes (ADR-0013), at each new generation and every usage
// interval after, limitsRetry after a failure. It never fails the reconcile.
func (run *configRun) keepLimits(ctx context.Context) {
	c := run.company
	key := client.ObjectKeyFromObject(c)
	pending := func(hold, withheld bool, message string) {
		if hold {
			run.holdPending(message)
		}
		if withheld {
			run.withheldPending(message)
		}
	}
	switch {
	case run.class == nil || !run.engineRuns():
		run.limitsLooks.forget(key)
		pending(true, true, "The engine's limits record is written once the engine runs.")
		return
	case run.operateUngranted:
		run.limitsLooks.forget(key)
		why := "the class grants the operator no operate routes (spec.operate), through which the engine's limits " +
			"record is written"
		run.holdUnserved(why, true)
		run.withheldUnserved(why, true)
		return
	case !meta.IsStatusConditionTrue(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady):
		run.limitsLooks.forget(key)
		pending(true, true, "The engine's limits record is written once every data pod runs the current "+
			"crewlet.yaml (RuntimeReady), which grants the operate routes.")
		return
	}
	now := run.clock()
	if run.limitsLooks.pending(key, c.Generation, now) > 0 {
		return
	}
	retry := func(hold, withheld bool, message string) {
		run.limitsLooks.after(key, c.Generation, now.Add(limitsRetry))
		pending(hold, withheld, message)
	}
	capabilities := run.capabilities
	if !run.capabilitiesRead {
		op, err := run.operate(ctx)
		if err == nil {
			capabilities, err = op.OperateCapabilities(ctx)
		}
		if err != nil {
			retry(true, true, ended("The engine's operate routes could not be read: "+err.Error()))
			return
		}
	} else if served := run.operateServed; served == nil || served.Status != metav1.ConditionTrue {
		retry(true, true, "The engine's limits record is written once the engine serves its operate routes to "+
			"the operator (OperateServed).")
		return
	}
	ask := limitsAsk{hold: slices.Contains(capabilities.Features, engine.FeatureHold),
		withheld: slices.Contains(capabilities.Features, engine.FeatureWithheld)}
	unannounced := func(feature string) string {
		return fmt.Sprintf("the engine does not announce %s among its operate features (%s); an engine that does "+
			"is told once it runs", feature, strings.Join(capabilities.Features, ", "))
	}
	if !ask.hold {
		run.holdUnserved(unannounced(engine.FeatureHold), false)
	}
	if !ask.withheld {
		run.withheldUnserved(unannounced(engine.FeatureWithheld), false)
	}
	if !ask.hold && !ask.withheld {
		run.limitsLooks.after(key, c.Generation, now.Add(run.usageInterval()))
		return
	}
	if ask.hold {
		ask.holdWant = c.Spec.Hold
	}
	if ask.withheld {
		ask.features, ask.planPage = engineFeatures(c.Spec.Withheld), c.Spec.PlanPage
	}
	op, err := run.operate(ctx)
	var stored engine.Limits
	var read *engine.Limits
	var untold string
	if err == nil {
		stored, read, untold, err = writeLimits(ctx, op, &ask)
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to keep the engine's limits record", "error", err.Error())
		if read != nil {
			run.reportedLimits(read, &ask)
		}
		retry(ask.hold, ask.withheld, ended("The engine's limits record could not be written: "+err.Error()))
		return
	}
	err = ask.answered(&stored)
	var held crewletaiv1alpha1.CompanyHoldStatus
	if err == nil && ask.hold {
		held, err = holdStatusOf(stored.Hold)
	}
	var withheld []string
	if err == nil && ask.withheld {
		withheld, err = withheldStatusOf(&stored)
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("The engine answered its limits record outside the operate contract",
			"error", err.Error())
		retry(ask.hold, ask.withheld, ended("The engine's answer to the limits write could not be recorded: "+
			err.Error()))
		return
	}
	run.limitsLooks.after(key, c.Generation, now.Add(run.usageInterval()))
	if ask.hold {
		run.heldAs(held, untold)
	}
	if ask.withheld {
		run.withheldAs(withheld, stored.PlanPage)
	}
}

// wantHold is the hold ask writes, nil for none.
func (ask *limitsAsk) wantHold() *engine.Hold {
	if !ask.hold || ask.holdWant.Reason == "" {
		return nil
	}
	return &engine.Hold{Reason: holdKind(ask.holdWant.Reason)}
}

// answered refuses a record that does not hold what ask wrote: outside the
// operate contract, and never recorded, as a hold asked for has a since.
func (ask *limitsAsk) answered(stored *engine.Limits) error {
	if want := ask.wantHold(); ask.hold && !sameHold(stored.Hold, want) {
		return fmt.Errorf("the engine answered the hold %s for a write of %s, outside the operate contract",
			holdWord(stored.Hold), holdWord(want))
	}
	if ask.withheld && !sameWithheld(stored, ask.features, ask.planPage) {
		return fmt.Errorf("the engine answered the withheld features %v and plan page %q for a write of %v and "+
			"%q, outside the operate contract", stored.Withheld, stored.PlanPage, ask.features, ask.planPage)
	}
	return nil
}

// reportedLimits records in status what a read answered before its write
// failed, so a lift or a clear still owed is reported; a part outside the
// contract is left as last recorded.
func (run *configRun) reportedLimits(read *engine.Limits, ask *limitsAsk) {
	if held, err := holdStatusOf(read.Hold); ask.hold && err == nil {
		run.holdRecorded, run.holdStatus = true, held
	}
	if withheld, err := withheldStatusOf(read); ask.withheld && err == nil {
		run.withheldRecorded, run.withheldStatus, run.planPageStatus = true, withheld, read.PlanPage
	}
}

// holdWord is h as a message names it.
func holdWord(h *engine.Hold) string {
	if h == nil {
		return "none"
	}
	return string(h.Reason)
}

// writeLimits reads the engine's limits record and writes every part ask
// names that differs in one write, from a fresh read after a lost race. It
// returns the record, and why the members are not told of the hold, if not;
// on an error, the record last read, nil where none was.
func writeLimits(ctx context.Context, op *engine.Client, ask *limitsAsk) (engine.Limits, *engine.Limits, string,
	error) {
	hold := ask.wantHold()
	var notice *engine.Notice
	if hold != nil {
		notice = holdNotice(ask.holdWant)
	}
	var read *engine.Limits
	for range limitsWrites {
		got, err := op.Limits(ctx)
		if err != nil {
			return engine.Limits{}, read, "", err
		}
		read = &got
		limits := got
		var untold string
		var shown bool
		if ask.hold {
			var show *engine.Notice
			show, untold = holdNoticeOn(&limits, notice)
			shown = show != nil
			if !sameHold(limits.Hold, hold) || (untold == "" && !sameNotice(noticeOn(&limits, holdNoticeID), show)) {
				limits.Notices = slices.DeleteFunc(slices.Clone(limits.Notices),
					func(n engine.Notice) bool { return n.ID == holdNoticeID })
				if show != nil {
					limits.Notices = append(limits.Notices, *show)
				}
				limits.Hold, limits.WriteHold = hold, true
			}
		}
		if ask.withheld && !sameWithheld(&limits, ask.features, ask.planPage) {
			limits.Withheld, limits.PlanPage, limits.WriteWithheld = ask.features, ask.planPage, true
		}
		if !limits.WriteHold && !limits.WriteWithheld {
			return limits, nil, untold, nil
		}
		stored, err := op.SetLimits(ctx, &limits)
		if errors.Is(err, engine.ErrStaleVersion) {
			continue
		}
		if err != nil {
			return engine.Limits{}, read, "", err
		}
		logf.FromContext(ctx).Info("Wrote the engine's limits record", "hold", limits.WriteHold, "held", hold != nil,
			"notice", holdNoticeID, "shown", shown, "withheld", limits.WriteWithheld,
			"features", len(ask.features), "planPage", ask.planPage != "")
		return stored, nil, untold, nil
	}
	return engine.Limits{}, read, "", fmt.Errorf("another writer changed the engine's limits record before each of %d "+
		"writes", limitsWrites)
}

// noticeOn is the notice of limits whose id is id, nil where it holds none.
func noticeOn(limits *engine.Limits, id string) *engine.Notice {
	at := slices.IndexFunc(limits.Notices, func(n engine.Notice) bool { return n.ID == id })
	if at < 0 {
		return nil
	}
	return &limits.Notices[at]
}

// limitsDecided reports whether keepLimits decided anything the status patch
// writes.
func (run *configRun) limitsDecided() bool {
	return run.holdApplied != nil || run.holdRemoved || run.holdRecorded || run.withheldApplied != nil ||
		run.withheldRemoved || run.withheldRecorded
}

// recordLimits writes onto status what keepLimits decided, but the
// conditions it set, which the patch sets with the others.
func (run *configRun) recordLimits(status *crewletaiv1alpha1.CompanyStatus) {
	if run.holdRemoved {
		meta.RemoveStatusCondition(&status.Conditions, crewletaiv1alpha1.ConditionHoldApplied)
	}
	if run.holdRecorded {
		status.Hold = run.holdStatus
	}
	if run.withheldRemoved {
		meta.RemoveStatusCondition(&status.Conditions, crewletaiv1alpha1.ConditionWithheldApplied)
	}
	if run.withheldRecorded {
		status.Withheld, status.PlanPage = run.withheldStatus, run.planPageStatus
	}
}

// limitsLookResync brings the Company back by its next look at its limits
// record, where the class sets spec.operate and the engine runs.
func (run *configRun) limitsLookResync(result ctrl.Result) ctrl.Result {
	if run.operateUngranted {
		return result
	}
	next := run.limitsLooks.pending(client.ObjectKeyFromObject(run.company), run.company.Generation, run.clock())
	if next == 0 {
		return result
	}
	if result.RequeueAfter == 0 || result.RequeueAfter > next {
		result.RequeueAfter = next
	}
	return result
}
