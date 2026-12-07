package controller

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// THE BOX BUDGET (ADR-0014). The operator sizes a company's boxes quota to
// what is left of spec.boxBudget: the engine's usage totals priced at the
// budget's rates since remaining was read, plus what the live box pods can
// still cost to their hard time limits, plus the most the quota could have let
// box pods cost since the totals were read, leave what is available, and the
// quota admits only the new boxes that can each cost a whole box's commitment
// out of it. A budget it cannot judge closes the quota.

// The engine's box meters, which box pods move while they run.
const (
	meterBoxSeconds            = "box_seconds"
	meterBoxCPUAboveDefault    = "box_cpu_above_default_millicore_seconds"
	meterBoxMemoryAboveDefault = "box_memory_above_default_mib_seconds"
)

// boxMeterLag is how far the engine's box meters may trail the instant its
// totals were read: a pass of its box meter, and a metrics sample's window.
const boxMeterLag = time.Minute

// The engine's totals are read on its own clock: one more than boxTotalsSkew
// ahead of the operator's, or more than boxTotalsMaxAge old, judges nothing.
// The words name them in the condition's message.
const (
	boxTotalsSkew        = 5 * time.Minute
	boxTotalsSkewWords   = "five minutes"
	boxTotalsMaxAge      = time.Hour
	boxTotalsMaxAgeWords = "an hour"
)

// boxPodGraceSeconds is a box pod's grace period where it states none: the
// kubelet stops a pod past its deadline with it.
const boxPodGraceSeconds = 30

// boxBudgetCeiling names the budget in limits.json, for the engine's words.
const boxBudgetCeiling = "budget"

// boxBudgetJudgement is how a Company's box budget stands as of one instant.
type boxBudgetJudgement struct {
	// set is whether the Company sets a budget; judged whether it could be
	// judged, and closed whether the quota is closed.
	set, judged, closed bool
	reason, message     string
	// left is what was left before what the totals added since: remaining's
	// amount, or limit.
	left int64
	// admit is how many box pods the quota admits, live ones included, where
	// the budget bounds them: nil where the class's quota alone does.
	admit *int64
	// status is status.boxBudget, unset where it was not judged.
	status crewletaiv1alpha1.BoxBudgetStatus
	// ceilings and observedAt are what spec.boxLimit reports to the engine.
	ceilings   []boxLimitCeiling
	observedAt *metav1.Time
}

// boxUnits are units of the engine's box meters, by meter.
type boxUnits map[string]*big.Int

func (u boxUnits) add(meter string, n *big.Int) {
	if u[meter] == nil {
		u[meter] = new(big.Int)
	}
	u[meter].Add(u[meter], n)
}

// judgeBoxBudget judges c's box budget and box limit at now, with pods the
// box pods in its boxes namespace and class its governing class: the
// narrower of the two holds.
func judgeBoxBudget(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, pods []corev1.Pod, now time.Time,
) boxBudgetJudgement {
	j := judgeBudget(c, class, pods, now)
	narrowByBoxLimit(&j, c, class, now)
	return j
}

