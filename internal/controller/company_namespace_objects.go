package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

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

// maxManifestBytes is the most a class's object may hold, written as JSON:
// sixteen of them in each of two lists stay well inside what the API server
// stores of one EngineClass.
const maxManifestBytes = 16 << 10

// objectsResync is how soon a Company whose class lists objects is looked at
// again: the operator watches none of those kinds, so one somebody deleted or
// changed comes back within it.
const objectsResync = 5 * time.Minute

// objectsNotPruned is the reason of the Warning event on a Company whose
// namespace records a kind the class no longer lists and the manager may not
// list: its objects there, if any, are left as they are.
const objectsNotPruned = "ObjectsNotPruned"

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
			raw := list.objects[i].Manifest.Raw
			if len(raw) > maxManifestBytes {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s holds %d bytes, more than the %d the operator "+
					"applies", at, len(raw), maxManifestBytes))
				continue
			}
			obj := &unstructured.Unstructured{}
			if err := obj.UnmarshalJSON(raw); err != nil {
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
			// The schema cannot see inside the object: what would tie it to
			// another object or hold up its deletion, or a status nobody but
			// its controller writes, is refused here.
			if set := lifecycleFields(obj); len(set) > 0 {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s sets %s, which a class's object may not: the "+
					"operator ties it to the Company by its labels and deletes it with its namespace", at, strings.Join(set, " and ")))
				continue
			}
			if list.component == crewletaiv1alpha1.NamespaceComponentBoxes && gvk.Group == "" && gvk.Kind == "ConfigMap" &&
				slices.Contains([]string{boxLimitsName, boxShapeName}, obj.GetName()) {
				refusal.findings = append(refusal.findings, fmt.Sprintf("%s takes the name of a ConfigMap the operator "+
					"keeps in the boxes namespace: the company's box ceilings, or the shape every box pod must have", at))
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

// lifecycleFields are the fields of an object that a class may not set:
// owner references, finalizers and a status.
func lifecycleFields(obj *unstructured.Unstructured) []string {
	var set []string
	if len(obj.GetOwnerReferences()) > 0 {
		set = append(set, "metadata.ownerReferences")
	}
	if len(obj.GetFinalizers()) > 0 {
		set = append(set, "metadata.finalizers")
	}
	if _, ok := obj.Object["status"]; ok {
		set = append(set, "status")
	}
	return set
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
// namespace not created yet. A kind no class's object may be of is never
// read from it: the operator applies none, so it has none to prune.
func appliedKinds(ns *corev1.Namespace) []schema.GroupKind {
	if ns == nil {
		return nil
	}
	var kinds []schema.GroupKind
	for name := range strings.SplitSeq(ns.Annotations[appliedKindsAnnotation], ",") {
		kind := schema.ParseGroupKind(name)
		if name != "" && !crewletaiv1alpha1.NamespaceObjectKindRefused(kind.Group, kind.Kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// objectLabels are the labels the operator gives a class's object in one of
// the Company's namespaces: those of everything it keeps there, with a role of
// their own, by which alone it finds them to prune.
func objectLabels(c *crewletaiv1alpha1.Company, component string) map[string]string {
	labels := namespacedLabels(c, component)
	labels[crewletaiv1alpha1.RoleLabel] = crewletaiv1alpha1.RoleObject
	return labels
}

// appliedFor reports whether an object carries every label the operator gives
// a class's object of the Company in a namespace of the component.
func appliedFor(obj metav1.Object, c *crewletaiv1alpha1.Company, component string) bool {
	labels := obj.GetLabels()
	for k, v := range objectLabels(c, component) {
		if labels[k] != v {
			return false
		}
	}
	return true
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
// object's own. An object of the name that the operator did not apply is never
// adopted: it is returned, and nothing after it is applied.
func (r *CompanyReconciler) applyNamespaceObjects(
	ctx context.Context, c *crewletaiv1alpha1.Company, objects []namespaceObject, namespace, component string,
) ([]*unstructured.Unstructured, error) {
	var taken []*unstructured.Unstructured
	for _, o := range objects {
		if o.component != component {
			continue
		}
		obj := o.object.DeepCopy()
		obj.SetNamespace(namespace)
		existing := &metav1.PartialObjectMetadata{}
		existing.SetGroupVersionKind(obj.GroupVersionKind())
		err := r.APIReader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: obj.GetName()}, existing)
		switch {
		case err == nil && !appliedFor(existing, c, component):
			taken = append(taken, obj)
			continue
		case err != nil && !apierrors.IsNotFound(err):
			return nil, fmt.Errorf("reading %s %s/%s: %w", obj.GroupVersionKind().GroupKind(), namespace, obj.GetName(), err)
		}
		// Fields the API server sets would make the apply refer to an object
		// of another namespace's history.
		obj.SetResourceVersion("")
		obj.SetUID("")
		obj.SetManagedFields(nil)
		labels := obj.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, objectLabels(c, component))
		obj.SetLabels(labels)
		err = r.Apply(ctx, client.ApplyConfigurationFromUnstructured(obj), client.FieldOwner(FieldOwner), client.ForceOwnership)
		if err != nil {
			return nil, fmt.Errorf("applying %s %s/%s: %w", obj.GroupVersionKind().GroupKind(), namespace, obj.GetName(), err)
		}
	}
	return taken, nil
}

// pruneNamespaceObjects deletes, from one of the Company's namespaces, every
// object of the kinds recorded that the operator applied for the class and
// that the class no longer lists, found through the API server by the labels
// of a class's object alone. It returns the kinds whose objects it may not
// list, which stay recorded: one the class no longer lists is reported as a
// Warning event and holds nothing up. A kind the cluster no longer serves has
// none left.
func (r *CompanyReconciler) pruneNamespaceObjects(
	ctx context.Context, c *crewletaiv1alpha1.Company, objects []namespaceObject, namespace, component string,
	kinds []schema.GroupKind,
) ([]schema.GroupKind, error) {
	keep := map[objectKey]bool{}
	for _, o := range objects {
		if o.component == component {
			keep[objectKey{kind: o.object.GroupVersionKind().GroupKind(), name: o.object.GetName()}] = true
		}
	}
	wanted := kindsOf(objects, component)
	var unlisted []schema.GroupKind
	for _, kind := range kinds {
		mapping, err := r.RESTMapper().RESTMapping(kind)
		if meta.IsNoMatchError(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("finding the kind %s: %w", kind, err)
		}
		if mapping.Scope.Name() != meta.RESTScopeNameNamespace {
			// A list of a cluster-scoped kind ignores the namespace: a record
			// naming one would prune across the cluster. No class's object is.
			continue
		}
		gvk := mapping.GroupVersionKind
		list := &metav1.PartialObjectMetadataList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		err = r.APIReader.List(ctx, list, client.InNamespace(namespace), client.MatchingLabels(objectLabels(c, component)))
		if apierrors.IsForbidden(err) && !slices.Contains(wanted, kind) {
			unlisted = append(unlisted, kind)
			r.Recorder.Eventf(c, nil, corev1.EventTypeWarning, objectsNotPruned, "PruneObjects",
				"Namespace %s records objects of kind %s, which the class no longer lists and the manager may not list; "+
					"any left there stay. Grant it list and delete on the kind, or remove them.", namespace, kind)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("listing the %s objects of namespace %s: %w", kind, namespace, err)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			if keep[objectKey{kind: kind, name: obj.Name}] {
				continue
			}
			obj.SetGroupVersionKind(gvk)
			err := r.Delete(ctx, obj, client.Preconditions{UID: &obj.UID}, client.PropagationPolicy(metav1.DeletePropagationBackground))
			if err != nil && !apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("deleting %s %s/%s: %w", kind, namespace, obj.Name, err)
			}
		}
	}
	return unlisted, nil
}

// objectsRefused is the NamespacesReady message of a Company whose class's
// objects are refused. It names the class and where to read why, not the
// class's objects, which a tenant who reads the Company has no need of.
func objectsRefused(class *crewletaiv1alpha1.EngineClass, existing bool) string {
	held := "the operator creates neither of this Company's namespaces and runs no engine for it"
	if existing {
		held = "the operator keeps this Company's namespaces guarded with the class's other objects and prunes none, and " +
			"its engine runs on"
	}
	return fmt.Sprintf("EngineClass %s's objects for each company's namespaces are refused, so %s until the class is "+
		"corrected. The class's Accepted condition says which and why.", class.Name, held)
}

// objectNameTaken is the NamespacesReady message of a Company one of whose
// namespaces holds an object of a name its class's objects give, which the
// operator did not apply.
func objectNameTaken(taken []*unstructured.Unstructured) string {
	names := make([]string, 0, len(taken))
	for _, obj := range taken {
		names = append(names, fmt.Sprintf("%s %s/%s", obj.GroupVersionKind().GroupKind(), obj.GetNamespace(), obj.GetName()))
	}
	return fmt.Sprintf("%s exists and is not one the operator applied for this Company's class, which it never adopts. "+
		"The namespaces stay guarded with the class's other objects, and an engine that runs runs on; a new one is not "+
		"started. Delete that object, or have the platform rename the class's.", strings.Join(names, ", "))
}
