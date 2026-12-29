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

// harnessSwitch is a setting of an LLMProvider that Crewlet turns on for some
// harnesses alone.
type harnessSwitch struct {
	// key is the entry's key for it, which Crewlet's refusal names.
	key string
	// rule finds the CEL rule that holds it to the harnesses Crewlet takes it
	// on, and captures its list of them.
	rule *regexp.Regexp
	set  func(*v1alpha1.LLMProviderSettings, *bool)
	// onUnset says the engine turns it on for an entry that names no key for it,
	// so that a provider that turns it off must say so.
	onUnset bool
}

var (
	workflowsSwitch = harnessSwitch{key: "workflows",
		rule: regexp.MustCompile(`!self\.workflows \|\| self\.harness in \[([^\]]*)\]`),
		set:  func(s *v1alpha1.LLMProviderSettings, on *bool) { s.Workflows = on }}
	autoModeSwitch = harnessSwitch{key: "auto_mode",
		rule: regexp.MustCompile(`!self\.autoMode \|\| self\.harness in \[([^\]]*)\]`),
		set:  func(s *v1alpha1.LLMProviderSettings, on *bool) { s.AutoMode = on }, onUnset: true}
)

// TestAProviderRendersItsSwitchesAsSet holds the entry's `workflows` and
// `auto_mode` to the provider's: no key at all where unset, so the engine's
// default holds; true where set true; and false where the engine would
// otherwise turn it on, or a provider that turns auto mode off would run in it.
//
// Mutations: drop either field from llmEntry, or render auto_mode as workflows
// is, only where true, and a case fails.
func TestAProviderRendersItsSwitchesAsSet(t *testing.T) {
	for _, sw := range []harnessSwitch{workflowsSwitch, autoModeSwitch} {
		for _, set := range []*bool{nil, new(false), new(true)} {
			var want any
			if set != nil && (*set || sw.onUnset) {
				want = *set
			}
			settings := v1alpha1.LLMProviderSettings{Harness: v1alpha1.HarnessClaudeCode, Model: probeModel}
			sw.set(&settings, set)
			raw, err := json.Marshal(llmEntry(&settings, "/state"))
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			if got := doc[sw.key]; got != want {
				t.Errorf("%s renders %s; want its %s to be %v", sw.key, raw, sw.key, want)
			}
		}
	}
}

// harnesses reads the harnesses the rule admits the setting for out of one
// generated CRD, as the API server will judge them: exactly one rule must be the
// setting's.
func (sw harnessSwitch) harnesses(t *testing.T, crd string) []v1alpha1.Harness {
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
				if m := sw.rule.FindStringSubmatch(rule); m != nil {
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
		t.Fatalf("%s carries %d %s rules, want one", crd, len(found), sw.key)
	}
	names := quotedList(found[0][1])
	out := make([]v1alpha1.Harness, 0, len(names))
	for _, name := range names {
		out = append(out, v1alpha1.Harness(name))
	}
	slices.Sort(out)
	return out
}

// followsTheEngine holds the API's list of harnesses the setting is admitted for
// to the engine's own verdict, harness by harness: a provider of each harness
// the API knows is rendered with it on, the API's own rule set aside, and handed
// to `crewlet validate`, which refuses the field, at providers.llm.<name>.<key>,
// on a harness it does not take it on. The rule must admit exactly the harnesses
// the engine takes, on an LLMProvider and on a platform provider alike: a
// harness Crewlet turns it on for fails here until the rule admits it.
func (sw harnessSwitch) followsTheEngine(t *testing.T) {
	t.Helper()
	admitted := sw.harnesses(t, "crewlet.ai_llmproviders.yaml")
	if platform := sw.harnesses(t, "crewlet.ai_engineclasses.yaml"); !slices.Equal(platform, admitted) {
		t.Errorf("a platform provider admits %s for %v, an LLMProvider for %v", sw.key, platform, admitted)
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
		settings := v1alpha1.LLMProviderSettings{Harness: harness, Model: probeModel}
		sw.set(&settings, new(true))
		in.LLMProviders = []v1alpha1.LLMProvider{{Spec: v1alpha1.LLMProviderSpec{
			CompanyRef:          v1alpha1.CompanyReference{Name: in.Company.Name},
			LLMProviderSettings: settings,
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
		if !strings.Contains(stdout, "providers.llm."+probeName+"."+sw.key) {
			takes = append(takes, harness)
		}
	}
	slices.Sort(takes)
	if !slices.Equal(takes, admitted) {
		t.Errorf("the engine takes %s for %v; the API admits it for %v", sw.key, takes, admitted)
	}
}

// TestContractWorkflowsFollowsTheEngine holds the harnesses workflows is
// admitted for to those Crewlet turns workflows on for.
func TestContractWorkflowsFollowsTheEngine(t *testing.T) { workflowsSwitch.followsTheEngine(t) }

// TestContractAutoModeFollowsTheEngine holds the harnesses autoMode is admitted
// for to those Crewlet turns an auto mode on for.
func TestContractAutoModeFollowsTheEngine(t *testing.T) { autoModeSwitch.followsTheEngine(t) }
