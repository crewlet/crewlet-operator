package render

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// janeAccount is the account the tests claim for the sample company's
// founder, on whichever surface.
const janeAccount = "jane.founder"

// TestContactKeysAreTheEngines holds the keys the render writes a contact
// under to the engine's schema of a role's contact, in both directions: a
// key Crewlet adds fails here until SeatContact has a field for it, or a
// reason not to beside this test, and a key it drops fails here rather than
// refusing every Human seat that sets the field.
func TestContactKeysAreTheEngines(t *testing.T) {
	schema := engineSchema(t, tierCompany)
	defs, _ := schema["$defs"].(map[string]any)
	role, _ := defs["Role"].(map[string]any)
	roleProperties, _ := role["properties"].(map[string]any)
	field, _ := roleProperties["contact"].(map[string]any)
	ref, _ := field["$ref"].(string)
	def, ok := defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
	if !ok {
		t.Fatalf("the engine's schema has no definition of a role's contact (Role.contact is %v)", field)
	}
	properties, _ := def["properties"].(map[string]any)
	engineKeys := slices.Sorted(maps.Keys(properties))

	keys := slices.Sorted(maps.Keys(contact(&v1alpha1.SeatContact{Accounts: []v1alpha1.SeatModuleAccount{{}}})))
	if !slices.Equal(keys, engineKeys) {
		t.Errorf("the engine's role contact has the keys %v; SeatContact writes %v", engineKeys, keys)
	}
}

// TestContractAModuleAccountIsOnePersons holds the accounts at modules to the
// engine: it takes one account at two connections, and refuses two seats' one
// at the same, which the render refuses first and names both seats of.
func TestContractAModuleAccountIsOnePersons(t *testing.T) {
	const founder, second = "founder", "second"
	in := companyCaseNamed(t, caseModules).input(t)
	e := enginetest.Start(t)
	addModules(t, e, in)
	twin := seat(in, founder).DeepCopy()
	twin.Name, twin.Spec.DisplayName = second, "Second"
	claimed := seat(in, founder).Spec.Contact.Accounts[0]
	twin.Spec.Contact.Accounts = []v1alpha1.SeatModuleAccount{{Connection: "pager_us", Account: claimed.Account}}
	in.Seats = append(in.Seats, *twin)

	doc, err := Company(in)
	if err != nil {
		t.Fatalf("one account at two connections is refused: %v", err)
	}
	client := e.Client()
	active := applyAndRead(t, client, engine.ApplyRequest{Document: doc.YAML, Summary: contractSummary, CreateOnly: true})

	var twice map[string]any
	if err := yaml.Unmarshal(doc.YAML, &twice); err != nil {
		t.Fatal(err)
	}
	roleIn(twice, second)["contact"] = map[string]any{contactModulesKey: map[string]any{claimed.Connection: claimed.Account}}
	written, err := yaml.Marshal(twice)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ApplyConfig(t.Context(), engine.ApplyRequest{Document: written, DryRun: true, IfMatch: active.RevisionID})
	verr, refused := errors.AsType[*engine.ValidationError](err)
	if !refused || !slices.ContainsFunc(verr.Problems, func(p engine.Problem) bool {
		return strings.HasSuffix(p.Path, ".contact.accounts."+claimed.Connection)
	}) {
		t.Errorf("the engine's dry run of two seats with one account answered %v, want a refusal at it", err)
	}

	seat(in, second).Spec.Contact.Accounts[0].Connection = claimed.Connection
	_, err = Company(in)
	var held []string
	for _, r := range RefErrors(err) {
		if r.Field == "spec.contact.accounts" && r.Reason == v1alpha1.ReasonConflict {
			held = append(held, r.Name)
		}
	}
	if !slices.Equal(held, []string{founder, second}) {
		t.Errorf("the render refuses %v for the account both claim, want both seats: %v", held, err)
	}
}
