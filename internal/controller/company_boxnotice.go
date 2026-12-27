package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// THE BOXES NOTICE (ADR-0014). While the box limit closes a company's boxes
// quota, the engine holds a message that needs a box as it holds one a full
// quota has no room for, and tells its writer that there is no room, but not
// why. So the operator tells the company's members, with one notice of its own
// on the engine's limits record (the operate routes, ADR-0013), and removes it
// once the quota opens. The record is shared: every write reads it first,
// writes back the people and agent seat limits as read and every other
// writer's notice whole, and is made only when the notice moves.
const (
	// boxesNoticeID is the operator's notice on the limits record, the one
	// it writes and removes.
	boxesNoticeID = "crewlet-operator-boxes"

	// boxesNoticeWrites is how many times one look writes the record when
	// another writer's write lands between its read and its write
	// (stale_version): a write is a read and a write apart, so three lost in
	// a row is a writer hammering the record, and the next look, within a
	// minute (boxPodsResync), tries again.
	boxesNoticeWrites = 3

	// boxesNoticeRecheck is how long the record is trusted to hold what the
	// operator last found there before it is read again: a restore brings
	// back the record a backup held, and another writer may drop the notice.
	// It is the period the operator reads the engine's usage totals on
	// (usageTotalsInterval), one more small read of the same routes. A look
	// at the record that failed after longer than slowLook is not made again
	// before it either, for the same notice: an engine that is slow or does not
	// answer would otherwise hold a worker at most of its Company's looks.
	boxesNoticeRecheck = usageTotalsInterval

	// boxesNoticeTimeout is how long one look may take of the engine, all of
	// its requests together: as long as the three it usually takes (the
	// capabilities, the record and the write) may take apart.
	boxesNoticeTimeout = 3 * engine.DefaultTimeout
)

// boxesNoticeHeld is the second sentence of every notice's body.
const boxesNoticeHeld = " No new box starts until boxes open again: runs already in a box finish, and runs waiting " +
	"for one start once boxes open."

// boxesNotice is the notice the operator shows c's members while j closes
// its boxes quota, nil while j leaves it open. Its words name only what moves
// with the judgement itself (the reason, the limit and its
// ceilings), never the charges that move each minute, so it is written when
// the quota closes or the limit moves, not on every look.
func boxesNotice(c *crewletaiv1alpha1.Company, j *boxLimitJudgement) *engine.Notice {
	if !j.closed {
		return nil
	}
	const paused = "Agent work that needs a box is paused"
	var title, why string
	switch j.reason {
	case crewletaiv1alpha1.ReasonLimitReached:
		title = paused + ": the box limit admits no box"
		why = "The company's box limit admits no box."
	case crewletaiv1alpha1.ReasonLimitExpired:
		title = paused + ": the box limit lapsed"
		why = "The company's box limit was not renewed"
		if at := c.Spec.BoxLimit.ExpiresAt; at != nil {
			why += " before " + at.UTC().Format(time.RFC3339)
		}
		why += "."
	default:
		title, why = paused, "The company's boxes are closed."
	}
	body := why + boxesNoticeHeld
	body += ceilingsSaid(j, engine.MaxNoticeBodyBytes-len(body))
	return &engine.Notice{ID: boxesNoticeID, Kind: engine.NoticeLimit, Severity: engine.SeverityWarning,
		Title: title, Body: body}
}

// ceilingsSaid is the box limit's ceilings in words, in room bytes: as many
// as fit, then how many more there are, and when their figures were read.
// Every byte is one the engine stores as one: names are a-z, 0-9, `_` and
// `-`, figures digits.
func ceilingsSaid(j *boxLimitJudgement, room int) string {
	if len(j.ceilings) == 0 {
		return ""
	}
	tail := ""
	if j.observedAt != nil {
		tail = " " + ended("Figures as of "+j.observedAt.UTC().Format(time.RFC3339))
	}
	room -= len(tail)
	var b strings.Builder
	for i, ceiling := range j.ceilings {
		line := ceilingSaid(ceiling)
		// Room is kept for saying how many follow one that fits.
		reserve := 0
		if after := len(j.ceilings) - i - 1; after > 0 {
			reserve = len(moreCeilings(after))
		}
		if len(line)+reserve > room {
			b.WriteString(moreCeilings(len(j.ceilings) - i))
			break
		}
		b.WriteString(line)
		room -= len(line)
	}
	return b.String() + tail
}

