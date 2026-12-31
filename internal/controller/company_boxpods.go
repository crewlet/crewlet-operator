package controller

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// A class's spec.boxPods has each company's engine start its boxes as pods
// in the Company's own namespace (ADR-0016, docs/reference/box-pods.md). The
// operator keeps the guards around them there, each owned by the Company:
// the shape the admission policy crewlet-operator-box-pods holds every box
// pod to, written first and removed last, so that it records the grant; the
// box pods' quota, which counts them alone and holds to the box limit
// (company_boxlimit.go); the box pods' NetworkPolicy; under the class's
// homes, the homes' quota (company_boxhomes.go); and,
// once those are in place, the RoleBinding that grants the engine's
// ServiceAccount the ClusterRole BoxEngineRole. It tells the company's members
// why the boxes are closed (company_boxnotice.go) and removes box pods whose
// engine is gone. Every name below
// is part of the contract with the engine, admission and a meter, and fixed,
// which is why one Company of a namespace may run box pods.
const (
	// BoxEngineRole is the ClusterRole that holds what an engine may do with
	// its box pods, granting nothing until bound; it is also the name of the
	// RoleBinding the operator binds it with in the Company's namespace.
	// config/box-pods and the chart's boxPods.enabled install it.
	BoxEngineRole = "crewlet-box-engine"

	// boxShapeName is the ConfigMap the operator writes the shape every box
	// pod must have into, which the admission policies read as their
	// parameters (render.BoxShape).
	boxShapeName = render.BoxShapeName

	// boxesQuotaName is the box pods' ResourceQuota, boxesPolicyName their
	// NetworkPolicy, and questionPolicyName that of those Ask Crewlet
	// answers in.
	boxesQuotaName     = "crewlet-boxes"
	boxesPolicyName    = "crewlet-boxes"
	questionPolicyName = "crewlet-question-boxes"

	// componentBoxes labels the operator's guards of the box pods.
	componentBoxes = "boxes"
	componentLabel = "app.kubernetes.io/component"

	// The labels the engine sets on every box pod it creates.
	boxManagedBy = "crewlet"
	boxComponent = "box"

	// boxForLabel is what the engine made a box pod for, boxForQuestion for an
	// answer of Ask Crewlet's.
	boxForLabel    = "crewlet.ai/box-for"
	boxForQuestion = "question"

	// boxPodsResync is how soon a Company of a class with box pods is
	// looked at again: its finished pods are swept on time and its box
	// limit is judged again.
	boxPodsResync = time.Minute
	// boxPodsWithdrawPoll is how soon a withdrawal is looked at again while
	// what it removes is still there: a box pod has ten seconds to stop.
	boxPodsWithdrawPoll = 5 * time.Second

	// forbiddenRetry is how soon a removal the API server forbade is tried
	// again: only an administrator restoring the manager's rights ends the
	// wait, which no watch announces.
	forbiddenRetry = time.Minute

	// A finished box pod is removed this long after it finished, so an
	// engine that was away can still count it from its record; one that never
	// left Pending is removed this long after it was created.
	boxFinishedTTL = 24 * time.Hour
	boxPendingTTL  = 15 * time.Minute
)

// The token an engine pod of a class with box pods reaches the API server
// with: projected, bound to the pod, and laid out as Kubernetes lays out the
// token it mounts itself, where the engine's client looks for it.
const (
	kubeAPIAccessVolume  = "kube-api-access"
	kubeAPIAccessDir     = "/var/run/secrets/kubernetes.io/serviceaccount"
	kubeAPITokenSeconds  = 3600
	kubeRootCAConfigMap  = "kube-root-ca.crt"
	kubeRootCAKey        = "ca.crt"
	kubeAPITokenPath     = "token"
	kubeAPINamespacePath = "namespace"
)

// The engine's variables naming the address a box pod dials back to its
// engine at: the tool bridge, and the telemetry receiver where the class
// sends telemetry.
const (
	envBridgeURL          = "CREWLET_MCP_BRIDGE_URL"
	envBoxOTLPReceiverURL = "CREWLET_SANDBOX_OTEL_RECEIVER_URL"
)

var (
	roleBindingGVK = rbacv1.SchemeGroupVersion.WithKind("RoleBinding")
	configMapGVK   = corev1.SchemeGroupVersion.WithKind("ConfigMap")
	quotaGVK       = corev1.SchemeGroupVersion.WithKind("ResourceQuota")
)

// defaultDNSPeer is where a box reaches DNS when its class names no dns
// peers: the cluster resolver's pods, which CoreDNS and kube-dns both label
// k8s-app=kube-dns in kube-system.
var defaultDNSPeer = crewletaiv1alpha1.NetworkPolicyPeer{
	NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: "kube-system"}},
	PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
}

