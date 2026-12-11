package controller

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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

// THE COMPANY'S HOLD (spec.hold). The engine's hold lives on its limits
// record beside the notices (operate.hold), so the operator writes both in
// one write: the hold, and its own notice that tells the members why. The
// record is shared, as for the boxes notice: every write reads it first and
// writes back the limits and every other writer's notice as read. The engine
// owns when the hold began, so a write names only its reason.
const (
	// holdNoticeID is the operator's notice beside the hold.
	holdNoticeID = "crewlet-operator-hold"

	// holdWrites is how many times one look writes the record when another
	// write lands between its read and its write (stale_version), as for
	// the boxes notice (boxesNoticeWrites).
	holdWrites = 3

	// holdRetry is how soon a look that could not settle the hold is made
	// again: a hold asked for is one the company's host is waiting on.
	holdRetry = 30 * time.Second
)

// holdNoticeBody is the notice's body where spec.hold sets no message.
const holdNoticeBody = "Work already running finishes. Nothing new starts until the hold is lifted."

// holdReasonWord matches an engine's hold reason this API can spell.
var holdReasonWord = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// holdLooks are, per Company, when its hold was last brought to the engine
// and for which generation: in memory, so an operator that restarts looks at
// each Company's hold at its first reconcile.
type holdLooks struct {
	mu   sync.Mutex
	last map[types.NamespacedName]holdLook
}

type holdLook struct {
	generation int64
	due        time.Time
}

// pending reports how long until key's next look at generation, zero when it
// is due: at once for a generation not looked at yet.
func (h *holdLooks) pending(key types.NamespacedName, generation int64, now time.Time) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	look, ok := h.last[key]
	if !ok || look.generation != generation {
		return 0
	}
	return max(look.due.Sub(now), 0)
}

func (h *holdLooks) after(key types.NamespacedName, generation int64, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last == nil {
		h.last = map[types.NamespacedName]holdLook{}
	}
	h.last[key] = holdLook{generation: generation, due: at}
}

// forget drops key's look, for a Company that is gone or whose engine cannot
// be reached, so the next look is made as soon as it can be.
func (h *holdLooks) forget(key types.NamespacedName) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.last, key)
}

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

// keepHold brings the engine's hold to spec.hold, for status.hold and
// HoldApplied, through the operate routes (ADR-0013), on every path of the
// reconcile: the hold is not in the document. A look is made at each new
// generation and every usage interval after, to bring back a hold another
// writer or a restore changed; one that fails is made again after holdRetry.
// Nothing it meets fails the reconcile.
func (run *configRun) keepHold(ctx context.Context) {
	c := run.company
	key := client.ObjectKeyFromObject(c)
	switch {
	case run.class == nil || !run.engineRuns():
		run.holdLooks.forget(key)
		run.holdPending("The engine's hold is brought to spec.hold once the engine runs.")
		return
	case run.operateUngranted:
		run.holdLooks.forget(key)
		run.holdUnserved("the class grants the operator no operate routes (spec.operate), through which the hold "+
			"is written", true)
		return
	case !meta.IsStatusConditionTrue(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady):
		run.holdLooks.forget(key)
		run.holdPending("The engine's hold is brought to spec.hold once every data pod runs the current " +
			"crewlet.yaml (RuntimeReady), which grants the operate routes.")
		return
	}
	now := run.clock()
	if run.holdLooks.pending(key, c.Generation, now) > 0 {
		return
	}
	retry := func(message string) {
		run.holdLooks.after(key, c.Generation, now.Add(holdRetry))
		run.holdPending(message)
	}
	capabilities := run.capabilities
	if !run.capabilitiesRead {
		op, err := run.operate(ctx)
		if err == nil {
			capabilities, err = op.OperateCapabilities(ctx)
		}
		if err != nil {
			retry(ended("The engine's operate routes could not be read: " + err.Error()))
			return
		}
	} else if served := run.operateServed; served == nil || served.Status != metav1.ConditionTrue {
		retry("The engine's hold is brought to spec.hold once the engine serves its operate routes to the operator " +
			"(OperateServed).")
		return
	}
	if !slices.Contains(capabilities.Features, engine.FeatureHold) {
		run.holdLooks.after(key, c.Generation, now.Add(run.usageInterval()))
		run.holdUnserved(fmt.Sprintf("the engine does not announce %s among its operate features (%s); an engine "+
			"that does is held once it runs", engine.FeatureHold, strings.Join(capabilities.Features, ", ")), false)
		return
	}
	want := wantHold(c.Spec.Hold)
	op, err := run.operate(ctx)
	var stored engine.Limits
	var read *engine.Limits
	var untold string
	if err == nil {
		stored, read, untold, err = writeHold(ctx, op, c.Spec.Hold)
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to keep the company's hold on the engine's limits record",
			"error", err.Error())
		if read != nil {
			run.reportedHold(read.Hold)
		}
		retry(ended("The engine's limits record could not be written: " + err.Error()))
		return
	}
	held, err := holdStatusOf(stored.Hold)
	if err == nil && !sameHold(stored.Hold, want) {
		err = fmt.Errorf("the engine answered the hold %s for a write of %s, outside the operate contract",
			holdWord(stored.Hold), holdWord(want))
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("The engine answered the company's hold outside the operate contract",
			"error", err.Error())
		retry(ended("The engine's answer to the hold's write could not be recorded: " + err.Error()))
		return
	}
	run.holdLooks.after(key, c.Generation, now.Add(run.usageInterval()))
	run.heldAs(held, untold)
}

