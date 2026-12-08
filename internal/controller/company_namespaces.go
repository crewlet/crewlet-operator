package controller

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	klabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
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
	defaultSAName      = "default"
	boxesNamespaceTail = "-box"
	componentLabel     = "app.kubernetes.io/component"
	crewletLabelValue  = "crewlet"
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

// defaultDNSPeer is where a box reaches DNS when its class names no dns
// peers: the cluster resolver's pods, which CoreDNS and kube-dns both label
// k8s-app=kube-dns in kube-system.
var defaultDNSPeer = crewletaiv1alpha1.NetworkPolicyPeer{
	NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "kube-system"}},
	PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
}

// companyNamespaceNames are the workload and boxes namespaces of a Company
// under a class's namePrefix: <prefix><name> and <prefix><name>-box, within
// 63 characters because a prefix is at most 12 and a Company's name 47. No
// two Companies share one: a name ending in -box is refused (NameReserved),
// one name in several namespaces of a class goes to the oldest Company, and
// no PerCompany class's prefix starts another's (PrefixConflict).
func companyNamespaceNames(c *crewletaiv1alpha1.Company, prefix string) (workload, boxes string) {
	workload = prefix + c.Name
	return workload, workload + boxesNamespaceTail
}

// keptNamespaceNames are the names of the Company's namespaces: the ones it
// owns, whichever class created them, else the ones its class's prefix gives.
// A class change keeps them, since the engine and its volumes live there
// (ADR-0010); status.namespaces holds what it owns (ownedNamespaces).
func keptNamespaceNames(c *crewletaiv1alpha1.Company, prefix string) (workload, boxes string) {
	owned := c.Status.Namespaces
	if owned == (crewletaiv1alpha1.CompanyNamespacesStatus{}) {
		return companyNamespaceNames(c, prefix)
	}
	workload = cmp.Or(owned.Workload, strings.TrimSuffix(owned.Boxes, boxesNamespaceTail))
	return workload, cmp.Or(owned.Boxes, workload+boxesNamespaceTail)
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

// guardLabels are the labels of a guard the operator keeps in one of the
// Company's namespaces: never taken for one of the engine's objects
// (controlledBy), whatever its name.
func guardLabels(c *crewletaiv1alpha1.Company, component string) map[string]string {
	labels := namespacedLabels(c, component)
	labels[crewletaiv1alpha1.RoleLabel] = crewletaiv1alpha1.RoleGuard
	return labels
}

// namespaceLabels are the labels of one of the Company's namespaces: the
// class's, the Pod Security level, and the operator's own with the Company's
// UID, which only the operator may set (the manager-writes and
// company-namespace-labels admission policies).
func namespaceLabels(c *crewletaiv1alpha1.Company, component string, class map[string]string) map[string]string {
	labels := maps.Clone(class)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, podSecurityLabels)
	maps.Copy(labels, namespacedLabels(c, component))
	labels[crewletaiv1alpha1.CompanyUIDLabel] = string(c.UID)
	return labels
}

// companyNamespace is one of a Company's two namespaces, and what the API
// server holds under its name.
type companyNamespace struct {
	name, component string
	existing        *corev1.Namespace
	// resourceVersion is the namespace's after the operator last wrote it.
	resourceVersion string
	// kinds are the kinds of the class's objects it may hold, as recorded.
	kinds []schema.GroupKind
}

// writeNamespace creates one of the Company's namespaces, or applies its
// labels and its record of kinds at the resourceVersion the operator last saw,
// so that the write fails if the namespace changed since it was found to be the
// Company's. Its first write in a reconcile removes the labels the operator
// wrote by create that its class no longer gives (staleLabels).
func (r *CompanyReconciler) writeNamespace(
	ctx context.Context, c *crewletaiv1alpha1.Company, ns *companyNamespace, classLabels map[string]string,
	kinds []schema.GroupKind,
) error {
	labels := namespaceLabels(c, ns.component, classLabels)
	annotations := namespaceAnnotations(ns.existing, kinds)
	if ns.existing == nil && ns.resourceVersion == "" {
		// Create, not apply: an apply would take over a namespace that
		// appeared since the read, where a create fails.
		created := &corev1.Namespace{Name: ns.name, Labels: labels, Annotations: annotations}
		err := r.Create(ctx, created, client.FieldOwner(FieldOwner))
		if apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("namespace %s appeared while it was being created; it is checked again", ns.name)
		}
		if err != nil {
			return fmt.Errorf("creating Namespace %s: %w", ns.name, err)
		}
		ns.resourceVersion = created.ResourceVersion
		return nil
	}
	version := ns.resourceVersion
	if version == "" {
		stale, err := staleLabels(ns.existing, labels)
		if err != nil {
			return err
		}
		if len(stale) > 0 {
			kept := ns.existing.DeepCopy()
			for _, key := range stale {
				delete(kept.Labels, key)
			}
			lock := client.MergeFromWithOptions(ns.existing, client.MergeFromWithOptimisticLock{})
			if err := r.Patch(ctx, kept, lock, client.FieldOwner(FieldOwner)); err != nil {
				return fmt.Errorf("removing labels %s from Namespace %s: %w", strings.Join(stale, ", "), ns.name, err)
			}
			ns.existing = kept
		}
		version = ns.existing.ResourceVersion
	}
	apply := corev1ac.Namespace(ns.name).WithResourceVersion(version).WithLabels(labels)
	if annotations != nil {
		apply.WithAnnotations(annotations)
	}
	if err := r.Apply(ctx, apply, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return fmt.Errorf("applying Namespace %s: %w", ns.name, err)
	}
	if apply.ResourceVersion != nil {
		ns.resourceVersion = *apply.ResourceVersion
	}
	return nil
}