// boxEngineURL is where a box pod reaches its engine: the engine's Service
// on the data pods' public listener, which serves the tool bridge and the
// telemetry receiver and relays a call to whichever node holds the seat, and
// which the box pods' policy lets a box reach. Plain http inside the
// cluster, as every caller of the public port reaches it.
func boxEngineURL(c *crewletaiv1alpha1.Company) string {
	return fmt.Sprintf("http://%s.%s.svc:%d", engineServiceName(c), c.Namespace, render.PublicPort)
}

// boxLabels are the labels the engine sets on every box pod it makes, and
// boxSelector selects them by.
var (
	boxLabels   = map[string]string{managedByLabel: boxManagedBy, componentLabel: boxComponent}
	boxSelector = client.MatchingLabels(boxLabels)
)

// boxesQuota is the box pods' ResourceQuota spec.hard: the class's, with
// pods at what the box limit admits, 0 while it is closed, so Kubernetes
// refuses every new box past it and lets running ones finish. A copy: the
// class is never changed.
func boxesQuota(class *crewletaiv1alpha1.EngineClass, j *boxLimitJudgement) corev1.ResourceList {
	hard := maps.Clone(class.Spec.BoxPods.Quota)
	if hard == nil {
		hard = corev1.ResourceList{}
	}
	pods := j.admit
	if j.closed {
		pods = new(int64(0))
	}
	if pods != nil {
		hard[corev1.ResourcePods] = *resource.NewQuantity(*pods, resource.DecimalSI)
	}
	return hard
}

// boxesQuotaObject is the box pods' ResourceQuota with hard as its spec.hard,
// scoped to Terminating: pods with spec.activeDeadlineSeconds, which every
// box pod has (the admission policy refuses one without) and no pod the
// operator makes does, so the engine's own pods never count against it nor
// are refused by it. A namespace-wide quota would hold the engine to the
// boxes' bound, and a closed limit would keep the engine from restarting.
func boxesQuotaObject(c *crewletaiv1alpha1.Company, hard corev1.ResourceList) *corev1ac.ResourceQuotaApplyConfiguration {
	return corev1ac.ResourceQuota(boxesQuotaName, c.Namespace).
		WithLabels(labelsFor(c, componentBoxes)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(corev1ac.ResourceQuotaSpec().WithHard(hard).WithScopes(corev1.ResourceQuotaScopeTerminating))
}

// boxGuards are the guards of the Company's box pods, in the order they are
// applied: the shape the admission policies hold every box pod to, first, so
// that no grant exists without it; the quota as j judged the limit; the
// policy of the pods Ask Crewlet answers in, then the box pods', which leaves
// those out; and, where the class keeps homes, the homes' quota, before the
// data StatefulSet that may make a claim it counts.
func boxGuards(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, j *boxLimitJudgement, homes *boxHomes,
) []runtime.ApplyConfiguration {
	guards := []runtime.ApplyConfiguration{
		corev1ac.ConfigMap(boxShapeName, c.Namespace).WithLabels(labelsFor(c, componentBoxes)).
			WithOwnerReferences(ownerReference(c)).WithData(render.BoxShape(class, serviceAccountName(c), homes.keeps())),
		boxesQuotaObject(c, boxesQuota(class, j)),
		questionPolicy(c),
		boxesPolicy(c, class),
	}
	if homes != nil {
		guards = append(guards, boxHomesQuotaObject(c, homes))
	}
	return guards
}

// boxGuardsSettle is how long the box shape must have existed before the
// engine is first bound BoxEngineRole. The admission policies read the shape
// through the API server's parameter informer, and the binding takes effect
// through the RBAC authorizer's own: two separate watches, so an API server
// could see the binding before the shape, and with parameterNotFoundAction
// Allow (a namespace without a shape holds no box pods) admit a pod that no
// shape holds. Ten seconds is far beyond a watch's usual lag, but it is no
// guarantee (ADR-0016). The age is the API server's creationTimestamp against
// the operator's clock: a clock behind the API server's waits longer, one
// ahead of it less.
const boxGuardsSettle = 10 * time.Second

// boxPodsRights is what a refusal of the manager's rights over the box pods'
// guards tells an administrator to do.
const boxPodsRights = "Install the operator's box pod rights (the chart's boxPods.enabled, or config/box-pods), " +
	"which hold the ClusterRole " + BoxEngineRole + ", the right to bind it, and the rights over the box pods' guards."

// applyBoxGuard applies one of the box pods' guards, or the engine's grant. A
// refusal for good is returned as why the engine cannot be granted its box
// pods, with the rights to install where they may be what is missing: a policy
// webhook refuses a guard as well.
func (r *CompanyReconciler) applyBoxGuard(ctx context.Context, obj runtime.ApplyConfiguration) (string, error) {
	err := r.Apply(ctx, obj, client.FieldOwner(FieldOwner), client.ForceOwnership)
	switch {
	case err == nil:
		return "", nil
	case !refusedForGood(err):
		return "", fmt.Errorf("applying a guard of the Company's box pods: %w", err)
	}
	refused := "The operator could not write the guards of the Company's box pods, so its engine could start no box: " +
		ended(err.Error())
	if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
		refused += " " + boxPodsRights
	}
	return refused, nil
}

