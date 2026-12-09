package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// A seat's pause is not in the company document: Crewlet keeps it in its
// coordination store, and a person takes and lifts it from the engine's
// dashboard. So the config reconciler reconciles it apart from the document,
// on every look at the engine, whatever became of the document: a pause is a
// brake, and holding it back because another object keeps the next revision
// from being applied would leave a seat running that its Seat asks to stop.
//
// Who owns a pause. A Seat that sets spec.paused owns its seat's pause under
// the Company's Enforce policy: a pause or resume made in the dashboard is
// undone on the operator's next look, as an edit of the document is. A Seat
// that leaves spec.paused unset owns nothing, under any policy: the operator
// only reports the pause. Reading unset as "not paused" would make the
// operator lift, within minutes, every pause a person takes in the dashboard
// of an operator-run company, which is the one control a person reaches for
// when an agent misbehaves, and the one the engine deliberately keeps out of
// the document. Observe and Seed change no pause, as they write no document.
// This is ADR-0003 (adr/0003-own-a-seats-pause-only-where-the-seat-asks.md).

// pauseVerdict is what a reconcile found about one seat's pause: its Paused
// condition and status.pause.
type pauseVerdict struct {
	status  metav1.ConditionStatus
	reason  string
	message string
	// pause is the pause the engine holds; zero when it holds none, or when
	// the reconcile could not tell.
	pause engine.SeatPause
}

// syncPauses reconciles the pause of every agent Seat of the company and
// returns result, sooner when a call should be made again.
//
// A Seat that owns its pause (spec.paused set, under Enforce) is paused or
// resumed on every look, whatever the engine's roster says: both tools change
// nothing on a seat already as asked, and answer with the coordination
// store's own record of the pause. The roster (GET /agents) is the engine's
// dashboard projection, moved by the announcement of each change, so a node
// that missed one reports a pause that is not the record's, and the brake
// would read as held when it is not. The roster is read to report the pause
// of a Seat that does not own it, and to tell which seats the engine runs at
// all: a seat it does not run has no pause to take. A roster that cannot be
// read leaves those Seats' Paused conditions as they were.
func (run *configRun) syncPauses(ctx context.Context, eng *engine.Client, result ctrl.Result) ctrl.Result {
	pauses, rosterErr := eng.SeatPauses(ctx)
	if rosterErr != nil {
		logf.FromContext(ctx).V(1).Info("Failed to read the engine's seat pauses", "error", rosterErr.Error())
	}
	enforce := run.policy() == crewletaiv1alpha1.ManagementPolicyEnforce
	var retry time.Duration
	soon := func(d time.Duration) {
		if d > 0 && (retry == 0 || d < retry) {
			retry = d
		}
	}
	for _, p := range run.parts {
		seat, ok := p.obj.(*crewletaiv1alpha1.Seat)
		if !ok || seat.Spec.Kind == crewletaiv1alpha1.SeatKindHuman {
			continue
		}
		if p.handleTaken {
			// The seat a handle two Seats derive is neither's to report.
			p.pauseGone = true
			continue
		}
		state, listed := pauses[render.SeatHandle(seat)]
		owned := enforce && seat.Spec.Paused != nil
		switch {
		case rosterErr == nil && !listed:
			// Not in the revision the engine runs yet, or no longer: there
			// is no seat of the engine's to pause. A Seat that asks to be
			// paused is looked at again as soon as the revision that adds
			// it can be applied, for the pause to follow it closely.
			p.pauseGone = true
			if owned && *seat.Spec.Paused {
				// While the revision applies, at its own pace; once it
				// runs, until the roster, which follows it, lists the seat.
				switch run.applied.kind {
				case appliedPending:
					soon(applyPollInterval)
				case appliedInRevision:
					soon(engineRetryInterval)
				case appliedUnknown, appliedBlocked, appliedObserved, appliedNotManaged, appliedFailed:
					// No revision that adds the seat is on its way.
				}
			}
		case owned:
			verdict, again := run.syncPause(ctx, eng, seat, state)
			p.pause = &verdict
			soon(again)
		case rosterErr != nil:
		default:
			verdict, _ := run.syncPause(ctx, eng, seat, state)
			p.pause = &verdict
		}
		if owned && rosterErr != nil {
			// The pause was taken or lifted all the same; the roster that
			// says whether the engine runs the seat is read again soon.
			soon(engineRetryInterval)
		}
	}
	if retry > 0 && (result.RequeueAfter == 0 || retry < result.RequeueAfter) {
		result.RequeueAfter = retry
	}
	return result
}

