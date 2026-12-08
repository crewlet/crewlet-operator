package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// statusConflictRetry is how soon a Company whose status write conflicted is
// reconciled again: long enough for the cache to have caught up with the
// write that conflicted, which is usually the config reconciler's.
const statusConflictRetry = 500 * time.Millisecond

// CompanyReconciler reconciles Company objects. It decides whether a Company
// is one the operator can act on (Accepted), and for an accepted one makes the
// engine exist and be reachable: the keyring and API tokens, the bootstrap
// document, the data StatefulSet, the seat pools' StatefulSets, the Services,
// the routes and the network policies (RuntimeReady, Exposed, SeatsPlaced).
// It also owns the Ready summary.
//
// The company document is not its concern: that is the config reconciler's,
// which owns the SecretsSynced and ConfigApplied conditions and
// status.config. Each writes only the status fields it owns, each with an
// optimistic lock, so neither overwrites the other's.
type CompanyReconciler struct {
	client.Client

	// APIReader reads from the API server directly. Secrets and Pods are
	// read through it and never through the cache: the manager caches
	// Secrets as metadata only, so that it does not hold every Secret of the
	// cluster in memory, and does not cache Pods at all.
	APIReader client.Reader

	// GatewayAPI is whether the cluster serves Gateway API HTTPRoutes,
	// detected once when the manager starts (GatewayAPIInstalled).
	GatewayAPI bool

	// OperatorNamespace is the namespace the operator runs in, whose
	// operator pods every engine's port admits under networkPolicy Isolated
	// so that the operator can reach the engines it configures. It is empty
	// when the operator runs outside the cluster.
	OperatorNamespace string

	// OperatorPodLabels select the operator's own pods in OperatorNamespace,
	// which the engines' network policies admit: not the whole namespace,
	// which other workloads may share.
	OperatorPodLabels map[string]string

	// Recorder records the events the reconciler emits on Companies.
	Recorder events.EventRecorder

	// Engines reaches a Company's engine, for the company document a
	// preflight validates beside crewlet.yaml and, through the operate
	// routes, for its scheduled backups and the notice that tells its members
	// why its boxes are closed. Unset, a preflight validates crewlet.yaml
	// alone, no backup is taken and no notice written.
	Engines EngineResolver

	// Clock is the time the backup schedule and the box budget keep; unset,
	// the system's.
	Clock func() time.Time

	// VaultTokenFile holds the operator's own projected service account
	// token for Vault, read at each login, for a class that keeps its
	// companies' keyrings there (spec.keyring.source Vault).
	VaultTokenFile string

	// backupCalls are the backups engines are taking (backups()).
	backupCalls *backupCalls
	backupsOnce sync.Once

	// retries are the companies waiting on Vault for a keyring
	// (vaultBackoff()).
	retries     *vaultRetries
	retriesOnce sync.Once

	// noticeLooks are the last looks at each Company's boxes notice
	// (boxesNotices()).
	noticeLooks *boxesNotices
	noticesOnce sync.Once
}

// Writes use server-side apply or patch, never update, so no rule grants
// update except on companies/finalizers, which is how the API server lets an
// owner reference block its owner's deletion.
//
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies/status,verbs=get;patch
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies/finalizers,verbs=update
// +kubebuilder:rbac:groups=crewlet.ai,resources=engineclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups=crewlet.ai,resources=seats;mcpservers,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets;services;serviceaccounts,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=list;delete
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=resourcequotas;limitranges,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=persistentvolumeclaims,verbs=get;list;watch;patch;delete
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses;networkpolicies,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=gateways,verbs=get