// boxesTaken returns why the Company may not run box pods in its namespace,
// "" where it may: the shape or the RoleBinding, whose names are fixed, is
// there and not the Company's, because another Company of the namespace
// runs box pods, an earlier Company of the name left it for the garbage
// collector, or someone else made it. Both are read from the API server: the
// manager watches neither kind.
func (r *CompanyReconciler) boxesTaken(ctx context.Context, c *crewletaiv1alpha1.Company) (string, error) {
	for _, held := range []struct {
		gvk  schema.GroupVersionKind
		name string
	}{{configMapGVK, boxShapeName}, {roleBindingGVK, BoxEngineRole}} {
		obj := &metav1.PartialObjectMetadata{}
		obj.SetGroupVersionKind(held.gvk)
		err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: held.name}, obj)
		switch {
		case apierrors.IsNotFound(err), apierrors.IsForbidden(err):
			// Forbidden: the apply that follows is refused too, and says
			// which rights to install.
			continue
		case err != nil:
			return "", fmt.Errorf("reading %s %s/%s: %w", held.gvk.Kind, c.Namespace, held.name, err)
		case metav1.IsControlledBy(obj, c):
			continue
		}
		whose := "is not the operator's"
		if owner := metav1.GetControllerOf(obj); owner != nil && isPreviousCompany(owner, c) {
			return fmt.Sprintf("%s %s/%s belongs to an earlier Company %s, which was deleted; the garbage collector "+
				"deletes it, and the engine is granted its box pods once it has.", held.gvk.Kind, c.Namespace, held.name, c.Name), nil
		} else if company := obj.Labels[crewletaiv1alpha1.CompanyLabel]; obj.Labels[managedByLabel] == FieldOwner && company != "" {
			whose = "is Company " + company + "'s, which runs box pods in this namespace"
		}
		return fmt.Sprintf("%s %s/%s %s. One Company of a namespace may run box pods, since their guards have fixed "+
			"names: give this Company a namespace of its own, or remove what holds the name.",
			held.gvk.Kind, c.Namespace, held.name, whose), nil
	}
	return "", nil
}

// keepBoxLimit holds a Company its class does not accept to its box limit:
// the engine keeps running what it runs, and its grant with it, so the quota
// still closes once the limit admits none or lapses, and finished box pods
// are still swept. The governing class decides, as for the access token
// (governingClass). It returns how soon to look again, 0 for never.
func (r *CompanyReconciler) keepBoxLimit(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, held *boxLimitJudgement,
) (time.Duration, error) {
	if meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen) == nil {
		// Never granted box pods: BoxesOpen is set with the first grant.
		return 0, nil
	}
	governing, err := r.governingClass(ctx, c, class, false)
	if err != nil || !render.UsesBoxPods(governing) {
		return 0, err
	}
	if taken, err := r.boxesTaken(ctx, c); err != nil || taken != "" {
		return 0, err
	}
	// Judged at the reconcile's start (holdBoxLimit).
	judged := held
	if judged == nil {
		fresh := judgeBoxLimit(c, governing, r.now())
		judged = &fresh
	}
	homes, err := r.keepBoxHomes(ctx, c, governing)
	if err != nil {
		return 0, err
	}
	for _, obj := range boxGuards(c, governing, judged, homes) {
		if err := r.Apply(ctx, obj, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
			return 0, fmt.Errorf("applying a guard of the Company's box pods: %w", err)
		}
	}
	r.recordBoxes(ctx, c, governing, judged)
	return boxPodsResync, r.sweepBoxPods(ctx, c.Namespace, homes.keeps())
}

