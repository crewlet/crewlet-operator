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

// EVERY GOOGLE CLOUD LEVEL A SEAT MAY NAME MAPS ONTO THE ENGINE'S, and unset
// onto nothing, which the engine reads as viewer.
func TestEveryGoogleCloudLevelMapsOntoTheEngines(t *testing.T) {
	t.Parallel()
	for level, want := range map[v1alpha1.GoogleCloudLevel]string{
		v1alpha1.GoogleCloudLevelViewer: "viewer", v1alpha1.GoogleCloudLevelOperator: "operator",
		v1alpha1.GoogleCloudLevelAdminister: "administer", "": "",
	} {
		if got := googleCloudLevel(level); got != want {
			t.Errorf("level %q renders %q, want %q", level, got, want)
		}
	}
}