// reconcileNamespaces creates the Company's workload and boxes namespaces
// when its class asks for them, keeps their guards, and reports both on
// status.namespaces and NamespacesReady. Every read that decides whether a
// namespace is the Company's goes to the API server, never the cache, and a
// namespace is the Company's only if it carries the Company's UID. An error
// is reported on NamespacesReady before it is returned.
func (r *CompanyReconciler) reconcileNamespaces(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, held *boxBudgetJudgement,
) error {
	if class.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		// status.namespaces names what the Company owns (ownedNamespaces);
		// a class without the mode is refused while it owns any.
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)
		return nil
	}
	settings := &class.Spec.Namespaces.PerCompany
	workload, boxes := keptNamespaceNames(c, settings.NamePrefix)
	refuse := func(reason, message string) {
		meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
			Type: crewletaiv1alpha1.ConditionNamespacesReady, Status: metav1.ConditionFalse,
			Reason: reason, Message: message, ObservedGeneration: c.Generation,
		})
	}
	failed := func(err error) error {
		refuse(crewletaiv1alpha1.ReasonGuardsNotApplied, err.Error())
		return err
	}

	refused, err := r.namesFree(ctx, c, class)
	if err != nil {
		return failed(err)
	}
	if refused != nil {
		refuse(refused.Reason, refused.Message)
		return nil
	}

	// The class's objects are checked before either namespace is created, so
	// that no engine starts where a guard the class asks for is missing.
	objects, objectRefusal, err := classObjects(r.RESTMapper(), class)
	if err != nil {
		return failed(err)
	}
	objectsRefusedAll := len(objectRefusal.findings) > 0

	// Both names are checked before either is created, so a refusal never
	// leaves one namespace created and the other not.
	namespaces := []*companyNamespace{
		{name: workload, component: crewletaiv1alpha1.NamespaceComponentWorkload},
		{name: boxes, component: crewletaiv1alpha1.NamespaceComponentBoxes},
	}
	for _, ns := range namespaces {
		existing, refused, err := r.inspectNamespace(ctx, c, ns.name, ns.component)
		if err != nil {
			return failed(err)
		}
		if refused != nil {
			refuse(refused.Reason, refused.Message)
			return nil
		}
		ns.existing = existing
	}
	if objectsRefusedAll && (namespaces[0].existing == nil || namespaces[1].existing == nil) {
		refuse(crewletaiv1alpha1.ReasonObjectRefused, objectsRefused(class, false))
		return nil
	}

	for _, ns := range namespaces {
		// The kinds the namespace may hold objects of are recorded before
		// any is applied, so that a reconcile that stops halfway leaves none
		// that a later one would not look through to prune.
		ns.kinds = withKinds(appliedKinds(ns.existing), kindsOf(objects, ns.component))
		if err := r.writeNamespace(ctx, c, ns, settings.Labels, ns.kinds); err != nil {
			return failed(err)
		}
	}

	// Judged at the reconcile's start where the boxes namespace already was
	// (holdBoxBudget).
	judged := held
	if judged == nil || boxes != c.Status.Namespaces.Boxes {
		fresh, err := r.judgeBoxBudget(ctx, c, class, boxes)
		if err != nil {
			return failed(err)
		}
		judged = &fresh
	}
	budgetGuards, err := boxGuards(c, class, boxes, judged)
	if err != nil {
		return failed(err)
	}
	guards := append([]runtime.ApplyConfiguration{
		noTokenServiceAccount(c, workload, crewletaiv1alpha1.NamespaceComponentWorkload),
		guardQuota(c, workload, crewletaiv1alpha1.NamespaceComponentWorkload, settings.Workload.Quota),
		guardLimits(c, workload, crewletaiv1alpha1.NamespaceComponentWorkload, &settings.Workload.Containers),
		defaultDeny(c, workload, crewletaiv1alpha1.NamespaceComponentWorkload),
		boxesToEngine(c, workload, boxes),
		noTokenServiceAccount(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes),
		guardLimits(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes, boxesLimits(class)),
		defaultDeny(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes),
		boxesPolicy(c, workload, boxes, class, &settings.Boxes),
	}, budgetGuards...)
	for _, obj := range guards {
		if err := r.Apply(ctx, obj, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
			return failed(fmt.Errorf("applying a guard of the Company's namespaces: %w", err))
		}
	}
	var taken []*unstructured.Unstructured
	for _, ns := range namespaces {
		// An object whose name is taken is skipped alone: every other object
		// of the class is still applied in both namespaces.
		skipped, err := r.applyNamespaceObjects(ctx, c, objects, ns.name, ns.component)
		if err != nil {
			return failed(err)
		}
		taken = append(taken, skipped...)
		// A refused class may have dropped an object only because it is
		// refused: nothing is pruned until the class is accepted again.
		if objectsRefusedAll {
			continue
		}
		unlisted, err := r.pruneNamespaceObjects(ctx, c, objects, ns.name, ns.component, ns.kinds)
		if err != nil {
			return failed(err)
		}
		if desired := withKinds(kindsOf(objects, ns.component), unlisted); len(desired) < len(ns.kinds) {
			if err := r.writeNamespace(ctx, c, ns, settings.Labels, desired); err != nil {
				return failed(err)
			}
		}
	}
	c.Status.Namespaces = crewletaiv1alpha1.CompanyNamespacesStatus{Workload: workload, Boxes: boxes}
	if render.UsesBoxPods(class) {
		recordBoxBudget(c, judged)
	}
	switch {
	case len(taken) > 0:
		refuse(crewletaiv1alpha1.ReasonObjectNameTaken, objectNameTaken(taken))
		return nil
	case objectsRefusedAll:
		refuse(crewletaiv1alpha1.ReasonObjectRefused, objectsRefused(class, true))
		return nil
	}

	boxesRun := "its boxes run in the engine pod"
	if render.UsesBoxPods(class) {
		boxesRun = "it starts its boxes as pods in " + boxes
	}
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionNamespacesReady, Status: metav1.ConditionTrue,
		Reason: crewletaiv1alpha1.ReasonNamespacesGuarded, ObservedGeneration: c.Generation,
		Message: fmt.Sprintf("Namespaces %s and %s exist with Pod Security restricted, their quota, limits and network rules. "+
			"The engine runs in %s; %s.", workload, boxes, workload, boxesRun),
	})
	return nil
}