// narrowByBoxLimit narrows j by c's spec.boxLimit at now: an expired limit
// or one of no pods closes the quota, and one of some pods bounds it. A
// quota the budget already closed keeps the budget's reason.
func narrowByBoxLimit(
	j *boxBudgetJudgement, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, now time.Time,
) {
	limit := &c.Spec.BoxLimit
	if limit.ExpiresAt == nil {
		return
	}
	j.observedAt = limit.ObservedAt
	for _, ceiling := range limit.Ceilings {
		j.ceilings = append(j.ceilings, boxLimitCeiling{Name: ceiling.Name, Limit: ceiling.Limit,
			Spent: ceiling.Spent, Committed: ceiling.Committed, Reached: ceiling.Reached != nil && *ceiling.Reached})
	}
	if j.closed {
		return
	}
	expires := limit.ExpiresAt.UTC().Format(time.RFC3339)
	switch {
	case !now.Before(limit.ExpiresAt.Time):
		j.closed, j.reason, j.admit = true, crewletaiv1alpha1.ReasonLimitExpired, new(int64(0))
		j.message = fmt.Sprintf("spec.boxLimit expired at %s and was not renewed. The boxes namespace's quota "+
			"lets no new box pod start until it is renewed or removed; boxes already running finish.", expires)
		return
	case limit.Pods == nil:
	case *limit.Pods == 0:
		j.closed, j.reason, j.admit = true, crewletaiv1alpha1.ReasonLimitReached, new(int64(0))
		j.message = "spec.boxLimit admits no box pod. The boxes namespace's quota lets no new box pod start " +
			"until it admits some or is removed; boxes already running finish."
		return
	default:
		admit := *limit.Pods
		if bound, bounded := boxesPodBound(class); bounded {
			admit = min(admit, bound)
		}
		if j.admit == nil || admit < *j.admit {
			j.admit = &admit
		}
	}
	if j.reason == crewletaiv1alpha1.ReasonNoBudget {
		j.reason = crewletaiv1alpha1.ReasonWithinLimit
		j.message = fmt.Sprintf("spec.boxLimit holds until %s", expires)
		if j.admit != nil {
			j.message += fmt.Sprintf(": the boxes namespace's quota admits %d box pods", *j.admit)
		}
		j.message += "."
		return
	}
	j.message += fmt.Sprintf(" spec.boxLimit holds until %s", expires)
	if j.admit != nil {
		j.message += fmt.Sprintf(", and the quota admits %d box pods", *j.admit)
	}
	j.message += "."
}

// judgeBudget judges c's box budget at now, with pods the box pods in its
// boxes namespace and class its governing class.
func judgeBudget(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, pods []corev1.Pod, now time.Time,
) boxBudgetJudgement {
	budget := &c.Spec.BoxBudget
	if budget.Limit == nil {
		return boxBudgetJudgement{reason: crewletaiv1alpha1.ReasonNoBudget,
			message: "The Company sets no box budget: the boxes namespace's quota alone bounds its boxes."}
	}
	unjudged := unjudgedBoxBudget
	totals := &c.Status.UsageTotals
	if totals.Source == "" || totals.Epoch == "" || totals.ObservedAt == nil || len(totals.Meters) == 0 {
		return unjudged("status.usageTotals holds no totals of the engine's yet.")
	}
	// Saturating: an absurd observedAt lands past either bound.
	age := now.Sub(totals.ObservedAt.Time)
	switch {
	case age < -boxTotalsSkew:
		return unjudged(fmt.Sprintf("status.usageTotals was read at %s, more than %s ahead of the operator's clock.",
			totals.ObservedAt.UTC().Format(time.RFC3339), boxTotalsSkewWords))
	case age > boxTotalsMaxAge:
		return unjudged(fmt.Sprintf("status.usageTotals was read at %s, more than %s ago.",
			totals.ObservedAt.UTC().Format(time.RFC3339), boxTotalsMaxAgeWords))
	}
	current := meterTotals(totals.Meters)
	left, from := *budget.Limit, map[string]int64{}
	if r := &budget.Remaining; r.Amount != nil {
		left = min(*r.Amount, left)
		if r.Source == totals.Source && r.Epoch == totals.Epoch {
			from = meterTotals(r.Totals)
		}
	}

	charged, prices := new(big.Int), map[string]crewletaiv1alpha1.BoxBudgetRate{}
	for _, rate := range budget.Rates {
		total, ok := current[rate.Meter]
		if !ok {
			return unjudged(fmt.Sprintf("status.usageTotals has no meter %s, which spec.boxBudget prices.", rate.Meter))
		}
		if total < from[rate.Meter] {
			return unjudged(fmt.Sprintf("status.usageTotals holds less of %s than spec.boxBudget.remaining was "+
				"read at, in the same series.", rate.Meter))
		}
		prices[rate.Meter] = rate
		charged.Add(charged, price(big.NewInt(total-from[rate.Meter]), rate))
	}

	// oneBox is what a box that starts now commits: its whole run at the
	// ceiling, to its time limit and its grace.
	committed, unread, oneBox := new(big.Int), new(big.Int), new(big.Int)
	live := liveBoxPods(pods)
	bound, bounded := boxesPodBound(class)
	if pricesBoxes(prices) {
		if !bounded {
			return unjudged("The boxes namespace's quota bounds no number of pods, so what box pods could cost " +
				"since the engine's totals were read has no bound.")
		}
		committed = priceUnits(boxPodsCommitted(class, pods, now), prices)
		unreadFor := ceilSeconds(max(age, 0)) + ceilSeconds(boxMeterLag)
		unread = priceUnits(boxPodUnits(class, max(bound, live), 0, 0, unreadFor), prices)
		oneBox = priceUnits(boxPodUnits(class, 1, 0, 0, boxPodSeconds(class, nil)), prices)
	}
	available := new(big.Int).Sub(big.NewInt(left), charged)
	available.Sub(available, committed).Sub(available, unread)
	for _, n := range []*big.Int{charged, committed, unread, available, oneBox} {
		if !n.IsInt64() {
			return unjudged("A cost of the box budget overflows.")
		}
	}

	j := boxBudgetJudgement{set: true, judged: true, left: left, status: crewletaiv1alpha1.BoxBudgetStatus{
		JudgedAt: &metav1.Time{Time: now}, Charged: new(charged.Int64()), Committed: new(committed.Int64()),
		Unread: new(unread.Int64()), Available: new(available.Int64()),
	}}
	figures := fmt.Sprintf("%d charged since it was read, %d committed by the running box pods and %d the quota "+
		"could have let box pods cost since the engine's totals were read", charged, committed, unread)
	switch {
	case available.Sign() <= 0:
		j.message = ended(fmt.Sprintf("The box budget has none left of %d: %s", left, figures))
	case oneBox.Sign() == 0:
		j.reason = crewletaiv1alpha1.ReasonWithinBudget
		j.message = ended(fmt.Sprintf("The box budget has %d available of %d: %s", available, left, figures))
		return j
	default:
		afford := new(big.Int).Quo(available, oneBox)
		if afford.Sign() > 0 {
			admit := bound
			if afford.Cmp(big.NewInt(bound-min(live, bound))) < 0 {
				admit = live + afford.Int64()
			}
			j.admit, j.reason = &admit, crewletaiv1alpha1.ReasonWithinBudget
			j.message = fmt.Sprintf("The box budget has %d available of %d: %s. One box commits %d, so the boxes "+
				"namespace's quota admits %d box pods, %d of them running.", available, left, figures, oneBox,
				admit, live)
			return j
		}
		j.message = ended(fmt.Sprintf("The box budget has %d available of %d, less than the %d one box commits: %s",
			available, left, oneBox, figures))
	}
	j.closed, j.reason, j.admit = true, crewletaiv1alpha1.ReasonBudgetSpent, new(int64(0))
	j.message += " The boxes namespace's quota lets no new box pod start until running boxes end, the budget " +
		"moves or it is removed; boxes already running finish."
	return j
}

