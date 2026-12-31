package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
)

// driftCheckInterval is how often the config reconciler looks at a Company's
// engine when nothing it watches has changed. The engine's document can be
// edited through its own API and dashboard, which no watch announces; this
// bounds how long such an edit runs before Enforce overwrites it, and how
// stale an Integration's Healthy condition gets.
const driftCheckInterval = 5 * time.Minute

// engineRetryInterval is how soon the config reconciler tries a Company's
// engine again after it could not reach it. A data pod that is starting is
// the usual cause, and nothing the operator watches says when it answers:
// the pod is not ready, and does not become ready, until it has a document.
const engineRetryInterval = 10 * time.Second

// companyWorkers look at the Companies, each at one of them, so while as many
// engines are slow, every other Company's changes wait for what one of them takes
// of its look. More workers would only take more slow engines to hold up, so the
// look is bounded instead.
const (
	// engineLookTimeout is how long one look may take of a Company's engine:
	// every request of it is over by then (engine.Client.Until), however many
	// there are, and what was done stays done. Only the requests end, so the
	// look still writes its status. To change the document takes five
	// requests one after another (the document, the fleet, the secret store's
	// listing, the dry run, the write), each at most engine.DefaultTimeout, so
	// a slow engine that answers them gets its document: in the look after the
	// one that wrote the values it reads, where there were any.
	engineLookTimeout = lookRequests * engine.DefaultTimeout

	// lookRequests is how many requests, each as long as one may take, fit in
	// a look.
	lookRequests = 6

	// slowLook is the longest a look may take and be followed by another as
	// soon as what it found asks for: past it the next one comes at the resync
	// interval, whatever it found, or once an object of the Company changes.
	// It is one request that got no answer. An engine whose pod is starting
	// refuses the connection at once, so it is still looked at again soon.
	slowLook = engine.DefaultTimeout
)

// CompanyConfigReconciler keeps the company document a Company's engine runs
// equal to what the Company and its parts (Units, Seats, LLMProviders,
// MCPServers, Integrations, Schedules) declare, as the Company's
// spec.config.managementPolicy says.
//
// It renders the whole document, pushes the Secret values it references
// into the engine's secret store, has the engine dry-run it, and applies it
// as one revision, or reports on the object at fault why it cannot. It owns
// the Company's SecretsSynced and ConfigApplied conditions and status.config,
// the conditions read from the engine (EngineHealthy, IdentityClaimed,
// OperateServed, UsageTotalsReported) and status.usageTotals, and the whole
// status of every part; the Company's other status fields are
// the CompanyReconciler's. Both write the Company's status with a merge patch
// under an optimistic lock, re-reading it on a conflict, so neither
// overwrites what the other wrote.
type CompanyConfigReconciler struct {
	client.Client

	// APIReader reads from the API server directly: the values of the
	// Secrets a company references, which the manager's cache holds as
	// metadata only, and the Company itself after a conflicting status
	// write, when the cache may not have caught up yet.
	APIReader client.Reader

	// Engines finds each Company's engine.
	Engines EngineResolver

	// OperatorNamespace is the namespace the operator runs in, where it
	// keeps the credentials of a Company whose class publishes no access
	// token (credentialsKey); conditions name the Secrets there.
	OperatorNamespace string

	// Recorder records the events the reconciler emits on Companies.
	Recorder events.EventRecorder

	// ResyncInterval is how often a Company whose engine answered is looked
	// at again with nothing having changed. Zero is driftCheckInterval.
	ResyncInterval time.Duration

	// UsageTotalsInterval is how often a Company's usage totals are read from
	// its engine. Zero is usageTotalsInterval.
	UsageTotalsInterval time.Duration

	// EmailReadTimeout bounds the question whether a Company has email. Zero is
	// emailReadTimeout.
	EmailReadTimeout time.Duration

	changes     changeClock
	pending     pendingApplies
	settling    placementSettling
	usagePolls  readSchedule
	limitsLooks limitsLooks
	// now is the clock the apply deadline is measured with; nil is the
	// wall clock.
	now func() time.Time
	// lookTimeout and slowAfter are engineLookTimeout and slowLook where
	// they are zero.
	lookTimeout, slowAfter time.Duration
}