// Reconcile brings a Company's engine to what the Company and its class ask
// for and records what it found in the Company's status; for a deleted
// Company, it stops the engine and releases the Company.
func (r *CompanyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	company := &crewletaiv1alpha1.Company{}
	if err := r.Get(ctx, req.NamespacedName, company); err != nil {
		// A request can outlive its object: the key of a Company deleted
		// since it was queued is not an error.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !company.DeletionTimestamp.IsZero() {
		// Where the engine runs is read from the namespaces that carry the
		// Company's UID, never from status alone, which a refusal may have
		// written over: a deletion that cannot find them waits (ADR-0009).
		owned, err := r.ownedNamespaces(ctx, company)
		if err != nil {
			return ctrl.Result{}, err
		}
		company.Status.Namespaces = owned
		return r.finalize(ctx, company)
	}

	base := company.DeepCopy()
	var (
		class                 *crewletaiv1alpha1.EngineClass
		isAccepted, finished  bool
		runErr, namespacesErr error
		// again is how soon the Company is looked at again unasked: a step the
		// runtime waits on, or the next look at a class's objects.
		again time.Duration
	)
	// WHATEVER STOPS THE RECONCILE BELOW, an error or a panic included, a class that publishes no
	// access token keeps its guarantee: finish runs on every return, and a panic goes on after it.
	defer func() {
		if finished {
			return
		}
		p := recover()
		_, _ = r.finish(ctx, company, base, class, isAccepted, fmt.Errorf("the reconcile panicked: %v", p), nil, 0)
		panic(p)
	}()
	run := func() error {
		owned, err := r.ownedNamespaces(ctx, company)
		if err != nil {
			return err
		}
		if !controllerutil.ContainsFinalizer(company, crewletaiv1alpha1.CompanyFinalizer) {
			patched := company.DeepCopy()
			controllerutil.AddFinalizer(patched, crewletaiv1alpha1.CompanyFinalizer)
			if err := r.Patch(ctx, patched, client.MergeFromWithOptions(company, client.MergeFromWithOptimisticLock{})); err != nil {
				return fmt.Errorf("adding the finalizer to Company %s: %w", req.NamespacedName, err)
			}
			company, base = patched, patched.DeepCopy()
		}
		company.Status.Namespaces = owned
		// Decided, and kept for the guarantee, before the runtime runs: a panic in it must still
		// see the class the Company names and whether it is accepted.
		class, isAccepted, err = r.decideAccepted(ctx, company)
		// THE BOX BUDGET FIRST, whatever fails after: its error is returned
		// once the rest has run.
		held, holdErr := r.holdBoxBudget(ctx, company, class, isAccepted)
		if err != nil {
			return errors.Join(err, holdErr)
		}
		if isAccepted && class != nil && company.Status.APITokens.ClassName == "" {
			// NOTHING RECORDED YET (as after an upgrade), and held, the template may stay unwritten:
			// the class it runs under is the one accepted now, so a later refusal cannot change it.
			company.Status.APITokens.ClassName = class.Name
		}
		namespacesErr, again, err = r.reconcileAllowed(ctx, company, class, isAccepted, held)
		return errors.Join(holdErr, err)
	}
	runErr = run()
	finished = true
	return r.finish(ctx, company, base, class, isAccepted, runErr, namespacesErr, again)
}

// finish holds the Company to its governing class's token guarantee whatever the reconcile met
// (keepWithdrawn, stopAsDecided), and writes its status, on an error path too, so that what the
// guarantee changed (apiAccessSecretRef unset, its conditions) is kept; runErr is returned after.
func (r *CompanyReconciler) finish(
	ctx context.Context, company, base *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	isAccepted bool, runErr, namespacesErr error, again time.Duration,
) (ctrl.Result, error) {
	withdrawal, withdrawErr := r.keepWithdrawn(ctx, company, class, isAccepted)
	stopping, stopErr := r.stopAsDecided(ctx, company)
	failed := errors.Join(runErr, withdrawErr, stopErr)
	ready := summarize(company)
	ready.ObservedGeneration = company.Generation
	meta.SetStatusCondition(&company.Status.Conditions, ready)
	if failed == nil {
		company.Status.ObservedGeneration = company.Generation
	}

	// The optimistic lock makes a status write fail, and the reconcile
	// retry, rather than drop a condition the config reconciler wrote since
	// the Company was read: a merge patch replaces the whole list.
	// The webhooks host has a write of its own (recordWebhooksHost), which
	// this one leaves alone.
	company.Status.Endpoints.WebhooksHost = base.Status.Endpoints.WebhooksHost
	key := client.ObjectKeyFromObject(company)
	if err := r.Status().Patch(ctx, company, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		if failed != nil {
			return ctrl.Result{}, errors.Join(failed, fmt.Errorf("updating the status of Company %s: %w", key, err))
		}
		if apierrors.IsConflict(err) {
			// Routine, with two reconcilers writing one status: the
			// Company changed since the cache served it. Not an error,
			// which would log a stack trace and back off.
			logf.FromContext(ctx).V(1).Info("The Company changed while it was reconciled; reconciling it again")
			return ctrl.Result{RequeueAfter: statusConflictRetry}, nil
		}
		return ctrl.Result{}, fmt.Errorf("updating the status of Company %s: %w", key, err)
	}
	if failed != nil {
		return ctrl.Result{}, failed
	}
	if namespacesErr != nil {
		return ctrl.Result{}, namespacesErr
	}
	logf.FromContext(ctx).V(1).Info("Reconciled the Company", "ready", ready.Status, "reason", ready.Reason)
	if runtime := meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady); runtime != nil &&
		runtime.Reason == crewletaiv1alpha1.ReasonSuspending {
		// The data pods stop once the seat pods are gone, which nothing
		// the operator watches announces reliably: it does not watch Pods.
		return ctrl.Result{RequeueAfter: drainPollInterval}, nil
	}
	return soonest(withdrawal, stopping, ctrl.Result{RequeueAfter: again}), nil
}

// soonest is the result that looks again first.
func soonest(results ...ctrl.Result) ctrl.Result {
	var out ctrl.Result
	for _, r := range results {
		if r.RequeueAfter > 0 && (out.RequeueAfter == 0 || r.RequeueAfter < out.RequeueAfter) {
			out.RequeueAfter = r.RequeueAfter
		}
	}
	return out
}

