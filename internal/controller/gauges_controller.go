package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// gaugesInterval is how often a Company's gauges are read from its engine.
// They are what the company does now, which a reader shows as running now: a
// minute keeps them that fresh at one small read a minute per Company, which
// the engine answers from its run records, active revision and directory
// copy, and a status write only when an answer differs.
const gaugesInterval = time.Minute

// gaugesReadTimeout bounds one read, the capabilities and the gauges
// together. The engine answers both in milliseconds; ten seconds is well
// inside the minute, so a stalled engine holds a worker for a sixth of it at
// most rather than the client's own timeout on each request.
const gaugesReadTimeout = 10 * time.Second

// CompanyGaugesReconciler copies each Company's gauges from its engine onto
// status.gauges and GaugesReported, where its class grants the operate
// routes (ADR-0018). It runs apart from the config reconciler, every look of
// which renders the document and reads its Secrets and much of the engine:
// that every minute would multiply the load of every Company for a read of
// three counts. It owns status.gauges and GaugesReported alone, and writes
// them with a merge patch under an optimistic lock, as the other reconcilers
// write theirs.
//
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies,verbs=get;list;watch
// +kubebuilder:rbac:groups=crewlet.ai,resources=companies/status,verbs=get;patch
// +kubebuilder:rbac:groups=crewlet.ai,resources=engineclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get
type CompanyGaugesReconciler struct {
	client.Client

	// APIReader reads the Company itself after a conflicting status write,
	// when the cache may not have caught up yet.
	APIReader client.Reader

	// Engines finds each Company's engine.
	Engines EngineResolver

	// Interval is how often a Company's gauges are read. Zero is
	// gaugesInterval.
	Interval time.Duration

	polls readSchedule
	// now is the clock the reads are scheduled on; nil is the wall clock.
	now func() time.Time
	// readTimeout bounds one read; zero is gaugesReadTimeout.
	readTimeout time.Duration
}

// SetupWithManager runs the reconciler for every Company: on a change of its
// spec, of whether it is accepted, its data pods run the current
// crewlet.yaml or its engine serves the operator its operate routes, and
// otherwise on its own interval. companyWorkers Companies are read at once:
// an engine that does not answer holds a worker for gaugesReadTimeout at
// most, and the others keep their minute meanwhile.
func (r *CompanyGaugesReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		WithOptions(controller.Options{MaxConcurrentReconciles: companyWorkers}).
		For(&crewletaiv1alpha1.Company{}, builder.WithPredicates(predicate.Or[client.Object](
			predicate.GenerationChangedPredicate{}, gaugeGatesChanged()))).
		Named("companygauges").
		Complete(r)
}

// gaugeGates are the Company conditions a gauge read waits on.
var gaugeGates = []string{
	crewletaiv1alpha1.ConditionAccepted, crewletaiv1alpha1.ConditionRuntimeReady,
	crewletaiv1alpha1.ConditionOperateServed,
}

// gaugeGatesChanged passes a Company update that changes the status of a
// condition in gaugeGates, or adds or removes one. Its own writes change
// none, so they bring nothing back.
func gaugeGatesChanged() predicate.Funcs {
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
			for _, t := range gaugeGates {
				before := meta.FindStatusCondition(old.Status.Conditions, t)
				after := meta.FindStatusCondition(updated.Status.Conditions, t)
				if (before == nil) != (after == nil) || (before != nil && before.Status != after.Status) {
					return true
				}
			}
			return false
		},
	}
}

func (r *CompanyGaugesReconciler) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *CompanyGaugesReconciler) interval() time.Duration {
	if r.Interval > 0 {
		return r.Interval
	}
	return gaugesInterval
}

