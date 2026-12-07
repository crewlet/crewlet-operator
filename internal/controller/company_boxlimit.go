package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// THE BOX LIMIT (ADR-0014). Another controller may cap a company's box pods
// through spec.boxLimit, judged from whatever it counts: the operator holds
// the boxes quota's pods to it, never past the class's, closes the quota
// once the limit admits none or its lease lapses, and passes its ceilings to
// the engine. It prices nothing itself.

// boxLimitJudgement is how a Company's box limit stands as of one instant.
type boxLimitJudgement struct {
	// closed is whether the quota admits no new box pod.
	closed          bool
	reason, message string
	// admit is how many box pods the quota admits, live ones included, where
	// the limit bounds them: nil where the class's quota alone does.
	admit *int64
	// ceilings and observedAt are what the limit reports to the engine.
	ceilings   []boxLimitCeiling
	observedAt *metav1.Time
}

// judgeBoxLimit judges c's spec.boxLimit at now under class, its governing
// class: an expired limit, or one of no pods, closes the quota, and one of
// some pods bounds it.
func judgeBoxLimit(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, now time.Time) boxLimitJudgement {
	limit := &c.Spec.BoxLimit
	if limit.ExpiresAt == nil {
		return boxLimitJudgement{reason: crewletaiv1alpha1.ReasonNoLimit,
			message: "The Company sets no box limit: the boxes namespace's quota alone bounds its boxes."}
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
		j.message = fmt.Sprintf("spec.boxLimit expired at %s and was not renewed. The boxes namespace's quota "+
			"lets no new box pod start until it is renewed or removed; boxes already running finish.", expires)
		return j
	case limit.Pods == nil:
	case *limit.Pods == 0:
		j.closed, j.reason, j.admit = true, crewletaiv1alpha1.ReasonLimitReached, new(int64(0))
		j.message = "spec.boxLimit admits no box pod. The boxes namespace's quota lets no new box pod start " +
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
		j.message += fmt.Sprintf(": the boxes namespace's quota admits %d box pods", *j.admit)
	}
	j.message += "."
	return j
}

// boxesPodBound is how many pods the class's boxes quota lets run at once,
// false where it bounds none.
func boxesPodBound(class *crewletaiv1alpha1.EngineClass) (int64, bool) {
	hard := class.Spec.Namespaces.PerCompany.Boxes.Quota
	for _, name := range []corev1.ResourceName{corev1.ResourcePods, "count/pods"} {
		if q, ok := hard[name]; ok {
			return q.Value(), true
		}
	}
	return 0, false
}

// holdBoxLimit judges c's box limit and applies its boxes quota before
// anything else the reconcile does can fail, wherever its boxes namespace
// exists under a governing class with box pods, and returns the judgement for
// the rest of the reconcile; nil where there is none to hold. A namespace
// gone or being deleted is the namespaces' step to report.
func (r *CompanyReconciler) holdBoxLimit(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, accepted bool,
) (*boxLimitJudgement, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return nil, nil
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, client.ObjectKey{Name: boxes}, ns); err != nil || !ns.DeletionTimestamp.IsZero() {
		return nil, client.IgnoreNotFound(err)
	}
	governing, err := r.governingClass(ctx, c, class, accepted)
	if err != nil || governing == nil || !render.UsesBoxPods(governing) ||
		governing.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		return nil, err
	}
	judged := judgeBoxLimit(c, governing, r.now())
	quota := guardQuota(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes, boxesQuota(governing, &judged))
	if err := r.Apply(ctx, quota, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return nil, fmt.Errorf("applying the quota of the Company's boxes namespace: %w", err)
	}
	recordBoxLimit(c, &judged)
	return &judged, nil
}

// boxLimitClock enqueues every Company that sets a box limit over a boxes
// namespace, each interval, whatever its last reconcile met: an error's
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
				if c.Spec.BoxLimit.ExpiresAt == nil || c.Status.Namespaces.Boxes == "" || !c.DeletionTimestamp.IsZero() {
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