// decideAccepted decides whether the Company is accepted, records it as Accepted, and returns the
// class it named (nil where none resolves) and whether it was accepted.
func (r *CompanyReconciler) decideAccepted(
	ctx context.Context, company *crewletaiv1alpha1.Company,
) (*crewletaiv1alpha1.EngineClass, bool, error) {
	class, accepted, err := r.accept(ctx, company)
	if err != nil {
		return nil, false, err
	}
	accepted.Type = crewletaiv1alpha1.ConditionAccepted
	accepted.ObservedGeneration = company.Generation
	meta.SetStatusCondition(&company.Status.Conditions, accepted)
	return class, accepted.Status == metav1.ConditionTrue, nil
}

// reconcileAllowed reconciles what acceptance allows: the namespaces and runtime of an accepted
// Company, or, refused, only a suspension. It returns an error from the namespaces, reported after
// the status is written, how soon to look at the Company again unasked, and an error to retry.
//
// A Company that is no longer accepted (its class was deleted, say) keeps the engine it has, unless
// no class governs it (governingClass): the runtime conditions keep the generation they describe,
// and Ready says why nothing changes. Suspending is the exception. It is how a platform stops a
// tenant's engine and keeps its data, and it needs nothing a refusal could be about, so it takes
// effect whatever else is wrong: otherwise a tenant could keep a suspended engine running by
// declaring one Seat more than its class allows. A box budget holds for the same reason
// (keepBoxBudget).
func (r *CompanyReconciler) reconcileAllowed(
	ctx context.Context, company *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, isAccepted bool,
	held *boxBudgetJudgement,
) (error, time.Duration, error) {
	if isAccepted {
		// A namespace error is on NamespacesReady already: the status is
		// written before the reconcile is retried for it.
		namespacesErr := r.reconcileNamespaces(ctx, company, class, held)
		var again time.Duration
		if listsObjects(class) {
			again = objectsResync
		}
		allowed, err := r.namespacesAllowRuntime(ctx, company, class)
		if err != nil {
			return namespacesErr, again, err
		}
		if !allowed {
			if suspended(company) {
				return namespacesErr, again, r.stop(ctx, company)
			}
			return namespacesErr, again, nil
		}
		// The soonest of the objects' next look, a step the runtime waits on
		// and the next step of the scheduled backups.
		due, err := r.reconcileRuntime(ctx, company, class)
		if err != nil {
			return namespacesErr, again, err
		}
		backups, err := r.reconcileBackups(ctx, company, class)
		return namespacesErr, soonest(ctrl.Result{RequeueAfter: again}, ctrl.Result{RequeueAfter: due},
			ctrl.Result{RequeueAfter: backups}).RequeueAfter, err
	}
	var stopErr error
	if suspended(company) {
		stopErr = r.stop(ctx, company)
	}
	// The engine keeps what it runs and the grant it was given, so its box
	// budget still closes its boxes' quota.
	keep, err := r.keepBoxBudget(ctx, company, class, held)
	return nil, keep, errors.Join(stopErr, err)
}

// listsObjects reports whether a class applies objects of its own in each
// company's namespaces, which no watch of the operator's follows.
func listsObjects(class *crewletaiv1alpha1.EngineClass) bool {
	settings := &class.Spec.Namespaces.PerCompany
	return class.Spec.Namespaces.Mode == crewletaiv1alpha1.CompanyNamespacesPerCompany &&
		len(settings.Workload.Objects)+len(settings.Boxes.Objects) > 0
}

// accept returns the EngineClass of a Company and its Accepted condition,
// without the condition's type and generation; the class is nil when it does
// not resolve. An error is one the reconcile should be retried for (the API
// server did not answer); everything about the Company itself is a condition.
func (r *CompanyReconciler) accept(
	ctx context.Context, company *crewletaiv1alpha1.Company,
) (*crewletaiv1alpha1.EngineClass, metav1.Condition, error) {
	class, refused, err := engineClassOf(ctx, r.Client, company)
	if err != nil {
		return nil, metav1.Condition{}, err
	}
	if refused != nil {
		return nil, *refused, nil
	}
	refused, err = r.namespaceAllowed(ctx, company, class)
	if err != nil {
		return nil, metav1.Condition{}, err
	}
	if refused != nil {
		return class, *refused, nil
	}
	refused, err = r.placeUnchanged(ctx, company, class)
	if err != nil {
		return nil, metav1.Condition{}, err
	}
	if refused != nil {
		return class, *refused, nil
	}
	condition, err := r.withinLimits(ctx, company, class)
	return class, condition, err
}

