package render

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretref"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// caseBoxService is the company case whose class runs its boxes on a box
// service.
const caseBoxService = "box-service"

// The box service and the workload namespace the box service case names.
const (
	testBoxServiceNamespace = "crewlet-sandboxd"
	testBoxServiceName      = "crewlet-sandboxd"
	testWorkloadNamespace   = "co-solo"
)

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

// TestBoxServicePlacesEveryRunInTheRemoteCell holds the document of a company
// whose class names a box service to placing every run there: the remote
// cell as the default, the service at its Service's https address, the token
// as a reference to the Secret beside the engine, and no local backend, so
// no run can land on the engine pod.
//
// Mutation: keep the local backend beside the remote one, and the document
// differs.
func TestBoxServicePlacesEveryRunInTheRemoteCell(t *testing.T) {
	in := companyCaseNamed(t, caseBoxService).input(t)
	doc, err := Company(in)
	if err != nil {
		t.Fatalf("the render refuses the document: %v", err)
	}
	token := secretref.Key{Namespace: testWorkloadNamespace, Name: in.Company.Name + "-box-service", Key: BoxServiceTokenKey}
	want := sandboxDoc{DefaultRunIn: sandboxRemote, Remote: &remoteSandboxDoc{
		URL:   "https://" + testBoxServiceName + "." + testBoxServiceNamespace + ".svc:8443",
		Token: "${" + secretsync.StoreName(token) + "}",
	}}
	var wanted map[string]any
	if raw, err := json.Marshal(want); err != nil || json.Unmarshal(raw, &wanted) != nil {
		t.Fatal(err)
	}
	if got := sandboxOf(t, doc); !reflect.DeepEqual(got, wanted) {
		t.Errorf("the document's providers.sandbox is %v, want %v", got, wanted)
	}
	if !slices.Contains(doc.Refs, token) {
		t.Errorf("the document refers to %v, and not to the box service token %v, which the secret sync must push", doc.Refs, token)
	}

	in.Class.Spec.BoxService.Port = 9443
	doc, err = Company(in)
	if err != nil {
		t.Fatal(err)
	}
	if url, _ := flatten(t, doc.YAML)["providers.sandbox.remote.url"].(string); !strings.HasSuffix(url, ".svc:9443") {
		t.Errorf("the box service's url is %q, not on the class's port 9443", url)
	}
}

// TestBoxLimitsFillTheDefaults holds a class's box limits to its own values
// where it states them and to the defaults the API documents where not.
func TestBoxLimitsFillTheDefaults(t *testing.T) {
	got := BoxLimitsOf(&v1alpha1.BoxServiceSettings{})
	if got.CPU.String() != "1" || got.Memory.String() != "2Gi" || got.EphemeralStorage.String() != "10Gi" || got.MaxBoxes != 2 {
		t.Errorf("the defaults are %s CPU, %s, %s and %d boxes; the API documents 1, 2Gi, 10Gi and 2",
			got.CPU.String(), got.Memory.String(), got.EphemeralStorage.String(), got.MaxBoxes)
	}
	half := resource.MustParse("500m")
	got = BoxLimitsOf(&v1alpha1.BoxServiceSettings{Box: v1alpha1.BoxSize{CPU: &half}, MaxBoxesPerCompany: 5})
	if got.CPU.String() != "500m" || got.Memory.String() != "2Gi" || got.MaxBoxes != 5 {
		t.Errorf("a class's own values are %s CPU and %d boxes, want 500m and 5, and the default memory", got.CPU.String(), got.MaxBoxes)
	}
	half.Set(2)
	if got.CPU.String() != "500m" {
		t.Errorf("the limits share the class's quantity: changing it changed them to %s", got.CPU.String())
	}
}

// TestContractRemoteCell hands the engine the document of a company whose
// class names a box service without each key it writes under
// providers.sandbox, its remote backend and its default_run_in, which the
// engine must refuse: each is what places a run on the box service, so a case
// it took either way would hold nothing. The document whole is the box
// service case of TestContractCompany.
//
// Mutation: write the local backend in the remote one's place, and the
// engine takes the document without its default_run_in no longer.
func TestContractRemoteCell(t *testing.T) {
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)
	doc, err := Company(companyCaseNamed(t, caseBoxService).input(t))
	if err != nil {
		t.Fatalf("the render refuses the document: %v", err)
	}
	env := bootstrapEnv(tierA)
	for _, k := range doc.Refs {
		env[secretsync.StoreName(k)] = dummyCredential(k)
	}
	written := slices.Sorted(maps.Keys(sandboxOf(t, doc)))
	if len(written) != 2 {
		t.Fatalf("the document writes %v under providers.sandbox, want the remote backend and the default alone", written)
	}
	for _, key := range written {
		var without map[string]any
		if err := yaml.Unmarshal(doc.YAML, &without); err != nil {
			t.Fatal(err)
		}
		delete(without[keyProviders].(map[string]any)["sandbox"].(map[string]any), key)
		data, err := yaml.Marshal(without)
		if err != nil {
			t.Fatal(err)
		}
		got, stdout, stderr, _ := verdict(t, env, "-config", config, "-company", write(t, "without-"+key+".yaml", data))
		refused := slices.ContainsFunc(got.Problems, func(raw json.RawMessage) bool {
			var p struct{ Path string }
			return json.Unmarshal(raw, &p) == nil && strings.HasPrefix(p.Path, keyProviders+".")
		})
		if got.Valid || !refused {
			t.Errorf("crewlet validate took the document without providers.sandbox.%s, or refused it outside "+
				"providers:\n%s\n%s", key, stdout, stderr)
		}
	}
}

// TestExecutorRunsOnTheBoxService holds the statement on a seat of a company
// whose class names a box service to where the run is: a box the service
// makes in the company's boxes namespace, never the engine pod.
//
// Mutation: drop the box service branch of runsOn, and the statement names
// the data pod.
func TestExecutorRunsOnTheBoxService(t *testing.T) {
	got := ExecutorOf(companyCaseNamed(t, caseBoxService).input(t))["support"]
	want := "in a box that the box service " + testBoxServiceNamespace + "/" + testBoxServiceName +
		" makes in Company solo's boxes namespace"
	if !strings.Contains(got.Message, want) || strings.Contains(got.Message, "data pod") {
		t.Errorf("the seat's executor runs %q, want a statement saying it runs %q", got.Message, want)
	}
}
