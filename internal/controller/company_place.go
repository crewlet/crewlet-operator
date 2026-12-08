package controller

import (
	"cmp"
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// engineNamespace is where the operator runs a Company's engine and keeps
// everything it makes for it: the workload namespace it created for the
// Company under its class's namespaces mode PerCompany, which
// status.namespaces names, or else the Company's own namespace (ADR-0009).
// What a person writes for the Company (its Seats, Units, LLMProviders and
// the Secrets they reference) is read from the Company's namespace either way.
func engineNamespace(c *crewletaiv1alpha1.Company) string {
	return cmp.Or(c.Status.Namespaces.Workload, c.Namespace)
}

// runsElsewhere reports whether the Company's engine runs outside the
// Company's namespace, in the workload namespace the operator created for it.
func runsElsewhere(c *crewletaiv1alpha1.Company) bool {
	return engineNamespace(c) != c.Namespace
}

// ownerReferences are the owner references of an object the operator makes
// for a Company: the Company as its controller in the Company's namespace,
// and none in the workload namespace. An owner reference names an owner in
// the object's own namespace, and the garbage collector deletes an object
// whose owner it cannot find there; the workload namespace's labels tie its
// objects to the Company instead, and deleting the namespace deletes them.
func ownerReferences(c *crewletaiv1alpha1.Company) []*metav1ac.OwnerReferenceApplyConfiguration {
	if runsElsewhere(c) {
		return nil
	}
	return []*metav1ac.OwnerReferenceApplyConfiguration{ownerReference(c)}
}

// setController makes the Company the controller of a typed object in its own
// namespace; an object in the workload namespace gets none (ownerReferences).
func setController(c *crewletaiv1alpha1.Company, obj metav1.Object, scheme *runtime.Scheme) error {
	if obj.GetNamespace() != c.Namespace {
		return nil
	}
	return controllerutil.SetControllerReference(c, obj, scheme)
}

// controlledBy reports whether the operator made an object for the Company:
// in the Company's namespace by its controller reference, and in the
// workload namespace, which the operator created for this Company alone, by
// the labels it gave the object there.
func controlledBy(obj metav1.Object, c *crewletaiv1alpha1.Company) bool {
	if obj.GetNamespace() == c.Namespace {
		return metav1.IsControlledBy(obj, c)
	}
	l := obj.GetLabels()
	return obj.GetNamespace() == engineNamespace(c) && l[managedByLabel] == FieldOwner &&
		l[crewletaiv1alpha1.RoleLabel] == crewletaiv1alpha1.RoleEngine &&
		l[crewletaiv1alpha1.CompanyLabel] == c.Name && l[crewletaiv1alpha1.CompanyNamespaceLabel] == c.Namespace
}

// companyOf maps an object the operator made for a Company to that Company:
// by the Company namespace label an object in a workload namespace carries,
// else by the object's own namespace.
func companyOf(obj client.Object, company string) client.ObjectKey {
	namespace := obj.GetNamespace()
	if l := obj.GetLabels(); l[managedByLabel] == FieldOwner && l[crewletaiv1alpha1.CompanyNamespaceLabel] != "" {
		namespace = l[crewletaiv1alpha1.CompanyNamespaceLabel]
	}
	return client.ObjectKey{Namespace: namespace, Name: company}
}

// placeUnchanged returns the Accepted=False condition of a Company whose
// engine ran under a class of the other namespaces mode, or nil: in the
// Company's namespace under a class that now creates namespaces, or in a
// workload namespace under a class that creates none. Running it in the new
// place would start a second engine on a new keyring and new volumes beside
// the first, which keeps running unmanaged; moving the data is not the
// operator's to decide. A class of the same mode runs it where it ran: the
// Company keeps the namespaces it owns (keptNamespaceNames, ADR-0010), which
// status.namespaces holds (ownedNamespaces). Owned namespaces that name no
// one place (ambiguousNamespaces) refuse it whatever its class.
func (r *CompanyReconciler) placeUnchanged(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*metav1.Condition, error) {
	if c.Status.Namespaces != (crewletaiv1alpha1.CompanyNamespacesStatus{}) {
		namespaces, err := r.ownedNamespaceList(ctx, c)
		if err != nil {
			return nil, err
		}
		if why := ambiguousNamespaces(namespaces); why != "" {
			return &metav1.Condition{
				Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonNamespacesAmbiguous,
				Message: fmt.Sprintf("The namespaces of this Company do not name one place for its engine: %s. Its engine "+
					"is left as it is until an administrator takes %s off the namespaces that are not this Company's.",
					why, crewletaiv1alpha1.CompanyUIDLabel),
			}, nil
		}
	}
	perCompany := class.Spec.Namespaces.Mode == crewletaiv1alpha1.CompanyNamespacesPerCompany
	owned := c.Status.Namespaces.Workload
	refuse := func(why string) *metav1.Condition {
		return &metav1.Condition{
			Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonNamespacesModeChanged,
			Message: fmt.Sprintf("EngineClass %s would run this Company's engine elsewhere than where it ran, %s; its "+
				"engine and data stay there. Name a class of the namespaces mode it ran under, or delete the Company and "+
				"create it again under EngineClass %s.", class.Name, why, class.Name),
		}
	}
	switch {
	case !perCompany && owned != "":
		return refuse(fmt.Sprintf("in workload namespace %s, which this class creates none like", owned)), nil
	case perCompany && owned == "":
		sts := &appsv1.StatefulSet{}
		err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: dataStatefulSetName(c)}, sts)
		switch {
		case err == nil && metav1.IsControlledBy(sts, c):
			return refuse("in the Company's namespace, under a class that creates none"), nil
		case err != nil && !apierrors.IsNotFound(err):
			return nil, fmt.Errorf("reading StatefulSet %s/%s: %w", c.Namespace, dataStatefulSetName(c), err)
		}
	}
	return nil, nil
}

