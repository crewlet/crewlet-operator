package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// TestPodOf pins how a node is told to be a pod of a StatefulSet: the engine
// node is named after its pod, and only the StatefulSet's name, '-' and an
// ordinal make one of its pods, so that a pool whose name extends another's
// is not taken for it.
// The Company, its data pod and the StatefulSet of its Shared pool general,
// in the tests of this file.
const (
	fleetCompany  = "acme"
	fleetDataPod  = "acme-data-0"
	fleetWorkload = "acme-seats-general"
)

func TestPodOf(t *testing.T) {
	for _, c := range []struct {
		node, workload string
		want           bool
	}{
		{fleetDataPod, "acme-data", true},
		{fleetWorkload + "-12", fleetWorkload, true},
		{fleetWorkload + "-2-0", fleetWorkload, false},
		{fleetWorkload + "-", fleetWorkload, false},
		{fleetWorkload, fleetWorkload, false},
		{fleetDataPod, fleetWorkload, false},
		{"acme-seat-ana-x", "acme-seat-ana", false},
	} {
		if got := podOf(c.node, c.workload); got != c.want {
			t.Errorf("podOf(%q, %q) = %t, want %t", c.node, c.workload, got, c.want)
		}
	}
}

// seatRun is a reconcile of one Company with one agent Seat, ana, placed in
// its Shared pool general, on StatefulSet fleetWorkload, and in the revision
// the engine runs; the Seat last reported node lastNode.
func seatRun(lastNode string) (*configRun, *part) {
	const workload = fleetWorkload
	company := &crewletaiv1alpha1.Company{Namespace: "ns", Name: fleetCompany, UID: testCompanyUID}
	company.Spec.Topology.SeatPools = []crewletaiv1alpha1.SeatPool{{Name: poolGeneral, Mode: crewletaiv1alpha1.SeatPoolShared}}
	seat := &crewletaiv1alpha1.Seat{Namespace: "ns", Name: seatAna, Generation: 3}
	seat.Status.Handle = seatAna
	seat.Status.Placement = crewletaiv1alpha1.SeatPlacementStatus{Pool: "general", Node: lastNode}
	seat.Status.Conditions = []metav1.Condition{{
		Type: crewletaiv1alpha1.ConditionApplied, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonInRevision,
		ObservedGeneration: 3,
	}}
	p := newPart(seat)
	// decide clears the placement and sets the workload before Ready.
	seat.Status.Placement = crewletaiv1alpha1.SeatPlacementStatus{Pool: "general", Workload: workload}
	return &configRun{CompanyConfigReconciler: &CompanyConfigReconciler{}, company: company, parts: []*part{p}}, p
}

// fleetStatefulSet is a StatefulSet named name that the seatRun Company
// controls, with ready pods.
func fleetStatefulSet(name string, ready int32) *appsv1.StatefulSet {
	sts := &appsv1.StatefulSet{}
	sts.Namespace, sts.Name = "ns", name
	sts.Labels = map[string]string{crewletaiv1alpha1.CompanyLabel: fleetCompany}
	sts.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: crewletaiv1alpha1.GroupVersion.String(), Kind: "Company", Name: fleetCompany, UID: testCompanyUID, Controller: new(true),
	}}
	sts.Status.ReadyReplicas = ready
	return sts
}

func readyOf(p *part) metav1.Condition {
	c := meta.FindStatusCondition(*p.conditions(), crewletaiv1alpha1.ConditionReady)
	if c == nil {
		return metav1.Condition{}
	}
	return *c
}

