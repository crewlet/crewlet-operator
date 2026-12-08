package chart_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// objectsPolicy is the name the chart and the install guide's example give
// the policy over a class's object kinds, for release crewlet-operator.
const objectsPolicy = release + "-company-namespace-objects"

// policyKind is the kind of an admission policy.
const policyKind = "ValidatingAdmissionPolicy"

// yamlFence is a fenced YAML block of a Markdown page.
var yamlFence = regexp.MustCompile("(?s)```yaml\n(.*?)\n```")

// TestInstallGuideObjectsPolicyIsTheCharts holds the policy the install guide
// has kustomize users write for a class's object kinds to the one the chart
// renders for the same kind and manager: a rule changed in one and not the
// other would leave kustomize installs held to less.
func TestInstallGuideObjectsPolicyIsTheCharts(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "guides", "installing.md"))
	if err != nil {
		t.Fatal(err)
	}
	var example []byte
	for _, m := range yamlFence.FindAllSubmatch(page, -1) {
		if bytes.Contains(m[1], []byte("name: "+objectsPolicy)) {
			example = m[1]
		}
	}
	if example == nil {
		t.Fatalf("docs/guides/installing.md shows no policy named %s", objectsPolicy)
	}

	cmd := exec.CommandContext(ctx, helmBinary(), "template", release, filepath.Join("..", "..", "dist", "chart"),
		"--namespace", releaseNamespace,
		"--set", "companyNamespaces.enabled=true",
		"--set", ruleGroup+objectGroup,
		"--set", ruleResource+objectResource,
	)
	var rendered, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &rendered, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\n%s", err, stderr.String())
	}

	want, got := policyObjects(t, rendered.Bytes(), objectsPolicy), policyObjects(t, example, objectsPolicy)
	for _, kind := range []string{policyKind, policyKind + "Binding"} {
		if want[kind] == nil || got[kind] == nil {
			t.Errorf("%s %s: the chart renders %v, the guide shows %v",
				kind, objectsPolicy, want[kind] != nil, got[kind] != nil)
			continue
		}
		if !reflect.DeepEqual(got[kind]["spec"], want[kind]["spec"]) {
			t.Errorf("the guide's %s %s is not the chart's:\nguide %v\nchart %v",
				kind, objectsPolicy, got[kind]["spec"], want[kind]["spec"])
		}
	}
}

// policyObjects reads the objects named name, an admission policy and its
// binding, out of a stream of YAML documents, by kind.
func policyObjects(t *testing.T, data []byte, name string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	for {
		doc, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(doc)) == "" {
			continue
		}
		obj := &unstructured.Unstructured{}
		if err := utilyaml.Unmarshal(doc, &obj.Object); err != nil {
			t.Fatal(err)
		}
		if obj.GetName() == name {
			out[obj.GetKind()] = obj.Object
		}
	}
}