// ceilingSaid is one ceiling in words.
func ceilingSaid(ceiling boxLimitCeiling) string {
	var figures []string
	if ceiling.Spent != "" {
		figures = append(figures, ceiling.Spent+" spent")
	}
	if ceiling.Committed != "" {
		figures = append(figures, ceiling.Committed+" committed")
	}
	line := ceiling.Name + ": limit " + ceiling.Limit
	if len(figures) > 0 {
		line = ceiling.Name + ": " + strings.Join(figures, " and ") + " of " + ceiling.Limit
	}
	if ceiling.Reached {
		line += ", reached"
	}
	return " " + ended(line)
}

// moreCeilings says that n more ceilings are not listed.
func moreCeilings(n int) string {
	if n == 1 {
		return " And 1 more ceiling."
	}
	return " And " + strconv.Itoa(n) + " more ceilings."
}

// boxesNoticeState is what became of the operator's notice at one look.
type boxesNoticeState struct {
	// want is the notice the look was for, nil for none.
	want *engine.Notice
	// done is whether nothing is left to do: the record holds want (shown,
	// where want is a notice), or cannot be given it, which why says.
	done, shown bool
	why         string
	// until is how long a look for the same notice is answered from here.
	until time.Time
}

// boxesNotices are, per Company, the last look at its notice that reached
// the engine, or that took long and failed: in memory, so an operator that
// restarts reads each record once.
type boxesNotices struct {
	mu   sync.Mutex
	last map[types.UID]boxesNoticeState
}

// recent is the last look at uid's notice for want, where it still holds at
// now.
func (b *boxesNotices) recent(uid types.UID, want *engine.Notice, now time.Time) (boxesNoticeState, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, ok := b.last[uid]
	if !ok || !now.Before(state.until) || !sameNotice(state.want, want) {
		return boxesNoticeState{}, false
	}
	return state, true
}

func (b *boxesNotices) remember(uid types.UID, state boxesNoticeState) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.last == nil {
		b.last = map[types.UID]boxesNoticeState{}
	}
	b.last[uid] = state
}

// forget drops uid's last look, for a Company that is gone.
func (b *boxesNotices) forget(uid types.UID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.last, uid)
}

// sameNotice reports whether a and b, either nil, are the same notice.
func sameNotice(a, b *engine.Notice) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Same(b)
}

// recordBoxes writes j onto c's status (recordBoxLimit) and keeps the
// operator's notice to it under class, c's governing class; while j closes
// the quota, BoxesOpen also says whether the members are told why.
func (r *CompanyReconciler) recordBoxes(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, j *boxLimitJudgement,
) {
	recordBoxLimit(c, j)
	want := boxesNotice(c, j)
	state := r.keepBoxesNotice(ctx, c, class, want)
	condition := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)
	switch {
	case want == nil || condition == nil || !state.shown && state.why == "":
	case state.shown:
		condition.Message += fmt.Sprintf(" The company's members are shown why on the dashboard (notice %s).",
			boxesNoticeID)
	case state.done:
		condition.Message += " The company's members are not told why: " + ended(state.why)
	default:
		condition.Message += " The company's members are not told why yet: " + ended(state.why)
	}
}

