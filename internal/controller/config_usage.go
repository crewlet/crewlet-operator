package controller

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// usageTotalsInterval is how often a Company's usage totals are read from its
// engine. The engine refreshes them every 15 seconds and promises a reader
// no more than 15 minutes of staleness; five minutes keeps status.usageTotals
// well inside that at one small read and one status write per Company.
const usageTotalsInterval = 5 * time.Minute

// readSchedule is when each Company's engine is next asked for one of the
// counts the operator copies (its usage totals, its gauges): in memory, so
// an operator that restarts reads them at its first reconcile of each.
type readSchedule struct {
	mu  sync.Mutex
	due map[types.NamespacedName]time.Time
}

// pending reports how long until key's next read, zero when it is due.
func (s *readSchedule) pending(key types.NamespacedName, now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(s.due[key].Sub(now), 0)
}

// after schedules key's next read at random between four fifths of an
// interval from now and the whole of it, so that Companies created together
// do not read their engines, and write their statuses, in step.
func (s *readSchedule) after(key types.NamespacedName, now time.Time, interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.due == nil {
		s.due = map[types.NamespacedName]time.Time{}
	}
	s.due[key] = now.Add(wait.Jitter(interval*4/5, 0.25))
}

// forget drops key's schedule, for a Company that is gone.
func (s *readSchedule) forget(key types.NamespacedName) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.due, key)
}

// usageInterval is UsageTotalsInterval, or usageTotalsInterval when unset.
func (r *CompanyConfigReconciler) usageInterval() time.Duration {
	if r.UsageTotalsInterval > 0 {
		return r.UsageTotalsInterval
	}
	return usageTotalsInterval
}

// readUsageTotals reads the engine's usage totals when their read is due, for
// status.usageTotals and UsageTotalsReported, with the operate credential
// (ADR-0013), on every path of the reconcile: the totals are the engine's,
// whatever became of the document. Nothing it meets fails the reconcile: a
// read that is due and cannot be made, or fails, keeps the last answer and
// says why.
func (run *configRun) readUsageTotals(ctx context.Context) {
	if run.class == nil || run.operateUngranted {
		return
	}
	key := client.ObjectKeyFromObject(run.company)
	now := run.clock()
	if run.usagePolls.pending(key, now) > 0 {
		return
	}
	notReported := func(message string) {
		run.usageReported = &metav1.Condition{Type: crewletaiv1alpha1.ConditionUsageTotalsReported,
			Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonUsageTotalsNotReported,
			Message: message + keptUsage(&run.company.Status.UsageTotals)}
	}
	if !run.engineRuns() ||
		!meta.IsStatusConditionTrue(run.company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady) {
		notReported("The operator reads the engine's usage totals once the engine runs and every data pod runs the " +
			"current crewlet.yaml (RuntimeReady), which grants the operate routes.")
		return
	}
	capabilities := run.capabilities
	switch {
	case run.capabilitiesRead:
		if c := run.operateServed; c == nil || c.Status != metav1.ConditionTrue {
			notReported("The operator reads the engine's usage totals once the engine serves its operate routes to it " +
				"(OperateServed).")
			return
		}
	case run.operateServed != nil:
		// A status read through the operate routes failed (operateUnread).
		run.usagePolls.after(key, now, run.usageInterval())
		notReported(ended("The engine's operate routes could not be read: " + run.operateServed.Message))
		return
	default:
		// The document did not reach the engine this reconcile, so its
		// operate routes were not asked: they are, apart from it.
		op, err := run.operate(ctx)
		if err == nil {
			capabilities, err = op.OperateCapabilities(ctx)
		}
		if err != nil {
			run.usagePolls.after(key, now, run.usageInterval())
			notReported(ended("The engine's operate routes could not be read: " + err.Error()))
			return
		}
	}
	run.usagePolls.after(key, now, run.usageInterval())
	if !slices.Contains(capabilities.Features, engine.FeatureUsageTotals) {
		run.usageReported = &metav1.Condition{Type: crewletaiv1alpha1.ConditionUsageTotalsReported,
			Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonUsageTotalsUnserved,
			Message: fmt.Sprintf("The engine does not announce %s among its operate features (%s), so it serves no "+
				"usage totals; an engine that does is read once it runs.", engine.FeatureUsageTotals,
				strings.Join(capabilities.Features, ", ")) + keptUsage(&run.company.Status.UsageTotals)}
		return
	}
	eng, err := run.operate(ctx)
	var totals engine.UsageTotals
	if err == nil {
		totals, err = eng.UsageTotals(ctx)
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to read the engine's usage totals", "error", err.Error())
		notReported(ended("The engine's usage totals could not be read: " + err.Error()))
		return
	}
	run.usageAnswer = &totals
}

// keptUsage says which answer status.usageTotals still holds, if any.
func keptUsage(held *crewletaiv1alpha1.UsageTotalsStatus) string {
	if held.ObservedAt == nil {
		return ""
	}
	return fmt.Sprintf(" status.usageTotals keeps the answer observed at %s.", held.ObservedAt.UTC().Format(time.RFC3339))
}

