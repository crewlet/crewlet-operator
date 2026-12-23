package render

import (
	"math"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// bytesQuantity is a volume limit of exactly n bytes.
func bytesQuantity(n int64) resource.Quantity {
	return *resource.NewQuantity(n, resource.BinarySI)
}

// TestAPodKeepsBoxesOnlyInTheRoomItsLiveBoxesLeave holds one pod's budget to
// its limit less a box's room for each box its seats may run at once: a budget
// a byte under Crewlet's least renders 0, which Crewlet takes and keeps no box
// on, rather than a value it refuses, and one at the least is kept; past
// Crewlet's most it is the most, and live boxes past the limit keep none
// without the room's product overflowing.
//
// Mutation: drop the room for a live box, compare with <= minKeptBoxesBudget,
// or drop the clamp or the overflow guard, and a case fails.
func TestAPodKeepsBoxesOnlyInTheRoomItsLiveBoxesLeave(t *testing.T) {
	for _, c := range []struct {
		name  string
		limit int64
		boxes int64
		want  int64
	}{
		{"a byte under the least beside one live box", keptBoxRoomBytes + minKeptBoxesBudget - 1, 1, 0},
		{"the least beside one live box", keptBoxRoomBytes + minKeptBoxesBudget, 1, minKeptBoxesBudget},
		{"the least beside two live boxes", 2*keptBoxRoomBytes + minKeptBoxesBudget, 2, minKeptBoxesBudget},
		{"a limit past the most", maxKeptBoxesBudget + 3*keptBoxRoomBytes, 1, maxKeptBoxesBudget},
		{"live boxes past the limit", 2 * keptBoxRoomBytes, 3, 0},
		{"live boxes whose room passes int64", math.MaxInt64, math.MaxInt32 * int64(math.MaxInt16), 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := keptBoxesBudgetOf(bytesQuantity(c.limit), c.boxes); got != c.want {
				t.Errorf("a limit of %d bytes beside %d live boxes keeps %d bytes, want %d", c.limit, c.boxes, got, c.want)
			}
		})
	}
}

// TestAnUnsetSandboxesLimitKeepsWhatItsDefaultLeaves renders a company whose
// class sets neither sandboxes limit, with one agent seat on the data pods at
// its default runs: the pod's volume is DefaultSandboxSizeLimit, which the
// operator mounts whatever the class leaves unset, so the budget is what that
// default leaves beside the seat's live boxes (20Gi less two boxes' 5 GiB,
// 10 GiB), never omitted for Crewlet's own 32 GiB default, which reads a disk
// the volume's limit is not.
//
// Mutation: treat an unset limit as no limit, or leave the budget unwritten
// when the class sets none, and the document differs.
func TestAnUnsetSandboxesLimitKeepsWhatItsDefaultLeaves(t *testing.T) {
	in := companyCaseNamed(t, "minimal-agent").input(t)
	if in.Class.Spec.Data.SandboxSizeLimit != nil || in.Class.Spec.SeatPools.Defaults.SandboxSizeLimit != nil {
		t.Fatal("the minimal-agent case's class sets a sandboxes limit; this test needs both unset")
	}
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	limit := resource.MustParse(DefaultSandboxSizeLimit)
	want := limit.Value() - defaultMaxConcurrentRuns*keptBoxRoomBytes
	if got, ok := keptBoxesBudgetIn(t, doc); !ok || got != want {
		t.Errorf("a class with no sandboxes limit keeps %d bytes of boxes (named: %t), want %d: %s less %d boxes of %d",
			got, ok, want, DefaultSandboxSizeLimit, defaultMaxConcurrentRuns, keptBoxRoomBytes)
	}
}

// keptBoxesBudgetIn is the document's providers.sandbox.local
// kept_boxes_max_bytes, and whether it names one.
func keptBoxesBudgetIn(t *testing.T, doc *Document) (int64, bool) {
	t.Helper()
	local, _ := sandboxOf(t, doc)["local"].(map[string]any)
	v, ok := local["kept_boxes_max_bytes"]
	if !ok {
		return 0, false
	}
	n, isNumber := v.(float64)
	if !isNumber {
		t.Fatalf("kept_boxes_max_bytes is %v (%T), want a number", v, v)
	}
	return int64(n), true
}