// reconcileBoxEngine keeps the guards of the Company's box pods and grants
// its engine BoxEngineRole under a class with box pods, and sweeps the box
// pods its engine left, or withdraws the grant and everything made under it
// where the class has none. limit is the box limit as the reconcile's start
// judged it, nil where it was not. A guard or a grant that cannot be made
// holds the pods as they are: an engine that cannot start a box would hold
// every run. It returns that hold and how soon to look again.
func (r *CompanyReconciler) reconcileBoxEngine(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, limit *boxLimitJudgement,
) (*held, time.Duration, error) {
	if !render.UsesBoxPods(class) {
		left, err := r.withdrawBoxEngine(ctx, c, class)
		if err != nil {
			return nil, 0, err
		}
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept)
		if left.message == "" {
			meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen)
		} else {
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
				Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionFalse,
				Reason: crewletaiv1alpha1.ReasonBoxPodsNotWithdrawn, Message: left.message, ObservedGeneration: c.Generation,
			})
		}
		return nil, left.again, nil
	}
	notBound, err := r.boxesTaken(ctx, c)
	if err != nil {
		return nil, 0, err
	}
	var homes *boxHomes
	if notBound == "" {
		if homes, err = r.keepBoxHomes(ctx, c, class); err != nil {
			return nil, 0, err
		}
		var settling time.Duration
		notBound, settling, err = r.grantBoxEngine(ctx, c, class, limit, homes)
		if err != nil {
			return nil, 0, err
		}
		if settling > 0 {
			message := fmt.Sprintf("The operator wrote the box pods' guards and binds the engine %s once the box "+
				"shape %s has existed for %s, so that the API server's admission policies read it first; %s to go.",
				BoxEngineRole, boxShapeName, boxGuardsSettle, settling.Round(time.Second))
			meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
				Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionFalse,
				Reason: crewletaiv1alpha1.ReasonBoxGuardsSettling, Message: message, ObservedGeneration: c.Generation,
			})
			return &held{reason: crewletaiv1alpha1.ReasonBoxGuardsSettling, message: message + " The pods are held as they are."},
				settling, nil
		}
	}
	if notBound == "" {
		if err := r.sweepBoxPods(ctx, c.Namespace, homes.keeps()); err != nil {
			return nil, 0, err
		}
		return nil, boxPodsResync, nil
	}
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonBoxEngineNotBound, Message: notBound, ObservedGeneration: c.Generation,
	})
	return &held{reason: crewletaiv1alpha1.ReasonBoxEngineNotBound, message: notBound + " The pods are held as they are."},
		boxPodsResync, nil
}

// grantBoxEngine applies the guards of the Company's box pods (boxGuards),
// with its homes as keepBoxHomes found them, records its box limit and keeps the notice of it (recordBoxes), and then,
// once the shape has settled (boxGuardsSettle), binds BoxEngineRole to the
// Company's engine ServiceAccount in its namespace. It returns why the engine
// is not granted its box pods, "" once it is, and how long the grant still
// waits for the shape to settle.
func (r *CompanyReconciler) grantBoxEngine(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, held *boxLimitJudgement,
	homes *boxHomes,
) (string, time.Duration, error) {
	judged := held
	if judged == nil {
		fresh := judgeBoxLimit(c, class, r.now())
		judged = &fresh
	}
	for _, obj := range boxGuards(c, class, judged, homes) {
		if refused, err := r.applyBoxGuard(ctx, obj); refused != "" || err != nil {
			return refused, 0, err
		}
	}
	if settling, err := r.boxGuardsSettling(ctx, c); err != nil || settling > 0 {
		return "", settling, err
	}
	if refused, err := r.applyBoxGuard(ctx, boxEngineBinding(c)); refused != "" || err != nil {
		return refused, 0, err
	}
	r.recordBoxes(ctx, c, class, judged)
	return "", 0, nil
}

// boxGuardsSettling is how long the engine's first grant still waits for the
// box shape to settle (boxGuardsSettle): zero once the shape has existed that
// long, or where the Company's RoleBinding already exists, so that a grant
// once made never waits again. Both are read from the API server: the
// manager watches neither kind.
func (r *CompanyReconciler) boxGuardsSettling(ctx context.Context, c *crewletaiv1alpha1.Company) (time.Duration, error) {
	binding := &metav1.PartialObjectMetadata{}
	binding.SetGroupVersionKind(roleBindingGVK)
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: BoxEngineRole}, binding)
	switch {
	case err == nil && metav1.IsControlledBy(binding, c):
		return 0, nil
	case err != nil && !apierrors.IsNotFound(err):
		return 0, fmt.Errorf("reading RoleBinding %s/%s: %w", c.Namespace, BoxEngineRole, err)
	}
	shape := &metav1.PartialObjectMetadata{}
	shape.SetGroupVersionKind(configMapGVK)
	if err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: boxShapeName}, shape); err != nil {
		return 0, fmt.Errorf("reading ConfigMap %s/%s: %w", c.Namespace, boxShapeName, err)
	}
	// Capped at boxGuardsSettle, so that a shape stamped ahead of the
	// operator's clock is looked at again no later than a fresh one.
	return min(max(boxGuardsSettle-r.now().Sub(shape.CreationTimestamp.Time), 0), boxGuardsSettle), nil
}

// boxEngineBinding is the RoleBinding that grants the Company's engine
// ServiceAccount BoxEngineRole in the Company's namespace: one subject, the
// engine's own account.
func boxEngineBinding(c *crewletaiv1alpha1.Company) *rbacv1ac.RoleBindingApplyConfiguration {
	return rbacv1ac.RoleBinding(BoxEngineRole, c.Namespace).
		WithLabels(labelsFor(c, componentBoxes)).
		WithOwnerReferences(ownerReference(c)).
		WithRoleRef(rbacv1ac.RoleRef().WithAPIGroup(rbacv1.GroupName).WithKind("ClusterRole").WithName(BoxEngineRole)).
		WithSubjects(rbacv1ac.Subject().WithKind(rbacv1.ServiceAccountKind).
			WithName(serviceAccountName(c)).WithNamespace(c.Namespace))
}

