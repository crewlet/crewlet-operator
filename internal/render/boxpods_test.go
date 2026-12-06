package render

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// caseBoxPods is the company case whose class has its engines start their
// boxes as pods. It is not one of companyCases: the engine the other
// contract tests run may not have the kubernetes cell, so
// TestContractKubernetesCell alone hands it to the engine.
const caseBoxPods = "box-pods"

// sandboxOf is the document's providers.sandbox.
func sandboxOf(t *testing.T, doc *Document) map[string]any {
	t.Helper()
	var tree struct {
		Providers struct {
			Sandbox map[string]any `json:"sandbox"`
		} `json:"providers"`
	}
	if err := yaml.Unmarshal(doc.YAML, &tree); err != nil {
		t.Fatal(err)
	}
	return tree.Providers.Sandbox
}

// TestBoxPodsPlaceEveryRunInTheKubernetesCell holds the document of a
// company whose class sets boxPods to placing every run in the kubernetes
// cell: the cell as the default, the Company's boxes namespace, the class's
// pod shape, a size in the units the engine reads with memory rounded down,
// and no local block, so no run can land on the engine pod. The executor
// statement says where the box runs, and a class without boxPods keeps the
// direct cell.
//
// Mutation: keep the local block beside the kubernetes one, or round a
// box's memory up, and the document differs.
func TestBoxPodsPlaceEveryRunInTheKubernetesCell(t *testing.T) {
	in := companyCase{name: caseBoxPods}.input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatalf("the render refuses the document: %v", err)
	}
	golden(t, filepath.Join("testdata", "company", caseBoxPods+".yaml"), doc.YAML)

	var want map[string]any
	if err := yaml.Unmarshal([]byte(`
default_run_in: kubernetes
kubernetes:
  namespace: co-solo-box
  image: registry.example.com/crewlet-box@sha256:3f1c9e2a4b5d6c7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e
  runtime_class: gvisor
  node_selector: {example.com/pool: boxes}
  tolerations:
  - {key: example.com/boxes, operator: Equal, value: "true", effect: NoSchedule}
  - {operator: Exists, effect: NoExecute}
  default_size: {cpu_millicores: 500, memory_mib: 1525}
  ceiling: {cpu_millicores: 2000, memory_mib: 4096}
  max_run_seconds: 7200
  finalizers: [meter.example.com/usage]
`), &want); err != nil {
		t.Fatal(err)
	}
	if got := sandboxOf(t, doc); !reflect.DeepEqual(got, want) {
		t.Errorf("the document's providers.sandbox is %v, want %v", got, want)
	}

	for seat, e := range ExecutorOf(in) {
		const says = "in a box pod the engine starts in Company solo's boxes namespace co-solo-box"
		if !strings.Contains(e.Message, says) {
			t.Errorf("the executor statement on %s does not say %q: %s", seat, says, e.Message)
		}
	}

	in.Class.Spec.BoxPods = v1alpha1.BoxPodsSettings{}
	doc, err = Company(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := sandboxOf(t, doc); got["default_run_in"] != sandboxDirect || got["kubernetes"] != nil || got["local"] == nil {
		t.Errorf("a class without boxPods places runs as %v, not on the engine pod alone", got)
	}
}

// TestContractKubernetesCell hands the box pods case's document to the real
// engine, which must take it with no problem and only the advisories every
// agent seat draws: the kubernetes block in its shape, and every run placed
// in the cell. The engine every other contract test runs gains the cell with
// the engine change this one follows; until then this test is the one that
// fails.
func TestContractKubernetesCell(t *testing.T) {
	in := companyCase{name: caseBoxPods}.input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	// The engine's own configuration does not depend on where its boxes
	// run, so the data pod's is the one every company contract test uses.
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	env := bootstrapEnv(tierA)
	for _, k := range doc.Refs {
		env[secretsync.StoreName(k)] = dummyCredential(k)
	}
	validate(t, env, []advisory{advisoryNoHumanSeat, advisoryHealthUnheld(firstRole), advisoryAuxiliaryModel(firstRole)},
		"-config", write(t, "crewlet.yaml", tierA.YAML), "-company", write(t, "company.yaml", doc.YAML))
}
