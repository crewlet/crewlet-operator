package render

import (
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// The engine's figures the kept boxes' budget is made from, copied (the mirror
// table holds each to its declaration).
const (
	// keptBoxRoomBytes is Crewlet's keptFreeFloor: what one box takes at most,
	// the largest turn-end box it measured (4.08 GB, a cold Go build), rounded
	// up. The engine keeps that much of its box disk free of kept boxes; on an
	// emptyDir it reads the node's disk instead, so the render keeps it for
	// each box the pod may run at once.
	keptBoxRoomBytes int64 = 5 << 30
	// minKeptBoxesBudget is Crewlet's MinKeptBoxesMaxBytes, the least budget
	// it takes but 0, and maxKeptBoxesBudget its maxKeptBoxesMaxBytes.
	minKeptBoxesBudget int64 = 5 << 30
	maxKeptBoxesBudget int64 = 16 << 40
	// defaultMaxConcurrentRuns is Crewlet's org.DefaultMaxConcurrentRuns, the
	// runs at once of a seat at Fixed whose maxConcurrentRuns is unset.
	defaultMaxConcurrentRuns = 2
)

// keptBoxesBudgetOf is the kept boxes' budget of one engine pod whose
// sandboxes volume has limit and whose seats may run boxes at once: the limit
// less keptBoxRoomBytes for each, at most maxKeptBoxesBudget, and 0, keeping
// none, below minKeptBoxesBudget.
func keptBoxesBudgetOf(limit resource.Quantity, boxes int64) int64 {
	if boxes > limit.Value()/keptBoxRoomBytes {
		return 0
	}
	budget := min(limit.Value()-boxes*keptBoxRoomBytes, maxKeptBoxesBudget)
	if budget < minKeptBoxesBudget {
		return 0
	}
	return budget
}

// keptBoxesBudget is providers.sandbox.local.kept_boxes_max_bytes: the least
// keptBoxesBudgetOf of the company's engine pods that run a seat, since
// Crewlet holds every node to the one budget. A pod's boxes are its seats'
// maxConcurrentRuns together, as if every seat its pool holds ran there, the
// seats a revision still pins to it while they move included; a run parked on
// a person's question holds its box inside the budget, which the engine
// shares with it. 0, keeping none, where a pod holds a seat no number limits,
// since no volume is sure to hold its runs. Nil, the engine's default, when no
// pod runs a seat, so no box is kept.
func (r *renderer) keptBoxesBudget() *int64 {
	type pod struct {
		limit resource.Quantity
		seats map[string]bool
	}
	pods := map[string]*pod{}
	// Keyed by the placement label the pods carry, so a seat pinned to the
	// same pods twice (held where it is placed) is counted once.
	place := func(label, value string, limit resource.Quantity, handle string) {
		key := label + "=" + value
		if pods[key] == nil {
			pods[key] = &pod{limit: limit, seats: map[string]bool{}}
		}
		pods[key].seats[handle] = true
	}
	data := SandboxSizeLimitOf(r.in.Class.Spec.Data.SandboxSizeLimit)
	seatPods := SandboxSizeLimitOf(r.in.Class.Spec.SeatPools.Defaults.SandboxSizeLimit)
	for _, h := range r.topology.DataSeats {
		place(PoolLabel, v1alpha1.DataPool, data, h)
	}
	for i := range r.topology.Pools {
		p := &r.topology.Pools[i]
		if p.Replicas == 0 {
			continue // parked at zero pods: no pod runs its seats until it is scaled up, which renders again
		}
		for _, h := range p.Seats {
			if p.Mode == v1alpha1.SeatPoolPerSeat {
				place(SeatLabel, h, p.SandboxSizeLimit, h)
			} else {
				place(PoolLabel, p.Name, p.SandboxSizeLimit, h)
			}
		}
	}
	for h, labels := range r.in.HeldPlacements {
		switch pool, seat := labels[PoolLabel], labels[SeatLabel]; {
		case pool == v1alpha1.DataPool:
			place(PoolLabel, pool, data, h)
		case pool != "":
			limit := seatPods
			if p := r.topology.Pool(pool); p != nil {
				limit = p.SandboxSizeLimit
			}
			place(PoolLabel, pool, limit, h)
		case seat != "":
			place(SeatLabel, seat, seatPods, h)
		}
	}

	var budget *int64
	for _, p := range pods {
		var boxes, kept int64
		counted := true
		for h := range p.seats {
			runs, limited := r.seatRunsAtOnce(h)
			boxes, counted = boxes+runs, counted && limited
		}
		if counted {
			kept = keptBoxesBudgetOf(p.limit, boxes)
		}
		if budget == nil || kept < *budget {
			budget = &kept
		}
	}
	return budget
}

// seatRunsAtOnce is how many of the seat handle's executor runs, each in a box
// of its own, may hold it at once: its maxConcurrentRuns, or Crewlet's default.
// limited is false for one at Auto that sets none, which no number limits.
func (r *renderer) seatRunsAtOnce(handle string) (runs int64, limited bool) {
	s := r.seatWithHandle(handle)
	switch {
	case s != nil && s.Spec.Sandbox.MaxConcurrentRuns > 0:
		return int64(s.Spec.Sandbox.MaxConcurrentRuns), true
	case s != nil && s.Spec.Sandbox.Concurrency == v1alpha1.RunConcurrencyAuto:
		return 0, false
	}
	return defaultMaxConcurrentRuns, true
}