// grantLeft is what is left of an engine's grant and boxes the operator is
// removing: why it is not all gone, and how soon to look again; zero once
// gone.
type grantLeft struct {
	message string
	again   time.Duration
}

// withdrawBoxEngine withdraws the engine's grant once its class has no box
// pods, with the box pods the engine made (removeBoxEngine), then
// the operator's notice on the engine's limits record under class, and then
// the other guards, the shape last. BoxesOpen and the shape are kept until a
// fresh look finds nothing made under the grant left: without either there
// is no grant to look for.
func (r *CompanyReconciler) withdrawBoxEngine(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (grantLeft, error) {
	if meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen) == nil {
		return grantLeft{}, nil
	}
	lead := fmt.Sprintf("The class has no box pods, so the operator removes what the Company's engine was granted "+
		"and made in namespace %s (RoleBinding %s, its box pods and home claims, and the box pods' guards) and its "+
		"notice %s on the engine's limits record", c.Namespace, BoxEngineRole, boxesNoticeID)
	left, err := r.removeBoxEngine(ctx, c, lead)
	if err == nil && left.message == "" {
		if notice := r.keepBoxesNotice(ctx, c, class, nil); !notice.done {
			return grantLeft{again: boxPodsResync, message: fmt.Sprintf("%s. Notice %s may still be on the record: %s",
				lead, boxesNoticeID, ended(notice.why))}, nil
		}
		for _, guard := range []struct {
			gvk  schema.GroupVersionKind
			name string
		}{
			{quotaGVK, boxesQuotaName}, {quotaGVK, boxHomesQuotaName}, {networkPolicyGVK, boxesPolicyName},
			{networkPolicyGVK, questionPolicyName}, {configMapGVK, boxShapeName},
		} {
			if err = r.dropControlled(ctx, c, guard.gvk, guard.name, r.deleteBoxObject(ctx, nil, true)); err != nil {
				break
			}
		}
	}
	if apierrors.IsForbidden(err) {
		return grantLeft{again: forbiddenRetry, message: fmt.Sprintf("%s, but it may not remove them: %s It tries "+
			"again every minute. %s", lead, ended(err.Error()), boxPodsRights)}, nil
	}
	return left, err
}

// releaseBoxes keeps a deleted Company until what its engine was granted and
// made is gone, having removed it once the engine has stopped: a box pod
// carries no owner reference to the Company, so the garbage collector would
// leave it running past the Company. It reports what is left on BoxesOpen, and whether it keeps the Company. A Company whose
// namespace holds no shape of its own was never granted box pods: the shape
// is written before the grant and removed only once nothing made under it
// is left. The guards themselves go with the Company, by owner reference.
//
// A manager without the box pods rights may not read the shape at all, and
// such a manager never wrote one: a refusal keeps the Company only where
// BoxesOpen says the operator once wrote the box pods' guards. Without that
// test every deleted Company of an install with no box pods rights would be
// kept forever, waiting for rights it never needs.
func (r *CompanyReconciler) releaseBoxes(ctx context.Context, c *crewletaiv1alpha1.Company) (bool, ctrl.Result, error) {
	shape := &metav1.PartialObjectMetadata{}
	shape.SetGroupVersionKind(configMapGVK)
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: boxShapeName}, shape)
	switch {
	case apierrors.IsNotFound(err):
		return false, ctrl.Result{}, nil
	case apierrors.IsForbidden(err) &&
		meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen) == nil:
		return false, ctrl.Result{}, nil
	case err != nil && !apierrors.IsForbidden(err):
		return false, ctrl.Result{}, fmt.Errorf("reading ConfigMap %s/%s: %w", c.Namespace, boxShapeName, err)
	case err == nil && !metav1.IsControlledBy(shape, c):
		return false, ctrl.Result{}, nil
	}
	lead := fmt.Sprintf("The Company is being deleted, so the operator removes the box pods and what its engine was "+
		"granted in namespace %s, and keeps the Company until all of it is gone", c.Namespace)
	left := grantLeft{}
	if err == nil {
		left, err = r.removeBoxEngine(ctx, c, lead)
	}
	if apierrors.IsForbidden(err) {
		left = grantLeft{again: forbiddenRetry, message: fmt.Sprintf("%s, but it may not: %s It tries again every "+
			"minute. %s", lead, ended(err.Error()), boxPodsRights)}
		err = nil
	}
	if err != nil || left.message == "" {
		return false, ctrl.Result{}, err
	}
	result, err := r.keepDeleted(ctx, c, &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonBoxPodsNotWithdrawn, Message: left.message,
	}, left.again)
	return true, result, err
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