// TestSeatReadyFollowsTheFleet pins each answer Ready gives an agent seat:
// the node the engine says holds it, and why none does.
func TestSeatReadyFollowsTheFleet(t *testing.T) {
	const workload = fleetWorkload
	acquired := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)

	t.Run("held by a pod of its StatefulSet", func(t *testing.T) {
		run, p := seatRun("")
		run.fleet = &engine.Fleet{Seats: []engine.SeatLease{{Handle: seatAna, Node: workload + "-1", Epoch: 4, AcquiredAt: acquired}}}
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		run.decideReady(p, seat)
		ready := readyOf(p)
		if ready.Status != metav1.ConditionTrue || ready.Reason != crewletaiv1alpha1.ReasonLeaseHeld || ready.ObservedGeneration != 3 ||
			seat.Status.Placement.Node != workload+"-1" || strings.Contains(ready.Message, "not a pod") ||
			!strings.Contains(ready.Message, "2026-10-09T08:00:00Z") {
			t.Errorf("Ready = %+v, node %q; want True, LeaseHeld, at generation 3, held by %s-1 since its tenure",
				ready, seat.Status.Placement.Node, workload)
		}
	})

	t.Run("held, as a node that does not run the seat names it", func(t *testing.T) {
		// A node that runs no company, or has not applied the revision
		// that added the seat, names its lease by the seat's id.
		run, p := seatRun("")
		run.company.Spec.CompanyName = "Acme"
		run.fleet = &engine.Fleet{Seats: []engine.SeatLease{{Handle: render.SeatID("Acme", seatAna), Node: workload + "-1", Epoch: 4}}}
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		run.decideReady(p, seat)
		if ready := readyOf(p); ready.Status != metav1.ConditionTrue || ready.Reason != crewletaiv1alpha1.ReasonLeaseHeld ||
			seat.Status.Placement.Node != workload+"-1" {
			t.Errorf("Ready = %+v, node %q; want True, LeaseHeld, held by %s-1", ready, seat.Status.Placement.Node, workload)
		}
	})

	t.Run("held by a pod outside its StatefulSet", func(t *testing.T) {
		run, p := seatRun("")
		run.fleet = &engine.Fleet{Seats: []engine.SeatLease{{Handle: seatAna, Node: fleetDataPod, Epoch: 1}}}
		run.decideReady(p, p.obj.(*crewletaiv1alpha1.Seat))
		moves := "the turn the seat is in is over, a pod of " + workload + " takes it"
		if ready := readyOf(p); ready.Status != metav1.ConditionTrue || !strings.Contains(ready.Message, moves) {
			t.Errorf("Ready = %+v, want True, saying that once %s", ready, moves)
		}
	})

	t.Run("in a pool no engine node runs", func(t *testing.T) {
		run, p := seatRun("acme-seats-general-0")
		run.fleet = &engine.Fleet{Unplaceable: []engine.UnplaceableSeat{{Handle: seatAna}}}
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		run.decideReady(p, seat)
		ready := readyOf(p)
		if ready.Status != metav1.ConditionFalse || ready.Reason != crewletaiv1alpha1.ReasonUnplaced ||
			!strings.Contains(ready.Message, "no running engine node carries the label") || seat.Status.Placement.Node != "" {
			t.Errorf("Ready = %+v, node %q; want False, Unplaced, no node carrying its label, and no node", ready, seat.Status.Placement.Node)
		}
	})

	t.Run("on pods without what its runs need", func(t *testing.T) {
		// The thing once for all the pods, whose image is the same, and a kind
		// this operator does not know by the engine's own name for it.
		claude := []engine.MachineThing{{Kind: engine.MachineProgram, Name: "claude"}, {Kind: engine.MachineBoxProgram, Name: "claude"}}
		var pods []engine.NodeLacks
		for i := range maxNamedNodes + 2 {
			pods = append(pods, engine.NodeLacks{Node: fmt.Sprintf("%s-%d", workload, i), Lacks: claude})
		}
		named := workload + "-0, " + workload + "-1, " + workload + "-2 and 2 more"
		for _, c := range []struct {
			name, want string
			missing    []engine.NodeLacks
		}{
			{"a harness", "No engine node holds the seat: there is no program claude on " + named + ". The engine image of its " +
				"class has to hold claude. Its messages wait for a node that has it.", pods},
			{"a place to run in, and what a newer engine names", "No engine node holds the seat: no kubernetes run starts on " +
				workload + "-0, and there is no gpu a100 on " + workload + "-0. Its messages wait for a node that has it.",
				[]engine.NodeLacks{{Node: workload + "-0", Lacks: []engine.MachineThing{
					{Kind: engine.MachineCell, Name: "kubernetes"}, {Kind: "gpu", Name: "a100"}}}}},
		} {
			run, p := seatRun("")
			run.fleet = &engine.Fleet{Unplaceable: []engine.UnplaceableSeat{{Handle: seatAna, Missing: c.missing}}}
			run.decideReady(p, p.obj.(*crewletaiv1alpha1.Seat))
			if ready := readyOf(p); ready.Status != metav1.ConditionFalse || ready.Reason != crewletaiv1alpha1.ReasonUnplaced ||
				ready.Message != c.want {
				t.Errorf("%s: Ready = %+v, want False, Unplaced: %s", c.name, ready, c.want)
			}
		}
	})

	t.Run("waiting for the one node signed in for its model", func(t *testing.T) {
		run, p := seatRun("")
		run.fleet = &engine.Fleet{Unplaceable: []engine.UnplaceableSeat{{Handle: seatAna, WaitsFor: workload + "-1",
			Missing: []engine.NodeLacks{{Node: workload + "-0", Lacks: []engine.MachineThing{{Kind: "sign-in", Name: "main"}}}}}}}
		run.decideReady(p, p.obj.(*crewletaiv1alpha1.Seat))
		if ready := readyOf(p); ready.Reason != crewletaiv1alpha1.ReasonUnplaced ||
			!strings.Contains(ready.Message, "it waits for "+workload+"-1, which ran it last") || strings.Contains(ready.Message, "main") {
			t.Errorf("Ready = %+v, want Unplaced, waiting for %s-1", ready, workload)
		}
	})

	t.Run("on pods that take no seat right now", func(t *testing.T) {
		run, p := seatRun("")
		run.fleet = &engine.Fleet{Unplaceable: []engine.UnplaceableSeat{{Handle: seatAna, Closed: []string{workload + "-1"},
			Missing: []engine.NodeLacks{{Node: workload + "-0", Lacks: []engine.MachineThing{{Kind: engine.MachineProgram, Name: "claude"}}}}}}}
		run.decideReady(p, p.obj.(*crewletaiv1alpha1.Seat))
		want := "No engine node holds the seat yet: none of those that could run it takes a seat right now (" + workload +
			"-1), as one does not that has just started or is behind on the company's state. Its messages wait for one that does."
		if ready := readyOf(p); ready.Status != metav1.ConditionFalse || ready.Reason != crewletaiv1alpha1.ReasonUnplaced ||
			ready.Message != want {
			t.Errorf("Ready = %+v, want False, Unplaced: %s", ready, want)
		}
	})

	t.Run("placeable and not placed yet", func(t *testing.T) {
		run, p := seatRun("")
		run.fleet = &engine.Fleet{}
		run.decideReady(p, p.obj.(*crewletaiv1alpha1.Seat))
		if ready := readyOf(p); ready.Reason != crewletaiv1alpha1.ReasonUnplaced || !strings.Contains(ready.Message, "yet") {
			t.Errorf("Ready = %+v, want Unplaced, not yet", ready)
		}
	})

	t.Run("not in the revision the engine runs", func(t *testing.T) {
		run, p := seatRun("")
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		seat.Generation = 4
		run.fleet = &engine.Fleet{Unplaceable: []engine.UnplaceableSeat{{Handle: seatAna}}}
		run.decideReady(p, seat)
		if ready := readyOf(p); ready.Reason != crewletaiv1alpha1.ReasonUnplaced || !strings.Contains(ready.Message, "not in the revision") {
			t.Errorf("Ready = %+v, want Unplaced, not in the revision", ready)
		}
	})

	t.Run("a fleet that could not be read", func(t *testing.T) {
		run, p := seatRun(workload + "-0")
		run.fleetErr = errors.New("GET /fleet: 503 unavailable")
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		run.decideReady(p, seat)
		ready := readyOf(p)
		if ready.Status != metav1.ConditionUnknown || ready.Reason != crewletaiv1alpha1.ReasonEngineUnavailable ||
			!strings.Contains(ready.Message, "503") || seat.Status.Placement.Node != workload+"-0" {
			t.Errorf("Ready = %+v, node %q; want Unknown, EngineUnavailable, the error, and the node last reported", ready, seat.Status.Placement.Node)
		}
	})

	t.Run("a fleet not read", func(t *testing.T) {
		run, p := seatRun(workload + "-0")
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		run.decideReady(p, seat)
		if ready := readyOf(p); ready.Reason != crewletaiv1alpha1.ReasonUnplaced || seat.Status.Placement.Node != workload+"-0" {
			t.Errorf("first Ready = %+v, node %q; want Unplaced, and the node last reported kept", ready, seat.Status.Placement.Node)
		}
		held := metav1.Condition{Type: crewletaiv1alpha1.ConditionReady, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonLeaseHeld, ObservedGeneration: 2}
		meta.SetStatusCondition(&seat.Status.Conditions, held)
		run.decideReady(p, seat)
		if ready := readyOf(p); ready.Reason != crewletaiv1alpha1.ReasonLeaseHeld || ready.ObservedGeneration != 2 {
			t.Errorf("Ready = %+v, want the condition as it was", ready)
		}
	})

	t.Run("a suspended company", func(t *testing.T) {
		run, p := seatRun(workload + "-0")
		run.company.Spec.Suspend = new(true)
		seat := p.obj.(*crewletaiv1alpha1.Seat)
		run.decideReady(p, seat)
		if ready := readyOf(p); ready.Reason != crewletaiv1alpha1.ReasonSuspended || seat.Status.Placement.Node != "" {
			t.Errorf("Ready = %+v, node %q; want Suspended and no node", ready, seat.Status.Placement.Node)
		}
	})
}

