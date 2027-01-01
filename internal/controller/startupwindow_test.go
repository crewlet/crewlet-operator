package controller

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// TestStartupSecondsFloorIsTheBootWindow holds the EngineClass's floor on
// data.startupSeconds, read from the generated CRD rather than restated, to
// the window the controller derives for a data pod's boot alone: a class may
// name no window shorter than the engine's own bounds on that boot, and the
// controller never derives one shorter.
func TestStartupSecondsFloorIsTheBootWindow(t *testing.T) {
	t.Parallel()
	path := filepath.Join("..", "..", "config", "crd", "bases", "crewlet.ai_engineclasses.yaml")
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(data, &crd); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Schema == nil {
		t.Fatalf("%s: want one version with a schema", path)
	}
	field := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["data"].Properties["startupSeconds"]
	if field.Minimum == nil {
		t.Fatalf("%s: spec.data.startupSeconds has no minimum", path)
	}
	if floor := int64(*field.Minimum); floor != dataPodBootWindow {
		t.Errorf("the API floors data.startupSeconds at %d, and a data pod's boot window is %d", floor, dataPodBootWindow)
	}
}

// TestStartupWindowFiguresAreTheControllers holds every hand-written comment
// and page that quotes a startup window the controller derives to the window
// it derives: nothing generates them from the constants, so a window the
// engine moves, and the constant with it, leaves each of them quoting the
// old figure until this fails.
func TestStartupWindowFiguresAreTheControllers(t *testing.T) {
	t.Parallel()
	for file, figures := range map[string][]int64{
		"api/v1alpha1/engineclass_types.go": {dataPodBootWindow},
		"docs/concepts/runtime.md":          {dataPodBootWindow, seatPodStartupSeconds},
		"docs/guides/troubleshooting.md":    {dataPodBootWindow},
	} {
		src, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(src), ",", "")
		for _, figure := range figures {
			if !regexp.MustCompile(`\b` + strconv.FormatInt(figure, 10) + `\b`).MatchString(text) {
				t.Errorf("%s does not quote %d seconds, a startup window the controller derives", file, figure)
			}
		}
	}
}
