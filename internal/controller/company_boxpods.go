package controller

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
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
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// A class's spec.boxPods has each company's engine start its boxes as pods
// in the company's boxes namespace (ADR-0014, docs/reference/box-pods.md).
// The operator grants the engine's ServiceAccount the ClusterRole
// BoxEngineRole there alone, closes the namespace's quota while a ceiling of
// the Company's is reached, writes the ceilings for the engine to read, and
// removes box pods whose engine is gone. Every name below is part of the
// contract with the engine, admission and a meter.
const (
	// BoxEngineRole is the ClusterRole that holds what an engine may do in
	// its boxes namespace, granting nothing until bound there; it is also
	// the name of the RoleBinding the operator binds it with.
	// config/company-namespaces and the chart install it.
	BoxEngineRole = "crewlet-box-engine"

	// boxEngineGrantAnnotation records, on a boxes namespace, the
	// ServiceAccount granted BoxEngineRole there, as <namespace>/<name>. It
	// is written before the grant and removed once the grant and the boxes
	// are gone, so a grant is withdrawn whatever stopped the reconciles
	// that made it.
	boxEngineGrantAnnotation = "crewlet.ai/box-engine-grant"

	// boxLimitsName is the ConfigMap the engine reads the company's
	// ceilings from, and boxLimitsKey its key.
	boxLimitsName = "crewlet-box-limits"
	boxLimitsKey  = "limits.json"

	// boxShapeName is the ConfigMap the operator writes the shape every box
	// pod must have into, which the admission policy crewlet-operator-box-pods
	// reads as its parameters (render.BoxShape).
	boxShapeName = render.BoxShapeName

	// The labels the engine sets on every box pod and Secret it creates.
	boxManagedBy = "crewlet"
	boxComponent = "box"

	// boxPodsResync is how soon a Company of a class with box pods is
	// looked at again: its finished pods are swept on time and the
	// meter's totals reach the engine's ConfigMap.
	boxPodsResync = time.Minute
	// boxPodsWithdrawPoll is how soon a withdrawal is looked at again while
	// what it removes is still there: a box pod has ten seconds to stop.
	boxPodsWithdrawPoll = 5 * time.Second

	// meterStaleAfter is how old status.meter.observedAt may grow before
	// BoxesOpen says the totals may be behind (MeterStale).
	meterStaleAfter = 5 * time.Minute

	// A finished box pod is removed this long after it finished, and one
	// that never left Pending this long after it was created.
	boxFinishedTTL = 10 * time.Minute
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

// boxEngineURL is where a box pod reaches its engine: the engine's Service
// on the data pods' public listener, which serves the tool bridge and the
// telemetry receiver and relays a call to whichever node holds the seat, and
// which the boxes namespace's policy lets a box reach (ADR-0009). Plain http
// inside the cluster, as every caller of the public port reaches it.
func boxEngineURL(c *crewletaiv1alpha1.Company) string {
	return fmt.Sprintf("http://%s.%s.svc:%d", engineServiceName(c), engineNamespace(c), render.PublicPort)
}

// boxSelector selects the box pods and Secrets the engine made.
var boxSelector = client.MatchingLabels{managedByLabel: boxManagedBy, componentLabel: boxComponent}

// ceilingState is one of a Company's box ceilings against the meter's total
// of its name: unmetered where the meter writes none.
type ceilingState struct {
	name    string
	limit   int64
	total   *crewletaiv1alpha1.BoxMeterTotal
	reached bool
}

// ceilingReached is whether spent and committed reach limit, without
// overflow: the API holds all three to at least 0.
func ceilingReached(spent, committed, limit int64) bool {
	return spent >= limit-committed
}

// boxCeilings are the Company's ceilings against the meter's totals, in the
// order spec.boxCeilings lists them, and whether any is reached. A total of
// no ceiling's name is the meter's own and counts for nothing.
func boxCeilings(c *crewletaiv1alpha1.Company) ([]ceilingState, bool) {
	states := make([]ceilingState, 0, len(c.Spec.BoxCeilings))
	closed := false
	for _, ceiling := range c.Spec.BoxCeilings {
		state := ceilingState{name: ceiling.Name, limit: deref(ceiling.Limit)}
		if i := slices.IndexFunc(c.Status.Meter.Totals, func(t crewletaiv1alpha1.BoxMeterTotal) bool {
			return t.Name == ceiling.Name
		}); i >= 0 {
			state.total = &c.Status.Meter.Totals[i]
			state.reached = ceilingReached(deref(state.total.Spent), deref(state.total.Committed), state.limit)
		}
		closed = closed || state.reached
		states = append(states, state)
	}
	return states, closed
}

// deref is the value n points at, 0 for none.
func deref(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

// meterStale is whether the totals the Company's ceilings are held to may be
// behind, as of now: a ceiling has a total, and the meter counted them more
// than meterStaleAfter ago, or never said when.
func meterStale(c *crewletaiv1alpha1.Company, states []ceilingState, now time.Time) bool {
	if !slices.ContainsFunc(states, func(s ceilingState) bool { return s.total != nil }) {
		return false
	}
	at := c.Status.Meter.ObservedAt
	return at == nil || now.Sub(at.Time) > meterStaleAfter
}

// boxesOpen is BoxesOpen as the Company's ceilings and the meter's totals
// decide it, as of now. A stale meter changes the reason, never the
// decision: the quota stays as the totals last written decide.
func boxesOpen(c *crewletaiv1alpha1.Company, now time.Time) metav1.Condition {
	states, closed := boxCeilings(c)
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionTrue, ObservedGeneration: c.Generation,
	}
	var reached, unmetered []string
	for _, s := range states {
		switch {
		case s.reached:
			reached = append(reached, fmt.Sprintf("%s (%d spent and %d committed of %d)",
				s.name, deref(s.total.Spent), deref(s.total.Committed), s.limit))
		case s.total == nil:
			unmetered = append(unmetered, s.name)
		}
	}
	switch {
	case closed:
		condition.Status, condition.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonCeilingReached
		condition.Message = fmt.Sprintf("Reached: %s. The boxes namespace's quota lets no new box pod start until "+
			"the ceiling moves above its total or is removed; boxes already running finish.", strings.Join(reached, "; "))
	case len(states) == 0:
		condition.Reason = crewletaiv1alpha1.ReasonNoCeilings
		condition.Message = "The Company sets no box ceiling: the boxes namespace's quota alone bounds its boxes."
	case len(unmetered) > 0:
		condition.Reason = crewletaiv1alpha1.ReasonUnmetered
		condition.Message = fmt.Sprintf("No ceiling is reached, and status.meter holds no total of %s, which closes "+
			"nothing until a meter writes one.", strings.Join(unmetered, ", "))
	default:
		condition.Reason = crewletaiv1alpha1.ReasonWithinCeilings
		condition.Message = "Every ceiling's total is below it."
	}
	if !meterStale(c, states, now) {
		return condition
	}
	condition.Reason = crewletaiv1alpha1.ReasonMeterStale
	if at := c.Status.Meter.ObservedAt; at != nil {
		condition.Message += fmt.Sprintf(" The meter last counted these totals at %s, more than five minutes ago, so "+
			"they may be behind what the boxes used; the quota stays as they decide until the meter writes again.",
			at.UTC().Format(time.RFC3339))
	} else {
		condition.Message += " status.meter does not say when the meter counted these totals (observedAt), so they " +
			"may be behind what the boxes used; the quota stays as they decide until the meter says when."
	}
	return condition
}

// boxCeilingsOutcome is what a Company's ceilings decide as of now, for a
// predicate to compare: which are reached, which unmetered and whether the
// meter is stale, not the totals or when they were counted, which a meter
// moves all the time and the periodic look picks up.
func boxCeilingsOutcome(c *crewletaiv1alpha1.Company, now time.Time) string {
	states, _ := boxCeilings(c)
	var reached, unmetered []string
	for _, s := range states {
		switch {
		case s.reached:
			reached = append(reached, s.name)
		case s.total == nil:
			unmetered = append(unmetered, s.name)
		}
	}
	return fmt.Sprintf("stale=%t reached=%s unmetered=%s",
		meterStale(c, states, now), strings.Join(reached, ","), strings.Join(unmetered, ","))
}

// boxCeilingsDecided passes a Company update that changes what its ceilings
// decide (boxCeilingsOutcome) on now's clock, which a meter's write of
// status.meter can, and no other status write does. A change of
// spec.boxCeilings is a new generation, which another predicate passes.
func boxCeilingsDecided(now func() time.Time) predicate.Funcs {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			old, ok := e.ObjectOld.(*crewletaiv1alpha1.Company)
			if !ok {
				return false
			}
			updated, ok := e.ObjectNew.(*crewletaiv1alpha1.Company)
			if !ok {
				return false
			}
			at := now()
			return boxCeilingsOutcome(old, at) != boxCeilingsOutcome(updated, at)
		},
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// boxesQuota is the boxes namespace's ResourceQuota spec.hard: the class's,
// with pods at 0 while one of the Company's ceilings is reached under box
// pods, so Kubernetes refuses every new box and lets running ones finish. A
// copy: the class is never changed.
func boxesQuota(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) corev1.ResourceList {
	hard := maps.Clone(class.Spec.Namespaces.PerCompany.Boxes.Quota)
	if _, closed := boxCeilings(c); closed && render.UsesBoxPods(class) {
		if hard == nil {
			hard = corev1.ResourceList{}
		}
		hard[corev1.ResourcePods] = resource.MustParse("0")
	}
	return hard
}

// The ephemeral storage every box pod is given under box pods where its class
// names none. The engine sets a box's CPU and memory alone, so the boxes
// LimitRange gives each box its disk: the scheduler reserves boxDiskRequest on
// the box's node, room for a clone, a build and a browser's shared memory,
// which Chromium keeps in /tmp (--disable-dev-shm-usage); the kubelet evicts a
// box whose home, /tmp and state write more than boxDiskLimit, so one box
// cannot fill its node's disk.
var (
	boxDiskRequest = resource.MustParse("2Gi")
	boxDiskLimit   = resource.MustParse("10Gi")
)

// boxesLimits is the boxes namespace's LimitRange item: the class's, with an
// ephemeral-storage request of boxDiskRequest and a max of boxDiskLimit under
// box pods where the class names ephemeral-storage nowhere in it. The API
// server makes a max the default limit of a container that states none, so
// every box is limited at it. A copy: the class is never changed.
func boxesLimits(class *crewletaiv1alpha1.EngineClass) *crewletaiv1alpha1.ContainerLimits {
	limits := class.Spec.Namespaces.PerCompany.Boxes.Containers.DeepCopy()
	if !render.UsesBoxPods(class) {
		return limits
	}
	for _, list := range []corev1.ResourceList{limits.Default, limits.DefaultRequest, limits.Max} {
		if _, named := list[corev1.ResourceEphemeralStorage]; named {
			return limits
		}
	}
	limits.DefaultRequest = withQuantity(limits.DefaultRequest, corev1.ResourceEphemeralStorage, boxDiskRequest)
	limits.Max = withQuantity(limits.Max, corev1.ResourceEphemeralStorage, boxDiskLimit)
	return limits
}

// withQuantity is list with name set to q, list itself when it is not nil.
func withQuantity(list corev1.ResourceList, name corev1.ResourceName, q resource.Quantity) corev1.ResourceList {
	if list == nil {
		list = corev1.ResourceList{}
	}
	list[name] = q.DeepCopy()
	return list
}

// boxLimits is limits.json, which the engine reads to say which ceiling
// holds a run back. Amounts are decimal strings; a ceiling the meter writes
// no total of has no spent or committed.
type boxLimits struct {
	Closed     bool              `json:"closed"`
	Ceilings   []boxLimitCeiling `json:"ceilings"`
	ObservedAt string            `json:"observed_at,omitempty"`
}

type boxLimitCeiling struct {
	Name      string `json:"name"`
	Limit     string `json:"limit"`
	Spent     string `json:"spent,omitempty"`
	Committed string `json:"committed,omitempty"`
	Reached   bool   `json:"reached"`
}

// boxLimitsJSON is the Company's limits.json. observed_at is when the meter
// counted the totals, never when the operator wrote them.
func boxLimitsJSON(c *crewletaiv1alpha1.Company) ([]byte, error) {
	states, closed := boxCeilings(c)
	limits := boxLimits{Closed: closed, Ceilings: make([]boxLimitCeiling, 0, len(states))}
	for _, s := range states {
		ceiling := boxLimitCeiling{Name: s.name, Limit: strconv.FormatInt(s.limit, 10), Reached: s.reached}
		if s.total != nil {
			ceiling.Spent = strconv.FormatInt(deref(s.total.Spent), 10)
			ceiling.Committed = strconv.FormatInt(deref(s.total.Committed), 10)
		}
		limits.Ceilings = append(limits.Ceilings, ceiling)
	}
	if at := c.Status.Meter.ObservedAt; at != nil {
		limits.ObservedAt = at.UTC().Format(time.RFC3339)
	}
	out, err := json.Marshal(limits)
	if err != nil {
		return nil, fmt.Errorf("encoding the box limits of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	return out, nil
}

// boxGuards are the guards of the Company's boxes namespace that follow its
// class's box pods and its ceilings: the quota, and under box pods the shape
// the admission policy holds every box pod to (boxShapeName), written
// before the engine is granted the namespace, and the ConfigMap the engine
// reads the ceilings from.
func boxGuards(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, boxes string,
) ([]runtime.ApplyConfiguration, error) {
	guards := make([]runtime.ApplyConfiguration, 0, 3)
	guards = append(guards, guardQuota(c, boxes, crewletaiv1alpha1.NamespaceComponentBoxes, boxesQuota(c, class)))
	if !render.UsesBoxPods(class) {
		return guards, nil
	}
	limits, err := boxLimitsJSON(c)
	if err != nil {
		return nil, err
	}
	labels := guardLabels(c, crewletaiv1alpha1.NamespaceComponentBoxes)
	return append(guards,
		corev1ac.ConfigMap(boxShapeName, boxes).WithLabels(labels).WithData(render.BoxShape(class)),
		corev1ac.ConfigMap(boxLimitsName, boxes).WithLabels(labels).
			WithData(map[string]string{boxLimitsKey: string(limits)})), nil
}

// keepBoxCeilings holds a Company its class does not accept to its ceilings:
// the engine keeps running what it runs, and its grant with it, so the quota
// still closes while a ceiling is reached, and finished box pods are still
// swept. The governing class decides, as for the access token
// (governingClass). It returns how soon to look again, 0 for never.
func (r *CompanyReconciler) keepBoxCeilings(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (time.Duration, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return 0, nil
	}
	governing, err := r.governingClass(ctx, c, class, false)
	if err != nil || !render.UsesBoxPods(governing) ||
		governing.Spec.Namespaces.Mode != crewletaiv1alpha1.CompanyNamespacesPerCompany {
		return 0, err
	}
	guards, err := boxGuards(c, governing, boxes)
	if err != nil {
		return 0, err
	}
	for _, obj := range guards {
		if err := r.Apply(ctx, obj, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
			return 0, fmt.Errorf("applying a guard of the Company's boxes namespace: %w", err)
		}
	}
	meta.SetStatusCondition(&c.Status.Conditions, boxesOpen(c, r.now()))
	return boxPodsResync, r.sweepBoxPods(ctx, boxes)
}

// reconcileBoxEngine grants the Company's engine its boxes namespace under a
// class with box pods and sweeps the box pods its engine left, or withdraws
// the grant and everything made under it where the class has none. A grant
// the API server refuses holds the pods as they are: an engine that cannot
// start a box would hold every run. It returns that hold and how soon to
// look again.
func (r *CompanyReconciler) reconcileBoxEngine(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*held, time.Duration, error) {
	if !render.UsesBoxPods(class) {
		left, err := r.withdrawBoxEngine(ctx, c)
		if err != nil {
			return nil, 0, err
		}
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
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		// boxPods requires namespaces mode PerCompany, which runs no engine
		// before both namespaces are guarded.
		return nil, 0, fmt.Errorf("company %s/%s has no boxes namespace in its status", c.Namespace, c.Name)
	}
	notBound, err := r.grantBoxEngine(ctx, c, boxes)
	if err != nil {
		return nil, 0, err
	}
	if err := r.sweepBoxPods(ctx, boxes); err != nil {
		return nil, 0, err
	}
	if notBound == "" {
		return nil, boxPodsResync, nil
	}
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxesOpen, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonBoxEngineNotBound, Message: notBound, ObservedGeneration: c.Generation,
	})
	return &held{reason: crewletaiv1alpha1.ReasonBoxEngineNotBound, message: notBound + " The pods are held as they are."},
		boxPodsResync, nil
}

// grantBoxEngine binds BoxEngineRole to the Company's engine ServiceAccount
// in its boxes namespace, and nowhere else, having recorded the grant on the
// namespace first. It returns why the engine is not granted it, "" once it
// is: a RoleBinding of the name that is not the operator's, or one the API
// server refuses (the manager was given no right to bind the role).
func (r *CompanyReconciler) grantBoxEngine(ctx context.Context, c *crewletaiv1alpha1.Company, boxes string) (string, error) {
	workload := engineNamespace(c)
	account := serviceAccountName(c)
	existing := &metav1.PartialObjectMetadata{}
	existing.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("RoleBinding"))
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: boxes, Name: BoxEngineRole}, existing)
	switch {
	case err == nil && existing.Labels[managedByLabel] != FieldOwner:
		return fmt.Sprintf("RoleBinding %s/%s exists and is not the operator's, so the Company's engine is granted "+
			"nothing in its boxes namespace; remove it to have the operator grant ServiceAccount %s/%s the namespace.",
			boxes, BoxEngineRole, workload, account), nil
	case err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err):
		return "", fmt.Errorf("reading RoleBinding %s/%s: %w", boxes, BoxEngineRole, err)
	}
	recorded, err := r.boxEngineGrant(ctx, r.APIReader, boxes)
	if err != nil {
		return "", err
	}
	if err := r.recordBoxEngineGrant(ctx, boxes, recorded, workload+"/"+account); err != nil {
		return "", err
	}
	err = r.Apply(ctx, boxEngineBinding(c, boxes), client.FieldOwner(FieldOwner), client.ForceOwnership)
	if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
		return fmt.Sprintf("The operator could not grant the Company's engine (ServiceAccount %s/%s) its boxes "+
			"namespace %s (RoleBinding %s to ClusterRole %s), so the engine could start no box: %s Install the "+
			"operator's company namespace rights (the chart's companyNamespaces.enabled, or config/company-namespaces), "+
			"which hold the ClusterRole and the right to bind it.",
			workload, account, boxes, BoxEngineRole, BoxEngineRole, ended(err.Error())), nil
	}
	return "", err
}

