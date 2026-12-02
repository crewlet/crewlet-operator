package controller

import (
	"context"
	"fmt"
	"maps"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// The objects the operator keeps in each namespace it creates for a Company
// (ADR-0009). Each namespace holds one Company's objects alone, so the names
// are fixed.
const (
	namespaceGuardName = "crewlet-company"
	defaultDenyName    = "crewlet-default-deny"
	boxesToEngineName  = "crewlet-boxes-to-engine"
	boxesPolicyName    = "crewlet-boxes"
	boxesNamespaceTail = "-box"
	componentLabel     = "app.kubernetes.io/component"
)

// podSecurityLabels hold every pod of a namespace the operator creates to the
// restricted Pod Security Standard, at the cluster's newest version of it.
var podSecurityLabels = map[string]string{
	"pod-security.kubernetes.io/enforce":         podSecurityLevel,
	"pod-security.kubernetes.io/enforce-version": podSecurityVersion,
	"pod-security.kubernetes.io/audit":           podSecurityLevel,
	"pod-security.kubernetes.io/audit-version":   podSecurityVersion,
	"pod-security.kubernetes.io/warn":            podSecurityLevel,
	"pod-security.kubernetes.io/warn-version":    podSecurityVersion,
}

const (
	podSecurityLevel   = "restricted"
	podSecurityVersion = "latest"
)

// companyNamespaceNames are the workload and boxes namespaces a class with
// namespaces mode PerCompany gives a Company.
func companyNamespaceNames(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (workload, boxes string) {
	workload = class.Spec.Namespaces.PerCompany.NamePrefix + c.Name
	return workload, workload + boxesNamespaceTail
}

// namespacedLabels are the labels of everything the operator creates for a
// Company outside its namespace: an owner reference cannot cross namespaces,
// so these labels are how the operator finds them again.
func namespacedLabels(c *crewletaiv1alpha1.Company, component string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":                crewletLabelValue,
		"app.kubernetes.io/part-of":             crewletLabelValue,
		managedByLabel:                          FieldOwner,
		componentLabel:                          component,
		crewletaiv1alpha1.CompanyLabel:          c.Name,
		crewletaiv1alpha1.CompanyNamespaceLabel: c.Namespace,
	}
}

const crewletLabelValue = "crewlet"

// isCompanyNamespace reports whether a namespace is the one of component the
// operator created for the Company. Any other namespace of the name is never
// adopted: a Company cannot take over a namespace by naming it.
func isCompanyNamespace(ns client.Object, c *crewletaiv1alpha1.Company, component string) bool {
	l := ns.GetLabels()
	return l[managedByLabel] == FieldOwner && l[componentLabel] == component &&
		l[crewletaiv1alpha1.CompanyLabel] == c.Name && l[crewletaiv1alpha1.CompanyNamespaceLabel] == c.Namespace
}

// reconcileNamespaces creates the Company's workload and boxes namespaces
// when its class asks for them, keeps their guards, and reports both on
// status.namespaces and NamespacesReady. Under any other mode it reports
// neither; namespaces created earlier stay until the Company is deleted.
func (r *CompanyReconciler) reconcileNamespaces(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) error {
	if class.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)
		c.Status.Namespaces = crewletaiv1alpha1.CompanyNamespacesStatus{}
		return nil
	}
	settings := &class.Spec.Namespaces.PerCompany
	workload, boxes := companyNamespaceNames(c, class)
	condition := metav1.Condition{
		Type:               crewletaiv1alpha1.ConditionNamespacesReady,
		ObservedGeneration: c.Generation,
	}
	for _, ns := range []struct{ name, component string }{
		{workload, crewletaiv1alpha1.NamespaceComponentWorkload},
		{boxes, crewletaiv1alpha1.NamespaceComponentBoxes},
	} {
		refused, err := r.applyNamespace(ctx, c, settings, ns.name, ns.component)
		if err != nil {
			return err
		}
		if refused != nil {
			condition.Status, condition.Reason, condition.Message = metav1.ConditionFalse, refused.Reason, refused.Message
			meta.SetStatusCondition(&c.Status.Conditions, condition)
			c.Status.Namespaces = crewletaiv1alpha1.CompanyNamespacesStatus{}
			return nil
		}
	}

	boxEgress := &settings.Boxes.Egress
	if len(boxEgress.ExceptCIDRs) == 0 && len(boxEgress.To) == 0 {
		boxEgress = &class.Spec.NetworkPolicy.Egress
	}
	objects := []runtime.ApplyConfiguration{
		guardQuota(c, workload, crewletaiv1alpha1.NamespaceComponentWorkload, settings.Workload.Quota),
		guardLimits(c, workload, crewletaiv1alpha1.NamespaceComponentWorkload, &settings.Workload.Containers),
		defaultDeny(c, workload),
		boxesToEngine(c, workload, boxes),
		guardQuota(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes, settings.Boxes.Quota),
		guardLimits(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes, &settings.Boxes.Containers),
		boxesPolicy(c, workload, boxes, boxEgress),
	}
	for _, obj := range objects {
		if err := r.Apply(ctx, obj, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
			return fmt.Errorf("applying a guard of Company %s/%s's namespaces: %w", c.Namespace, c.Name, err)
		}
	}

	condition.Status, condition.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonNamespacesGuarded
	condition.Message = fmt.Sprintf("Namespaces %s and %s exist with Pod Security restricted, their quota, limits and network rules.",
		workload, boxes)
	meta.SetStatusCondition(&c.Status.Conditions, condition)
	c.Status.Namespaces = crewletaiv1alpha1.CompanyNamespacesStatus{Workload: workload, Boxes: boxes}
	return nil
}