// namespaceAllowed returns the Accepted=False condition of a Company whose
// namespace its class's spec.allowedNamespaces does not select, or nil.
func (r *CompanyReconciler) namespaceAllowed(
	ctx context.Context, company *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*metav1.Condition, error) {
	if class.Spec.AllowedNamespaces == nil {
		return nil, nil
	}
	selector, err := metav1.LabelSelectorAsSelector(class.Spec.AllowedNamespaces)
	if err != nil {
		// The API server does not check a selector in a custom resource.
		// One that cannot be read admits nothing: the class's author meant
		// to restrict it.
		return classNotAllowed(fmt.Sprintf("EngineClass %s's spec.allowedNamespaces is not a valid label selector (%v), "+
			"so it admits no namespace until it is corrected.", class.Name, err)), nil
	}
	ns := &metav1.PartialObjectMetadata{}
	ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	if err := r.Get(ctx, types.NamespacedName{Name: company.Namespace}, ns); err != nil {
		return nil, fmt.Errorf("reading Namespace %s: %w", company.Namespace, err)
	}
	if selector.Matches(labels.Set(ns.Labels)) {
		return nil, nil
	}
	return classNotAllowed(fmt.Sprintf("EngineClass %s does not admit Companies in namespace %s: its labels do not match "+
		"the class's spec.allowedNamespaces (%s). Name another class, or have the platform admit the namespace.",
		class.Name, company.Namespace, selector)), nil
}

func classNotAllowed(message string) *metav1.Condition {
	return &metav1.Condition{
		Status:  metav1.ConditionFalse,
		Reason:  crewletaiv1alpha1.ReasonClassNotAllowed,
		Message: message,
	}
}