// boxEngineBinding is the RoleBinding that grants the Company's engine
// ServiceAccount BoxEngineRole in its boxes namespace: one subject, the
// engine's own account in its workload namespace.
func boxEngineBinding(c *crewletaiv1alpha1.Company, boxes string) *rbacv1ac.RoleBindingApplyConfiguration {
	return rbacv1ac.RoleBinding(BoxEngineRole, boxes).
		WithLabels(guardLabels(c, crewletaiv1alpha1.NamespaceComponentBoxes)).
		WithRoleRef(rbacv1ac.RoleRef().WithAPIGroup(rbacv1.GroupName).WithKind("ClusterRole").WithName(BoxEngineRole)).
		WithSubjects(rbacv1ac.Subject().WithKind(rbacv1.ServiceAccountKind).
			WithName(serviceAccountName(c)).WithNamespace(engineNamespace(c)))
}

// boxEngineGrant reads the annotations of the boxes namespace through
// reader: nil where the namespace is gone, and every grant in it with it.
func (r *CompanyReconciler) boxEngineGrant(ctx context.Context, reader client.Reader, boxes string) (map[string]string, error) {
	ns := &metav1.PartialObjectMetadata{}
	ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	err := reader.Get(ctx, types.NamespacedName{Name: boxes}, ns)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading Namespace %s: %w", boxes, err)
	}
	if ns.Annotations == nil {
		return map[string]string{}, nil
	}
	return ns.Annotations, nil
}