// deleteEngineObjectsButData deletes, from a deleted Company's workload
// namespace that deletionPolicy Retain keeps, every object of its engine but
// its volumes and the keyring that opens them: the routes, which hold its
// hostnames, the Services, network policies and disruption budgets, the
// preflight Jobs, the ServiceAccount, and the Secrets that hold the class's
// and the Company's values and the engine's tokens. In the Company's own
// namespace the garbage collector deletes them with the Company.
func (r *CompanyReconciler) deleteEngineObjectsButData(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	if !runsElsewhere(c) {
		return nil
	}
	kinds := []schema.GroupVersionKind{
		secretGVK, serviceGVK, serviceAccountGVK, networkPolicyGVK, podDisruptionBudgetGVK, ingressGVK, jobGVK,
	}
	if r.GatewayAPI {
		kinds = append(kinds, httpRouteGVK)
	}
	selector := client.MatchingLabels{
		managedByLabel:                          FieldOwner,
		crewletaiv1alpha1.RoleLabel:             crewletaiv1alpha1.RoleEngine,
		crewletaiv1alpha1.CompanyLabel:          c.Name,
		crewletaiv1alpha1.CompanyNamespaceLabel: c.Namespace,
	}
	for _, gvk := range kinds {
		list := &metav1.PartialObjectMetadataList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.APIReader.List(ctx, list, client.InNamespace(engineNamespace(c)), selector); err != nil {
			return fmt.Errorf("listing the %ss of Company %s/%s: %w", gvk.Kind, c.Namespace, c.Name, err)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			if gvk == secretGVK && obj.Name == keyringSecretName(c) {
				continue
			}
			obj.SetGroupVersionKind(gvk)
			err := r.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationBackground))
			if err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("deleting %s %s/%s: %w", gvk.Kind, obj.Namespace, obj.Name, err)
			}
		}
	}
	return nil
}