// keepBoxesNotice brings the operator's notice on c's engine's limits record
// to want, removing it for nil, through the operate routes class grants, and
// says what became of it. A look that reached the engine is not repeated for
// the same notice within boxesNoticeRecheck; one that failed is tried on the
// next look, unless it took long (boxesNoticeRecheck).
func (r *CompanyReconciler) keepBoxesNotice(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, want *engine.Notice,
) boxesNoticeState {
	if r.Engines == nil {
		// A reconciler that reaches no engine tells nobody.
		return boxesNoticeState{want: want, done: true}
	}
	now := r.now()
	if state, ok := r.boxesNotices().recent(c.UID, want, now); ok {
		return state
	}
	state := boxesNoticeState{want: want}
	switch {
	case !render.OperateGranted(class):
		state.done, state.why = true, "the class grants the operator no operate routes (spec.operate)"
		return state
	case !meta.IsStatusConditionTrue(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady):
		state.why = "the operator reaches the engine's limits record once the engine runs (RuntimeReady)"
		return state
	}
	began := time.Now()
	done, why, err := r.writeBoxesNotice(ctx, c, class, want)
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to keep the boxes notice on the engine's limits record",
			"error", err.Error())
		state.why = "the engine's limits record could not be written: " + err.Error()
		if time.Since(began) > cmp.Or(r.slowNotice, slowLook) {
			state.until = now.Add(boxesNoticeRecheck)
			r.boxesNotices().remember(c.UID, state)
		}
		return state
	}
	state.done, state.why, state.until = done, why, now.Add(boxesNoticeRecheck)
	state.shown = done && why == "" && want != nil
	r.boxesNotices().remember(c.UID, state)
	return state
}

// writeBoxesNotice reads c's engine's limits record and, where its notice is
// not want, writes the record back with want in its place, every other
// writer's notice and the limits as read, again from a fresh read where
// another write landed first. It returns whether the record is settled and,
// where want is not on it, why.
func (r *CompanyReconciler) writeBoxesNotice(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, want *engine.Notice,
) (bool, string, error) {
	op, err := r.Engines.Operate(ctx, c, class)
	if err != nil {
		return false, "", err
	}
	op = op.Until(time.Now().Add(cmp.Or(r.noticeTimeout, boxesNoticeTimeout)))
	capabilities, err := op.OperateCapabilities(ctx)
	if err != nil {
		return false, "", err
	}
	if !slices.Contains(capabilities.Features, engine.FeatureNotices) {
		return true, fmt.Sprintf("the engine announces no %s operate feature, so its limits record takes no notice; "+
			"an engine release that does is told once it runs", engine.FeatureNotices), nil
	}
	for range boxesNoticeWrites {
		limits, err := op.Limits(ctx)
		if err != nil {
			return false, "", err
		}
		at := slices.IndexFunc(limits.Notices, func(n engine.Notice) bool { return n.ID == boxesNoticeID })
		var held *engine.Notice
		if at >= 0 {
			held = &limits.Notices[at]
		}
		switch {
		case sameNotice(held, want):
			return true, "", nil
		case held == nil && len(limits.Notices) >= engine.MaxNotices:
			return true, fmt.Sprintf("the engine's limits record holds %d notices of other writers, the most it "+
				"takes", len(limits.Notices)), nil
		}
		next := slices.DeleteFunc(slices.Clone(limits.Notices), func(n engine.Notice) bool { return n.ID == boxesNoticeID })
		if want != nil {
			next = append(next, *want)
		}
		limits.Notices = next
		_, err = op.SetLimits(ctx, &limits)
		if errors.Is(err, engine.ErrStaleVersion) {
			continue
		}
		if err != nil {
			return false, "", err
		}
		logf.FromContext(ctx).Info("Wrote the boxes notice on the engine's limits record", "notice", boxesNoticeID,
			"shown", want != nil)
		return true, "", nil
	}
	return false, "", fmt.Errorf("another writer changed the engine's limits record before each of %d writes",
		boxesNoticeWrites)
}

// boxesNotices is the reconciler's record of its last look at each
// Company's notice.
func (r *CompanyReconciler) boxesNotices() *boxesNotices {
	r.noticesOnce.Do(func() {
		if r.noticeLooks == nil {
			r.noticeLooks = &boxesNotices{}
		}
	})
	return r.noticeLooks
}