// syncPause decides one seat's pause: for a Seat that owns its pause, from
// the engine's answer to the call that makes it so; otherwise from state, the
// roster's account of it. again is how soon to look once more, zero for the
// reconcile's own interval.
func (run *configRun) syncPause(
	ctx context.Context, eng *engine.Client, seat *crewletaiv1alpha1.Seat, state engine.SeatPause,
) (verdict pauseVerdict, again time.Duration) {
	want := seat.Spec.Paused
	stop := seat.Spec.StopRunning != nil && *seat.Spec.StopRunning
	switch {
	case want == nil:
		return reported(state), 0
	case run.policy() != crewletaiv1alpha1.ManagementPolicyEnforce:
		v := reported(state)
		if *want != state.Paused || (*want && stop && !state.StopRunning) {
			v.reason = crewletaiv1alpha1.ReasonPauseNotManaged
			v.message += fmt.Sprintf(" spec.paused asks for it to be %s; under the Company's %s policy the operator changes no pause.",
				pausedWord(*want, stop), run.policy())
		}
		return v, 0
	}

	handle := render.SeatHandle(seat)
	var answer engine.PauseResult
	var err error
	if *want {
		answer, err = eng.PauseSeat(ctx, handle, seat.Spec.PauseReason, stop)
	} else {
		answer, err = eng.ResumeSeat(ctx, handle)
	}
	var refused *engine.ToolError
	switch {
	case errors.Is(err, engine.ErrOutcomeUnknown):
		return pauseVerdict{
			status: metav1.ConditionUnknown, reason: crewletaiv1alpha1.ReasonPauseUnknown,
			message: ended(fmt.Sprintf("The engine may or may not have recorded the operator's %s of the seat; the operator asks again in %s: %s",
				changeWord(*want), engineRetryInterval, err)),
		}, engineRetryInterval
	case errors.As(err, &refused):
		// A refusal is often contention (the record lost to other writers
		// several times in a row), which the next call wins: a brake asked
		// for is asked for again soon rather than at the next resync.
		return pauseVerdict{
			status: metav1.ConditionUnknown, reason: crewletaiv1alpha1.ReasonPauseRefused,
			message: ended(fmt.Sprintf("The engine refused the operator's %s of the seat, which it asks for again in %s: %s",
				changeWord(*want), engineRetryInterval, refused.Message)),
		}, engineRetryInterval
	case err != nil:
		logf.FromContext(ctx).V(1).Info("Failed to change a seat's pause", "seat", seat.Name, "error", err.Error())
		return pauseVerdict{
			status: metav1.ConditionUnknown, reason: crewletaiv1alpha1.ReasonPauseUnknown,
			message: ended(fmt.Sprintf("The operator's %s of the seat may not have reached the engine; it tries again in %s: %s",
				changeWord(*want), engineRetryInterval, err)),
		}, engineRetryInterval
	}
	if answer.Changed {
		run.recordPause(seat, state, answer.SeatPause, *want)
	}
	return reported(answer.SeatPause), 0
}

