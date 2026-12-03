package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// appliedKindsAnnotation records, on each namespace the operator created for
// a Company, the kinds of its class's objects it applied there (ADR-0011), as
// an ApplySet records its kinds on its parent: the class's list says what to
// keep, and this record what to look through for what it no longer lists.
const appliedKindsAnnotation = "crewlet.ai/applied-kinds"

// namespaceObject is one object a class applies in each company's workload
// or boxes namespace, decoded and checked.
type namespaceObject struct {
	component string
	object    *unstructured.Unstructured
}

// objectRefusal is what is wrong with a class's objects: a sentence for each
// object refused, and whether one of them is of a kind the cluster does not
// serve yet, which installing its definition can change.
type objectRefusal struct {
	findings []string
	unserved bool
}

// classObjects decodes the objects a class with namespaces mode PerCompany
// applies in each company's namespaces and checks what its schema cannot: that
// none names a namespace, that no two of one namespace share a kind and a name,
// and that each kind is served and namespaced. An error is the API server's.
func classObjects(mapper meta.RESTMapper, class *crewletaiv1alpha1.EngineClass) ([]namespaceObject, objectRefusal, error) {
	var refusal objectRefusal
	if class.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		return nil, refusal, nil
	}
	settings := &class.Spec.Namespaces.PerCompany
	var objects []namespaceObject
	for _, list := range []struct {
		component string
		objects   []crewletaiv1alpha1.NamespaceObject
	}{
		{crewletaiv1alpha1.NamespaceComponentWorkload, settings.Workload.Objects},
		{crewletaiv1alpha1.NamespaceComponentBoxes, settings.Boxes.Objects},
	} {
		seen := map[objectKey]int{}
		for i := range list.objects {
			at := fmt.Sprintf("object namespaces.perCompany.%s.objects[%d]", list.component, i)
			obj := &unstructured.Unstructured{}
			if err := obj.UnmarshalJSON(list.objects[i].Manifest.Raw); err != nil {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s is not an object the operator can read: %v", at, err))
				continue
			}
			gvk := obj.GroupVersionKind()
			at = fmt.Sprintf("%s (%s %s)", at, gvk.GroupKind(), obj.GetName())
			key := objectKey{kind: gvk.GroupKind(), name: obj.GetName()}
			if first, ok := seen[key]; ok {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s has the kind and name of objects[%d]", at, first))
				continue
			}
			seen[key] = i
			if namespace := obj.GetNamespace(); namespace != "" {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s names namespace %s: the operator puts it in each "+
					"company's namespace itself, so it names none", at, namespace))
				continue
			}
			if crewletaiv1alpha1.NamespaceObjectKindRefused(gvk.Group, gvk.Kind) {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s is of a kind that runs pods, grants rights, or "+
					"that the operator keeps in a company's namespaces itself", at))
				continue
			}
			mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
			switch {
			case meta.IsNoMatchError(err):
				refusal.unserved = true
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s is of a kind the cluster does not serve: "+
					"install its definition first", at))
				continue
			case err != nil:
				return nil, refusal, fmt.Errorf("finding the kind of %s: %w", at, err)
			case mapping.Scope.Name() != meta.RESTScopeNameNamespace:
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s is of a cluster-scoped kind, which no "+
					"company's namespace can hold", at))
				continue
			}
			objects = append(objects, namespaceObject{component: list.component, object: obj})
		}
	}
	return objects, refusal, nil
}

// objectKey is an object's kind and name within one namespace.
type objectKey struct {
	kind schema.GroupKind
	name string
}