// TestTheDocumentKeepsBoxesWithinItsTightestPod renders the seat-pools company
// (cy on the data pods; bo in general, Shared at two pods; ana in isolated,
// PerSeat; dee in batch, parked at zero pods) and holds its one budget to the
// pod whose limit leaves its live boxes the least: each seat counted at its
// maxConcurrentRuns, every seat of a Shared pool on each of its pods, a seat
// still pinned to its old pods counted there, a pool parked at zero pods not
// at all. A seat at Auto that names a number is counted at it.
//
// Mutation: count a seat once whatever its maxConcurrentRuns, a Shared pool's
// seats spread over its pods, skip the held seats, count a parked pool, or
// leave a seat at Auto uncounted whatever it names, and a case fails.
func TestTheDocumentKeepsBoxesWithinItsTightestPod(t *testing.T) {
	const fay = "fay"
	room := func(boxes int64) *resource.Quantity {
		q := bytesQuantity(boxes*keptBoxRoomBytes + minKeptBoxesBudget)
		return &q
	}
	plenty := room(64)
	for _, c := range []struct {
		name         string
		data, seats  *resource.Quantity
		mutate       func(*Input)
		wantMoreThan bool
	}{
		{name: "the data pods' seat at its default runs", data: room(defaultMaxConcurrentRuns), seats: plenty},
		{
			name: "a seat at its own maxConcurrentRuns", data: room(3), seats: plenty,
			mutate: func(in *Input) { seatNamed(in, seatCy).Spec.Sandbox.MaxConcurrentRuns = 3 },
		},
		{
			name: "a seat at Auto that names a number", data: room(3), seats: plenty,
			mutate: func(in *Input) {
				box := &seatNamed(in, seatCy).Spec.Sandbox
				box.MaxConcurrentRuns, box.Concurrency = 3, v1alpha1.RunConcurrencyAuto
			},
		},
		{
			// bo and fay may both land on either of general's two pods.
			name: "every seat of a Shared pool on each of its pods", data: plenty, seats: room(2 * defaultMaxConcurrentRuns),
			mutate: func(in *Input) {
				f := seatNamed(in, seatBo).DeepCopy()
				f.Name = fay
				in.Seats = append(in.Seats, *f)
			},
		},
		{
			// bo still runs on ana's own pods while general's start.
			name: "a seat held on its old pods", data: plenty, seats: room(2 * defaultMaxConcurrentRuns),
			mutate: func(in *Input) {
				in.HeldPlacements = map[string]map[string]string{seatBo: {SeatLabel: seatAna}}
			},
		},
		{
			// dee's pool runs no pod, so the tightest is general's or ana's.
			name: "a pool parked at zero pods", data: plenty, seats: room(defaultMaxConcurrentRuns),
			mutate: func(in *Input) { seatNamed(in, seatDee).Spec.Sandbox.MaxConcurrentRuns = 64 },
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := companyCaseNamed(t, caseSeatPools).input(t)
			in.Class.Spec.Data.SandboxSizeLimit = c.data
			in.Class.Spec.SeatPools.Defaults.SandboxSizeLimit = c.seats
			if c.mutate != nil {
				c.mutate(in)
			}
			doc, err := Company(in)
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := keptBoxesBudgetIn(t, doc); !ok || got != minKeptBoxesBudget {
				t.Errorf("the document keeps %d bytes of boxes (named: %t), want %d", got, ok, minKeptBoxesBudget)
			}
		})
	}
}

// TestASeatNoNumberLimitsKeepsNoBox holds a company one of whose seats is at Auto
// and names no maxConcurrentRuns to a budget of 0 whatever its limits: Crewlet runs
// as many of that seat's boxes at once as its pod's memory and processors take, which
// no sandboxes volume is sure to hold beside kept ones. One whose pool runs no pod
// costs nothing.
//
// Mutation: count such a seat at the default of two, or at none, and this fails.
func TestASeatNoNumberLimitsKeepsNoBox(t *testing.T) {
	plenty := bytesQuantity(64 * keptBoxRoomBytes)
	for handle, keeps := range map[string]bool{seatCy: false, seatBo: false, seatDee: true} {
		in := companyCaseNamed(t, caseSeatPools).input(t)
		in.Class.Spec.Data.SandboxSizeLimit = &plenty
		in.Class.Spec.SeatPools.Defaults.SandboxSizeLimit = &plenty
		seatNamed(in, handle).Spec.Sandbox.Concurrency = v1alpha1.RunConcurrencyAuto
		doc, err := Company(in)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := keptBoxesBudgetIn(t, doc); !ok || (got > 0) != keeps {
			t.Errorf("with %s held to no number the document keeps %d bytes of boxes (named: %t), want some: %t",
				handle, got, ok, keeps)
		}
	}
}

// TestNoPodThatRunsASeatLeavesTheBudgetUnwritten holds a company none of whose
// pods runs a seat to no kept_boxes_max_bytes, which no box would read, while
// the same company with an agent seat on its data pods writes one.
//
// Mutation: write the budget with no seat, or skip the data pods' seats, and
// a case fails.
func TestNoPodThatRunsASeatLeavesTheBudgetUnwritten(t *testing.T) {
	in := companyCaseNamed(t, caseMinimal).input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := keptBoxesBudgetIn(t, doc); ok {
		t.Errorf("a company with no seat keeps %d bytes of boxes, want no kept_boxes_max_bytes", got)
	}

	seats := companyCaseNamed(t, caseSeatPools).input(t)
	seats.Company.Spec.Topology = v1alpha1.CompanyTopology{}
	for i := range seats.Seats {
		seats.Seats[i].Spec.Placement.Pool = ""
	}
	limit := bytesQuantity(int64(len(seats.Seats))*defaultMaxConcurrentRuns*keptBoxRoomBytes + minKeptBoxesBudget)
	seats.Class.Spec.Data.SandboxSizeLimit = &limit
	doc, err = Company(seats)
	if err != nil {
		t.Fatal(err)
	}
	// Every Seat but the person jane is an agent on the data pods, so the
	// limit holds one more seat's runs than they take.
	if got, ok := keptBoxesBudgetIn(t, doc); !ok || got != defaultMaxConcurrentRuns*keptBoxRoomBytes+minKeptBoxesBudget {
		t.Errorf("the data pods' agent seats keep %d bytes of boxes (named: %t), want %d", got, ok,
			defaultMaxConcurrentRuns*keptBoxRoomBytes+minKeptBoxesBudget)
	}
}
