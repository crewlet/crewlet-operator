package crd_test

import (
	"os"
	"slices"
	"testing"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// shellNamesFile is the engine's file whose shellNames are the variables bash
// or dash keeps for itself, which its config refuses in every env a box is
// given.
const shellNamesFile = "internal/envref/envref.go"

// TestShellNamesFollowTheEngine holds the API's refusal of a variable a shell
// keeps for itself to Crewlet's: the names are the ones the engine's source
// lists, and in each env a box is given crewlet validate refuses those names
// and takes the ones beside them, as TestShellNamesValidation holds the API to.
func TestShellNamesFollowTheEngine(t *testing.T) {
	source, err := os.OpenRoot(enginetest.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	src, err := source.ReadFile(shellNamesFile)
	if err != nil {
		t.Fatal(err)
	}
	if engines := setOf(t, shellNamesFile, src, "shellNames"); !slices.Equal(engines, shellNames) {
		t.Errorf("the engine refuses %v, and the API's rules are tried with %v", engines, shellNames)
	}

	// One document giving every name in each place: each refusal names the
	// variable it refuses, at its own path.
	names := slices.Concat(shellNames, plainNames)
	in := sandboxCompany(setupStepWithEnv(names...), &v1.SeatSandbox{
		Env:   seatSandboxEnv(names...),
		Setup: setupStepWithEnv(names...),
	})
	in.LLMProviders[0].Spec.Env = providerEnv(names...)
	in.Company.Spec.LLM.UsePlatformProviders = new(true)
	in.Class.Spec.PlatformLLMProviders = []v1.PlatformLLMProvider{platformProviderWithEnv(names...)}
	refused := make([][]string, len(shellNamePlaces))
	for _, p := range validateProblems(t, in) {
		place, name, ok := envPlaceOf(shellNamePlaces, p.Segments)
		if !ok {
			t.Fatalf("crewlet validate refused the document elsewhere than this test expects (%s): %s",
				render.PathOf(p.Segments), p.Message)
		}
		refused[place] = append(refused[place], name)
	}
	want := slices.Sorted(slices.Values(shellNames))
	for i, place := range shellNamePlaces {
		slices.Sort(refused[i])
		if !slices.Equal(refused[i], want) {
			t.Errorf("in %s crewlet validate refuses %v, and the API %v", place.name, refused[i], want)
		}
	}
}