// kindsOf are the kinds of the objects meant for one of a Company's
// namespaces, sorted and each once.
func kindsOf(objects []namespaceObject, component string) []schema.GroupKind {
	var kinds []schema.GroupKind
	for _, o := range objects {
		if kind := o.object.GroupVersionKind().GroupKind(); o.component == component && !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	slices.SortFunc(kinds, func(a, b schema.GroupKind) int { return strings.Compare(a.String(), b.String()) })
	return kinds
}

// appliedKinds are the kinds a namespace's record names, or none for a
// namespace not created yet.
func appliedKinds(ns *corev1.Namespace) []schema.GroupKind {
	if ns == nil {
		return nil
	}
	var kinds []schema.GroupKind
	for kind := range strings.SplitSeq(ns.Annotations[appliedKindsAnnotation], ",") {
		if kind != "" {
			kinds = append(kinds, schema.ParseGroupKind(kind))
		}
	}
	return kinds
}

// withKinds is kinds and more, sorted and each once.
func withKinds(kinds, more []schema.GroupKind) []schema.GroupKind {
	out := slices.Clone(kinds)
	for _, kind := range more {
		if !slices.Contains(out, kind) {
			out = append(out, kind)
		}
	}
	slices.SortFunc(out, func(a, b schema.GroupKind) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// kindsRecord is the appliedKindsAnnotation value naming kinds.
func kindsRecord(kinds []schema.GroupKind) string {
	names := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		names = append(names, kind.String())
	}
	return strings.Join(names, ",")
}

// namespaceAnnotations are the annotations the operator writes on one of a
// Company's namespaces: the record of kinds, once there has been one. Written
// even empty, since a namespace the operator created holds it as written by
// the create, which a later apply leaving it out would not remove.
func namespaceAnnotations(existing *corev1.Namespace, kinds []schema.GroupKind) map[string]string {
	recorded := false
	if existing != nil {
		_, recorded = existing.Annotations[appliedKindsAnnotation]
	}
	if !recorded && len(kinds) == 0 {
		return nil
	}
	return map[string]string{appliedKindsAnnotation: kindsRecord(kinds)}
}

// applyNamespaceObjects applies the class's objects meant for one of the
// Company's namespaces, with that namespace and the operator's labels over the
// object's own, which tie it to the Company as for every guard.
func (r *CompanyReconciler) applyNamespaceObjects(
	ctx context.Context, c *crewletaiv1alpha1.Company, objects []namespaceObject, namespace, component string,
) error {
	for _, o := range objects {
		if o.component != component {
			continue
		}
		obj := o.object.DeepCopy()
		obj.SetNamespace(namespace)
		// Fields the API server sets would make the apply refer to an object
		// of another namespace's history.
		obj.SetResourceVersion("")
		obj.SetUID("")
		obj.SetManagedFields(nil)
		labels := obj.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, guardLabels(c, component))
		obj.SetLabels(labels)
		err := r.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(FieldOwner), client.ForceOwnership)
		if err != nil {
			return fmt.Errorf("applying %s %s/%s: %w", obj.GroupVersionKind().GroupKind(), namespace, obj.GetName(), err)
		}
	}
	return nil
}

// pruneNamespaceObjects deletes, from one of the Company's namespaces, every
// object of kinds that the operator applied for the class and that the class
// no longer lists. Objects are found by the guard labels the operator gave
// them, through the API server: no cache holds kinds only a class names. A
// kind the cluster no longer serves has none left.
func (r *CompanyReconciler) pruneNamespaceObjects(
	ctx context.Context, c *crewletaiv1alpha1.Company, objects []namespaceObject, namespace, component string,
	kinds []schema.GroupKind,
) error {
	keep := map[objectKey]bool{}
	for _, o := range objects {
		if o.component == component {
			keep[objectKey{kind: o.object.GroupVersionKind().GroupKind(), name: o.object.GetName()}] = true
		}
	}
	for _, kind := range kinds {
		mapping, err := r.RESTMapper().RESTMapping(kind)
		if meta.IsNoMatchError(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("finding the kind %s: %w", kind, err)
		}
		gvk := mapping.GroupVersionKind
		list := &metav1.PartialObjectMetadataList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.APIReader.List(ctx, list, client.InNamespace(namespace), client.MatchingLabels(guardLabels(c, component))); err != nil {
			return fmt.Errorf("listing the %s objects of namespace %s: %w", kind, namespace, err)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			if keep[objectKey{kind: kind, name: obj.Name}] {
				continue
			}
			obj.SetGroupVersionKind(gvk)
			err := r.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationBackground))
			if err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("deleting %s %s/%s: %w", kind, namespace, obj.Name, err)
			}
		}
	}
	return nil
}

// objectsRefused is the NamespacesReady message of a Company whose class's
// objects are refused.
func objectsRefused(class *crewletaiv1alpha1.EngineClass, refusal objectRefusal) string {
	return bounded(fmt.Sprintf("EngineClass %s's objects for each company's namespaces are refused, so the operator "+
		"guards neither of this Company's namespaces and runs no engine for it until the class is corrected. %s",
		class.Name, sentences(refusal.findings)))
}