// TestPlacementResyncPollsOnlyWhileSeatsSettle pins the one fast look the
// config reconciler takes: while a seat of the running revision is not held
// by a pod of its StatefulSet and that StatefulSet has a ready pod, for at
// most placementSettleWindow; and the resync interval otherwise, even after a
// reconcile that would not have looked again.
func TestPlacementResyncPollsOnlyWhileSeatsSettle(t *testing.T) {
	const workload = fleetWorkload
	statefulSet := func(ready int32) *appsv1.StatefulSet { return fleetStatefulSet(workload, ready) }
	start := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	reconciler := &CompanyConfigReconciler{ResyncInterval: time.Minute}
	look := func(at time.Time, ready int32, fleet *engine.Fleet, result ctrl.Result) time.Duration {
		t.Helper()
		reconciler.Client = fakeClient().WithObjects(statefulSet(ready)).Build()
		reconciler.now = func() time.Time { return at }
		run, _ := seatRun("")
		run.CompanyConfigReconciler = reconciler
		run.fleet = fleet
		got, err := run.placementResync(context.Background(), result)
		if err != nil {
			t.Fatal(err)
		}
		return got.RequeueAfter
	}
	unplaced := &engine.Fleet{}
	held := &engine.Fleet{Seats: []engine.SeatLease{{Handle: seatAna, Node: workload + "-0"}}}

	if got := look(start, 1, unplaced, ctrl.Result{}); got != placementPollInterval {
		t.Errorf("a seat not placed on a ready pool: RequeueAfter = %s, want %s", got, placementPollInterval)
	}
	if got := look(start.Add(time.Minute), 1, unplaced, ctrl.Result{RequeueAfter: 2 * time.Second}); got != 2*time.Second {
		t.Errorf("a sooner look asked for: RequeueAfter = %s, want it kept", got)
	}
	if got := look(start.Add(placementSettleWindow), 1, unplaced, ctrl.Result{}); got != time.Minute {
		t.Errorf("past the settle window: RequeueAfter = %s, want the resync interval", got)
	}
	if got := look(start.Add(placementSettleWindow+time.Second), 1, held, ctrl.Result{}); got != time.Minute {
		t.Errorf("a placed seat: RequeueAfter = %s, want the resync interval", got)
	}
	// Placed, so the next seat to settle starts a window of its own: here
	// one held by a data pod while its pool's pod is ready, which the engine
	// moves.
	later := start.Add(time.Hour)
	elsewhere := &engine.Fleet{Seats: []engine.SeatLease{{Handle: seatAna, Node: fleetDataPod}}}
	if got := look(later, 1, elsewhere, ctrl.Result{}); got != placementPollInterval {
		t.Errorf("a seat held outside its ready pool, after the seats were placed: RequeueAfter = %s, want %s", got, placementPollInterval)
	}
	if got := look(later, 0, unplaced, ctrl.Result{}); got != time.Minute {
		t.Errorf("a pool with no ready pod: RequeueAfter = %s, want the resync interval", got)
	}
	run, _ := seatRun("")
	run.CompanyConfigReconciler = reconciler
	if got, err := run.placementResync(context.Background(), ctrl.Result{}); err != nil || got.RequeueAfter != 0 {
		t.Errorf("a reconcile that did not read the fleet: %+v, %v, want the result unchanged", got, err)
	}
}