// Reconcile reads a Company's gauges when their read is due and records what
// it found. Nothing the engine answers fails it: a read that cannot be made,
// or fails, keeps the last gauges and says why.
func (r *CompanyGaugesReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	company := &crewletaiv1alpha1.Company{}
	if err := r.Get(ctx, req.NamespacedName, company); err != nil {
		if apierrors.IsNotFound(err) {
			r.polls.forget(req.NamespacedName)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, fmt.Errorf("reading Company %s: %w", req.NamespacedName, err)
	}
	if !company.DeletionTimestamp.IsZero() {
		r.polls.forget(req.NamespacedName)
		return ctrl.Result{}, nil
	}
	class, refused, err := engineClassOf(ctx, r.Client, company)
	if err != nil {
		return ctrl.Result{}, err
	}
	if refused != nil {
		// Accepted turns False, which brings the Company back once the class
		// resolves. Gauges reported before are frozen until then, so a
		// GaugesReported already held says so; a Company that never had one
		// gets none, as its class may grant no operate route.
		r.polls.forget(req.NamespacedName)
		if meta.FindStatusCondition(company.Status.Conditions, crewletaiv1alpha1.ConditionGaugesReported) == nil {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, r.record(ctx, company, notReported(company, ended(
			"The operator reads the engine's gauges through its class's operate grant, and the Company's class "+
				"cannot be resolved: "+refused.Message)))
	}
	if !render.OperateGranted(class) {
		// No route to read them through: the condition goes, and the last
		// gauges read stay, as the usage totals do.
		r.polls.forget(req.NamespacedName)
		return ctrl.Result{}, r.record(ctx, company, gaugeRead{ungranted: true})
	}
	if wait := r.polls.pending(req.NamespacedName, r.clock()); wait > 0 {
		return ctrl.Result{RequeueAfter: wait}, nil
	}
	read := r.read(ctx, company, class)
	if err := r.record(ctx, company, read); err != nil {
		return ctrl.Result{}, err
	}
	// A read that waits on a gate is brought back by the gate's change.
	if wait := r.polls.pending(req.NamespacedName, r.clock()); wait > 0 {
		return ctrl.Result{RequeueAfter: wait}, nil
	}
	return ctrl.Result{}, nil
}

// gaugeRead is what one look found: the engine's answer, or the condition
// that says why there is none; ungranted drops the condition.
type gaugeRead struct {
	answer    *engine.Gauges
	condition *metav1.Condition
	ungranted bool
}

// read reads the gauges of company, whose class grants the operate routes,
// scheduling the next read unless it waits on a gate.
func (r *CompanyGaugesReconciler) read(
	ctx context.Context, company *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) gaugeRead {
	key := client.ObjectKeyFromObject(company)
	notReported := func(message string) gaugeRead { return notReported(company, message) }
	conditions := company.Status.Conditions
	if !meta.IsStatusConditionTrue(conditions, crewletaiv1alpha1.ConditionAccepted) || suspended(company) ||
		!meta.IsStatusConditionTrue(conditions, crewletaiv1alpha1.ConditionRuntimeReady) {
		return notReported("The operator reads the engine's gauges once the engine runs and every data pod runs the " +
			"current crewlet.yaml (RuntimeReady), which grants the operate routes.")
	}
	if !meta.IsStatusConditionTrue(conditions, crewletaiv1alpha1.ConditionOperateServed) {
		return notReported("The operator reads the engine's gauges once the engine serves its operate routes to it " +
			"(OperateServed).")
	}
	r.polls.after(key, r.clock(), r.interval())
	timeout := r.readTimeout
	if timeout <= 0 {
		timeout = gaugesReadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	op, err := r.Engines.Operate(ctx, company, class)
	var capabilities engine.OperateCapabilities
	if err == nil {
		capabilities, err = op.OperateCapabilities(ctx)
	}
	if err != nil {
		return notReported(ended("The engine's operate routes could not be read: " + err.Error()))
	}
	if !slices.Contains(capabilities.Features, engine.FeatureGauges) {
		return gaugeRead{condition: &metav1.Condition{Type: crewletaiv1alpha1.ConditionGaugesReported,
			Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonGaugesUnserved,
			Message: fmt.Sprintf("The engine does not announce %s among its operate features (%s), so it serves no "+
				"gauges; an engine that does is read once it runs.", engine.FeatureGauges,
				strings.Join(capabilities.Features, ", ")) + keptGauges(company.Status.Gauges)}}
	}
	gauges, err := op.Gauges(ctx)
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to read the engine's gauges", "error", err.Error())
		return notReported(ended("The engine's gauges could not be read: " + err.Error()))
	}
	return gaugeRead{answer: &gauges}
}

// notReported is GaugesReported Unknown for company, saying why with
// message and naming the gauges status still holds.
func notReported(company *crewletaiv1alpha1.Company, message string) gaugeRead {
	return gaugeRead{condition: &metav1.Condition{Type: crewletaiv1alpha1.ConditionGaugesReported,
		Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonGaugesNotReported,
		Message: message + keptGauges(company.Status.Gauges)}}
}

// keptGauges says which answer status.gauges still holds, if any.
func keptGauges(held crewletaiv1alpha1.GaugesStatus) string {
	if held.ObservedAt == nil {
		return ""
	}
	return fmt.Sprintf(" status.gauges keeps the answer observed at %s.", held.ObservedAt.UTC().Format(time.RFC3339))
}

// recordGauges is what an answer makes of status: the answer, unless its
// gauges are the ones held while GaugesReported is True, which leaves both as
// they are, so an idle company is not written every minute. Its observedAt is
// then when the engine first answered them, at a read every one since has
// agreed with.
func recordGauges(status *crewletaiv1alpha1.CompanyStatus, got *engine.Gauges) {
	held := status.Gauges
	if meta.IsStatusConditionTrue(status.Conditions, crewletaiv1alpha1.ConditionGaugesReported) &&
		held.ObservedAt != nil && sameGauge(held.RunningTurns, got.RunningTurns) &&
		sameGauge(held.AgentSeats, got.AgentSeats) && sameGauge(held.People, got.People) {
		return
	}
	observed := metav1.NewMicroTime(got.ObservedAt)
	status.Gauges = crewletaiv1alpha1.GaugesStatus{ObservedAt: &observed, RunningTurns: new(got.RunningTurns),
		AgentSeats: new(got.AgentSeats), People: new(got.People)}
}

func sameGauge(held *int64, got int64) bool {
	return held != nil && *held == got
}

// gaugesReported is GaugesReported for an answer recorded. Its message names
// no instant, so a read that agrees writes nothing.
var gaugesReported = metav1.Condition{Type: crewletaiv1alpha1.ConditionGaugesReported,
	Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonGaugesReported,
	Message: "status.gauges is the engine's latest answer, read every minute."}

// record writes what read found onto company's status, weighing an answer
// against the status as each write finds it, and writes nothing where that
// changes nothing.
func (r *CompanyGaugesReconciler) record(ctx context.Context, company *crewletaiv1alpha1.Company, read gaugeRead) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		base := company.DeepCopy()
		if read.ungranted {
			meta.RemoveStatusCondition(&company.Status.Conditions, crewletaiv1alpha1.ConditionGaugesReported)
		} else {
			if read.answer != nil {
				// Before the condition: whether the answer is written depends
				// on the condition as the write finds it.
				recordGauges(&company.Status, read.answer)
			}
			condition := gaugesReported
			if read.condition != nil {
				condition = *read.condition
			}
			condition.ObservedGeneration = company.Generation
			condition.Message = bounded(condition.Message)
			meta.SetStatusCondition(&company.Status.Conditions, condition)
		}
		if equality.Semantic.DeepEqual(base.Status, company.Status) {
			return nil
		}
		err := r.Status().Patch(ctx, company, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
		if apierrors.IsConflict(err) {
			fresh := &crewletaiv1alpha1.Company{}
			if getErr := r.APIReader.Get(ctx, client.ObjectKeyFromObject(company), fresh); getErr != nil {
				return getErr
			}
			*company = *fresh
		}
		if err != nil {
			return fmt.Errorf("updating the status of Company %s/%s: %w", company.Namespace, company.Name, err)
		}
		return nil
	})
}
