package controller

import (
	"cmp"
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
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

// modeUnchanged returns the Accepted=False condition of a Company whose
// engine ran under a class of the other namespaces mode, or nil. Running it
// in its new place would start a second engine on new volumes beside the
// first, and moving the data is not the operator's to decide.
func (r *CompanyReconciler) modeUnchanged(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*metav1.Condition, error) {
	perCompany := class.Spec.Namespaces.Mode == crewletaiv1alpha1.CompanyNamespacesPerCompany
	var ranElsewhere bool
	if perCompany {
		sts := &appsv1.StatefulSet{}
		err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: dataStatefulSetName(c)}, sts)
		switch {
		case err == nil:
			ranElsewhere = metav1.IsControlledBy(sts, c)
		case !apierrors.IsNotFound(err):
			return nil, fmt.Errorf("reading StatefulSet %s/%s: %w", c.Namespace, dataStatefulSetName(c), err)
		}
	} else {
		namespaces := &corev1.NamespaceList{}
		if err := r.APIReader.List(ctx, namespaces, client.MatchingLabels{
			managedByLabel: FieldOwner, crewletaiv1alpha1.CompanyUIDLabel: string(c.UID),
			componentLabel: crewletaiv1alpha1.NamespaceComponentWorkload,
		}); err != nil {
			return nil, fmt.Errorf("listing the namespaces of Company %s/%s: %w", c.Namespace, c.Name, err)
		}
		ranElsewhere = len(namespaces.Items) > 0
	}
	if !ranElsewhere {
		return nil, nil
	}
	where := "in the Company's namespace, under a class that creates none"
	if !perCompany {
		where = "in the workload namespace its earlier class created"
	}
	return &metav1.Condition{
		Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonNamespacesModeChanged,
		Message: fmt.Sprintf("EngineClass %s runs a company's engine in a different place than the one this Company's engine "+
			"ran in, %s; its engine and data stay there. Name a class of the same namespaces mode again, or delete the "+
			"Company and create it again under EngineClass %s.", class.Name, where, class.Name),
	}, nil
}
