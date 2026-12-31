package controller

import (
	"context"
	"encoding/json"
	"testing"

	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestThePreflightsDocumentIsYAML holds the document a preflight validates,
// which the engine served as JSON and reads as YAML, to the text it carries:
// the characters JSON takes as they are and YAML does not are escapes there.
func TestThePreflightsDocumentIsYAML(t *testing.T) {
	type company struct {
		Name    string `json:"name" yaml:"name"`
		Mission string `json:"mission" yaml:"mission"`
	}
	want := company{Name: "Acmé \U00004e16 \U0001f600", Mission: "a\u007fb\u0085c\u009fd\U0000fffee\U0000ffff \\ \" \n\t\U00002028"}
	document, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got company
	if err := yaml.Unmarshal(document, &got); err == nil && got == want {
		t.Fatal("the JSON reads as YAML as it is; the test proves nothing")
	}
	written, fits := jsonAsYAML(document, 6*len(document))
	if err := yaml.Unmarshal([]byte(written), &got); !fits || err != nil || got != want {
		t.Errorf("the preflight's document reads as %q, %v, want %q", got, err, want)
	}
}

// TestThePreflightReadsTheEnginesDocumentAsYAML holds what a preflight takes of
// the engine it asks to a document that reads as YAML, a character JSON alone
// takes as it is among its text.
func TestThePreflightReadsTheEnginesDocumentAsYAML(t *testing.T) {
	const mission = "a\u007fb"
	_, client := newStoreEngine(t, []byte("name: Acme\nmission: \"a\\x7fb\"\n"))
	r := &CompanyReconciler{Engines: fixedEngine{client: client}}
	document := r.activeDocument(context.Background(), &crewletaiv1alpha1.Company{}, &crewletaiv1alpha1.EngineClass{}, corev1.MaxSecretSize)
	var got struct {
		Mission string `yaml:"mission"`
	}
	if err := yaml.Unmarshal([]byte(document), &got); err != nil || got.Mission != mission {
		t.Errorf("activeDocument() = %q, which reads as the mission %q, %v, want %q", document, got.Mission, err, mission)
	}
}