// removeBoxEngine deletes the engine's grant and the box pods and home claims
// it made, and says what a fresh look still finds, after lead, which says why:
// zero once all is gone. A refusal of the manager's rights is the caller's to
// report.
func (r *CompanyReconciler) removeBoxEngine(ctx context.Context, c *crewletaiv1alpha1.Company, lead string) (grantLeft, error) {
	left, err := r.boxPodsLeft(ctx, c, true)
	if err == nil {
		left, err = r.boxPodsLeft(ctx, c, false)
	}
	if err != nil || len(left) == 0 {
		return grantLeft{}, err
	}
	return removing(lead, left, r.now()), nil
}

// boxLeft is one object a removal found still there: the node a pod was
// placed on, and the finalizers that hold it where it is already being
// deleted.
type boxLeft struct {
	name       string
	node       string
	deletedAt  *metav1.Time
	finalizers []string
}

// removing says what a removal still waits for. An object deleting for a
// minute past its deletionTimestamp, which for a pod is already the end of
// its grace period, is stuck: a finalizer holds it, which the operator never
// removes, or its node never said its pod stopped. Where every object left
// is stuck, it names what holds each and looks again at the slower pace.
func removing(lead string, left []boxLeft, now time.Time) grantLeft {
	names := make([]string, 0, len(left))
	stuck, held, unheld := true, false, false
	for _, l := range left {
		var notes []string
		if l.deletedAt != nil && l.node != "" {
			notes = append(notes, "on node "+l.node)
		}
		if l.deletedAt != nil && len(l.finalizers) > 0 {
			notes = append(notes, "held by "+strings.Join(l.finalizers, ", "))
		}
		name := l.name
		if len(notes) > 0 {
			name += " (" + strings.Join(notes, ", ") + ")"
		}
		names = append(names, name)
		stuck = stuck && l.deletedAt != nil && now.Sub(l.deletedAt.Time) >= time.Minute
		held = held || len(l.finalizers) > 0
		unheld = unheld || len(l.finalizers) == 0
	}
	out := grantLeft{again: boxPodsWithdrawPoll, message: lead + ". Still there: " + ended(strings.Join(names, ", "))}
	if !stuck {
		return out
	}
	out.again = boxPodsResync
	if held {
		out.message += " A finalizer is removed by the party that set it, a meter say, never by the operator; " +
			"where that party no longer runs, an administrator removes it."
	}
	if unheld {
		out.message += " A pod past its grace period that no finalizer holds waits for its node to say it stopped; " +
			"where the node is lost, the pod goes once the Node is deleted, or an administrator force-deletes it."
	}
	return out
}

// deleteBoxObject is a drop for boxPodsLeft and dropControlled: it notes
// what it is handed into left, where left is not nil, and, where remove is
// set and it is not already being deleted, deletes it by its UID.
func (r *CompanyReconciler) deleteBoxObject(
	ctx context.Context, left *[]boxLeft, remove bool,
) func(kind string, obj client.Object, node string) error {
	return func(kind string, obj client.Object, node string) error {
		if left != nil {
			*left = append(*left, boxLeft{
				name: kind + " " + obj.GetName(), node: node, deletedAt: obj.GetDeletionTimestamp(), finalizers: obj.GetFinalizers(),
			})
		}
		if !remove || obj.GetDeletionTimestamp() != nil {
			return nil
		}
		uid := obj.GetUID()
		if err := client.IgnoreNotFound(r.Delete(ctx, obj, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting %s %s/%s: %w", kind, obj.GetNamespace(), obj.GetName(), err)
		}
		return nil
	}
}

// boxPodsLeft reads, from the API server, the Company's grant and every box
// pod and home claim the engine made, deleting each where remove is
// set (the grant first, so the engine makes nothing more), and names them. A
// home claim has no owner once it is kept, so the garbage collector would
// leave it, and its volume, past the grant. A
// RoleBinding of the grant's name that is not the Company's is not its to
// remove. A pod already being deleted is not deleted
// again.
func (r *CompanyReconciler) boxPodsLeft(ctx context.Context, c *crewletaiv1alpha1.Company, remove bool) ([]boxLeft, error) {
	var left []boxLeft
	drop := r.deleteBoxObject(ctx, &left, remove)
	if err := r.dropControlled(ctx, c, roleBindingGVK, BoxEngineRole, drop); err != nil {
		return nil, err
	}
	// Whole pods, for the node each was placed on.
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(c.Namespace), boxSelector); err != nil {
		return nil, fmt.Errorf("listing the box Pods in %s: %w", c.Namespace, err)
	}
	for i := range pods.Items {
		if err := drop("Pod", &pods.Items[i], pods.Items[i].Spec.NodeName); err != nil {
			return nil, err
		}
	}
	claims := &metav1.PartialObjectMetadataList{}
	claims.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("PersistentVolumeClaimList"))
	if err := r.APIReader.List(ctx, claims, client.InNamespace(c.Namespace), boxHomeSelector); err != nil {
		return nil, fmt.Errorf("listing the box home claims in %s: %w", c.Namespace, err)
	}
	for i := range claims.Items {
		obj := &claims.Items[i]
		obj.SetGroupVersionKind(claimGVK)
		if err := drop(claimGVK.Kind, obj, ""); err != nil {
			return nil, err
		}
	}
	return left, nil
}

