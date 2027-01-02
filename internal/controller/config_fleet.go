package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// Where the engine runs each agent seat is the engine's to decide: every node
// that runs seats claims, from the leases in the coordination store, the
// seats whose role.placement its labels match, a few every five seconds, and
// a node that stops releases them or lets their leases lapse. The operator
// only places the pods and pins each seat to its pool's labels. What it
// reports on a Seat (status.placement.node, and Ready) is therefore what the
// engine's GET /fleet says, read on each of the config reconciler's looks at
// the engine: every node answers it the same, from the lease table.

// placementPollInterval is how soon the config reconciler looks at a
// Company's fleet again while an agent seat of the revision the engine runs
// is not held by a pod of its own StatefulSet although that StatefulSet has a
// ready pod: the engine is placing the seat. A node that runs seats sweeps
// every 5 seconds and claims at most 4 seats a sweep; a node that has just
// joined claims nothing until a data node reports its copy level, and a seat
// whose holder was killed waits out its 45-second lease. Fifteen seconds is
// three sweeps, so the Seat's status follows a move within a few looks, each
// costing the reconciler's usual handful of reads of the engine.
const placementPollInterval = 15 * time.Second

// placementSettleWindow bounds how long the config reconciler looks that
// often. A seat the engine has not placed on a ready pod of its StatefulSet
// in three minutes, four times the longest lease, is not being placed but is
// stuck (a pod that runs and never joins the fleet: a seat pod whose leaf
// cannot reach the data pods gives up and restarts within a minute, over
// and over). The Seat's Ready condition says so, and the reconciler goes back
// to its resync interval rather than polling a fault.
const placementSettleWindow = 3 * time.Minute

// placementMoveWindow is how long after one of several pods took a seat the
// engine may still be moving others: it gives a pod its seats one after
// another, the next once the last has started there, tool servers and all. The
// engine waits as long for a pod that is starting others before a free seat
// goes to another (internal/seat/placement, Patience).
const placementMoveWindow = time.Minute

// placementSettling remembers, per Company and per seat, since when each of
// its seats has been settling (see placementPollInterval): one seat stuck
// past the window must not cost a seat that starts settling later its quick
// looks. In memory only: an operator that restarts polls one more window,
// which costs nothing.
type placementSettling struct {
	mu    sync.Mutex
	since map[types.NamespacedName]map[string]time.Time
}

// recent records which of the company's seats are settling now, forgetting
// those that no longer are, and reports whether any started settling less
// than placementSettleWindow ago.
func (p *placementSettling) recent(company types.NamespacedName, seats []string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.since == nil {
		p.since = map[types.NamespacedName]map[string]time.Time{}
	}
	before := p.since[company]
	current := make(map[string]time.Time, len(seats))
	recent := false
	for _, seat := range seats {
		since, ok := before[seat]
		if !ok {
			since = now
		}
		current[seat] = since
		recent = recent || now.Sub(since) < placementSettleWindow
	}
	p.since[company] = current
	return recent
}

func (p *placementSettling) forget(company types.NamespacedName) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.since, company)
}

// fleetOf is the engine's fleet, read at most once a reconcile: the apply's
// verification and the seats' placement read the same answer.
func (run *configRun) fleetOf(ctx context.Context, eng *engine.Client) (*engine.Fleet, error) {
	if run.fleet == nil && run.fleetErr == nil {
		fleet, err := eng.Fleet(ctx)
		if err != nil {
			logf.FromContext(ctx).V(1).Info("Failed to read the engine's fleet", "error", err.Error())
			run.fleetErr = err
		} else {
			run.fleet = &fleet
		}
	}
	return run.fleet, run.fleetErr
}

// lookAtFleet reads the fleet of a Company whose next document this
// reconcile did not get to apply (it refers to something missing, or holds a
// Secret key that does not exist): the engine keeps running its last good
// revision, and places that revision's seats whatever is wrong with the next.
// A Company that runs no engine has no fleet to read.
func (run *configRun) lookAtFleet(ctx context.Context) {
	c := run.company
	if suspended(c) || meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady) == nil {
		return
	}
	eng, err := run.engine(ctx)
	if err != nil {
		run.fleetErr = err
		return
	}
	_, _ = run.fleetOf(ctx, eng)
}

