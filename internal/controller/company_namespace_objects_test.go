package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// The kinds the specs list as a class's objects: the suite's own
// (testdata/objects), built-in ones the schema admits, and one nothing serves.
var (
	podPolicyGVK     = schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "PodPolicy"}
	configMapGVK     = corev1.SchemeGroupVersion.WithKind("ConfigMap")
	priorityClassGVK = schema.GroupVersionKind{Group: "scheduling.k8s.io", Version: "v1", Kind: "PriorityClass"}
	unservedGVK      = podPolicyGVK.GroupVersion().WithKind("Unserved")
)

// The names the specs give a class's objects, and a namespace one names.
const (
	policyName      = "tenant-egress"
	boxesObjectName = "boxes-egress"
	otherNamespace  = "elsewhere"
)

// objectOf is a class's object of kind gvk named name, changed by each of
// mutate.
func objectOf(gvk schema.GroupVersionKind, name string, mutate ...func(*unstructured.Unstructured)) crewletaiv1alpha1.NamespaceObject {
	obj := &unstructured.Unstructured{Object: map[string]any{}}
	obj.SetGroupVersionKind(gvk)
	obj.SetName(name)
	for _, m := range mutate {
		m(obj)
	}
	raw, err := obj.MarshalJSON()
	if err != nil {
		panic(err)
	}
	return crewletaiv1alpha1.NamespaceObject{Manifest: runtime.RawExtension{Raw: raw}}
}

// inOtherNamespace names a namespace, otherNamespace, in a class's object.
func inOtherNamespace(obj *unstructured.Unstructured) { obj.SetNamespace(otherNamespace) }

// refusedObjects is a client whose server refuses to apply any object a
// class lists, as for a manager not granted the rights to its kind.
type refusedObjects struct{ client.Client }

func (r refusedObjects) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	if u, ok := obj.(runtime.Unstructured); ok {
		gvk := u.GetObjectKind().GroupVersionKind()
		return apierrors.NewForbidden(schema.GroupResource{Group: gvk.Group, Resource: "podpolicies"}, boxesObjectName,
			errors.New("the manager may not patch it"))
	}
	return r.Client.Apply(ctx, obj, opts...)
}

// forbiddenLists is a reader whose server forbids listing one kind, as for a
// manager whose rights to it were taken away.
type forbiddenLists struct {
	client.Reader
	kind string
}

func (f forbiddenLists) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if list.GetObjectKind().GroupVersionKind().Kind == f.kind+"List" {
		return apierrors.NewForbidden(schema.GroupResource{Resource: strings.ToLower(f.kind) + "s"}, "",
			errors.New("the manager may not list them"))
	}
	return f.Reader.List(ctx, list, opts...)
}