// TestPlacementSettlingIsPerSeat keeps one seat stuck past the settle window
// from costing a seat that starts settling later its quick looks, and starts
// a seat's window again once it settled and starts over.
func TestPlacementSettlingIsPerSeat(t *testing.T) {
	var settling placementSettling
	company := types.NamespacedName{Namespace: "ns", Name: fleetCompany}
	start := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	if !settling.recent(company, []string{seatAna}, start) {
		t.Fatal("a seat that starts settling gets no quick looks")
	}
	stuck := start.Add(placementSettleWindow + time.Minute)
	if settling.recent(company, []string{seatAna}, stuck) {
		t.Error("a seat stuck past the window still gets quick looks")
	}
	if !settling.recent(company, []string{seatAna, "bo"}, stuck) {
		t.Error("a seat that starts settling beside a stuck one gets no quick looks")
	}
	settling.recent(company, nil, stuck)
	if !settling.recent(company, []string{seatAna}, stuck.Add(time.Second)) {
		t.Error("a seat that settled and starts over gets no quick looks")
	}
}

// TestSeatsMovingBetweenPodsAreSettling holds the quick looks to a move the
// engine makes between two pods of one StatefulSet, which the Seats must
// follow before the next resync: a pod that holds none of the pool's seats is
// given some by one that holds several, and a seat a pod took within the last
// minute has others behind it, however long each takes to start there. A pod
// is one the engine counts live, not one of the StatefulSet's ready ones.
//
// Mutation: ask of a pod what it holds beside no empty one, or of a seat when
// it was taken where no other pod could hold it, and this goes red.
func TestSeatsMovingBetweenPodsAreSettling(t *testing.T) {
	const (
		workload = fleetWorkload
		seatBo   = "bo"
	)
	now := time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)
	long := now.Add(-time.Hour)
	nodes := func(n int) []engine.FleetNode {
		var out []engine.FleetNode
		for i := range n {
			out = append(out, engine.FleetNode{ID: fmt.Sprintf("%s-%d", workload, i)})
		}
		return append(out, engine.FleetNode{ID: fleetDataPod})
	}
	leases := func(ana string, since time.Time, bo string) []engine.SeatLease {
		return []engine.SeatLease{{Handle: seatAna, Node: ana, AcquiredAt: since}, {Handle: seatBo, Node: bo, AcquiredAt: long}}
	}
	const first, second = workload + "-0", workload + "-1"
	for _, c := range []struct {
		name  string
		ready int32
		fleet *engine.Fleet
		want  []string
	}{
		{"both seats on one of two pods", 2,
			&engine.Fleet{Nodes: nodes(2), Seats: leases(first, long, first)}, []string{seatAna, seatBo}},
		{"one seat on each of two pods", 2,
			&engine.Fleet{Nodes: nodes(2), Seats: leases(first, long, second)}, nil},
		{"both seats on the one pod", 1,
			&engine.Fleet{Nodes: nodes(1), Seats: leases(first, long, first)}, nil},
		// A seat pod's /ready requires its presence lease, so a ready pod
		// the fleet does not list live is a moment between two reads, and
		// the engine gives it nothing yet.
		{"both seats on one of two ready pods, one of them live", 2,
			&engine.Fleet{Nodes: nodes(1), Seats: leases(first, long, first)}, nil},
		// The pod with one seat keeps it: only the other seat is moving.
		{"one seat beside an empty pod, the other still on the data pod", 2,
			&engine.Fleet{Nodes: nodes(2), Seats: leases(first, long, fleetDataPod)}, []string{seatBo}},
		{"a seat taken a moment ago", 2,
			&engine.Fleet{Nodes: nodes(2), Seats: leases(first, now.Add(time.Second-placementMoveWindow), second)}, []string{seatAna}},
		{"a seat taken as long ago as a move may last", 2,
			&engine.Fleet{Nodes: nodes(2), Seats: leases(first, now.Add(-placementMoveWindow), second)}, nil},
		{"a seat the only pod took a moment ago", 1,
			&engine.Fleet{Nodes: nodes(1), Seats: leases(first, now, first)}, nil},
		{"a seat the engine does not date", 2,
			&engine.Fleet{Nodes: nodes(2), Seats: leases(first, time.Time{}, second)}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			run, ana := seatRun("")
			bo := ana.obj.(*crewletaiv1alpha1.Seat).DeepCopy()
			bo.Name, bo.Status.Handle = seatBo, seatBo
			run.parts = append(run.parts, newPart(bo))
			bo.Status.Placement = ana.obj.(*crewletaiv1alpha1.Seat).Status.Placement
			run.Client = fakeClient().WithObjects(fleetStatefulSet(workload, c.ready)).Build()
			run.now = func() time.Time { return now }
			run.fleet = c.fleet
			got, err := run.settlingSeats(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("settling %v, want %v", got, c.want)
			}
		})
	}
}
