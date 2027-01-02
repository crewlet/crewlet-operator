package crd_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/crewlet/crewlet-operator/internal/render"
)

// catalogAddresses are the spec.modules.catalog values
// TestModulesFollowTheEngine offers the API servers and the engine: none, an
// address with and without a port and a version, each part a registry refuses,
// and the longest repository and its neighbour.
var catalogAddresses = []string{
	"none",
	"ghcr.io/crewlet/hublet/catalog",
	"registry.example.com:5000/platform/modules:2026-12",
	"registry.example.com/" + strings.Repeat("a", 255),
	"registry.example.com/" + strings.Repeat("a", 256),
	"registry.example.com/" + strings.Repeat("a", 255) + ":" + strings.Repeat("v", 128),
	"registry.example.com/modules:" + strings.Repeat("v", 129),
	"registry.example.com",
	"registry/platform/modules",
	"localhost:5000/modules",
	"https://registry.example.com/platform/modules",
	"registry.example.com/Platform/modules",
	"registry.example.com/platform//modules",
	"registry.example.com/platform/modules:",
	"registry.example.com/platform/modules@sha256:" + strings.Repeat("0", 64),
	"registry.example.com/${REGISTRY_TOKEN}",
	"None",
}

// TestModulesFollowTheEngine holds the API's verdict on an EngineClass's
// spec.modules to `crewlet validate`'s on the crewlet.yaml the render writes
// for it, both ways: an address the engine refuses would crash-loop every data
// pod of the class.
func TestModulesFollowTheEngine(t *testing.T) {
	prefix := strings.ToLower(namespacePrefix(newNamespace(t)))
	for i, catalog := range catalogAddresses {
		t.Run(fmt.Sprintf("%02d", i), func(t *testing.T) {
			class := engineClass("", fmt.Sprintf("%s-modules-%02d", prefix, i))
			class.Spec.Modules.Catalog = catalog
			in := bootstrapInput()
			in.Class = class
			doc, err := render.Bootstrap(in)
			if err != nil {
				t.Fatal(err)
			}
			problems, out := validate(t, doc.YAML)
			for _, p := range problems {
				if p != "modules.catalog" {
					t.Fatalf("crewlet validate refused the Tier A at %s, not only at modules.catalog:\n%s", p, out)
				}
			}
			for _, a := range admissions(t, class) {
				if engine := len(problems) == 0; a.admitted != engine {
					t.Errorf("%s admits %q: %v; crewlet validate takes the crewlet.yaml the render writes for it: %v\n%s",
						a.server, catalog, a.admitted, engine, out)
				}
			}
		})
	}
}