// reservedLabel matches the label keys a class's labels may not use, which
// the operator and Kubernetes set (the API server's kubernetes.io/metadata.name
// among them): never a class's label to take off.
var reservedLabel = regexp.MustCompile(`^(crewlet[.]ai|pod-security[.]kubernetes[.]io|app[.]kubernetes[.]io)/|(^|[.])(kubernetes[.]io|k8s[.]io)/`)

// staleLabels are the labels the operator wrote on a namespace other than by
// an apply, at its creation, that it no longer gives it and nobody else set:
// an apply removes only what it applied, so a label a class dropped, or one of
// a class the Company moved from (ADR-0010), would otherwise stay for good.
func staleLabels(ns *corev1.Namespace, want map[string]string) ([]string, error) {
	written, others := map[string]bool{}, map[string]bool{}
	for _, entry := range ns.ManagedFields {
		if entry.FieldsV1 == nil {
			continue
		}
		var fields struct {
			Metadata struct {
				Labels map[string]json.RawMessage `json:"f:labels"`
			} `json:"f:metadata"`
		}
		if err := json.Unmarshal(entry.FieldsV1.GetRawBytes(), &fields); err != nil {
			return nil, fmt.Errorf("reading the fields %s wrote on Namespace %s: %w", entry.Manager, ns.Name, err)
		}
		mine := entry.Manager == FieldOwner && entry.Operation != metav1.ManagedFieldsOperationApply
		for key := range fields.Metadata.Labels {
			label := strings.TrimPrefix(key, "f:")
			switch {
			case mine:
				written[label] = true
			case entry.Manager != FieldOwner:
				others[label] = true
			}
		}
	}
	var stale []string
	for label := range written {
		_, wanted := want[label]
		if _, has := ns.Labels[label]; has && !wanted && !others[label] && !reservedLabel.MatchString(label) {
			stale = append(stale, label)
		}
	}
	slices.Sort(stale)
	return stale, nil
}

// inspectNamespace reads the namespace of a name through the API server and
// says whether it is absent (nil, nil), the Company's (it, nil), or one the
// Company cannot use (nil, the reason). A namespace of the name that the
// operator did not create for this Company is never named in the refusal.
func (r *CompanyReconciler) inspectNamespace(
	ctx context.Context, c *crewletaiv1alpha1.Company, name, component string,
) (*corev1.Namespace, *metav1.Condition, error) {
	ns := &corev1.Namespace{}
	if err := r.APIReader.Get(ctx, types.NamespacedName{Name: name}, ns); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("reading Namespace %s: %w", name, err)
	}
	l := ns.Labels
	sameCompany := l[managedByLabel] == FieldOwner && l[componentLabel] == component &&
		l[crewletaiv1alpha1.CompanyLabel] == c.Name && l[crewletaiv1alpha1.CompanyNamespaceLabel] == c.Namespace
	switch {
	case !sameCompany:
		return nil, &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNamespaceTaken, Message: fmt.Sprintf(
			"The %s namespace's name is taken by a namespace the operator did not create for this Company, "+
				"which is never adopted. An administrator deletes that namespace for it to be created.", component)}, nil
	case !ns.DeletionTimestamp.IsZero():
		return nil, &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNamespaceTerminating, Message: terminating(ns)}, nil
	case l[crewletaiv1alpha1.CompanyUIDLabel] != string(c.UID):
		return nil, retained(c, name, component), nil
	}
	return ns, nil, nil
}