// leaseOf is the lease of the seat with handle in the fleet the reconcile
// read, found by its handle or by the id the engine derives for it, which a
// node that does not run the seat names the lease by (engine.Fleet.Holder).
// run.fleet must be set.
func (run *configRun) leaseOf(handle string) (engine.SeatLease, bool) {
	return run.fleet.Holder(handle, render.SeatID(run.company.Spec.CompanyName, handle))
}

// decideReady sets an agent Seat's Ready condition and status.placement.node
// from the engine's fleet: True (LeaseHeld) while a node holds the seat's
// lease, naming where its executor runs, False (Unplaced) while none does.
// Neither changes when this reconcile did not read the fleet, which it reads
// whenever the Company runs an engine; Unknown is an engine whose fleet could
// not be read.
func (run *configRun) decideReady(p *part, s *crewletaiv1alpha1.Seat) {
	gen := s.Generation
	conditions := p.conditions()
	handle := s.Status.Handle
	workload := s.Status.Placement.Workload
	switch {
	case suspended(run.company):
		setCondition(conditions, gen, crewletaiv1alpha1.ConditionReady, false, crewletaiv1alpha1.ReasonSuspended,
			fmt.Sprintf("Company %s is suspended: no engine node runs its seats, and their messages wait.", run.company.Name))
	case run.fleet != nil:
		lease, held := run.leaseOf(handle)
		if held {
			s.Status.Placement.Node = lease.Node
			message := heldMessage(lease, workload)
			if p.executor != nil {
				message += " " + ended("It "+p.executor.Message)
			}
			setCondition(conditions, gen, crewletaiv1alpha1.ConditionReady, true, crewletaiv1alpha1.ReasonLeaseHeld, message)
			return
		}
		if pool := s.Status.Placement.Pool; !declaredPool(run.company, pool) {
			setCondition(conditions, gen, crewletaiv1alpha1.ConditionReady, false, crewletaiv1alpha1.ReasonPoolNotFound, fmt.Sprintf(
				"No engine node holds the seat: it is placed in pool %s, which Company %s does not declare "+
					"(spec.topology.seatPools), so no pod carries the label it is pinned to. Its messages wait for the "+
					"Company to declare the pool, or for the Seat to name another.", pool, run.company.Name))
			return
		}
		setCondition(conditions, gen, crewletaiv1alpha1.ConditionReady, false, crewletaiv1alpha1.ReasonUnplaced,
			run.unplacedMessage(p, handle, workload))
	case run.fleetErr != nil:
		s.Status.Placement.Node = p.base.(*crewletaiv1alpha1.Seat).Status.Placement.Node
		meta.SetStatusCondition(conditions, metav1.Condition{
			Type: crewletaiv1alpha1.ConditionReady, Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonEngineUnavailable,
			Message:            bounded(ended("The engine's fleet, which says which node holds the seat, could not be read: " + run.fleetErr.Error())),
			ObservedGeneration: gen,
		})
	default:
		// Not looked at: what the engine last reported stands, but not a
		// verdict of the spec's that this render no longer finds.
		s.Status.Placement.Node = p.base.(*crewletaiv1alpha1.Seat).Status.Placement.Node
		if meta.FindStatusCondition(*conditions, crewletaiv1alpha1.ConditionReady) == nil {
			setCondition(conditions, gen, crewletaiv1alpha1.ConditionReady, false, crewletaiv1alpha1.ReasonUnplaced,
				"No engine has reported holding the seat yet.")
		}
	}
}

// declaredPool reports whether pool is one a seat of the Company can run in:
// data, or one of its spec.topology.seatPools.
func declaredPool(c *crewletaiv1alpha1.Company, pool string) bool {
	return pool == crewletaiv1alpha1.DataPool ||
		slices.ContainsFunc(c.Spec.Topology.SeatPools, func(p crewletaiv1alpha1.SeatPool) bool { return p.Name == pool })
}