// recordPause records the operator's change of a seat's pause as an event on
// the Seat: a Warning when it undid a change somebody made in the engine
// since the Seat last reported its pause as spec.paused asks, which is drift.
func (run *configRun) recordPause(seat *crewletaiv1alpha1.Seat, before, after engine.SeatPause, paused bool) {
	action := "Resumed"
	if paused {
		action = "Paused"
	}
	previous := meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionPaused)
	wantedBefore := metav1.ConditionFalse
	if paused {
		wantedBefore = metav1.ConditionTrue
	}
	drifted := previous != nil && previous.ObservedGeneration == seat.Generation && previous.Status == wantedBefore &&
		previous.Reason != crewletaiv1alpha1.ReasonPauseNotManaged
	if drifted {
		somebody := "somebody"
		if before.By != "" {
			somebody = before.By
		}
		recordEvent(run.Recorder, seat, corev1.EventTypeWarning, crewletaiv1alpha1.ReasonDrifted, "SyncPause",
			"%s changed the seat's pause in the engine, and spec.paused asks for it to be %s: under the Company's Enforce "+
				"policy the operator %s it again.", somebody, pausedWord(paused, after.StopRunning), strings.ToLower(action))
		return
	}
	recordEvent(run.Recorder, seat, corev1.EventTypeNormal, "Seat"+action, "SyncPause", "%s the seat in the engine, as spec.paused asks.", action)
}

// reported is the verdict of a seat whose pause is what the engine holds.
func reported(state engine.SeatPause) pauseVerdict {
	if !state.Paused {
		return pauseVerdict{
			status: metav1.ConditionFalse, reason: crewletaiv1alpha1.ReasonSeatRunning,
			message: "The engine runs the seat: nobody has it paused.",
		}
	}
	held := fmt.Sprintf("The engine holds the seat paused since %s, paused by %s", state.At.Format(time.RFC3339), state.By)
	if state.Reason != "" {
		// The reason is whoever paused the seat's own words, which may end
		// a sentence of their own.
		held += ": " + state.Reason
	}
	waits := "It starts no new turn and its mail waits on its inbox"
	if state.StopRunning {
		waits += "; its running work was stopped: the turn it was on, and its executor run at once"
	}
	return pauseVerdict{
		status: metav1.ConditionTrue, reason: crewletaiv1alpha1.ReasonSeatPaused,
		message: ended(held) + " " + ended(waits), pause: state,
	}
}

func pausedWord(paused, stop bool) string {
	switch {
	case paused && stop:
		return "paused, its running work stopped"
	case paused:
		return "paused"
	}
	return "running"
}

func changeWord(paused bool) string {
	if paused {
		return "pause"
	}
	return "resume"
}

// decidePause sets a Seat's Paused condition and status.pause from the
// reconcile's verdict. A Human seat has neither: the engine takes no work for
// a person that a pause could hold; nor has a Seat the engine runs no seat of
// (not in its revision, or a handle another Seat takes too). A Seat with no
// verdict keeps what it had.
func decidePause(p *part, seat *crewletaiv1alpha1.Seat) {
	if seat.Spec.Kind == crewletaiv1alpha1.SeatKindHuman {
		meta.RemoveStatusCondition(&seat.Status.Conditions, crewletaiv1alpha1.ConditionPaused)
		seat.Status.Pause = crewletaiv1alpha1.SeatPauseStatus{}
		return
	}
	if p.pauseGone {
		// The engine runs no seat of this Seat's: it holds no pause of it.
		meta.RemoveStatusCondition(&seat.Status.Conditions, crewletaiv1alpha1.ConditionPaused)
		seat.Status.Pause = crewletaiv1alpha1.SeatPauseStatus{}
		return
	}
	v := p.pause
	if v == nil {
		return
	}
	meta.SetStatusCondition(&seat.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionPaused, Status: v.status, Reason: v.reason, Message: bounded(v.message),
		ObservedGeneration: seat.Generation,
	})
	if v.status == metav1.ConditionUnknown {
		// What the engine holds is not known: the last report stands.
		return
	}
	seat.Status.Pause = crewletaiv1alpha1.SeatPauseStatus{}
	if v.pause.Paused {
		at := metav1.NewTime(v.pause.At)
		seat.Status.Pause = crewletaiv1alpha1.SeatPauseStatus{
			PausedBy: v.pause.By, PausedAt: &at, Reason: v.pause.Reason, StopRunning: new(v.pause.StopRunning),
		}
	}
}