// terminating says since when a namespace has been deleted and what holds it.
func terminating(ns *corev1.Namespace) string {
	var message strings.Builder
	fmt.Fprintf(&message, "Namespace %s is being deleted, since %s; the operator creates it again once it is gone.",
		ns.Name, ns.DeletionTimestamp.UTC().Format(time.RFC3339))
	for _, condition := range ns.Status.Conditions {
		if condition.Status == corev1.ConditionTrue {
			fmt.Fprintf(&message, " %s: %s", condition.Type, ended(condition.Message))
		}
	}
	return message.String()
}

// noTokenServiceAccount keeps the namespace's default ServiceAccount from
// mounting a token into the pods that run as it.
func noTokenServiceAccount(c *crewletaiv1alpha1.Company, namespace, component string) *corev1ac.ServiceAccountApplyConfiguration {
	return corev1ac.ServiceAccount(defaultSAName, namespace).
		WithLabels(guardLabels(c, component)).
		WithAutomountServiceAccountToken(false)
}

// guardQuota is the ResourceQuota of one of the Company's namespaces.
func guardQuota(c *crewletaiv1alpha1.Company, namespace, component string, hard corev1.ResourceList) *corev1ac.ResourceQuotaApplyConfiguration {
	return corev1ac.ResourceQuota(namespaceGuardName, namespace).
		WithLabels(guardLabels(c, component)).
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
		WithLabels(guardLabels(c, component)).
		WithSpec(corev1ac.LimitRangeSpec().WithLimits(item))
}

// defaultDeny selects every pod of one of the Company's namespaces and admits
// nothing: whatever the other policies there do not admit is refused.
func defaultDeny(c *crewletaiv1alpha1.Company, namespace, component string) *networkingv1ac.NetworkPolicyApplyConfiguration {
	return networkingv1ac.NetworkPolicy(defaultDenyName, namespace).
		WithLabels(guardLabels(c, component)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector()).
			WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
}

// boxesToEngine admits the Company's boxes namespace to the public port of
// the data pods in its workload namespace, the one port a box reaches its
// engine on once boxes run in the boxes namespace.
func boxesToEngine(c *crewletaiv1alpha1.Company, workload, boxes string) *networkingv1ac.NetworkPolicyApplyConfiguration {
	return networkingv1ac.NetworkPolicy(boxesToEngineName, workload).
		WithLabels(guardLabels(c, crewletaiv1alpha1.NamespaceComponentWorkload)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentData))).
			WithPolicyTypes(networkingv1.PolicyTypeIngress).
			WithIngress(networkingv1ac.NetworkPolicyIngressRule().
				WithPorts(tcpPort(render.PublicPort)).
				WithFrom(namespacesNamed(boxes))))
}

// boxesPolicy lets the pods of the boxes namespace reach the cluster's DNS,
// their engine's public port in the workload namespace and boxEgress alone,
// never one another or the rest of the cluster. Under the class's box pods it
// admits the engine pods to them on the box port (boxesIngress); defaultDeny
// there admits nothing else to them.
func boxesPolicy(
	c *crewletaiv1alpha1.Company, workload, boxes string,
	engineClass *crewletaiv1alpha1.EngineClass, settings *crewletaiv1alpha1.BoxNamespaceGuards,
) *networkingv1ac.NetworkPolicyApplyConfiguration {
	class := &engineClass.Spec.NetworkPolicy.Egress
	dns := settings.DNS
	if len(dns) == 0 {
		dns = []crewletaiv1alpha1.NetworkPolicyPeer{defaultDNSPeer}
	}
	resolvers := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, len(dns))
	for i := range dns {
		resolvers = append(resolvers, peerOf(&dns[i]))
	}
	var apiServer []string
	if render.UsesBoxPods(engineClass) {
		apiServer = engineClass.Spec.BoxPods.APIServer.CIDRs
	}
	outside := boxEgress(class, &settings.Egress, apiServer)
	egress := make([]*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration, 0, 2+len(outside))
	egress = append(egress,
		dnsEgress().WithTo(resolvers...),
		networkingv1ac.NetworkPolicyEgressRule().
			WithPorts(tcpPort(render.PublicPort)).
			WithTo(namespacesNamed(workload).
				WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentData)))))
	spec := networkingv1ac.NetworkPolicySpec().
		WithPodSelector(metav1ac.LabelSelector()).
		WithPolicyTypes(networkingv1.PolicyTypeEgress).
		WithEgress(append(egress, outside...)...)
	if render.UsesBoxPods(engineClass) {
		spec.WithPolicyTypes(networkingv1.PolicyTypeIngress).WithIngress(boxesIngress(c, workload))
	}
	return networkingv1ac.NetworkPolicy(boxesPolicyName, boxes).
		WithLabels(guardLabels(c, crewletaiv1alpha1.NamespaceComponentBoxes)).
		WithSpec(spec)
}