// recordBoxEngineGrant records grantee as granted in the boxes namespace, or
// no grant for "", where its annotations as read say otherwise; nothing
// where the namespace is gone.
func (r *CompanyReconciler) recordBoxEngineGrant(
	ctx context.Context, boxes string, annotations map[string]string, grantee string,
) error {
	if annotations == nil || annotations[boxEngineGrantAnnotation] == grantee {
		return nil
	}
	value := any(grantee)
	if grantee == "" {
		value = nil
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"annotations": map[string]any{boxEngineGrantAnnotation: value}}})
	if err != nil {
		return err
	}
	ns := &metav1.PartialObjectMetadata{}
	ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	ns.SetName(boxes)
	if err := r.Patch(ctx, ns, client.RawPatch(types.MergePatchType, patch), client.FieldOwner(FieldOwner)); err != nil {
		return fmt.Errorf("recording the box engine grant %q on Namespace %s: %w", grantee, boxes, err)
	}
	return nil
}

// grantLeft is what is left of an engine's grant and boxes the operator is
// removing: why it is not all gone, and how soon to look again; zero once
// gone.
type grantLeft struct {
	message string
	again   time.Duration
}

// withdrawBoxEngine withdraws the engine's grant from the Company's boxes
// namespace once its class has no box pods, with the box pods and Secrets the
// engine made there and the operator's ConfigMap (removeBoxEngine), and the
// grant's record once a fresh look finds none of it left. The record and
// BoxesOpen are kept until then: without either there is no grant to look
// for.
func (r *CompanyReconciler) withdrawBoxEngine(ctx context.Context, c *crewletaiv1alpha1.Company) (grantLeft, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return grantLeft{}, nil
	}
	if meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxesOpen) == nil {
		// A class that never had box pods is the common case, and the
		// cache answers it. A record the cache holds no copy of yet is read
		// on the reconcile its arrival brings (namespaceChanged).
		cached, err := r.boxEngineGrant(ctx, r.Client, boxes)
		if err != nil || cached[boxEngineGrantAnnotation] == "" {
			return grantLeft{}, err
		}
	}
	recorded, err := r.boxEngineGrant(ctx, r.APIReader, boxes)
	if err != nil || recorded == nil {
		return grantLeft{}, err
	}
	grantee := cmp.Or(recorded[boxEngineGrantAnnotation], "the Company's engine")
	lead := fmt.Sprintf("The class has no box pods, so the operator removes what %s was granted and made in the "+
		"Company's boxes namespace %s (RoleBinding %s, its box pods and Secrets, and ConfigMaps %s and %s), and keeps "+
		"the grant's record until all of it is gone", grantee, boxes, BoxEngineRole, boxLimitsName, boxShapeName)
	left, err := r.removeBoxEngine(ctx, boxes, lead)
	switch {
	case apierrors.IsForbidden(err):
		return grantLeft{again: forbiddenRetry, message: fmt.Sprintf("%s, but it may not remove them: %s It tries "+
			"again every minute: give the manager its company namespace rights again (the chart's "+
			"companyNamespaces.enabled, or config/company-namespaces).", lead, ended(err.Error()))}, nil
	case err != nil || left.message != "":
		return left, err
	}
	return grantLeft{}, r.recordBoxEngineGrant(ctx, boxes, recorded, "")
}