// unjudgedBoxBudget is a budget that cannot be judged, for why: the quota
// closes.
func unjudgedBoxBudget(why string) boxBudgetJudgement {
	return boxBudgetJudgement{set: true, closed: true, reason: crewletaiv1alpha1.ReasonBudgetUnjudged,
		message: why + " The boxes namespace's quota lets no new box pod start until the budget can be " +
			"judged; boxes already running finish."}
}

// liveBoxPods is how many of pods have not ended, which the quota's pods
// counts.
func liveBoxPods(pods []corev1.Pod) int64 {
	var n int64
	for i := range pods {
		if !boxPodFinished(&pods[i]) {
			n++
		}
	}
	return n
}

// boxPodSeconds is the most a box pod runs from its start: its hard time
// limit, the class's for none or a pod not given, and its grace period.
func boxPodSeconds(class *crewletaiv1alpha1.EngineClass, pod *corev1.Pod) int64 {
	deadline, grace := int64(class.Spec.BoxPods.MaxRunSeconds), int64(boxPodGraceSeconds)
	if pod != nil {
		if d := pod.Spec.ActiveDeadlineSeconds; d != nil {
			deadline = *d
		}
		if g := pod.Spec.TerminationGracePeriodSeconds; g != nil {
			grace = *g
		}
	}
	return deadline + grace
}

// meterTotals are meters' totals by name.
func meterTotals(meters []crewletaiv1alpha1.UsageMeter) map[string]int64 {
	out := make(map[string]int64, len(meters))
	for _, m := range meters {
		out[m.Name] = deref(m.Total)
	}
	return out
}