// boxEgress is where a box may connect outside the cluster: every address of
// a family the class's and the boxes' exceptCIDRs name a block of, but those
// blocks and the cloud metadata endpoint; and the boxes' egress.to. A family
// neither list names is closed: its "everything" would include the cluster's
// own networks of that family, which no list keeps out. Under box pods the
// API server's endpoints (apiServer) are kept out of a family that is open,
// so a box never reaches the API server its engine starts it through; they
// open no family of their own.
func boxEgress(
	class, boxes *crewletaiv1alpha1.NetworkPolicyEgress, apiServer []string,
) []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration {
	except := slices.Concat(class.ExceptCIDRs, boxes.ExceptCIDRs)
	kept := slices.Clone(except)
	for _, block := range apiServer {
		if !slices.Contains(kept, block) {
			kept = append(kept, block)
		}
	}
	var peers []*networkingv1ac.NetworkPolicyPeerApplyConfiguration
	for _, family := range []struct {
		ipv6 bool
		any  string
	}{{false, anyIPv4}, {true, anyIPv6}} {
		named := slices.ContainsFunc(except, func(block string) bool {
			prefix, err := netip.ParsePrefix(block)
			return err == nil && prefix.Addr().Is6() == family.ipv6
		})
		if named {
			peers = append(peers, networkingv1ac.NetworkPolicyPeer().WithIPBlock(networkingv1ac.IPBlock().
				WithCIDR(family.any).WithExcept(exceptCIDRs(kept, family.ipv6)...)))
		}
	}
	var rules []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration
	if len(peers) > 0 {
		rules = append(rules, networkingv1ac.NetworkPolicyEgressRule().WithTo(peers...))
	}
	if len(boxes.To) > 0 {
		to := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, len(boxes.To))
		for i := range boxes.To {
			to = append(to, peerOf(&boxes.To[i]))
		}
		rules = append(rules, networkingv1ac.NetworkPolicyEgressRule().WithTo(to...))
	}
	return rules
}

// deleteCompanyNamespaces deletes the namespaces the operator created for a
// deleted Company, found through the API server by the Company's UID: the
// boxes namespace always, and the workload namespace under deletionPolicy
// Delete. Under Retain the workload namespace stays, and is never adopted on
// its own by a Company created again (NamespaceRetained).
func (r *CompanyReconciler) deleteCompanyNamespaces(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	namespaces := &corev1.NamespaceList{}
	if err := r.APIReader.List(ctx, namespaces, client.MatchingLabels{
		managedByLabel:                    FieldOwner,
		crewletaiv1alpha1.CompanyUIDLabel: string(c.UID),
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
		if err := r.Delete(ctx, ns, client.Preconditions{UID: &ns.UID}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting Namespace %s: %w", ns.Name, err)
		}
	}
	return nil
}

// namespacesAllowRuntime reports whether the operator may run the Company's
// engine: always, unless its class creates its namespaces, which must exist
// and be guarded first. A class's object that cannot be applied holds back
// only an engine not started yet: one whose data StatefulSet exists runs on.
func (r *CompanyReconciler) namespacesAllowRuntime(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (bool, error) {
	if class.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		return true, nil
	}
	ready := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionNamespacesReady)
	switch {
	case ready == nil:
		return false, nil
	case ready.Status == metav1.ConditionTrue:
		return true, nil
	case ready.Reason != crewletaiv1alpha1.ReasonObjectRefused && ready.Reason != crewletaiv1alpha1.ReasonObjectNameTaken,
		c.Status.Namespaces.Workload == "":
		return false, nil
	}
	sts, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return false, err
	}
	return sts != nil && controlledBy(sts, c), nil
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