// Writes are patches, never updates. Secrets are read with get (values,
// through the APIReader) and watched as metadata; the reconciler writes one
// Secret per Company, the secret sync's state, with server-side apply. Pods
// are listed through the APIReader and never watched: the secret sync reads
// whether an engine pod the engine's fleet does not list is running at all
// (keepServing).
//
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies,verbs=get;list;watch
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies/status,verbs=get;patch
// +kubebuilder:rbac:groups=crewlet.ai,resources=engineclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups=crewlet.ai,resources=units;seats;llmproviders;mcpservers;integrations;schedules,verbs=get;list;watch
// +kubebuilder:rbac:groups=crewlet.ai,resources=units/status;seats/status;llmproviders/status;mcpservers/status;integrations/status;schedules/status,verbs=get;patch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;patch
// +kubebuilder:rbac:groups="",resources=pods,verbs=list
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile brings a Company's document in its engine to what its objects
// declare, and records the outcome on the Company and on each of its parts.
func (r *CompanyConfigReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	company := &crewletaiv1alpha1.Company{}
	if err := r.Get(ctx, req.NamespacedName, company); err != nil {
		if apierrors.IsNotFound(err) {
			r.changes.forget(req.NamespacedName)
			r.pending.forget(req.NamespacedName)
			r.settling.forget(req.NamespacedName)
			r.usagePolls.forget(req.NamespacedName)
			r.limitsLooks.forget(req.NamespacedName)
			return ctrl.Result{}, r.orphan(ctx, req.NamespacedName)
		}
		return ctrl.Result{}, fmt.Errorf("reading Company %s: %w", req.NamespacedName, err)
	}
	if !company.DeletionTimestamp.IsZero() {
		// The runtime reconciler stops the engine; there is no document
		// left to keep.
		r.changes.forget(req.NamespacedName)
		r.pending.forget(req.NamespacedName)
		r.settling.forget(req.NamespacedName)
		r.usagePolls.forget(req.NamespacedName)
		r.limitsLooks.forget(req.NamespacedName)
		return ctrl.Result{}, nil
	}
	// Before anything is rendered: a burst is often an object and what it
	// references, created in some order, and reporting the reference as
	// missing for the instant between the two would be noise.
	if wait := r.changes.unsettled(req.NamespacedName); wait > 0 {
		return ctrl.Result{RequeueAfter: wait}, nil
	}

	parts, err := r.partsOf(ctx, company)
	if err != nil {
		return ctrl.Result{}, err
	}
	run := &configRun{CompanyConfigReconciler: r, company: company, parts: parts, began: time.Now()}
	result, err := run.reconcile(ctx)
	// Before the status is written, which says when the next look comes.
	slow := run.slow()
	if slow {
		run.restateWaits()
	}
	if statusErr := run.writeStatus(ctx); statusErr != nil {
		if err == nil {
			err = statusErr
		} else {
			err = fmt.Errorf("%w; and %w", err, statusErr)
		}
	}
	if slow || !run.recorded && run.tookLong() {
		// Whatever the look found, the API server failing included: nothing
		// shortens the wait after it. Nor is a change followed soon that the
		// status does not hold, by which the next look knows it (slow).
		if err != nil {
			logf.FromContext(ctx).Error(err, "A slow look at a Company's engine failed", "nextLook", r.resyncInterval())
		}
		return ctrl.Result{RequeueAfter: r.resyncInterval()}, nil
	}
	if err != nil {
		return result, err
	}
	// After the status is written: which seats are settling depends on
	// their Applied condition as decided.
	return run.placementResync(ctx, result)
}

func (r *CompanyConfigReconciler) resyncInterval() time.Duration {
	if r.ResyncInterval > 0 {
		return r.ResyncInterval
	}
	return driftCheckInterval
}

// partsOf lists the parts of a company from the cache, by companyRefIndex.
func (r *CompanyConfigReconciler) partsOf(ctx context.Context, company *crewletaiv1alpha1.Company) ([]*part, error) {
	var parts []*part
	for _, list := range partLists() {
		if err := r.List(ctx, list, client.InNamespace(company.Namespace),
			client.MatchingFields{companyRefIndex: company.Name}); err != nil {
			return nil, fmt.Errorf("listing the parts of Company %s/%s: %w", company.Namespace, company.Name, err)
		}
		for _, obj := range itemsOf(list) {
			parts = append(parts, newPart(obj))
		}
	}
	return parts, nil
}