// deref is the value n points at, 0 for none.
func deref(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

// price is what units of rate's meter cost, rounded up.
func price(units *big.Int, rate crewletaiv1alpha1.BoxBudgetRate) *big.Int {
	per := max(rate.Per, 1)
	cost := new(big.Int).Mul(units, big.NewInt(deref(rate.Amount)))
	cost.Add(cost, big.NewInt(per-1))
	return cost.Quo(cost, big.NewInt(per))
}

// priceUnits is what units cost at prices; a meter with no price costs
// nothing.
func priceUnits(units boxUnits, prices map[string]crewletaiv1alpha1.BoxBudgetRate) *big.Int {
	total := new(big.Int)
	for meter, n := range units {
		if rate, ok := prices[meter]; ok {
			total.Add(total, price(n, rate))
		}
	}
	return total
}

// pricesBoxes is whether prices price a meter box pods move.
func pricesBoxes(prices map[string]crewletaiv1alpha1.BoxBudgetRate) bool {
	for _, meter := range []string{meterBoxSeconds, meterBoxCPUAboveDefault, meterBoxMemoryAboveDefault} {
		if _, ok := prices[meter]; ok {
			return true
		}
	}
	return false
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

// boxPodUnits is what pods box pods of cpu millicores and mib MiB add to the
// box meters over seconds, each at the class's ceiling where 0 or above it.
func boxPodUnits(class *crewletaiv1alpha1.EngineClass, pods, cpu, mib, seconds int64) boxUnits {
	defaultCPU, defaultMiB, ceilingCPU, ceilingMiB := render.BoxSizes(class)
	// The engine counts no box past the ceiling.
	if cpu <= 0 || cpu > ceilingCPU {
		cpu = ceilingCPU
	}
	if mib <= 0 || mib > ceilingMiB {
		mib = ceilingMiB
	}
	podSeconds := new(big.Int).Mul(big.NewInt(pods), big.NewInt(seconds))
	return boxUnits{
		meterBoxSeconds:            podSeconds,
		meterBoxCPUAboveDefault:    new(big.Int).Mul(podSeconds, big.NewInt(max(cpu-defaultCPU, 0))),
		meterBoxMemoryAboveDefault: new(big.Int).Mul(podSeconds, big.NewInt(max(mib-defaultMiB, 0))),
	}
}

// boxPodsCommitted is what the box pods still running can add to the box
// meters, each at its limits to its hard time limit.
func boxPodsCommitted(class *crewletaiv1alpha1.EngineClass, pods []corev1.Pod, now time.Time) boxUnits {
	units := boxUnits{}
	for i := range pods {
		pod := &pods[i]
		if boxPodFinished(pod) {
			continue
		}
		// A pod not started yet has its whole run ahead: its deadline counts
		// from its start.
		var ran int64
		if s := pod.Status.StartTime; s != nil {
			ran = int64(max(now.Sub(s.Time), 0) / time.Second)
		}
		cpu, mib := podLimits(pod)
		for meter, n := range boxPodUnits(class, 1, cpu, mib, max(boxPodSeconds(class, pod)-ran, 0)) {
			units.add(meter, n)
		}
	}
	return units
}

// podLimits are pod's CPU limit in millicores and memory limit in MiB,
// rounded up: its containers' together, or its largest init container's where
// that is more, as Kubernetes counts a pod. 0 where a container leaves either
// unlimited.
func podLimits(pod *corev1.Pod) (cpu, mib int64) {
	limits := func(c *corev1.Container) (int64, int64, bool) {
		l := c.Resources.Limits
		if l.Cpu().IsZero() || l.Memory().IsZero() {
			return 0, 0, false
		}
		return l.Cpu().MilliValue(), (l.Memory().Value() + mebibyte - 1) / mebibyte, true
	}
	for i := range pod.Spec.Containers {
		c, m, ok := limits(&pod.Spec.Containers[i])
		if !ok {
			return 0, 0
		}
		cpu, mib = cpu+c, mib+m
	}
	for i := range pod.Spec.InitContainers {
		c, m, ok := limits(&pod.Spec.InitContainers[i])
		if !ok {
			return 0, 0
		}
		cpu, mib = max(cpu, c), max(mib, m)
	}
	return cpu, mib
}

// mebibyte is a MiB in bytes.
const mebibyte = 1 << 20

// ceilSeconds is d in whole seconds, rounded up, at least 0.
func ceilSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64((d + time.Second - 1) / time.Second)
}

// judgeBoxBudget judges c's box budget under class, reading the box pods in
// its boxes namespace where it sets a budget. A list that fails judges nothing,
// which closes the quota, and is returned.
func (r *CompanyReconciler) judgeBoxBudget(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, boxes string,
) (boxBudgetJudgement, error) {
	var pods []corev1.Pod
	if c.Spec.BoxBudget.Limit != nil && boxes != "" {
		list := &corev1.PodList{}
		if err := r.APIReader.List(ctx, list, client.InNamespace(boxes), boxSelector); err != nil {
			err = fmt.Errorf("listing the box pods in %s: %w", boxes, err)
			return unjudgedBoxBudget(ended(err.Error())), err
		}
		pods = list.Items
	}
	return judgeBoxBudget(c, class, pods, r.now()), nil
}

// holdBoxBudget judges c's box budget and applies its boxes quota before
// anything else the reconcile does can fail, wherever its boxes namespace
// exists under a governing class with box pods, and returns the judgement for
// the rest of the reconcile; nil where there is none to hold. A namespace
// gone or being deleted is the namespaces' step to report.
func (r *CompanyReconciler) holdBoxBudget(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, accepted bool,
) (*boxBudgetJudgement, error) {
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
	judged, listErr := r.judgeBoxBudget(ctx, c, governing, boxes)
	quota := guardQuota(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes, boxesQuota(governing, &judged))
	if err := r.Apply(ctx, quota, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return nil, errors.Join(listErr, fmt.Errorf("applying the quota of the Company's boxes namespace: %w", err))
	}
	recordBoxBudget(c, &judged)
	return &judged, listErr
}

// boxBudgetClock enqueues every Company that sets a box budget or a box
// limit over a boxes namespace, each interval, whatever its last reconcile
// met: an error's backoff never stretches how long its quota stays as last
// judged, nor keeps an expired limit open.
func (r *CompanyReconciler) boxBudgetClock(interval time.Duration, events chan<- event.GenericEvent) manager.RunnableFunc {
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
				logf.FromContext(ctx).Error(err, "Listing the Companies whose box budget is judged; trying again next tick")
				continue
			}
			for i := range companies.Items {
				c := &companies.Items[i]
				if (c.Spec.BoxBudget.Limit == nil && c.Spec.BoxLimit.ExpiresAt == nil) ||
					c.Status.Namespaces.Boxes == "" || !c.DeletionTimestamp.IsZero() {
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

// recordBoxBudget writes j onto c's status: status.boxBudget, keeping its
// judgedAt while the figures stay as they were, and BoxesOpen.
func recordBoxBudget(c *crewletaiv1alpha1.Company, j *boxBudgetJudgement) {
	next := j.status
	if old := c.Status.BoxBudget; old.JudgedAt != nil && next.JudgedAt != nil {
		old.JudgedAt = next.JudgedAt
		if reflect.DeepEqual(old, next) {
			next.JudgedAt = c.Status.BoxBudget.JudgedAt
		}
	}
	c.Status.BoxBudget = next
	condition := metav1.Condition{Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionTrue,
		Reason: j.reason, Message: j.message, ObservedGeneration: c.Generation}
	if j.closed {
		condition.Status = metav1.ConditionFalse
	}
	meta.SetStatusCondition(&c.Status.Conditions, condition)
}

// boxBudgetMoved passes a Company update that moves the engine's usage totals
// a box budget is judged from; a change of spec.boxBudget is a new
// generation, which another predicate passes.
func boxBudgetMoved() predicate.Funcs {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			old, ok := e.ObjectOld.(*crewletaiv1alpha1.Company)
			if !ok {
				return false
			}
			updated, ok := e.ObjectNew.(*crewletaiv1alpha1.Company)
			if !ok {
				return false
			}
			return updated.Spec.BoxBudget.Limit != nil &&
				!reflect.DeepEqual(old.Status.UsageTotals, updated.Status.UsageTotals)
		},
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}