// TestClassObjectsRefuseWhatTheSchemaCannotSee holds classObjects to the
// checks the API server cannot make of an embedded object: its namespace, a
// kind and name repeated in one namespace, and the kind's scope and existence,
// each reported where it is and only for the objects concerned.
func TestClassObjectsRefuseWhatTheSchemaCannotSee(t *testing.T) {
	t.Parallel()
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(podPolicyGVK, meta.RESTScopeNamespace)
	mapper.Add(configMapGVK, meta.RESTScopeNamespace)
	mapper.Add(priorityClassGVK, meta.RESTScopeRoot)
	class := func(workload, boxes []crewletaiv1alpha1.NamespaceObject) *crewletaiv1alpha1.EngineClass {
		c := &crewletaiv1alpha1.EngineClass{}
		c.Spec.Namespaces.Mode = crewletaiv1alpha1.CompanyNamespacesPerCompany
		c.Spec.Namespaces.PerCompany.Workload.Objects = workload
		c.Spec.Namespaces.PerCompany.Boxes.Objects = boxes
		return c
	}
	policy := objectOf(podPolicyGVK, policyName)

	objects, refusal, err := classObjects(mapper, class(
		[]crewletaiv1alpha1.NamespaceObject{policy, objectOf(configMapGVK, policyName)},
		[]crewletaiv1alpha1.NamespaceObject{policy},
	))
	if err != nil || len(refusal.findings) > 0 || len(objects) != 3 {
		t.Fatalf("a class of served namespaced objects: %d objects, %v, %v", len(objects), refusal.findings, err)
	}
	if got := kindsRecord(kindsOf(objects, crewletaiv1alpha1.NamespaceComponentWorkload)); got != "ConfigMap,PodPolicy.example.com" {
		t.Errorf("the workload namespace's kinds are recorded as %q", got)
	}

	big := objectOf(configMapGVK, policyName, func(obj *unstructured.Unstructured) {
		obj.Object["data"] = map[string]any{"large": strings.Repeat("x", maxManifestBytes)}
	})
	for _, c := range []struct {
		name    string
		object  crewletaiv1alpha1.NamespaceObject
		says    string
		unserve bool
	}{
		{"a namespace", objectOf(configMapGVK, policyName, inOtherNamespace),
			"objects[1] (ConfigMap " + policyName + ") names namespace " + otherNamespace, false},
		{"a repeated kind and name", objectOf(podPolicyGVK.GroupKind().WithVersion("v2"), policyName),
			"objects[1] (PodPolicy.example.com " + policyName + ") has the kind and name of objects[0]", false},
		{"a cluster-scoped kind", objectOf(priorityClassGVK, policyName),
			"objects[1] (PriorityClass.scheduling.k8s.io " + policyName + ") is of a cluster-scoped kind", false},
		{"an unserved kind", objectOf(unservedGVK, policyName),
			"objects[1] (Unserved.example.com " + policyName + ") is of a kind the cluster does not serve", true},
		{"a kind the operator keeps", objectOf(corev1.SchemeGroupVersion.WithKind("Secret"), policyName),
			"objects[1] (Secret " + policyName + ") is of a kind that runs pods, grants rights", false},
		{"owner references", objectOf(configMapGVK, policyName, func(obj *unstructured.Unstructured) {
			obj.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "v1", Kind: "ConfigMap", Name: "owner", UID: "1"}})
		}), "objects[1] (ConfigMap " + policyName + ") sets metadata.ownerReferences", false},
		{"finalizers and a status", objectOf(configMapGVK, policyName, func(obj *unstructured.Unstructured) {
			obj.SetFinalizers([]string{"example.com/hold"})
			obj.Object["status"] = map[string]any{"ready": true}
		}), "objects[1] (ConfigMap " + policyName + ") sets metadata.finalizers and status", false},
		{"too many bytes", big, fmt.Sprintf("objects[1] holds %d bytes", len(big.Manifest.Raw)), false},
		{"the box ceilings' name", objectOf(configMapGVK, boxLimitsName),
			"objects[1] (ConfigMap " + boxLimitsName + ") takes the name of a ConfigMap the operator keeps", false},
		{"the box shape's name", objectOf(configMapGVK, boxShapeName),
			"objects[1] (ConfigMap " + boxShapeName + ") takes the name of a ConfigMap the operator keeps", false},
	} {
		_, refusal, err := classObjects(mapper, class(nil, []crewletaiv1alpha1.NamespaceObject{policy, c.object}))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(refusal.findings) != 1 || !strings.Contains(refusal.findings[0], "namespaces.perCompany.boxes."+c.says) {
			t.Errorf("%s is refused with %q, want one finding saying %q", c.name, refusal.findings, c.says)
		}
		if refusal.unserved != c.unserve {
			t.Errorf("%s: unserved is %t", c.name, refusal.unserved)
		}
	}

	if _, refusal, err := classObjects(mapper, class([]crewletaiv1alpha1.NamespaceObject{objectOf(configMapGVK, boxLimitsName)}, nil)); len(refusal.findings) > 0 || err != nil {
		t.Errorf("the workload namespace may not hold a ConfigMap named %s: %v, %v", boxLimitsName, refusal.findings, err)
	}

	shared := class([]crewletaiv1alpha1.NamespaceObject{objectOf(corev1.SchemeGroupVersion.WithKind("Secret"), policyName)}, nil)
	shared.Spec.Namespaces.Mode = crewletaiv1alpha1.CompanyNamespacesShared
	if objects, refusal, err := classObjects(mapper, shared); len(objects) > 0 || len(refusal.findings) > 0 || err != nil {
		t.Errorf("a class without per-company namespaces has objects %v, %v, %v", objects, refusal.findings, err)
	}
}

// TestAppliedKindsReadTheRecord reads a namespace's record of kinds back as
// kindsRecord wrote it, and none from a namespace without one.
func TestAppliedKindsReadTheRecord(t *testing.T) {
	t.Parallel()
	kinds := []schema.GroupKind{{Kind: "ConfigMap"}, {Group: "example.com", Kind: "PodPolicy"}}
	ns := &corev1.Namespace{Annotations: map[string]string{appliedKindsAnnotation: kindsRecord(kinds)}}
	if got := appliedKinds(ns); len(got) != 2 || got[0] != kinds[0] || got[1] != kinds[1] {
		t.Errorf("the record %q reads back as %v", kindsRecord(kinds), got)
	}
	if got := appliedKinds(&corev1.Namespace{}); len(got) != 0 {
		t.Errorf("a namespace without a record names %v", got)
	}
	// A record somebody else wrote never names a kind the operator keeps.
	forged := &corev1.Namespace{Annotations: map[string]string{
		appliedKindsAnnotation: "NetworkPolicy.networking.k8s.io,ServiceAccount,ResourceQuota,PodPolicy.example.com",
	}}
	if got := appliedKinds(forged); len(got) != 1 || got[0] != kinds[1] {
		t.Errorf("a record naming the operator's own kinds reads as %v, want only %v", got, kinds[1])
	}
	if got := namespaceAnnotations(&corev1.Namespace{}, nil); got != nil {
		t.Errorf("a namespace that never held an object is annotated %v", got)
	}
	if got := namespaceAnnotations(ns, nil); got[appliedKindsAnnotation] != "" || len(got) != 1 {
		t.Errorf("a namespace whose objects all went is annotated %v, want an empty record", got)
	}
}