// dropControlled hands drop the object of gvk and name in the Company's
// namespace, read from the API server, where the Company controls it.
func (r *CompanyReconciler) dropControlled(
	ctx context.Context, c *crewletaiv1alpha1.Company, gvk schema.GroupVersionKind, name string,
	drop func(kind string, obj client.Object, node string) error,
) error {
	obj := &metav1.PartialObjectMetadata{}
	obj.SetGroupVersionKind(gvk)
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: name}, obj)
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("reading %s %s/%s: %w", gvk.Kind, c.Namespace, name, err)
	case !metav1.IsControlledBy(obj, c):
		return nil
	}
	return drop(gvk.Kind, obj, "")
}

// sweepBoxPods deletes, in the namespace, the box pods whose engine left them
// (boxPodExpired), each by its UID, and, unless the engine keeps homes
// (keepsHomes), every home claim it made (releaseBoxHomes).
func (r *CompanyReconciler) sweepBoxPods(ctx context.Context, namespace string, keepsHomes bool) error {
	if !keepsHomes {
		if err := r.releaseBoxHomes(ctx, namespace); err != nil {
			return err
		}
	}
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(namespace), boxSelector); err != nil {
		return fmt.Errorf("listing the box pods in %s: %w", namespace, err)
	}
	now := r.now()
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !boxPodExpired(pod, now) {
			continue
		}
		uid := pod.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, pod, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting box pod %s/%s: %w", namespace, pod.Name, err)
		}
	}
	return nil
}

// boxPodFinished is whether a box pod's containers are done: Succeeded or
// Failed.
func boxPodFinished(pod *corev1.Pod) bool {
	return pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
}

// boxPodExpired is whether a box pod is one its engine no longer drives, as
// of now: finished (Succeeded or Failed) more than boxFinishedTTL ago, or
// still Pending boxPendingTTL after its creation. The engine removes its own
// boxes far sooner, once it has counted them; these are an engine's that was
// away. A pod already being deleted is left to whoever holds it.
func boxPodExpired(pod *corev1.Pod, now time.Time) bool {
	if pod.DeletionTimestamp != nil {
		return false
	}
	switch {
	case boxPodFinished(pod):
		return now.Sub(boxPodFinishedAt(pod)) > boxFinishedTTL
	case pod.Status.Phase == corev1.PodPending:
		return now.Sub(pod.CreationTimestamp.Time) > boxPendingTTL
	default:
		return false
	}
}

// boxPodFinishedAt is when a finished pod finished: its containers' latest
// end, else its conditions' latest change, else its creation.
func boxPodFinishedAt(pod *corev1.Pod) time.Time {
	var at time.Time
	statuses := slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses)
	for i := range statuses {
		if t := statuses[i].State.Terminated; t != nil && t.FinishedAt.After(at) {
			at = t.FinishedAt.Time
		}
	}
	if !at.IsZero() {
		return at
	}
	for _, c := range pod.Status.Conditions {
		if c.LastTransitionTime.After(at) {
			at = c.LastTransitionTime.Time
		}
	}
	if !at.IsZero() {
		return at
	}
	return pod.CreationTimestamp.Time
}

// withBoxEngineToken gives an engine pod of a class with box pods the token
// it starts its boxes with: projected and bound to the pod, rotated by the
// kubelet, for the API server's own audience. The ServiceAccount's
// automounted token stays off (enginePodSpec).
func withBoxEngineToken(
	class *crewletaiv1alpha1.EngineClass, spec *corev1ac.PodSpecApplyConfiguration,
	container *corev1ac.ContainerApplyConfiguration,
) {
	if !render.UsesBoxPods(class) {
		return
	}
	spec.WithVolumes(corev1ac.Volume().WithName(kubeAPIAccessVolume).WithProjected(corev1ac.ProjectedVolumeSource().
		WithSources(
			corev1ac.VolumeProjection().WithServiceAccountToken(corev1ac.ServiceAccountTokenProjection().
				WithPath(kubeAPITokenPath).WithExpirationSeconds(kubeAPITokenSeconds)),
			corev1ac.VolumeProjection().WithConfigMap(corev1ac.ConfigMapProjection().WithName(kubeRootCAConfigMap).
				WithItems(corev1ac.KeyToPath().WithKey(kubeRootCAKey).WithPath(kubeRootCAKey))),
			corev1ac.VolumeProjection().WithDownwardAPI(corev1ac.DownwardAPIProjection().
				WithItems(corev1ac.DownwardAPIVolumeFile().WithPath(kubeAPINamespacePath).
					WithFieldRef(corev1ac.ObjectFieldSelector().WithAPIVersion("v1").WithFieldPath("metadata.namespace")))),
		)))
	container.WithVolumeMounts(corev1ac.VolumeMount().WithName(kubeAPIAccessVolume).
		WithMountPath(kubeAPIAccessDir).WithReadOnly(true))
}

