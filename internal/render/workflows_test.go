package render

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// TestAProviderRendersItsWorkflowsOnlyWhereSet holds the entry's `workflows` to
// the provider's: true where set true, and no key at all where unset or false,
// the engine's default, so a document of a provider that never turned them on
// is the one it was before the field.
//
// Mutation: drop the field from llmEntry, or render false, and a case fails.
func TestAProviderRendersItsWorkflowsOnlyWhereSet(t *testing.T) {
	for _, set := range []*bool{nil, new(false), new(true)} {
		on := set != nil && *set
		entry := llmEntry(&v1alpha1.LLMProviderSettings{Harness: v1alpha1.HarnessClaudeCode, Model: probeModel,
			Workflows: set}, "/state")
		raw, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		got, named := doc["workflows"]
		if named != on || on && got != true {
			t.Errorf("workflows written %v, on %v, renders %s; want `workflows: true` only where set true",
				set != nil, on, raw)
		}
	}
}

// workflowsRule finds the CEL rule that holds workflows to the harnesses whose
// workflows Crewlet turns on, and captures its list of them.
var workflowsRule = regexp.MustCompile(`!self\.workflows \|\| self\.harness in \[([^\]]*)\]`)

// workflowsHarnesses reads the harnesses the rule admits workflows for out of
// one generated CRD, as the API server will judge them: exactly one rule must
// be the workflows rule.
func workflowsHarnesses(t *testing.T, crd string) []v1alpha1.Harness {
	t.Helper()
	//nolint:gosec // G304: crd is one of the two CRD file names this file passes, under the module's own config.
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "crd", "bases", crd))
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var found [][]string
	var walk func(any)
	walk = func(node any) {
		switch v := node.(type) {
		case map[string]any:
			if rule, ok := v["rule"].(string); ok {
				if m := workflowsRule.FindStringSubmatch(rule); m != nil {
					found = append(found, m)
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(doc)
	if len(found) != 1 {
		t.Fatalf("%s carries %d workflows rules, want one", crd, len(found))
	}
	names := quotedList(found[0][1])
	out := make([]v1alpha1.Harness, 0, len(names))
	for _, name := range names {
		out = append(out, v1alpha1.Harness(name))
	}
	slices.Sort(out)
	return out
}

// TestContractWorkflowsFollowsTheEngine holds the API's list of harnesses
// workflows is admitted for to the engine's own verdict, harness by harness: a
// provider of each harness the API knows is rendered with workflows on, the
// API's own rule set aside, and handed to `crewlet validate`, which refuses the
// field, at providers.llm.<name>.workflows, on a harness whose workflows it
// does not turn on. The rule must admit exactly the harnesses the engine takes,
// on an LLMProvider and on a platform provider alike: a harness Crewlet turns
// on fails here until the rule admits it.
func TestContractWorkflowsFollowsTheEngine(t *testing.T) {
	admitted := workflowsHarnesses(t, "crewlet.ai_llmproviders.yaml")
	if platform := workflowsHarnesses(t, "crewlet.ai_engineclasses.yaml"); !slices.Equal(platform, admitted) {
		t.Errorf("a platform provider admits workflows for %v, an LLMProvider for %v", platform, admitted)
	}
	tierA, err := Bootstrap(bootstrapCases()[0].input(t))
	if err != nil {
		t.Fatal(err)
	}
	config := write(t, "crewlet.yaml", tierA.YAML)

	var takes []v1alpha1.Harness
	for _, harness := range []v1alpha1.Harness{
		v1alpha1.HarnessClaudeCode, v1alpha1.HarnessCodex, v1alpha1.HarnessQwenCode,
		v1alpha1.HarnessOpenCode, v1alpha1.HarnessCopilot, v1alpha1.HarnessGrok, v1alpha1.HarnessMuseCode,
		v1alpha1.HarnessKimiCode, v1alpha1.HarnessHermes, v1alpha1.HarnessPi, v1alpha1.HarnessAntigravityCLI,
	} {
		in := companyCaseNamed(t, "minimal").input(t)
		in.LLMProviders = []v1alpha1.LLMProvider{{Spec: v1alpha1.LLMProviderSpec{
			CompanyRef: v1alpha1.CompanyReference{Name: in.Company.Name},
			LLMProviderSettings: v1alpha1.LLMProviderSettings{
				Harness: harness, Model: probeModel, Workflows: new(true),
			},
		}}}
		in.LLMProviders[0].Name = probeName
		doc, err := Company(in)
		if err != nil {
			t.Fatalf("%s: %v", harness, err)
		}
		env := bootstrapEnv(tierA)
		for _, k := range doc.Refs {
			env[secretsync.StoreName(k)] = dummyCredential(k)
		}
		// A provider with no sign-in is refused as well, and a seat with no
		// round cap on it, so the verdict read here is the field's own:
		// whether a problem names it.
		_, stdout, _, _ := verdict(t, env, "-config", config, "-company", write(t, "company.yaml", doc.YAML))
		if !strings.Contains(stdout, "providers.llm."+probeName+".workflows") {
			takes = append(takes, harness)
		}
	}
	slices.Sort(takes)
	if !slices.Equal(takes, admitted) {
		t.Errorf("the engine takes workflows for %v; the API admits them for %v", takes, admitted)
	}
}