// releaseBoxes keeps a deleted Company, and its boxes namespace, until what
// its engine was granted and made there is gone, having removed it once the
// engine has stopped: a box pod a finalizer holds would otherwise outlive the
// Company in a namespace that never finishes terminating. It reports what is
// left on BoxesOpen, rights it lacks as for namespaces it may not delete,
// and whether it keeps the Company. A namespace no engine was granted holds
// none of it: the grant is recorded before it is made, and the record goes
// only once nothing made under it is left.
func (r *CompanyReconciler) releaseBoxes(ctx context.Context, c *crewletaiv1alpha1.Company) (bool, ctrl.Result, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return false, ctrl.Result{}, nil
	}
	if recorded, err := r.boxEngineGrant(ctx, r.APIReader, boxes); err != nil || recorded[boxEngineGrantAnnotation] == "" {
		return false, ctrl.Result{}, err
	}
	left, err := r.removeBoxEngine(ctx, boxes, fmt.Sprintf("The Company is being deleted, so the operator removes "+
		"the box pods and what its engine was granted in the boxes namespace %s, and keeps the Company and that "+
		"namespace until all of it is gone", boxes))
	if apierrors.IsForbidden(err) {
		result, err := r.namespacesNotDeleted(ctx, c, err)
		return true, result, err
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

// removeBoxEngine deletes the engine's grant in the boxes namespace, the box
// pods and Secrets it made there and the operator's ConfigMaps, and says what
// a fresh look still finds, after lead, which says why: zero once all is
// gone. A refusal of the manager's rights is the caller's to report.
func (r *CompanyReconciler) removeBoxEngine(ctx context.Context, boxes, lead string) (grantLeft, error) {
	left, err := r.boxPodsLeft(ctx, boxes, true)
	if err == nil {
		left, err = r.boxPodsLeft(ctx, boxes, false)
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

// boxPodsLeft reads, from the API server, the operator's grant in the boxes
// namespace, every box pod and Secret the engine made there and the
// operator's ConfigMaps, deleting each where remove is set (the grant first,
// so the engine makes nothing more there), and names them. An object of the
// grant's or a ConfigMap's name that is not the operator's is not its to
// remove. A pod already being deleted is not deleted again.
func (r *CompanyReconciler) boxPodsLeft(ctx context.Context, boxes string, remove bool) ([]boxLeft, error) {
	var left []boxLeft
	drop := func(kind string, obj client.Object, node string) error {
		left = append(left, boxLeft{
			name: kind + " " + obj.GetName(), node: node, deletedAt: obj.GetDeletionTimestamp(), finalizers: obj.GetFinalizers(),
		})
		if !remove || obj.GetDeletionTimestamp() != nil {
			return nil
		}
		uid := obj.GetUID()
		if err := client.IgnoreNotFound(r.Delete(ctx, obj, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting %s %s/%s: %w", kind, boxes, obj.GetName(), err)
		}
		return nil
	}
	if err := r.dropOperatorObject(ctx, boxes, rbacv1.SchemeGroupVersion.WithKind("RoleBinding"), BoxEngineRole, drop); err != nil {
		return nil, err
	}
	// Whole pods, for the node each was placed on.
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(boxes), boxSelector); err != nil {
		return nil, fmt.Errorf("listing the box Pods in %s: %w", boxes, err)
	}
	for i := range pods.Items {
		if err := drop("Pod", &pods.Items[i], pods.Items[i].Spec.NodeName); err != nil {
			return nil, err
		}
	}
	secrets := &metav1.PartialObjectMetadataList{}
	secrets.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("SecretList"))
	if err := r.APIReader.List(ctx, secrets, client.InNamespace(boxes), boxSelector); err != nil {
		return nil, fmt.Errorf("listing the box Secrets in %s: %w", boxes, err)
	}
	for i := range secrets.Items {
		obj := &secrets.Items[i]
		obj.SetGroupVersionKind(secretGVK)
		if err := drop(secretGVK.Kind, obj, ""); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{boxShapeName, boxLimitsName} {
		if err := r.dropOperatorObject(ctx, boxes, corev1.SchemeGroupVersion.WithKind("ConfigMap"), name, drop); err != nil {
			return nil, err
		}
	}
	return left, nil
}

// dropOperatorObject hands drop the object of gvk and name in the boxes
// namespace, read from the API server, where it is the operator's.
func (r *CompanyReconciler) dropOperatorObject(
	ctx context.Context, boxes string, gvk schema.GroupVersionKind, name string,
	drop func(kind string, obj client.Object, node string) error,
) error {
	obj := &metav1.PartialObjectMetadata{}
	obj.SetGroupVersionKind(gvk)
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: boxes, Name: name}, obj)
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("reading %s %s/%s: %w", gvk.Kind, boxes, name, err)
	case obj.Labels[managedByLabel] != FieldOwner:
		return nil
	}
	return drop(gvk.Kind, obj, "")
}