// withinLimits returns the Accepted condition of a Company whose class
// resolves: whether its Seats and MCPServers stay within the class's limits.
func (r *CompanyReconciler) withinLimits(
	ctx context.Context, company *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (metav1.Condition, error) {

	limits := class.Spec.Limits
	if limits.MaxSeats != nil {
		seats := &crewletaiv1alpha1.SeatList{}
		if err := r.List(ctx, seats, client.InNamespace(company.Namespace)); err != nil {
			return metav1.Condition{}, fmt.Errorf("listing the Seats of Company %s/%s: %w", company.Namespace, company.Name, err)
		}
		n := countOf(seats.Items, company.Name, func(s crewletaiv1alpha1.Seat) string { return s.Spec.CompanyRef.Name })
		if n > *limits.MaxSeats {
			return limitExceeded("Seats", n, class.Name, "maxSeats", *limits.MaxSeats), nil
		}
	}
	if limits.MaxMCPServers != nil {
		servers := &crewletaiv1alpha1.MCPServerList{}
		if err := r.List(ctx, servers, client.InNamespace(company.Namespace)); err != nil {
			return metav1.Condition{}, fmt.Errorf("listing the MCPServers of Company %s/%s: %w", company.Namespace, company.Name, err)
		}
		n := countOf(servers.Items, company.Name, func(s crewletaiv1alpha1.MCPServer) string { return s.Spec.CompanyRef.Name })
		if n > *limits.MaxMCPServers {
			return limitExceeded("MCPServers", n, class.Name, "maxMCPServers", *limits.MaxMCPServers), nil
		}
	}

	return metav1.Condition{
		Status:  metav1.ConditionTrue,
		Reason:  crewletaiv1alpha1.ReasonValid,
		Message: fmt.Sprintf("The Company runs with EngineClass %s and is within its limits.", class.Name),
	}, nil
}

// engineClassOf resolves the EngineClass a Company runs with: the one it
// names, or else the one class annotated as the default. When it cannot, it
// returns the Accepted=False condition that says why instead. Both
// reconcilers resolve it this way, so they never disagree on a Company's
// class.
func engineClassOf(
	ctx context.Context, r client.Reader, company *crewletaiv1alpha1.Company,
) (*crewletaiv1alpha1.EngineClass, *metav1.Condition, error) {
	if name := company.Spec.EngineClassName; name != "" {
		class := &crewletaiv1alpha1.EngineClass{}
		err := r.Get(ctx, types.NamespacedName{Name: name}, class)
		if apierrors.IsNotFound(err) {
			return nil, classNotFound(fmt.Sprintf("EngineClass %s does not exist.", name)), nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("reading EngineClass %s: %w", name, err)
		}
		return class, nil, nil
	}

	classes := &crewletaiv1alpha1.EngineClassList{}
	if err := r.List(ctx, classes); err != nil {
		return nil, nil, fmt.Errorf("listing EngineClasses: %w", err)
	}
	var defaults []*crewletaiv1alpha1.EngineClass
	for i := range classes.Items {
		if classes.Items[i].Annotations[crewletaiv1alpha1.DefaultEngineClassAnnotation] == "true" {
			defaults = append(defaults, &classes.Items[i])
		}
	}
	switch len(defaults) {
	case 1:
		return defaults[0], nil, nil
	case 0:
		return nil, classNotFound(fmt.Sprintf(
			"spec.engineClassName is unset and no EngineClass is annotated %s=true.",
			crewletaiv1alpha1.DefaultEngineClassAnnotation)), nil
	default:
		// Picking one would make which class a Company gets depend on list
		// order; the platform has to settle it.
		names := make([]string, 0, len(defaults))
		for _, c := range defaults {
			names = append(names, c.Name)
		}
		slices.Sort(names)
		return nil, classNotFound(fmt.Sprintf(
			"spec.engineClassName is unset and %d EngineClasses are annotated %s=true (%s): name one, or leave one default.",
			len(defaults), crewletaiv1alpha1.DefaultEngineClassAnnotation, strings.Join(names, ", "))), nil
	}
}

func classNotFound(message string) *metav1.Condition {
	return &metav1.Condition{
		Status:  metav1.ConditionFalse,
		Reason:  crewletaiv1alpha1.ReasonEngineClassNotFound,
		Message: message,
	}
}

func limitExceeded(kind string, n int32, class, limit string, max int32) metav1.Condition {
	return metav1.Condition{
		Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonLimitExceeded,
		Message: fmt.Sprintf("The Company has %d %s; EngineClass %s allows %d (spec.limits.%s).",
			n, kind, class, max, limit),
	}
}

// countOf counts the items that belong to the company named.
func countOf[T any](items []T, company string, companyOf func(T) string) int32 {
	var n int32
	for _, item := range items {
		if companyOf(item) == company {
			n++
		}
	}
	return n
}

// SetupWithManager sets up the controller with the Manager.
//
// A Company is re-run by its own spec changes, by a change of the
// ConfigApplied condition the config reconciler writes (Ready summarises it),
// and by changes to what it owns. Its acceptance and its engine also depend on
// objects it does not own: the EngineClasses (one may appear, disappear,
// change, or become the default), the labels of its namespace, which the
// class may admit by, the Seats and MCPServers its limits count,
// the platform's Secrets its class copies into its namespace, and a keyring
// or tokens Secret another controller supplies, and another Company's record
// of a webhooks host (webhooksHostOf). Each of those enqueues the Companies
// it can affect.
//
// Everything owned except the StatefulSet is watched as metadata only: the
// reconciler writes those objects whole with server-side apply and reads the
// status it needs from the apply's answer, so a full cache of every Secret,
// ConfigMap and Service in the cluster would buy nothing. The quotas the
// operator keeps are watched whole, so that a change of their status alone
// can be told from one of their spec (quotaChanged).
//
// companyWorkers Companies are reconciled at once, never one Company twice:
// what one Company's reconcile writes that another's could is created, never
// applied, or written at the version read, as it already is for the other
// controllers writing beside this one.
func (r *CompanyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &crewletaiv1alpha1.Company{},
		webhooksHostIndex, indexWebhooksHost); err != nil {
		return fmt.Errorf("indexing Companies by %s: %w", webhooksHostIndex, err)
	}
	ticks := make(chan event.GenericEvent, companyWorkers)
	if err := mgr.Add(r.boxBudgetClock(boxPodsResync, ticks)); err != nil {
		return fmt.Errorf("adding the box budget clock: %w", err)
	}
	b := ctrl.NewControllerManagedBy(mgr).
		WithOptions(controller.Options{MaxConcurrentReconciles: companyWorkers}).
		For(&crewletaiv1alpha1.Company{}, builder.WithPredicates(predicate.Or[client.Object](
			predicate.GenerationChangedPredicate{}, configReported(), boxBudgetMoved()))).
		Owns(&appsv1.StatefulSet{}).
		Owns(&batchv1.Job{}).
		// A budget's status moves with every readiness flip of a seat pod,
		// and nothing here reads it: only its spec, or its deletion, does.
		Owns(&policyv1.PodDisruptionBudget{}, builder.OnlyMetadata, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Owns(&corev1.Service{}, builder.OnlyMetadata).
		Owns(&corev1.ServiceAccount{}, builder.OnlyMetadata).
		Owns(&corev1.Secret{}, builder.OnlyMetadata).
		Owns(&networkingv1.Ingress{}, builder.OnlyMetadata).
		Owns(&networkingv1.NetworkPolicy{}, builder.OnlyMetadata).
		WatchesMetadata(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.companiesOfSecret)).
		Watches(&crewletaiv1alpha1.EngineClass{}, handler.EnqueueRequestsFromMapFunc(r.companiesOfClass)).
		// An older Company of the same name holds the names of the
		// namespaces its class gives it until it is gone (ADR-0009).
		Watches(&crewletaiv1alpha1.Company{}, handler.EnqueueRequestsFromMapFunc(
			func(ctx context.Context, obj client.Object) []reconcile.Request {
				return r.companiesNamed(ctx, obj.GetName())
			}),
			builder.WithPredicates(deletedOnly())).
		// A host one Company records or lets go is decided again for the
		// others on it (webhooksHostOf).
		Watches(&crewletaiv1alpha1.Company{}, handler.EnqueueRequestsFromMapFunc(r.companiesOnWebhooksHost),
			builder.WithPredicates(webhooksHostChanged())).
		// A namespace's labels decide whether its Companies' classes admit
		// them (spec.allowedNamespaces), and its mesh port lists are merged
		// into their engine pods' (namespaceMeshPorts).
		WatchesMetadata(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(r.companiesInNamespace),
			builder.WithPredicates(namespaceChanged())).
		// What the operator keeps in the namespaces it creates for a Company
		// carries no owner reference, which cannot cross namespaces: its
		// labels name the Company (ADR-0009).
		// A boxes namespace's quota has its status rewritten at every box
		// pod's start and end, which changes nothing the operator applied.
		// A LimitRange has no status: every update of one is a change.
		Watches(&corev1.ResourceQuota{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels),
			builder.WithPredicates(quotaChanged())).
		WatchesMetadata(&corev1.LimitRange{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		WatchesMetadata(&networkingv1.NetworkPolicy{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		WatchesMetadata(&corev1.ServiceAccount{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		// The engine's own objects in a workload namespace, which Owns
		// cannot see for want of an owner reference; Secrets go through
		// companiesOfSecret, which maps by these labels too.
		Watches(&appsv1.StatefulSet{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		Watches(&batchv1.Job{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		WatchesMetadata(&policyv1.PodDisruptionBudget{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		WatchesMetadata(&corev1.Service{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		WatchesMetadata(&networkingv1.Ingress{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels)).
		// How many there are matters to the limits, and where each agent
		// seat is placed to the seat pools; companyRef is immutable, so no
		// other update (the config reconciler writing a part's status, an
		// edit of a goal) changes what a Company runs.
		Watches(&crewletaiv1alpha1.Seat{}, handler.EnqueueRequestsFromMapFunc(companyOfChild), builder.WithPredicates(seatPlacementChanged())).
		Watches(&crewletaiv1alpha1.MCPServer{}, handler.EnqueueRequestsFromMapFunc(companyOfChild), builder.WithPredicates(createdOrDeleted())).
		// A data volume claim its owner expanded grows the engine's event
		// stream once the expansion lands (dataVolumeSize); no other change
		// of a claim moves what the Company runs.
		Watches(&corev1.PersistentVolumeClaim{}, handler.EnqueueRequestsFromMapFunc(companyOfDataClaim),
			builder.WithPredicates(claimResized())).
		// A backup an engine finished taking for the operator (backupCalls).
		WatchesRawSource(source.Channel(r.backups().done, &handler.EnqueueRequestForObject{})).
		// The box budget's look each minute, which no error's backoff delays.
		WatchesRawSource(source.Channel(ticks, &handler.EnqueueRequestForObject{}))
	// Without the Gateway API's CRDs a watch on HTTPRoutes would fail the
	// manager's start; GatewayAPI is false there, and nothing reads them.
	if r.GatewayAPI {
		b = b.Owns(&gatewayv1.HTTPRoute{}, builder.OnlyMetadata).
			WatchesMetadata(&gatewayv1.HTTPRoute{}, handler.EnqueueRequestsFromMapFunc(companyOfLabels))
	}
	return b.Named("company").Complete(r)
}

// configReported passes a Company update that changes what the config
// reconciler reports and this reconciler acts on: the ConfigApplied
// condition, which the Ready summary depends on, and
// status.config.placement, which says which seat pods the running revision
// still needs. The reconciler's own status writes do not pass it.
func configReported() predicate.Funcs {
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
			if !equality.Semantic.DeepEqual(old.Status.Config.Placement, updated.Status.Config.Placement) {
				return true
			}
			before := meta.FindStatusCondition(old.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
			after := meta.FindStatusCondition(updated.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
			switch {
			case before == nil || after == nil:
				return (before == nil) != (after == nil)
			default:
				// The generation too: the config reconciler re-stamps a
				// condition it keeps (an engine found in sync after a spec
				// change), and Ready waits for exactly that.
				return before.Status != after.Status || before.Reason != after.Reason || before.Message != after.Message ||
					before.ObservedGeneration != after.ObservedGeneration
			}
		},
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// seatPlacementChanged passes the creation and the deletion of a Seat, and an
// update that can move it to another pool: of its placement, its kind (an
// agent is placed, a person is not) or its handle (a PerSeat seat's pods are
// named after it).
func seatPlacementChanged() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return true },
		DeleteFunc: func(event.DeleteEvent) bool { return true },
		UpdateFunc: func(e event.UpdateEvent) bool {
			old, ok := e.ObjectOld.(*crewletaiv1alpha1.Seat)
			if !ok {
				return false
			}
			updated, ok := e.ObjectNew.(*crewletaiv1alpha1.Seat)
			if !ok {
				return false
			}
			return old.Spec.Placement != updated.Spec.Placement || old.Spec.Kind != updated.Spec.Kind ||
				old.Spec.Handle != updated.Spec.Handle
		},
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// companyWorkers is how many Companies the Company controller reconciles at
// once.
const companyWorkers = 4

// quotaChanged passes every event of a ResourceQuota but an update of its
// status alone, which the API server's quota controller makes whenever what
// the namespace holds changes.
func quotaChanged() predicate.Funcs {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			old, okOld := e.ObjectOld.(*corev1.ResourceQuota)
			updated, okNew := e.ObjectNew.(*corev1.ResourceQuota)
			if !okOld || !okNew {
				return true
			}
			return !equality.Semantic.DeepEqual(old.Spec, updated.Spec) ||
				old.GetGeneration() != updated.GetGeneration() ||
				!equality.Semantic.DeepEqual(old.GetDeletionTimestamp(), updated.GetDeletionTimestamp()) ||
				!equality.Semantic.DeepEqual(old.GetLabels(), updated.GetLabels()) ||
				!equality.Semantic.DeepEqual(old.GetAnnotations(), updated.GetAnnotations()) ||
				!slices.Equal(old.GetFinalizers(), updated.GetFinalizers()) ||
				!equality.Semantic.DeepEqual(old.GetOwnerReferences(), updated.GetOwnerReferences())
		},
	}
}

// createdOrDeleted passes the creation and the deletion of an object, and
// nothing else.
func createdOrDeleted() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		UpdateFunc:  func(event.UpdateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// companiesOfSecret maps a Secret to the Companies it can affect beyond the
// one that owns it (Owns covers that):
//
//   - the Companies whose class copies a value from it into their namespace
//     (platformValues), so that rotating a platform credential reaches every
//     engine that uses it;
//   - the Company whose keyring, API tokens or operate credential it is by
//     name, which matters when the Secret is supplied by another controller
//     and so not owned;
//   - the Companies of its namespace whose spec.objects.credentialsSecretRef
//     spec.founder.invitationSecretRef or a runtime.env value names it.
func (r *CompanyReconciler) companiesOfSecret(ctx context.Context, obj client.Object) []reconcile.Request {
	var requests []reconcile.Request
	for _, suffix := range []string{"-keyring", "-api-tokens", "-operate"} {
		if company, ok := strings.CutSuffix(obj.GetName(), suffix); ok && company != "" {
			requests = append(requests, reconcile.Request{NamespacedName: companyOf(obj, company)})
		}
	}
	// One of a workload namespace, whose labels name its Company.
	requests = append(requests, companyOfLabels(ctx, obj)...)
	companies := &crewletaiv1alpha1.CompanyList{}
	if err := r.List(ctx, companies, client.InNamespace(obj.GetNamespace())); err != nil {
		// See companiesOfClass.
		logf.FromContext(ctx).Error(err, "Failed to list the Companies a Secret change affects", "secret", client.ObjectKeyFromObject(obj))
		return requests
	}
	for i := range companies.Items {
		c := &companies.Items[i]
		// A runtime.env value an engine in the workload namespace is given
		// is copied from the Secret (readCompanyEnv).
		envRef := slices.ContainsFunc(c.Spec.Runtime.Env, func(e crewletaiv1alpha1.EnvVar) bool {
			return e.ValueFrom.SecretKeyRef.Name == obj.GetName()
		})
		if c.Spec.Objects.CredentialsSecretRef.Name == obj.GetName() || c.Spec.Founder.InvitationSecretRef.Name == obj.GetName() || envRef {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		}
	}
	classes := &crewletaiv1alpha1.EngineClassList{}
	if err := r.List(ctx, classes); err != nil {
		// See companiesOfClass.
		logf.FromContext(ctx).Error(err, "Failed to list the EngineClasses a Secret change affects", "secret", client.ObjectKeyFromObject(obj))
		return requests
	}
	for i := range classes.Items {
		class := &classes.Items[i]
		if !referencesPlatformSecret(class, obj.GetNamespace(), obj.GetName()) {
			continue
		}
		requests = append(requests, r.companiesOfClass(ctx, class)...)
	}
	return requests
}

// referencesPlatformSecret reports whether a class copies a value from the
// Secret named into its companies' namespaces. Company-level overrides do not
// matter here: a spurious reconcile is cheap, a missed one is not.
func referencesPlatformSecret(class *crewletaiv1alpha1.EngineClass, namespace, name string) bool {
	is := func(ns, n string) bool { return ns == namespace && n == name }
	if ref := class.Spec.Telemetry.HeadersSecretRef; is(ref.Namespace, ref.Name) {
		return true
	}
	return slices.ContainsFunc(class.Spec.PodTemplate.Spec.Env, func(e crewletaiv1alpha1.ClassEnvVar) bool {
		return is(e.ValueFrom.SecretKeyRef.Namespace, e.ValueFrom.SecretKeyRef.Name)
	})
}

// companiesOfClass maps an EngineClass to every Company that names it, to every
// Company that names no class, since a change of the default annotation can
// change the class those run with, and to every Company it governs (governingClass).
func (r *CompanyReconciler) companiesOfClass(ctx context.Context, obj client.Object) []reconcile.Request {
	companies := &crewletaiv1alpha1.CompanyList{}
	if err := r.List(ctx, companies); err != nil {
		// The map function cannot return an error. The cache answers this
		// list from memory, so it fails only while the cache is not synced,
		// before any event can be delivered; log it rather than drop it
		// silently.
		logf.FromContext(ctx).Error(err, "Failed to list the Companies an EngineClass change affects", "engineClass", obj.GetName())
		return nil
	}
	var requests []reconcile.Request
	for i := range companies.Items {
		c := &companies.Items[i]
		// AND THE COMPANIES WHOSE TEMPLATE WAS WRITTEN UNDER IT, whatever they name now: its switch to
		// None withdraws their token (governingClass). The list already reads every Company from the cache.
		if c.Spec.EngineClassName == "" || c.Spec.EngineClassName == obj.GetName() || c.Status.APITokens.ClassName == obj.GetName() {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(c)})
		}
	}
	return requests
}

// companiesInNamespace maps a Namespace to the Companies in it, and to the
// Company it was created for, if any.
func (r *CompanyReconciler) companiesInNamespace(ctx context.Context, obj client.Object) []reconcile.Request {
	companies := &crewletaiv1alpha1.CompanyList{}
	if err := r.List(ctx, companies, client.InNamespace(obj.GetName())); err != nil {
		// As in companiesOfClass: the cache fails only before it is synced.
		logf.FromContext(ctx).Error(err, "Failed to list the Companies of a Namespace", "namespace", obj.GetName())
		return nil
	}
	// A namespace the operator created for a Company is that Company's too,
	// and one of the name a Company's class would give it is that Company's
	// to retry for.
	requests := append(companyOfLabels(ctx, obj), r.companiesOfNamespaceName(ctx, obj.GetName())...)
	for i := range companies.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&companies.Items[i])})
	}
	return requests
}

// companyOfChild maps a Seat or an MCPServer to the Company it names.
func companyOfChild(_ context.Context, obj client.Object) []reconcile.Request {
	var company string
	switch child := obj.(type) {
	case *crewletaiv1alpha1.Seat:
		company = child.Spec.CompanyRef.Name
	case *crewletaiv1alpha1.MCPServer:
		company = child.Spec.CompanyRef.Name
	default:
		return nil
	}
	return []reconcile.Request{{Namespace: obj.GetNamespace(), Name: company}}
}

// companyOfDataClaim maps a data volume claim to the Company whose data pod
// it holds, by the labels its claim template gave it.
func companyOfDataClaim(_ context.Context, obj client.Object) []reconcile.Request {
	claimLabels := obj.GetLabels()
	company := claimLabels[crewletaiv1alpha1.CompanyLabel]
	if company == "" || claimLabels["app.kubernetes.io/component"] != componentData {
		return nil
	}
	return []reconcile.Request{{NamespacedName: companyOf(obj, company)}}
}

// claimResized passes a data volume claim update that changes the storage it
// asks for or the storage it was given, which is what dataVolumeSize reads.
// A claim's creation and deletion are already the StatefulSet's to report.
func claimResized() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return false },
		DeleteFunc: func(event.DeleteEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			old, ok := e.ObjectOld.(*corev1.PersistentVolumeClaim)
			if !ok {
				return false
			}
			updated, ok := e.ObjectNew.(*corev1.PersistentVolumeClaim)
			if !ok {
				return false
			}
			return !old.Spec.Resources.Requests.Storage().Equal(*updated.Spec.Resources.Requests.Storage()) ||
				!old.Status.Capacity.Storage().Equal(*updated.Status.Capacity.Storage())
		},
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// webhooksHostChanged passes a Company's deletion and a change of its
// status.endpoints.webhooksHost.
func webhooksHostChanged() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return false },
		DeleteFunc: func(event.DeleteEvent) bool { return true },
		UpdateFunc: func(e event.UpdateEvent) bool {
			old, ok := e.ObjectOld.(*crewletaiv1alpha1.Company)
			updated, ok2 := e.ObjectNew.(*crewletaiv1alpha1.Company)
			return ok && ok2 && old.Status.Endpoints.WebhooksHost != updated.Status.Endpoints.WebhooksHost
		},
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// companiesOnWebhooksHost maps a Company to the Companies whose webhooks
// host it may decide: itself, since an administrator's clear of its record
// changes no generation, which its own watch passes; those that record its
// host; and those held back by one (WebhooksHostInUse). The map is called for
// the old and the new object of an update, so a host let go is decided again
// too.
func (r *CompanyReconciler) companiesOnWebhooksHost(ctx context.Context, obj client.Object) []reconcile.Request {
	c, ok := obj.(*crewletaiv1alpha1.Company)
	if !ok {
		return nil
	}
	requests := []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(c)}}
	companies := &crewletaiv1alpha1.CompanyList{}
	if err := r.List(ctx, companies); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list the Companies a webhooks host change affects", "company", client.ObjectKeyFromObject(c))
		return requests
	}
	for i := range companies.Items {
		other := &companies.Items[i]
		if other.UID == c.UID {
			continue
		}
		exposed := meta.FindStatusCondition(other.Status.Conditions, crewletaiv1alpha1.ConditionExposed)
		held := exposed != nil && exposed.Reason == crewletaiv1alpha1.ReasonWebhooksHostInUse
		if held || (c.Status.Endpoints.WebhooksHost != "" && other.Status.Endpoints.WebhooksHost == c.Status.Endpoints.WebhooksHost) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(other)})
		}
	}
	return requests
}

// deletedOnly passes the deletion of an object, and nothing else.
func deletedOnly() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		UpdateFunc:  func(event.UpdateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// vaultBackoff is the reconciler's record of the companies waiting on Vault,
// made on first use so a reconciler built as a literal has one.
func (r *CompanyReconciler) vaultBackoff() *vaultRetries {
	r.retriesOnce.Do(func() { r.retries = &vaultRetries{delay: map[types.UID]time.Duration{}} })
	return r.retries
}