// applyNamespace creates or updates one of the Company's namespaces, or
// returns why it cannot: the name is another's, or still being deleted.
func (r *CompanyReconciler) applyNamespace(
	ctx context.Context, c *crewletaiv1alpha1.Company, settings *crewletaiv1alpha1.PerCompanyNamespaces, name, component string,
) (*metav1.Condition, error) {
	existing := &metav1.PartialObjectMetadata{}
	existing.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	err := r.Get(ctx, types.NamespacedName{Name: name}, existing)
	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		return nil, fmt.Errorf("reading Namespace %s: %w", name, err)
	case !isCompanyNamespace(existing, c, component):
		return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNamespaceTaken, Message: fmt.Sprintf(
			"Namespace %s exists and the operator did not create it for this Company's %s, so it is not used. "+
				"Delete it, or change the class's namespaces.perCompany.namePrefix.", name, component)}, nil
	case !existing.DeletionTimestamp.IsZero():
		return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNamespaceTerminating, Message: fmt.Sprintf(
			"Namespace %s is being deleted; the operator creates it again once it is gone.", name)}, nil
	}

	nsLabels := maps.Clone(settings.Labels)
	if nsLabels == nil {
		nsLabels = map[string]string{}
	}
	maps.Copy(nsLabels, podSecurityLabels)
	maps.Copy(nsLabels, namespacedLabels(c, component))
	ns := corev1ac.Namespace(name).WithLabels(nsLabels)
	if err := r.Apply(ctx, ns, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return nil, fmt.Errorf("applying Namespace %s: %w", name, err)
	}
	return nil, nil
}

// guardQuota is the ResourceQuota of one of the Company's namespaces.
func guardQuota(c *crewletaiv1alpha1.Company, namespace, component string, hard corev1.ResourceList) *corev1ac.ResourceQuotaApplyConfiguration {
	return corev1ac.ResourceQuota(namespaceGuardName, namespace).
		WithLabels(namespacedLabels(c, component)).
		WithSpec(corev1ac.ResourceQuotaSpec().WithHard(hard))
}

// guardLimits is the LimitRange of one of the Company's namespaces.
func guardLimits(
	c *crewletaiv1alpha1.Company, namespace, component string, limits *crewletaiv1alpha1.ContainerLimits,
) *corev1ac.LimitRangeApplyConfiguration {
	item := corev1ac.LimitRangeItem().WithType(corev1.LimitTypeContainer)
	if len(limits.Default) > 0 {
		item.WithDefault(limits.Default)
	}
	if len(limits.DefaultRequest) > 0 {
		item.WithDefaultRequest(limits.DefaultRequest)
	}
	if len(limits.Max) > 0 {
		item.WithMax(limits.Max)
	}
	return corev1ac.LimitRange(namespaceGuardName, namespace).
		WithLabels(namespacedLabels(c, component)).
		WithSpec(corev1ac.LimitRangeSpec().WithLimits(item))
}