// orphan reports, on every part that names a Company that does not exist,
// that it is not accepted.
func (r *CompanyConfigReconciler) orphan(ctx context.Context, company types.NamespacedName) error {
	missing := &crewletaiv1alpha1.Company{}
	missing.Namespace, missing.Name = company.Namespace, company.Name
	parts, err := r.partsOf(ctx, missing)
	if err != nil {
		return err
	}
	for _, p := range parts {
		setCondition(p.conditions(), p.obj.GetGeneration(), crewletaiv1alpha1.ConditionAccepted, false,
			crewletaiv1alpha1.ReasonCompanyNotFound,
			fmt.Sprintf("Company %s does not exist in namespace %s.", company.Name, company.Namespace))
		p.setObservedGeneration()
		if err := r.patchPartStatus(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// SetupWithManager sets up the controller with the Manager.
//
// A Company is re-run by a change of its spec; by a change of what the
// runtime reconciler found that decides whether there is an engine to talk
// to (Accepted, RuntimeReady, the public base URL); by any change to one of
// its parts or to a Secret it references, through the indexes; and by a
// change to its EngineClass's platform model providers. Status writes to the
// parts, which are this reconciler's own, change no generation and so run
// nothing.
func (r *CompanyConfigReconciler) SetupWithManager(mgr ctrl.Manager) error {
	ctx := context.Background()
	indexer := mgr.GetFieldIndexer()
	for _, list := range partLists() {
		obj := itemsOfKind(list)
		if err := indexer.IndexField(ctx, obj, companyRefIndex, indexCompanyRef); err != nil {
			return fmt.Errorf("indexing %T by %s: %w", obj, companyRefIndex, err)
		}
		if err := indexer.IndexField(ctx, obj, refIndex, indexSecretRefs); err != nil {
			return fmt.Errorf("indexing %T by %s: %w", obj, refIndex, err)
		}
	}
	for _, obj := range []client.Object{&crewletaiv1alpha1.Company{}, &crewletaiv1alpha1.EngineClass{}} {
		if err := indexer.IndexField(ctx, obj, refIndex, indexSecretRefs); err != nil {
			return fmt.Errorf("indexing %T by %s: %w", obj, refIndex, err)
		}
	}

	parts := handler.EnqueueRequestsFromMapFunc(r.companyOfPart)
	specChanged := builder.WithPredicates(predicate.GenerationChangedPredicate{})
	b := ctrl.NewControllerManagedBy(mgr).
		WithOptions(controller.Options{MaxConcurrentReconciles: companyWorkers}).
		For(&crewletaiv1alpha1.Company{}, builder.WithPredicates(predicate.Or[client.Object](
			predicate.GenerationChangedPredicate{}, engineStateChanged())))
	for _, list := range partLists() {
		b = b.Watches(itemsOfKind(list), parts, specChanged)
	}
	return b.
		WatchesMetadata(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.companiesOfSecret)).
		// Moving the default-class annotation changes no generation, and
		// changes the class of every Company that names none.
		Watches(&crewletaiv1alpha1.EngineClass{}, handler.EnqueueRequestsFromMapFunc(r.companiesOfClass),
			builder.WithPredicates(predicate.Or[client.Object](predicate.GenerationChangedPredicate{}, defaultClassChanged()))).
		Named("companyconfig").
		Complete(r)
}

// defaultClassChanged passes an EngineClass update that sets, removes or
// changes the DefaultEngineClassAnnotation.
func defaultClassChanged() predicate.Funcs {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetAnnotations()[crewletaiv1alpha1.DefaultEngineClassAnnotation] !=
				e.ObjectNew.GetAnnotations()[crewletaiv1alpha1.DefaultEngineClassAnnotation]
		},
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// itemsOfKind returns an empty object of the kind a list partLists returned
// holds.
func itemsOfKind(list client.ObjectList) client.Object {
	switch list.(type) {
	case *crewletaiv1alpha1.UnitList:
		return &crewletaiv1alpha1.Unit{}
	case *crewletaiv1alpha1.SeatList:
		return &crewletaiv1alpha1.Seat{}
	case *crewletaiv1alpha1.LLMProviderList:
		return &crewletaiv1alpha1.LLMProvider{}
	case *crewletaiv1alpha1.MCPServerList:
		return &crewletaiv1alpha1.MCPServer{}
	case *crewletaiv1alpha1.ScheduleList:
		return &crewletaiv1alpha1.Schedule{}
	default:
		return &crewletaiv1alpha1.Integration{}
	}
}

// engineStateChanged passes a Company update that changes what decides
// whether, and where, its document can be applied: whether it is Accepted
// and why not, the state of its engine's pods (RuntimeReady), whether its
// box homes' StorageClass fits (BoxHomesKept), which the document names only
// then, and the public base URL the render's verdicts and the Seats' webhook
// addresses are built on; and a change of its pods' counts
// (status.topology), after which the engine moves seats: a pod that comes up
// takes seats, one that goes down leaves its seats unplaced, which the Seats'
// Ready reports. These are status fields the runtime reconciler writes; the
// config reconciler's own status writes change none of them.
func engineStateChanged() predicate.Funcs {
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
			if old.Status.Endpoints.PublicBaseURL != updated.Status.Endpoints.PublicBaseURL ||
				!equality.Semantic.DeepEqual(old.Status.Topology, updated.Status.Topology) {
				return true
			}
			// The whole of Accepted, not only its status: the parts'
			// Accepted condition repeats why a Company is refused.
			beforeAccepted := meta.FindStatusCondition(old.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
			afterAccepted := meta.FindStatusCondition(updated.Status.Conditions, crewletaiv1alpha1.ConditionAccepted)
			if (beforeAccepted == nil) != (afterAccepted == nil) || (beforeAccepted != nil &&
				(beforeAccepted.Status != afterAccepted.Status || beforeAccepted.Reason != afterAccepted.Reason ||
					beforeAccepted.Message != afterAccepted.Message)) {
				return true
			}
			if meta.IsStatusConditionTrue(old.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept) !=
				meta.IsStatusConditionTrue(updated.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept) {
				return true
			}
			before := meta.FindStatusCondition(old.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
			after := meta.FindStatusCondition(updated.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
			if before == nil || after == nil {
				return (before == nil) != (after == nil)
			}
			return before.Status != after.Status || before.Reason != after.Reason
		},
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}