// namesFree returns why the Company may not have the namespaces it keeps, or
// its name gives it under its class, whatever exists under those names yet, or nil.
// Every Company and class is read from the API server, so that the answer
// does not depend on which Company or class was reconciled first.
func (r *CompanyReconciler) namesFree(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*metav1.Condition, error) {
	if strings.HasSuffix(c.Name, boxesNamespaceTail) {
		return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNameReserved, Message: fmt.Sprintf(
			"A Company of a class with namespaces mode PerCompany may not have a name ending in %s, which the "+
				"boxes namespaces of the class's other companies end in. Create it under another name.", boxesNamespaceTail)}, nil
	}
	if guard := guardNamed(c); guard != "" {
		return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNameReserved, Message: fmt.Sprintf(
			"A Company of a class with namespaces mode PerCompany may not have a name that makes one of its engine's "+
				"objects share the name %s with a guard the operator keeps in its namespaces. Create it under another name.",
			guard)}, nil
	}
	conflict, err := prefixConflict(ctx, r.APIReader, class)
	if err != nil {
		return nil, err
	}
	if conflict {
		return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonPrefixConflict, Message: fmt.Sprintf(
			"EngineClass %s's namespaces.perCompany.namePrefix starts, or is started by, the prefix of an older class "+
				"with namespaces mode PerCompany, whose companies' namespaces its own could take; see the class's Accepted condition.",
			class.Name)}, nil
	}
	if kept, err := r.retainedElsewhere(ctx, c); err != nil || kept != nil {
		return kept, err
	}
	// A name whose namespaces exist is decided by whose UID they carry
	// (inspectNamespace): a holder keeps its names whatever Company of the
	// name appears or switches to the class later. Only names nobody holds
	// go to the oldest Company the class admits.
	held, err := r.namesHeld(ctx, c, class)
	if err != nil || held {
		return nil, err
	}
	twins := &crewletaiv1alpha1.CompanyList{}
	if err := r.APIReader.List(ctx, twins, client.MatchingFields{"metadata.name": c.Name}); err != nil {
		return nil, fmt.Errorf("listing the Companies named %s: %w", c.Name, err)
	}
	for i := range twins.Items {
		twin := &twins.Items[i]
		if twin.UID == c.UID || !twin.DeletionTimestamp.IsZero() || !runsWith(twin, class) || !olderThan(twin, c) {
			continue
		}
		admitted, err := classAdmits(ctx, r.APIReader, class, twin.Namespace)
		if err != nil {
			return nil, err
		}
		if !admitted {
			continue
		}
		// A twin that owns namespaces keeps their names, from whichever class
		// it moved from (ADR-0010); none is this Company's, which namesHeld found free.
		owns, err := r.ownedNamespaces(ctx, twin)
		if err != nil {
			return nil, err
		}
		if owns != (crewletaiv1alpha1.CompanyNamespacesStatus{}) {
			continue
		}
		return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNamespaceTaken, Message: fmt.Sprintf(
			"An older Company of EngineClass %s has this Company's name in another namespace, and with it the names of "+
				"its namespaces. Give one of them another name, or keep the class to one namespace of Companies "+
				"(spec.allowedNamespaces).", class.Name)}, nil
	}
	return nil, nil
}

// runsWith reports whether a Company names the class, or names none while the
// class is the default.
func runsWith(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) bool {
	if c.Spec.EngineClassName == "" {
		return class.Annotations[crewletaiv1alpha1.DefaultEngineClassAnnotation] == "true"
	}
	return c.Spec.EngineClassName == class.Name
}

// olderThan orders objects by creation, then by UID where the API server gave
// both the same second, so that exactly one of two is the older.
func olderThan(a, b metav1.Object) bool {
	at, bt := a.GetCreationTimestamp(), b.GetCreationTimestamp()
	if !at.Equal(&bt) {
		return at.Before(&bt)
	}
	return a.GetUID() < b.GetUID()
}

// prefixConflict reports whether a class with namespaces mode PerCompany has
// a namePrefix that starts, or is started by, the prefix of an older such
// class: <co-><x-y> and <co-x-><y> would name one namespace.
func prefixConflict(ctx context.Context, reader client.Reader, class *crewletaiv1alpha1.EngineClass) (bool, error) {
	if class.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		return false, nil
	}
	classes := &crewletaiv1alpha1.EngineClassList{}
	if err := reader.List(ctx, classes); err != nil {
		return false, fmt.Errorf("listing EngineClasses: %w", err)
	}
	prefix := class.Spec.Namespaces.PerCompany.NamePrefix
	for i := range classes.Items {
		other := &classes.Items[i]
		if other.UID == class.UID || other.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
			continue
		}
		theirs := other.Spec.Namespaces.PerCompany.NamePrefix
		if (strings.HasPrefix(prefix, theirs) || strings.HasPrefix(theirs, prefix)) && olderThan(other, class) {
			return true, nil
		}
	}
	return false, nil
}

// companiesOfNamespaceName maps a namespace to every Company whose class's
// prefix and name would name it, whoever labelled it: a Company refused
// because the name was taken or still being deleted is retried once it is
// free.
func (r *CompanyReconciler) companiesOfNamespaceName(ctx context.Context, name string) []reconcile.Request {
	classes := &crewletaiv1alpha1.EngineClassList{}
	if err := r.List(ctx, classes); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list the EngineClasses a namespace change affects", "namespace", name)
		return nil
	}
	var names []string
	for i := range classes.Items {
		class := &classes.Items[i]
		prefix := class.Spec.Namespaces.PerCompany.NamePrefix
		if class.Spec.Namespaces.Mode == crewletaiv1alpha1.CompanyNamespacesPerCompany && strings.HasPrefix(name, prefix) {
			names = append(names, strings.TrimSuffix(strings.TrimPrefix(name, prefix), boxesNamespaceTail))
		}
	}
	if len(names) == 0 {
		return nil
	}
	return r.companiesNamed(ctx, names...)
}

// companiesNamed maps names to every Company of one of them, in any
// namespace.
func (r *CompanyReconciler) companiesNamed(ctx context.Context, names ...string) []reconcile.Request {
	companies := &crewletaiv1alpha1.CompanyList{}
	if err := r.List(ctx, companies); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list the Companies of a name", "names", names)
		return nil
	}
	var requests []reconcile.Request
	for i := range companies.Items {
		if slices.Contains(names, companies.Items[i].Name) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&companies.Items[i])})
		}
	}
	return requests
}

