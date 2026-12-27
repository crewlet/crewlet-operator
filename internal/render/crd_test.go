package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// crdSchemas are the v1alpha1 schemas of the generated CRDs, by kind.
func crdSchemas(t *testing.T) map[string]*apiextensionsv1.JSONSchemaProps {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "config", "crd", "bases", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("the CRDs in config/crd/bases: %v", err)
	}
	schemas := map[string]*apiextensionsv1.JSONSchemaProps{}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		var crd apiextensionsv1.CustomResourceDefinition
		if err := yaml.Unmarshal(data, &crd); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, v := range crd.Spec.Versions {
			if v.Name == "v1alpha1" {
				schemas[crd.Spec.Names.Kind] = v.Schema.OpenAPIV3Schema
			}
		}
	}
	return schemas
}

// crdField is the schema of a field of the API, written with its kind first and
// `[]` after a list (EngineClass.spec.engine.settings[].name), or nil where the
// API has no such field.
func crdField(schemas map[string]*apiextensionsv1.JSONSchemaProps, field string) *apiextensionsv1.JSONSchemaProps {
	kind, path, _ := strings.Cut(field, ".")
	node, ok := schemas[kind]
	if !ok {
		return nil
	}
	for segment := range strings.SplitSeq(path, ".") {
		name, list := strings.CutSuffix(segment, "[]")
		child, ok := node.Properties[name]
		if !ok {
			return nil
		}
		node = &child
		if list {
			if node.Items == nil || node.Items.Schema == nil {
				return nil
			}
			node = node.Items.Schema
		}
	}
	return node
}
