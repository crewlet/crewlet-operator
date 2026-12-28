package render

import (
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

const testModuleSource = "ghcr.io/example/crewlet-pager"

// TestAModuleNamesItsRegistryAndAnAgentsScope covers the three fields the modules
// company leaves out, since the engine checks that one against a real node: a
// source would have it reach a registry, and only a module with a program of
// its own has a scope, or lets an agent work with the company's account.
func TestAModuleNamesItsRegistryAndAnAgentsScope(t *testing.T) {
	in := companyCaseNamed(t, caseModules).input(t)
	in.Company.Spec.Modules[0].Source = testModuleSource
	for i := range in.Seats {
		if parts := in.Seats[i].Spec.Integrations.Modules; len(parts) > 1 {
			parts[0].Scope, parts[0].Identity = []string{unitPlatform}, v1alpha1.ModuleIdentityCompany
		}
	}
	doc, err := Company(in)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Modules map[string]struct{ Source string }
		Roles   []struct {
			Integrations map[string]struct {
				Identity string
				Scope    []string
			}
		}
	}
	if err := yaml.Unmarshal(doc.YAML, &got); err != nil {
		t.Fatal(err)
	}
	if got.Modules[in.Company.Spec.Modules[0].Name].Source != testModuleSource {
		t.Errorf("modules = %+v, want the first one's source %s", got.Modules, testModuleSource)
	}
	var scopes [][]string
	var identities []string
	for _, r := range got.Roles {
		if s := r.Integrations[connectionPager].Scope; s != nil {
			scopes = append(scopes, s)
		}
		if is := r.Integrations[connectionPager].Identity; is != "" {
			identities = append(identities, is)
		}
	}
	if len(scopes) != 1 || len(scopes[0]) != 1 || scopes[0][0] != unitPlatform {
		t.Errorf("the seats' scopes at %s are %v, want %s for one of them", connectionPager, scopes, unitPlatform)
	}
	if len(identities) != 1 || identities[0] != "company" {
		t.Errorf("the seats' identities at %s are %q, want company for the one that names it", connectionPager, identities)
	}
}