// namesHeld reports whether a namespace of either of the Company's names
// exists, read from the API server: the Company's own, or another's that
// inspectNamespace refuses.
func (r *CompanyReconciler) namesHeld(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (bool, error) {
	workload, boxes := keptNamespaceNames(c, class.Spec.Namespaces.PerCompany.NamePrefix)
	for _, name := range []string{workload, boxes} {
		ns := &metav1.PartialObjectMetadata{}
		ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
		err := r.APIReader.Get(ctx, types.NamespacedName{Name: name}, ns)
		switch {
		case err == nil:
			return true, nil
		case !apierrors.IsNotFound(err):
			return false, fmt.Errorf("reading Namespace %s: %w", name, err)
		}
	}
	return false, nil
}

// classAdmits reports whether a class's spec.allowedNamespaces selects a
// namespace, read from the API server; one it cannot read admits nothing, as
// for the Company reconciler's Accepted condition.
func classAdmits(ctx context.Context, reader client.Reader, class *crewletaiv1alpha1.EngineClass, namespace string) (bool, error) {
	if class.Spec.AllowedNamespaces == nil {
		return true, nil
	}
	selector, err := metav1.LabelSelectorAsSelector(class.Spec.AllowedNamespaces)
	if err != nil {
		return false, nil //nolint:nilerr // an unreadable selector admits nothing, and the class reports it
	}
	ns := &metav1.PartialObjectMetadata{}
	ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	if err := reader.Get(ctx, types.NamespacedName{Name: namespace}, ns); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("reading Namespace %s: %w", namespace, err)
	}
	return selector.Matches(klabels.Set(ns.Labels)), nil
}

// forbiddenRetry is how soon the deletion of a Company whose namespaces the
// operator may not delete is tried again: only an administrator restoring
// its rights ends the wait, which no watch announces.
const forbiddenRetry = time.Minute

// namespacesNotDeleted reports, on NamespacesReady and as a Warning event,
// that the API server forbade deleting a deleted Company's namespaces, and
// holds the Company until it no longer does.
func (r *CompanyReconciler) namespacesNotDeleted(ctx context.Context, c *crewletaiv1alpha1.Company, cause error) (ctrl.Result, error) {
	message := "The operator may not delete this Company's namespaces, or the box pods in its boxes namespace, so " +
		"the Company is kept until it may. " +
		"Give the manager its company namespace rights again (the chart's companyNamespaces.enabled, or " +
		"config/company-namespaces): they must stay while any Company of a class with namespaces mode PerCompany exists. " +
		ended(cause.Error())
	result, err := r.keepDeleted(ctx, c, &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionNamespacesReady, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonNamespacesNotDeleted, Message: message,
	}, forbiddenRetry)
	if err != nil {
		return result, err
	}
	r.Recorder.Eventf(c, nil, corev1.EventTypeWarning, crewletaiv1alpha1.ReasonNamespacesNotDeleted, "DeleteNamespaces", "%s", message)
	logf.FromContext(ctx).Info("The Company's namespaces may not be deleted; keeping the Company", "error", cause.Error())
	return result, nil
}