// heldMessage is Ready's message for a seat a node holds.
func heldMessage(lease engine.SeatLease, workload string) string {
	message := fmt.Sprintf("Engine node %s holds the seat (lease epoch %d)", lease.Node, lease.Epoch)
	if !lease.AcquiredAt.IsZero() {
		message += " since " + lease.AcquiredAt.UTC().Format(time.RFC3339)
	}
	message += "."
	if workload != "" && !podOf(lease.Node, workload) {
		message += fmt.Sprintf(" It is not a pod of StatefulSet %s, which runs the seat in the revision being applied; "+
			"once the node has applied that revision and the turn the seat is in is over, a pod of %s takes it.", workload, workload)
	}
	return message
}

// unplacedMessage is Ready's message for an agent seat no node holds, by
// what keeps it unplaced.
func (run *configRun) unplacedMessage(p *part, handle, workload string) string {
	seat, unplaceable := run.fleet.Unplaced(handle)
	switch {
	case !p.inRevision():
		return "No engine node holds the seat: it is not in the revision the engine runs (see Applied)."
	case workload == "":
		return "No engine node holds the seat: no pod runs its pool (see SeatsPlaced on Company " + run.company.Name + ")."
	case seat.WaitsFor != "":
		return fmt.Sprintf("No engine node holds the seat: it waits for %s, which ran it last, since no other node is "+
			"signed in for the model it runs on.", seat.WaitsFor)
	case len(seat.Closed) > 0:
		return "No engine node holds the seat yet: none of those that could run it takes a seat right now (" +
			firstOf(seat.Closed, maxNamedNodes) + "), as one does not that has just started or is behind on the company's " +
			"state. Its messages wait for one that does."
	case len(seat.Missing) > 0:
		return "No engine node holds the seat: " + missingWords(seat.Missing) + " Its messages wait for a node that has it."
	case unplaceable:
		return fmt.Sprintf("No engine node holds the seat: no running engine node carries the label its placement "+
			"asks for, which only the pods of StatefulSet %s carry. Its messages wait for one (see SeatsPlaced on Company %s).",
			workload, run.company.Name)
	}
	return fmt.Sprintf("No engine node holds the seat yet: a pod of StatefulSet %s runs, and the engine claims a few seats "+
		"every five seconds; a node that has just started claims none before a data node reports its copy current.", workload)
}

// missingWords says what each of a seat's nodes is without that its runs need:
// each thing once, with the nodes, and where it has to come from.
func missingWords(missing []engine.NodeLacks) string {
	var said, programs []string
	on := map[string][]string{} // the nodes that each of said is true of
	for _, node := range missing {
		for _, thing := range node.Lacks {
			var words string
			switch thing.Kind {
			case engine.MachineProgram, engine.MachineBoxProgram:
				// One of them for a person: both are what the image has on its PATH.
				words = "there is no program " + thing.Name
				if !slices.Contains(programs, thing.Name) {
					programs = append(programs, thing.Name)
				}
			case engine.MachineCell:
				words = "no " + thing.Name + " run starts"
			default:
				words = fmt.Sprintf("there is no %s %s", thing.Kind, thing.Name)
			}
			if !slices.Contains(said, words) {
				said = append(said, words)
			}
			if !slices.Contains(on[words], node.Node) {
				on[words] = append(on[words], node.Node)
			}
		}
	}
	for i, words := range said {
		said[i] = words + " on " + firstOf(on[words], maxNamedNodes)
	}
	message := ended(strings.Join(said, ", and "))
	if len(programs) > 0 {
		message += fmt.Sprintf(" The engine image of its class has to hold %s.", strings.Join(programs, ", "))
	}
	return message
}

// maxNamedNodes is how many engine nodes a Seat's Ready names: they all run its
// class's one image, so the first few say it of all.
const maxNamedNodes = 3

