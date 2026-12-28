package crd_test

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestEngineClassSettings: a class gives the engine a setting by a name the API
// has decided a platform may give, once each. That the engine takes every one
// of those names is internal/render's contract test.
func TestEngineClassSettings(t *testing.T) {
	const level = "logging.level"
	settings := func(nameThenValue ...string) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) {
			for i := 0; i < len(nameThenValue); i += 2 {
				c.Spec.Engine.Settings = append(c.Spec.Engine.Settings, v1.EngineSetting{
					Name:  v1.EngineSettingName(nameThenValue[i]),
					Value: &v1.EngineConfigValue{Raw: []byte(nameThenValue[i+1])},
				})
			}
		}
	}
	turns := func(n int32) func(*v1.EngineClass) {
		return func(c *v1.EngineClass) { c.Spec.Data.MaxConcurrentTurns = n }
	}
	runCreateCases(t, engineClass, []createCase[*v1.EngineClass]{
		{
			name:   "a string, a number and a boolean are accepted",
			mutate: settings(level, `"debug"`, "store.busy_timeout_seconds", `7.5`, "stream.debug", `true`),
		},
		{
			name:   "one the operator writes is refused",
			mutate: settings("logging.format", `"text"`),
			want:   `spec.engine.settings[0].name: Unsupported value: "logging.format"`,
		},
		{
			name:   "one another field gives is refused",
			mutate: settings("node.max_concurrent", `4`),
			want:   `spec.engine.settings[0].name: Unsupported value: "node.max_concurrent"`,
		},
		{
			name:   "one that takes a procedure is refused",
			mutate: settings("coordination.lease_ttl_seconds", `60`),
			want:   `spec.engine.settings[0].name: Unsupported value: "coordination.lease_ttl_seconds"`,
		},
		{
			name:   "one that a company sets for all of its pods at once is refused",
			mutate: settings("stream.event_retention_hours", `48`),
			want:   `spec.engine.settings[0].name: Unsupported value: "stream.event_retention_hours"`,
		},
		{
			name:   "one given twice is refused",
			mutate: settings(level, `"debug"`, level, `"info"`),
			want:   msgDuplicate,
		},
		{name: "a data pod's turns are accepted", mutate: turns(12)},
		{name: "fewer turns than one are refused", mutate: turns(-1), want: msgBelowOne},
	})
}

// TestAnEngineValueIsNeverMissing: the operator reads the value of every engine
// setting and of every engineConfig entry, so neither is stored without one, a
// null included.
func TestAnEngineValueIsNeverMissing(t *testing.T) {
	namespace := newNamespace(t)
	for _, list := range []struct {
		kind string
		in   client.Object
		path string
		name string
	}{
		{kindEngineClass, engineClass("", namespacePrefix(namespace)+"-value"), "spec.engine.settings", "logging.level"},
		{kindCompany, company(namespace, "value"), "spec.engineConfig", "scheduling"},
	} {
		for given, entry := range map[string]map[string]any{
			"no value": {},
			"a null":   {"value": nil},
		} {
			t.Run(list.kind+", "+given, func(t *testing.T) {
				entry["name"] = list.name
				content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(list.in)
				if err != nil {
					t.Fatal(err)
				}
				if err := unstructured.SetNestedSlice(content, []any{entry}, strings.Split(list.path, ".")...); err != nil {
					t.Fatal(err)
				}
				obj := &unstructured.Unstructured{Object: content}
				obj.SetGroupVersionKind(v1.GroupVersion.WithKind(list.kind))
				expect(t, k8sClient.Create(ctx, obj), list.path+"[0].value: Required value")
			})
		}
	}
}