// reportedHold records in status.hold the hold a read answered before its
// write failed, so a lift still owed is reported; one outside the contract is
// left as last recorded.
func (run *configRun) reportedHold(h *engine.Hold) {
	if held, err := holdStatusOf(h); err == nil {
		run.holdRecorded, run.holdStatus = true, held
	}
}

// holdPending is HoldApplied Unknown, for why, while spec.hold asks for a hold
// or status.hold reports one not lifted yet; else HoldApplied as it was.
func (run *configRun) holdPending(why string) {
	run.holdRemoved = false
	reported := run.company.Status.Hold
	if run.holdRecorded {
		reported = run.holdStatus
	}
	switch {
	case run.company.Spec.Hold.Reason != "":
	case reported.Reason != "":
		why = "The engine last reported a hold the operator has not lifted yet. " + why
	default:
		return
	}
	run.holdApplied = &metav1.Condition{Type: crewletaiv1alpha1.ConditionHoldApplied,
		Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonHoldPending, Message: why}
}

// holdUnserved is HoldApplied False, for why, while spec.hold or status.hold
// names a hold the operator cannot write or lift, else none. kept keeps
// status.hold as last reported; an engine without operate.hold clears it.
func (run *configRun) holdUnserved(why string, kept bool) {
	if !kept {
		run.holdRecorded, run.holdStatus = true, crewletaiv1alpha1.CompanyHoldStatus{}
	}
	var message string
	switch c := run.company; {
	case c.Spec.Hold.Reason != "" && kept:
		message = "spec.hold is set and cannot be carried: " + ended(why)
	case c.Spec.Hold.Reason != "":
		message = "spec.hold is set and cannot be carried: " + ended(why) + " The company is not held."
	case kept && c.Status.Hold.Reason != "":
		message = "The engine last reported a hold the operator can no longer write or lift: " + ended(why)
	default:
		run.holdApplied, run.holdRemoved = nil, true
		return
	}
	run.holdRemoved = false
	run.holdApplied = &metav1.Condition{Type: crewletaiv1alpha1.ConditionHoldApplied,
		Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonHoldUnserved, Message: message}
}

// heldAs is status.hold and HoldApplied once the engine holds held, as
// spec.hold asks; untold is why the members are not told, empty if they are.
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

// wantHold is the hold spec.hold asks the engine for, nil for none.
func wantHold(h crewletaiv1alpha1.CompanyHold) *engine.Hold {
	if h.Reason == "" {
		return nil
	}
	return &engine.Hold{Reason: holdKind(h.Reason)}
}

// sameHold reports whether the record's hold, either nil, has want's reason.
func sameHold(on, want *engine.Hold) bool {
	if on == nil || want == nil {
		return on == nil && want == nil
	}
	return on.Reason == want.Reason
}

// holdWord is h as a message names it.
func holdWord(h *engine.Hold) string {
	if h == nil {
		return "none"
	}
	return string(h.Reason)
}

// writeHold reads the engine's limits record and, where its hold or the
// operator's notice beside it is not what want asks, writes the record back
// with both in one write, every other writer's notice and the limits as read,
// again from a fresh read where another write landed first. It returns the
// record as it holds them and, where the members are not told, why: a record
// full of other writers' notices still takes the hold. On an error it returns
// the record last read, nil where none was.
func writeHold(ctx context.Context, op *engine.Client, want crewletaiv1alpha1.CompanyHold) (engine.Limits,
	*engine.Limits, string, error) {
	hold := wantHold(want)
	var notice *engine.Notice
	if hold != nil {
		notice = holdNotice(want)
	}
	var read *engine.Limits
	for range holdWrites {
		limits, err := op.Limits(ctx)
		if err != nil {
			return engine.Limits{}, read, "", err
		}
		read = &limits
		at := slices.IndexFunc(limits.Notices, func(n engine.Notice) bool { return n.ID == holdNoticeID })
		var shown *engine.Notice
		if at >= 0 {
			shown = &limits.Notices[at]
		}
		show, untold := notice, ""
		if show != nil && shown == nil && len(limits.Notices) >= engine.MaxNotices {
			untold = fmt.Sprintf("the engine's limits record holds %d notices of other writers, the most it takes",
				len(limits.Notices))
			show = nil
		}
		if sameHold(limits.Hold, hold) && (untold != "" || sameNotice(shown, show)) {
			return limits, nil, untold, nil
		}
		next := slices.DeleteFunc(slices.Clone(limits.Notices), func(n engine.Notice) bool { return n.ID == holdNoticeID })
		if show != nil {
			next = append(next, *show)
		}
		write := limits
		write.Notices, write.Hold, write.WriteHold = next, hold, true
		stored, err := op.SetLimits(ctx, write)
		if errors.Is(err, engine.ErrStaleVersion) {
			continue
		}
		if err != nil {
			return engine.Limits{}, read, "", err
		}
		logf.FromContext(ctx).Info("Wrote the company's hold on the engine's limits record", "held", hold != nil,
			"notice", holdNoticeID, "shown", show != nil)
		return stored, nil, untold, nil
	}
	return engine.Limits{}, read, "", fmt.Errorf("another writer changed the engine's limits record before each of %d "+
		"writes", holdWrites)
}

// holdLookResync brings the Company back by its next look at its hold, where
// the class sets spec.operate and the engine runs.
func (run *configRun) holdLookResync(result ctrl.Result) ctrl.Result {
	if run.operateUngranted {
		return result
	}
	next := run.holdLooks.pending(client.ObjectKeyFromObject(run.company), run.company.Generation, run.clock())
	if next == 0 {
		return result
	}
	if result.RequeueAfter == 0 || result.RequeueAfter > next {
		result.RequeueAfter = next
	}
	return result
}