// recordUsageTotals is what an answer makes of status.usageTotals and
// UsageTotalsReported (ADR-0013, ADR-0018): the answer, whole but for an
// agent held that it leaves out, unless it is the series status holds (one
// source and epoch) with a total below the one held, an agent's included, or
// a meter held missing, which the engine never answers within a series. Such
// an answer is not recorded (nil), so no total in status ever decreases.
func recordUsageTotals(held *crewletaiv1alpha1.UsageTotalsStatus, got *engine.UsageTotals) (
	*crewletaiv1alpha1.UsageTotalsStatus, *metav1.Condition) {

	condition := &metav1.Condition{Type: crewletaiv1alpha1.ConditionUsageTotalsReported}
	series := held.Source == got.Source && held.Epoch == got.Epoch
	if series {
		if message := wentBack(held, got); message != "" {
			condition.Status, condition.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonUsageTotalsWentBack
			condition.Message = fmt.Sprintf("The engine's usage totals of %s went back within epoch %s: %s. The "+
				"answer is not recorded, so no total here decreases.", got.ObservedAt.UTC().Format(time.RFC3339),
				got.Epoch, message)
			return nil, condition
		}
	}
	observed := metav1.NewMicroTime(got.ObservedAt)
	out := &crewletaiv1alpha1.UsageTotalsStatus{Source: got.Source, Epoch: got.Epoch, ObservedAt: &observed,
		Meters: make([]crewletaiv1alpha1.UsageMeter, 0, len(got.Meters)), AgentsElided: got.AgentsElided}
	for _, m := range got.Meters {
		out.Meters = append(out.Meters, crewletaiv1alpha1.UsageMeter{Name: m.Name, Total: new(m.Total)})
	}
	var kept []crewletaiv1alpha1.UsageAgent
	if series {
		kept = held.Agents
	}
	out.Agents = keptAgents(kept, got.Agents)
	condition.Status, condition.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonUsageTotalsReported
	condition.Message = fmt.Sprintf("status.usageTotals is the engine's answer observed at %s, epoch %s.",
		got.ObservedAt.UTC().Format(time.RFC3339), got.Epoch)
	return out, condition
}

// wentBack says how an answer in the series held holds less than status
// does: a meter or an agent below the total held, or a meter held missing;
// empty where it holds no less. An agent it leaves out is no evidence: the
// engine lists only the agents with the largest totals.
func wentBack(held *crewletaiv1alpha1.UsageTotalsStatus, got *engine.UsageTotals) string {
	answered := make(map[string]int64, len(got.Meters))
	for _, m := range got.Meters {
		answered[m.Name] = m.Total
	}
	for _, m := range held.Meters {
		total, ok := answered[m.Name]
		if m.Total == nil || (ok && total >= *m.Total) {
			continue
		}
		said := fmt.Sprintf("answered %d", total)
		if !ok {
			// Recording it would drop a meter a reader holds a total of.
			said = "no longer lists it; until the engine lists it again or begins a new epoch (as after it was " +
				"rolled back past the release that added it), no answer is recorded, every meter's total stays"
		}
		return fmt.Sprintf("meter %s is %d here and the engine %s", m.Name, *m.Total, said)
	}
	agents := make(map[string]int64, len(got.Agents))
	for _, a := range got.Agents {
		agents[a.ID] = a.BusySeconds
	}
	for _, a := range held.Agents {
		if seconds, ok := agents[a.AgentID]; ok && a.BusySeconds != nil && seconds < *a.BusySeconds {
			return fmt.Sprintf("agent %s is at %d busy seconds here and the engine answered %d", a.AgentID,
				*a.BusySeconds, seconds)
		}
	}
	return ""
}

// keptAgents is the agents status holds after an answer: each one it lists,
// and each one of held (the series' agents, none for a new series) it leaves
// out at its last figure, as the engine's contract has a reader keep them.
// At most engine.MaxUsageAgents, the largest totals kept, ties by id, as the
// engine keeps them; sorted by id.
func keptAgents(held []crewletaiv1alpha1.UsageAgent, got []engine.UsageAgent) []crewletaiv1alpha1.UsageAgent {
	seconds := make(map[string]int64, len(got)+len(held))
	for _, a := range got {
		seconds[a.ID] = a.BusySeconds
	}
	for _, a := range held {
		if _, listed := seconds[a.AgentID]; !listed && a.BusySeconds != nil {
			seconds[a.AgentID] = *a.BusySeconds
		}
	}
	if len(seconds) == 0 {
		return nil
	}
	ids := slices.Collect(maps.Keys(seconds))
	if len(ids) > engine.MaxUsageAgents {
		slices.SortFunc(ids, func(a, b string) int { return cmp.Or(cmp.Compare(seconds[b], seconds[a]), cmp.Compare(a, b)) })
		ids = ids[:engine.MaxUsageAgents]
	}
	slices.Sort(ids)
	out := make([]crewletaiv1alpha1.UsageAgent, 0, len(ids))
	for _, id := range ids {
		out = append(out, crewletaiv1alpha1.UsageAgent{AgentID: id, BusySeconds: new(seconds[id])})
	}
	return out
}

// usageResync brings the Company back by its next usage read, where the class
// sets spec.operate: nothing else may, on a company at rest.
func (run *configRun) usageResync(result ctrl.Result) ctrl.Result {
	if run.operateUngranted {
		return result
	}
	next := run.usagePolls.pending(client.ObjectKeyFromObject(run.company), run.clock())
	if next == 0 {
		next = run.usageInterval()
	}
	if result.RequeueAfter == 0 || result.RequeueAfter > next {
		result.RequeueAfter = next
	}
	return result
}