// boxPodsPeer is every box pod of the namespace, by the labels the engine
// gives each.
func boxPodsPeer() *networkingv1ac.NetworkPolicyPeerApplyConfiguration {
	return networkingv1ac.NetworkPolicyPeer().WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(boxLabels))
}

// boxPodsEgress admits an engine pod of a class with box pods to the API
// server's endpoints, through which it starts its boxes and runs every command
// in them (pods/exec), so it never connects to a box itself; nothing for a
// class without box pods.
func boxPodsEgress(class *crewletaiv1alpha1.EngineClass) []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration {
	if !render.UsesBoxPods(class) {
		return nil
	}
	api := &class.Spec.BoxPods.APIServer
	endpoints := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, len(api.CIDRs))
	for _, block := range api.CIDRs {
		endpoints = append(endpoints, networkingv1ac.NetworkPolicyPeer().WithIPBlock(networkingv1ac.IPBlock().WithCIDR(block)))
	}
	port := api.Port
	if port == 0 {
		port = defaultAPIServerPort
	}
	return []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration{
		networkingv1ac.NetworkPolicyEgressRule().WithPorts(tcpPort(port)).WithTo(endpoints...),
	}
}

// defaultAPIServerPort is the API server endpoints' port where a class
// leaves it unset, as the API defaults it.
const defaultAPIServerPort int32 = 443

// questionPolicy holds the box pods that Ask Crewlet answers in to nothing at
// all. The engine carries what such a box says to its model and to the engine's
// tools over the API server's pods/exec, and gives it no work before it has
// shown, from inside, that nothing answers it.
func questionPolicy(c *crewletaiv1alpha1.Company) *networkingv1ac.NetworkPolicyApplyConfiguration {
	question := maps.Clone(boxLabels)
	question[boxForLabel] = boxForQuestion
	return networkingv1ac.NetworkPolicy(questionPolicyName, c.Namespace).
		WithLabels(labelsFor(c, componentBoxes)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(question)).
			WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
}

// boxesPolicy holds the box pods, selected by the labels the engine gives
// each, to the cluster's DNS, their engine's public port and boxEgress alone,
// never one another, the engine's other ports or the rest of the cluster, and
// admits nothing to them: the engine drives each box through the API
// server's pods/exec, never by connecting to it. It leaves out those that Ask
// Crewlet answers in, since a pod may do what any policy that selects it
// allows ([questionPolicy]). The class's networkPolicy Isolated, which box pods
// require, keeps every engine policy from selecting a box. Where the class
// offers email, no rule to the outside admits port 25 ([portsButSMTP]).
func boxesPolicy(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) *networkingv1ac.NetworkPolicyApplyConfiguration {
	settings := &class.Spec.BoxPods
	dns := settings.DNS
	if len(dns) == 0 {
		dns = []crewletaiv1alpha1.NetworkPolicyPeer{defaultDNSPeer}
	}
	resolvers := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, len(dns))
	for i := range dns {
		resolvers = append(resolvers, peerOf(&dns[i]))
	}
	outside := boxEgress(&class.Spec.NetworkPolicy.Egress, &settings.Egress, settings.APIServer.CIDRs)
	if render.OffersEmail(class) {
		// Every rule to the outside, the class's own egress.to too: one that
		// admitted port 25 would open it whatever the others say.
		for _, rule := range outside {
			rule.WithPorts(portsButSMTP()...)
		}
	}
	egress := make([]*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration, 0, 2+len(outside))
	egress = append(egress,
		dnsEgress().WithTo(resolvers...),
		networkingv1ac.NetworkPolicyEgressRule().
			WithPorts(tcpPort(render.PublicPort)).
			WithTo(networkingv1ac.NetworkPolicyPeer().
				WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentData)))))
	return networkingv1ac.NetworkPolicy(boxesPolicyName, c.Namespace).
		WithLabels(labelsFor(c, componentBoxes)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(boxLabels).
				WithMatchExpressions(metav1ac.LabelSelectorRequirement().
					WithKey(boxForLabel).WithOperator(metav1.LabelSelectorOpNotIn).WithValues(boxForQuestion))).
			WithPolicyTypes(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress).
			WithEgress(append(egress, outside...)...))
}

// boxEgress is where a box may connect outside the cluster: every address of
// a family the class's and the boxes' exceptCIDRs name a block of, but those
// blocks, the cloud metadata endpoint and the API server's endpoints
// (apiServer), so a box never reaches the API server its engine starts it
// through; and the boxes' egress.to. A family neither list names is closed:
// its "everything" would include the cluster's own networks of that family,
// which no list keeps out; the API server's endpoints open no family of their
// own.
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