// podOf reports whether an engine node, named after its pod, is a pod of the
// StatefulSet workload: the StatefulSet's name, '-', and an ordinal.
func podOf(node, workload string) bool {
	ordinal, ok := strings.CutPrefix(node, workload+"-")
	if !ok || ordinal == "" {
		return false
	}
	for _, r := range ordinal {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// placementResync decides when to look at the Company's fleet again, once
// this reconcile has read it: soon while seats are settling onto a ready pod
// (placementPollInterval, for at most placementSettleWindow), and otherwise
// at the resync interval at the latest, including after a reconcile that
// applied nothing, so that the Seats' Ready follows the engine while the
// next document is held back.
func (run *configRun) placementResync(ctx context.Context, result ctrl.Result) (ctrl.Result, error) {
	if run.fleet == nil {
		return result, nil
	}
	key := client.ObjectKeyFromObject(run.company)
	settling, err := run.settlingSeats(ctx)
	if err != nil {
		return result, err
	}
	if result.RequeueAfter == 0 {
		result.RequeueAfter = run.resyncInterval()
	}
	if len(settling) == 0 {
		run.settling.forget(key)
		return result, nil
	}
	if run.settling.recent(key, settling, run.clock()) {
		result.RequeueAfter = min(result.RequeueAfter, placementPollInterval)
		logf.FromContext(ctx).V(1).Info("Seats are being placed; looking at the engine's fleet again soon",
			"seats", settling, "after", result.RequeueAfter)
	}
	return result, nil
}

// settlingSeats are the handles of the agent seats of the revision the
// engine runs that the engine is still placing on the pods of their
// StatefulSet, while that StatefulSet has a ready pod: those no pod of it
// holds (the engine is placing them, or moving them there), and those it is
// moving from one pod of it to another.
//
// The engine spreads a pool's seats over its pods by what each seat's runs
// use, which the operator does not read, so it goes by what shows of a move:
// a pod that holds none of the pool's seats is given some by one that holds
// several, and a seat a pod took a moment ago is seldom the only one
// (placementMoveWindow). Without the second kind the Seats would name the pod
// they left until the next resync.
func (run *configRun) settlingSeats(ctx context.Context) ([]string, error) {
	list := &appsv1.StatefulSetList{}
	if err := run.List(ctx, list, client.InNamespace(run.company.Namespace),
		client.MatchingLabels{crewletaiv1alpha1.CompanyLabel: run.company.Name}); err != nil {
		return nil, fmt.Errorf("listing the StatefulSets of Company %s/%s: %w", run.company.Namespace, run.company.Name, err)
	}
	// The company's StatefulSets that have a ready pod.
	ready := map[string]bool{}
	for i := range list.Items {
		if sts := &list.Items[i]; metav1.IsControlledBy(sts, run.company) && sts.Status.ReadyReplicas > 0 {
			ready[sts.Name] = true
		}
	}
	var out []string
	// The seats each pod of a ready StatefulSet holds, by StatefulSet, and
	// since when.
	type tenure struct {
		handle string
		since  time.Time
	}
	held := map[string]map[string][]tenure{}
	for _, p := range run.parts {
		s, ok := p.obj.(*crewletaiv1alpha1.Seat)
		if !ok || s.Spec.Kind == crewletaiv1alpha1.SeatKindHuman || p.handleTaken || !p.inRevision() {
			continue
		}
		workload := s.Status.Placement.Workload
		if workload == "" || !ready[workload] {
			continue
		}
		lease, isHeld := run.leaseOf(s.Status.Handle)
		if !isHeld || !podOf(lease.Node, workload) {
			out = append(out, s.Status.Handle)
			continue
		}
		if held[workload] == nil {
			held[workload] = map[string][]tenure{}
		}
		held[workload][lease.Node] = append(held[workload][lease.Node], tenure{s.Status.Handle, lease.AcquiredAt})
	}
	now := run.clock()
	for workload, on := range held {
		// By the pods the engine counts live. A seat pod's /ready requires its
		// presence lease, so its ready pods say nothing the live ones do not.
		live, empty := 0, false
		for i := range run.fleet.Nodes {
			if pod := run.fleet.Nodes[i].ID; podOf(pod, workload) {
				live++
				empty = empty || len(on[pod]) == 0
			}
		}
		for _, seats := range on {
			givesSome := empty && len(seats) > 1
			for _, seat := range seats {
				if givesSome || live > 1 && now.Sub(seat.since) < placementMoveWindow {
					out = append(out, seat.handle)
				}
			}
		}
	}
	slices.Sort(out)
	return out, nil
}
