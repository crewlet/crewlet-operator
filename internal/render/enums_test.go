package render

import (
	"testing"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// EVERY WAY A SEAT MAY USE THE ROOM BELOW ITS CAP OF RUNS MAPS ONTO THE ENGINE'S,
// and unset onto nothing, which the engine reads as fixed.
func TestEveryRunConcurrencyMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for concurrency, want := range map[v1alpha1.RunConcurrency]string{
		v1alpha1.RunConcurrencyFixed: "fixed", v1alpha1.RunConcurrencyAuto: "auto", "": "",
	} {
		if got := runConcurrency(concurrency); got != want {
			t.Errorf("concurrency %q renders %q, want %q", concurrency, got, want)
		}
	}
}
