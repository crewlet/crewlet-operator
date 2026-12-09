package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// THE BOX LIMIT (ADR-0014, ADR-0016). Another controller may cap a company's
// box pods through spec.boxLimit, judged from whatever it counts, the
// engine's usage totals on status.usageTotals among them: the operator holds
// the box pods' quota to it, never past the class's, closes the quota once
// the limit admits none or lapses, and names its ceilings to the company's
// members. It prices nothing itself.

// boxLimitJudgement is how a Company's box limit stands as of one instant.
type boxLimitJudgement struct {
	// closed is whether the quota admits no new box pod.
	closed          bool
	reason, message string
	// admit is how many box pods the quota admits, live ones included, where
	// the limit bounds them: nil where the class's quota alone does.
	admit *int64
	// ceilings and observedAt are what spec.boxLimit reports to the
	// company's members (boxesNotice).
	ceilings   []boxLimitCeiling
	observedAt *metav1.Time
}

// boxLimitCeiling is one of spec.boxLimit's ceilings, as it is.
type boxLimitCeiling struct {
	Name, Limit, Spent, Committed string
	Reached                       bool
}

// judgeBoxLimit judges c's spec.boxLimit at now under class, its governing
// class: an expired limit, or one of no pods, closes the quota, and one of
// some pods bounds it.
func judgeBoxLimit(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, now time.Time) boxLimitJudgement {
	limit := &c.Spec.BoxLimit
	if limit.ExpiresAt == nil {
		return boxLimitJudgement{reason: crewletaiv1alpha1.ReasonNoLimit,
			message: "The Company sets no box limit: the box pods' quota alone bounds its boxes."}
	}
	j := boxLimitJudgement{observedAt: limit.ObservedAt}
	for _, ceiling := range limit.Ceilings {
		j.ceilings = append(j.ceilings, boxLimitCeiling{Name: ceiling.Name, Limit: ceiling.Limit,
			Spent: ceiling.Spent, Committed: ceiling.Committed, Reached: ceiling.Reached != nil && *ceiling.Reached})
	}
	expires := limit.ExpiresAt.UTC().Format(time.RFC3339)
	switch {
	case !now.Before(limit.ExpiresAt.Time):
		j.closed, j.reason, j.admit = true, crewletaiv1alpha1.ReasonLimitExpired, new(int64(0))
		j.message = fmt.Sprintf("spec.boxLimit expired at %s and was not renewed. The box pods' quota "+
			"lets no new box pod start until it is renewed or removed; boxes already running finish.", expires)
		return j
	case limit.Pods == nil:
	case *limit.Pods == 0:
		j.closed, j.reason, j.admit = true, crewletaiv1alpha1.ReasonLimitReached, new(int64(0))
		j.message = "spec.boxLimit admits no box pod. The box pods' quota lets no new box pod start " +
			"until it admits some or is removed; boxes already running finish."
		return j
	default:
		admit := *limit.Pods
		if bound, bounded := boxesPodBound(class); bounded {
			admit = min(admit, bound)
		}
		j.admit = &admit
	}
	j.reason = crewletaiv1alpha1.ReasonWithinLimit
	j.message = fmt.Sprintf("spec.boxLimit holds until %s", expires)
	if j.admit != nil {
		j.message += fmt.Sprintf(": the box pods' quota admits %d box pods", *j.admit)
	}
	j.message += "."
	return j
}

// boxesPodBound is how many pods the class's box pods' quota lets run at
// once, false where it bounds none.
func boxesPodBound(class *crewletaiv1alpha1.EngineClass) (int64, bool) {
	q, ok := class.Spec.BoxPods.Quota[corev1.ResourcePods]
	return q.Value(), ok
}

// holdBoxLimit judges c's box limit and applies its box pods' quota before
// anything else the reconcile does can fail, under a governing class with box
// pods, and returns the judgement for the rest of the reconcile; nil where
// there is none to hold. A Company its class does not accept holds one only
// where it was granted box pods (BoxesOpen), and none holds one in a
// namespace whose box pods are another's (boxesTaken), which the grant
// reports.
func (r *CompanyReconciler) holdBoxLimit(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, accepted bool,
) (*boxLimitJudgement, error) {
	if !accepted && meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen) == nil {
		return nil, nil
	}
	governing, err := r.governingClass(ctx, c, class, accepted)
	if err != nil || governing == nil || !render.UsesBoxPods(governing) {
		return nil, err
	}
	if taken, err := r.boxesTaken(ctx, c); err != nil || taken != "" {
		return nil, err
	}
	judged := judgeBoxLimit(c, governing, r.now())
	quota := boxesQuotaObject(c, boxesQuota(governing, &judged))
	if err := r.Apply(ctx, quota, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil &&
		!apierrors.IsForbidden(err) {
		// Forbidden: the grant that follows is refused too, and says which
		// rights to install.
		return nil, fmt.Errorf("applying the quota of the Company's box pods: %w", err)
	}
	r.recordBoxes(ctx, c, governing, &judged)
	return &judged, nil
}

// boxLimitClock enqueues every Company that sets a box limit and was granted
// box pods, each interval, whatever its last reconcile met: an error's
// backoff never keeps an expired limit open.
func (r *CompanyReconciler) boxLimitClock(interval time.Duration, events chan<- event.GenericEvent) manager.RunnableFunc {
	return func(ctx context.Context) error {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
			companies := &crewletaiv1alpha1.CompanyList{}
			if err := r.List(ctx, companies); err != nil {
				logf.FromContext(ctx).Error(err, "Listing the Companies whose box limit is judged; trying again next tick")
				continue
			}
			for i := range companies.Items {
				c := &companies.Items[i]
				if c.Spec.BoxLimit.ExpiresAt == nil ||
					meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen) == nil ||
					!c.DeletionTimestamp.IsZero() {
					continue
				}
				select {
				case events <- event.GenericEvent{Object: c}:
				case <-ctx.Done():
					return nil
				}
			}
		}
	}
}

// recordBoxLimit writes j onto c's status as BoxesOpen.
func recordBoxLimit(c *crewletaiv1alpha1.Company, j *boxLimitJudgement) {
	condition := metav1.Condition{Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionTrue,
		Reason: j.reason, Message: j.message, ObservedGeneration: c.Generation}
	if j.closed {
		condition.Status = metav1.ConditionFalse
	}
	meta.SetStatusCondition(&c.Status.Conditions, condition)
}