// keepDeleted keeps a deleted Company, saying why on condition, and looks at
// it again after again. A condition that says nothing new is not written
// again.
func (r *CompanyReconciler) keepDeleted(
	ctx context.Context, c *crewletaiv1alpha1.Company, condition *metav1.Condition, again time.Duration,
) (ctrl.Result, error) {
	base := c.DeepCopy()
	condition.ObservedGeneration = c.Generation
	if !meta.SetStatusCondition(&c.Status.Conditions, *condition) {
		return ctrl.Result{RequeueAfter: again}, nil
	}
	if err := r.Status().Patch(ctx, c, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		return ctrl.Result{}, fmt.Errorf("updating the status of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	return ctrl.Result{RequeueAfter: again}, nil
}

// ownedNamespaces are the namespaces the operator created for the Company,
// found through the API server by the Company's UID, which only the operator
// may label a namespace with: where its engine runs, whatever a refusal or an
// error since did to status.namespaces. An error leaves the caller unable to
// tell, and so to stop or release anything.
func (r *CompanyReconciler) ownedNamespaces(
	ctx context.Context, c *crewletaiv1alpha1.Company,
) (crewletaiv1alpha1.CompanyNamespacesStatus, error) {
	var owned crewletaiv1alpha1.CompanyNamespacesStatus
	namespaces, err := r.ownedNamespaceList(ctx, c)
	if err != nil {
		return owned, err
	}
	for i := range namespaces {
		switch ns := &namespaces[i]; ns.Labels[componentLabel] {
		case crewletaiv1alpha1.NamespaceComponentWorkload:
			owned.Workload = ns.Name
		case crewletaiv1alpha1.NamespaceComponentBoxes:
			owned.Boxes = ns.Name
		}
	}
	return owned, nil
}

// ownedNamespaceList is every namespace that carries the Company's UID and
// identity, read from the API server: ownedNamespaces' answer, and what
// ambiguousNamespaces holds to one workload and one boxes namespace.
func (r *CompanyReconciler) ownedNamespaceList(ctx context.Context, c *crewletaiv1alpha1.Company) ([]corev1.Namespace, error) {
	namespaces := &corev1.NamespaceList{}
	if err := r.APIReader.List(ctx, namespaces, client.MatchingLabels{
		managedByLabel:                    FieldOwner,
		crewletaiv1alpha1.CompanyUIDLabel: string(c.UID),
	}); err != nil {
		return nil, fmt.Errorf("listing the namespaces of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	owned := namespaces.Items[:0]
	for i := range namespaces.Items {
		if ns := &namespaces.Items[i]; ns.Labels[crewletaiv1alpha1.CompanyLabel] == c.Name &&
			ns.Labels[crewletaiv1alpha1.CompanyNamespaceLabel] == c.Namespace {
			owned = append(owned, *ns)
		}
	}
	return owned, nil
}

// ambiguousNamespaces says why the namespaces that carry a Company's UID do
// not name one place for its engine and boxes, or returns "": more than one of
// a component, or a boxes namespace not named after the workload one. Only an
// administrator's relabelling makes either, and the operator then picks none.
func ambiguousNamespaces(namespaces []corev1.Namespace) string {
	byComponent := map[string][]string{}
	for i := range namespaces {
		component := namespaces[i].Labels[componentLabel]
		byComponent[component] = append(byComponent[component], namespaces[i].Name)
	}
	for _, component := range []string{crewletaiv1alpha1.NamespaceComponentWorkload, crewletaiv1alpha1.NamespaceComponentBoxes} {
		if names := byComponent[component]; len(names) > 1 {
			slices.Sort(names)
			return fmt.Sprintf("namespaces %s all carry its UID as its %s namespace", strings.Join(names, ", "), component)
		}
	}
	workload, boxes := byComponent[crewletaiv1alpha1.NamespaceComponentWorkload], byComponent[crewletaiv1alpha1.NamespaceComponentBoxes]
	if len(workload) == 1 && len(boxes) == 1 && boxes[0] != workload[0]+boxesNamespaceTail {
		return fmt.Sprintf("its boxes namespace %s is not named after its workload namespace %s", boxes[0], workload[0])
	}
	return ""
}

// retainedElsewhere returns NamespaceRetained for a Company that owns no
// namespace while a workload namespace a deleted Company of its name and
// namespace kept under Retain exists under any name, the prefix of a class it
// moved from included (ADR-0010), or nil: it is never adopted on its own.
func (r *CompanyReconciler) retainedElsewhere(ctx context.Context, c *crewletaiv1alpha1.Company) (*metav1.Condition, error) {
	if c.Status.Namespaces != (crewletaiv1alpha1.CompanyNamespacesStatus{}) {
		return nil, nil
	}
	namespaces := &corev1.NamespaceList{}
	if err := r.APIReader.List(ctx, namespaces, client.MatchingLabels{
		managedByLabel:                          FieldOwner,
		componentLabel:                          crewletaiv1alpha1.NamespaceComponentWorkload,
		crewletaiv1alpha1.CompanyLabel:          c.Name,
		crewletaiv1alpha1.CompanyNamespaceLabel: c.Namespace,
	}); err != nil {
		return nil, fmt.Errorf("listing the workload namespaces kept for Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range namespaces.Items {
		ns := &namespaces.Items[i]
		if ns.DeletionTimestamp.IsZero() && ns.Labels[crewletaiv1alpha1.CompanyUIDLabel] != string(c.UID) {
			return retained(c, ns.Name, crewletaiv1alpha1.NamespaceComponentWorkload), nil
		}
	}
	return nil, nil
}

// retained is NamespaceRetained for a namespace a deleted Company of the
// Company's name and namespace kept, which names it: it held this Company's
// name, never another Company's.
func retained(c *crewletaiv1alpha1.Company, name, component string) *metav1.Condition {
	return &metav1.Condition{Reason: crewletaiv1alpha1.ReasonNamespaceRetained, Message: fmt.Sprintf(
		"Namespace %s is the %s namespace a deleted Company of this name kept under deletionPolicy Retain, and is "+
			"never adopted on its own. An administrator deletes it, or labels it %s=%s to give it to this Company.",
		name, component, crewletaiv1alpha1.CompanyUIDLabel, c.UID)}
}

// guardNames are the names of the guards the operator keeps in a Company's
// namespaces, which none of its engine's objects may take.
var guardNames = []string{namespaceGuardName, defaultDenyName, boxesToEngineName, boxesPolicyName, defaultSAName}

// guardNamed returns the guard name one of the Company's engine objects of a
// kind a guard has too would take, or "".
func guardNamed(c *crewletaiv1alpha1.Company) string {
	for _, name := range []string{
		networkPolicyName(c), brokerPolicyName(c), seatsPolicyName(c), preflightPolicyName(c), serviceAccountName(c),
	} {
		if slices.Contains(guardNames, name) {
			return name
		}
	}
	return ""
}