// defaultDeny selects every pod of the workload namespace and admits
// nothing: what the engine's own policies (<c>-engine, <c>-broker, <c>-seats)
// and boxesToEngine do not admit is refused.
func defaultDeny(c *crewletaiv1alpha1.Company, workload string) *networkingv1ac.NetworkPolicyApplyConfiguration {
	return networkingv1ac.NetworkPolicy(defaultDenyName, workload).
		WithLabels(namespacedLabels(c, crewletaiv1alpha1.NamespaceComponentWorkload)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector()).
			WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
}

// boxesToEngine admits the Company's boxes to its data pods' public port,
// the one port a box reaches its engine on.
func boxesToEngine(c *crewletaiv1alpha1.Company, workload, boxes string) *networkingv1ac.NetworkPolicyApplyConfiguration {
	return networkingv1ac.NetworkPolicy(boxesToEngineName, workload).
		WithLabels(namespacedLabels(c, crewletaiv1alpha1.NamespaceComponentWorkload)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentData))).
			WithPolicyTypes(networkingv1.PolicyTypeIngress).
			WithIngress(networkingv1ac.NetworkPolicyIngressRule().
				WithPorts(tcpPort(render.PublicPort)).
				WithFrom(namespacesNamed(boxes))))
}

// boxesPolicy selects every pod of the boxes namespace: it admits no
// connection to them, and lets them reach DNS, their engine's public port
// and the egress path alone, never one another or the rest of the cluster.
func boxesPolicy(
	c *crewletaiv1alpha1.Company, workload, boxes string, egress *crewletaiv1alpha1.NetworkPolicyEgress,
) *networkingv1ac.NetworkPolicyApplyConfiguration {
	return networkingv1ac.NetworkPolicy(boxesPolicyName, boxes).
		WithLabels(namespacedLabels(c, crewletaiv1alpha1.NamespaceComponentBoxes)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector()).
			WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress).
			WithEgress(dnsEgress(),
				networkingv1ac.NetworkPolicyEgressRule().
					WithPorts(tcpPort(render.PublicPort)).
					WithTo(namespacesNamed(workload).
						WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentData))))).
			WithEgress(outsideEgress(egress)...))
}

// deleteCompanyNamespaces deletes the namespaces the operator created for a
// deleted Company, found by their labels whatever its class says now: the
// boxes namespace always, and the workload namespace under deletionPolicy
// Delete. Under Retain the workload namespace keeps what the Company's
// volumes need, for a Company created again with its name and namespace.
func (r *CompanyReconciler) deleteCompanyNamespaces(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	namespaces := &metav1.PartialObjectMetadataList{}
	namespaces.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("NamespaceList"))
	if err := r.List(ctx, namespaces, client.MatchingLabels{
		managedByLabel:                          FieldOwner,
		crewletaiv1alpha1.CompanyLabel:          c.Name,
		crewletaiv1alpha1.CompanyNamespaceLabel: c.Namespace,
	}); err != nil {
		return fmt.Errorf("listing the namespaces of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range namespaces.Items {
		ns := &namespaces.Items[i]
		keep := ns.Labels[componentLabel] == crewletaiv1alpha1.NamespaceComponentWorkload &&
			c.Spec.DeletionPolicy != crewletaiv1alpha1.DeletionPolicyDelete
		if keep || !ns.DeletionTimestamp.IsZero() {
			continue
		}
		if err := r.Delete(ctx, ns); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting Namespace %s: %w", ns.Name, err)
		}
	}
	return nil
}

// companyOfLabels maps an object the operator created outside a Company's
// namespace (a namespace, or a guard in one) to that Company.
func companyOfLabels(_ context.Context, obj client.Object) []reconcile.Request {
	l := obj.GetLabels()
	name, namespace := l[crewletaiv1alpha1.CompanyLabel], l[crewletaiv1alpha1.CompanyNamespaceLabel]
	if l[managedByLabel] != FieldOwner || name == "" || namespace == "" {
		return nil
	}
	return []reconcile.Request{{Namespace: namespace, Name: name}}
}