// sweepBoxPods deletes, in the boxes namespace, the box pods whose engine
// left them (boxPodExpired), each by its UID. A deleted pod's Secret goes
// with it, through its owner reference.
func (r *CompanyReconciler) sweepBoxPods(ctx context.Context, boxes string) error {
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(boxes), boxSelector); err != nil {
		return fmt.Errorf("listing the box pods in %s: %w", boxes, err)
	}
	now := r.now()
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !boxPodExpired(pod, now) {
			continue
		}
		uid := pod.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, pod, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting box pod %s/%s: %w", boxes, pod.Name, err)
		}
	}
	return nil
}

// boxPodExpired is whether a box pod is one its engine no longer drives, as
// of now: finished (Succeeded or Failed) more than boxFinishedTTL ago, or
// still Pending boxPendingTTL after its creation. The engine removes its own
// boxes far sooner; these are an engine's that is gone. A pod already being
// deleted is left to whoever holds it.
func boxPodExpired(pod *corev1.Pod, now time.Time) bool {
	if pod.DeletionTimestamp != nil {
		return false
	}
	switch pod.Status.Phase {
	case corev1.PodSucceeded, corev1.PodFailed:
		return now.Sub(boxPodFinishedAt(pod)) > boxFinishedTTL
	case corev1.PodPending:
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

// boxPodsEgress admits an engine pod of a class with box pods to its boxes
// on their port, and to the API server's endpoints it starts them through;
// nothing for a class without box pods.
func boxPodsEgress(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration {
	if !render.UsesBoxPods(class) || c.Status.Namespaces.Boxes == "" {
		return nil
	}
	api := &class.Spec.BoxPods.APIServer
	endpoints := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, len(api.CIDRs))
	for _, block := range api.CIDRs {
		endpoints = append(endpoints, networkingv1ac.NetworkPolicyPeer().WithIPBlock(networkingv1ac.IPBlock().WithCIDR(block)))
	}
	return []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration{
		networkingv1ac.NetworkPolicyEgressRule().WithPorts(tcpPort(render.BoxPort)).
			WithTo(namespacesNamed(c.Status.Namespaces.Boxes)),
		networkingv1ac.NetworkPolicyEgressRule().WithPorts(tcpPort(cmp.Or(api.Port, defaultAPIServerPort))).
			WithTo(endpoints...),
	}
}

// defaultAPIServerPort is the API server endpoints' port where a class
// leaves it unset, as the API defaults it.
const defaultAPIServerPort int32 = 443

// boxesIngress admits the Company's engine pods, data and seat pods alike,
// to every box pod of its boxes namespace on the box port.
func boxesIngress(c *crewletaiv1alpha1.Company, workload string) *networkingv1ac.NetworkPolicyIngressRuleApplyConfiguration {
	from := make([]*networkingv1ac.NetworkPolicyPeerApplyConfiguration, 0, 2)
	for _, component := range []string{componentData, componentSeats} {
		from = append(from, namespacesNamed(workload).
			WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, component))))
	}
	return networkingv1ac.NetworkPolicyIngressRule().WithPorts(tcpPort(render.BoxPort)).WithFrom(from...)
}
