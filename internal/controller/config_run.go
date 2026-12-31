package controller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/secretref"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// configRun is one reconcile of one Company's document: what it read, and
// the verdict it reached, which writeStatus records.
type configRun struct {
	*CompanyConfigReconciler

	company *crewletaiv1alpha1.Company
	class   *crewletaiv1alpha1.EngineClass
	parts   []*part
	// began is when the look began, zero for one without a limit on its time.
	began time.Time
	// waits rewrite what the look says of when the next one comes, for one
	// that comes later than was known when it was said (restateWaits).
	waits []func(after time.Duration)
	// recorded is whether the Company's status holds what the look decided of
	// it.
	recorded bool
	// reactivated is the engine's own activation of base again at the secret
	// sync, the revision it ran before, until the reconcile records it: nil
	// for none.
	reactivated *engine.Reload
	base        *engine.ActiveConfig
	// eng is the client of the Company's engine, once resolved.
	eng *engine.Client
	doc *render.Document

	// op is the client of the engine's operate routes and opErr why it could
	// not be had, once opResolved (operate).
	op         *engine.Client
	opErr      error
	opResolved bool

	// read is what the reconcile read of the Secrets the document
	// references, and desired the store entries the document calls for once
	// every one of them could be read: nil while that is not so. missing is
	// every reference read whose Secret or key does not exist, those the
	// document lets go without and those it holds for alike.
	read, desired *secretsync.Desired
	missing       []*secretsync.MissingError
	// companyEmpty are the values the Company's own setup steps give a
	// seat's executor run from a Secret key that holds an empty value, under a key
	// they do not declare optional, and companyLeftOut those under a key
	// they do whose Secret or key does not exist or holds nothing
	// (checkSecretValues).
	companyEmpty   []string
	companyLeftOut []leftOutValue
	// retained are the references whose Secret or key does not exist, which
	// the document lets go without, whose value the engine's store keeps for
	// a revision an engine pod runs or starts on, which reads them as
	// required, or is one whose reading the operator does not know, and so
	// takes to (see config_withdraw.go), as the last secret sync of this
	// reconcile left them. keptFor are the revisions that keep them, the
	// fleet's first, keptUnread the pods whose revisions the operator does
	// not know, which keep everything, kept the store names of those it has
	// not yet said it keeps (keep), and told the names the state the
	// reconcile loaded says it said it keeps.
	retained   []secretref.Key
	keptFor    []keptRevision
	keptUnread []string
	kept, told []string

	// serving is what the last secret sync of this reconcile found the
	// company's engine pods run and start on (keepServing), nil before one
	// did, and held the names that sync kept in the store only for a
	// revision other than the fleet's, or for a pod whose revisions it does
	// not know.
	serving *servingView
	held    []string

	// The Company's conditions this reconcile decided, nil where it left
	// one as it was, and status.config when it changed it.
	secretsSynced *metav1.Condition
	configApplied *metav1.Condition
	engineHealthy *metav1.Condition
	// identityClaimed is IdentityClaimed, decided wherever the engine's
	// health was read.
	identityClaimed *metav1.Condition
	// operateServed is OperateServed, decided where the engine's health was
	// read; operateUngranted removes it, for a class that grants no
	// operate route.
	operateServed    *metav1.Condition
	operateUngranted bool
	// capabilities is what the engine announced on its operate routes,
	// read with operateServed where capabilitiesRead is set.
	capabilities     engine.OperateCapabilities
	capabilitiesRead bool
	// usageAnswer is the engine's usage totals read this reconcile, which
	// patchCompanyStatus weighs against the status it writes onto
	// (recordUsageTotals); usageReported is UsageTotalsReported where no
	// answer was read. Nil leaves each as it was.
	usageAnswer   *engine.UsageTotals
	usageReported *metav1.Condition
	// emailOn is EmailOn as readEmail decided it, and emailUnset removes it,
	// for a Company that has no email to report (hasEmail). Nil and unset leave
	// it as it was.
	emailOn    *metav1.Condition
	emailUnset bool
	// holdApplied is HoldApplied as keepLimits decided it, holdRemoved
	// removes it, and holdStatus is status.hold where holdRecorded. Nil and
	// unset leave each as it was.
	holdApplied  *metav1.Condition
	holdRemoved  bool
	holdStatus   crewletaiv1alpha1.CompanyHoldStatus
	holdRecorded bool
	// withheldApplied, withheldRemoved, withheldStatus and planPageStatus
	// are the same for WithheldApplied, status.withheld and status.planPage,
	// set where withheldRecorded.
	withheldApplied  *metav1.Condition
	withheldRemoved  bool
	withheldStatus   []string
	planPageStatus   string
	withheldRecorded bool
	// operateFailed is the first status read through the operate routes that
	// failed this reconcile: every condition read through them is Unknown.
	operateFailed *engine.OperateReadError
	config        *crewletaiv1alpha1.ConfigStatus
	// wrote is whether this reconcile activated a revision.
	wrote bool
	// confirmed is the revision, empty for none, that this reconcile found
	// the engine running and that the operator wrote and the engine could
	// not confirm activating (confirmUnconfirmed): a write an earlier
	// reconcile made, of what it rendered then.
	confirmed string

	// objectsChecked and secretsChecked are whether the reconcile got as
	// far as resolving the parts' references to other objects, and to
	// Secret keys, so that their ResolvedRefs condition says something.
	objectsChecked, secretsChecked bool

	// signInsRead is whether the reconcile got as far as the credentials the
	// Seats give the connected modules (syncSignIns).
	signInsRead bool
	// applied is what the reconcile found about the parts' Applied
	// condition.
	applied appliedVerdict
	// health is the engine's verdict on each tool, by key; nil when the
	// reconcile did not read it.
	health map[string]engine.IntegrationStatus

	// fleet is the engine's GET /fleet once this reconcile has read it, and
	// fleetErr why it could not; both nil when it did not try (fleetOf).
	fleet    *engine.Fleet
	fleetErr error
	// toolsErr is the error that kept the engine's integration status from
	// being read, nil when it was read or not asked.
	toolsErr error

	// rendered is where the rendered document pins its seats, and running
	// where the document the engine runs or is applying does, once this
	// reconcile has found out; see recordPlacement. runningRevision is the
	// revision of running when it is the engine's own document (Observe,
	// Seed), whose apply only the engine's record of it tells, and empty for
	// a document the operator wrote or found in sync with the rendered one,
	// whose apply verifyApplied settles.
	rendered, running *crewletaiv1alpha1.RevisionPlacement
	runningRevision   string
	// active is the document the engine ran when converge last read it,
	// nil before it did, while the engine had none, and while it could not
	// open the one it ran.
	active []byte
	// unsealed is the engine's active revision when converge last read it,
	// where the engine stores it without a seal and the reconcile replaces
	// it (engine.Unsealed, under Enforce): read by nothing, the operator and
	// the engine's own nodes included, which run the revision before it, so
	// the reconcile goes on with no active document and the write is
	// conditioned on it (enforce). Empty for any other revision.
	unsealed string
	// placement is what status.config.placement becomes once this reconcile
	// writes the status; nil leaves it as it is.
	placement *placementUpdate
	// holding is whether doc keeps a moving seat pinned where it runs (see
	// holdMoves).
	holding bool
}

// appliedKind is what a reconcile found out about whether the parts are in
// the revision the engine runs.
type appliedKind int

const (
	// appliedUnknown leaves every part's Applied condition as it was: the
	// reconcile did not get as far as the engine.
	appliedUnknown appliedKind = iota
	// appliedInRevision is every part in revision.
	appliedInRevision
	// appliedBlocked is a document that could not be applied: the parts
	// with a problem of their own report it, the others are blocked by
	// them, unless their current generation is already running.
	appliedBlocked
	// appliedObserved is a document compared, not applied (Observe): the
	// parts that differ from the engine's document have drifted, the
	// others are in revision.
	appliedObserved
	// appliedNotManaged is a document the engine owns (Seed, once seeded).
	appliedNotManaged
	// appliedPending is a revision activated and not applied yet: the
	// parts whose current generation the engine runs already stay in
	// revision, the others are applying.
	appliedPending
	// appliedFailed is a revision the engine did not apply: the parts
	// whose current generation the engine runs already stay in revision,
	// the others are not applied.
	appliedFailed
)

type appliedVerdict struct {
	kind     appliedKind
	revision string
	// message says why, for appliedBlocked, appliedNotManaged and
	// appliedFailed.
	message string
}

// within is eng, one of the look's clients, with every request of it over
// when the look's time is (engineLookTimeout).
func (run *configRun) within(eng *engine.Client) *engine.Client {
	if eng == nil || run.began.IsZero() {
		return eng
	}
	return eng.Until(run.began.Add(run.lookLimit()))
}

// lookLimit is lookTimeout, or engineLookTimeout when unset.
func (r *CompanyConfigReconciler) lookLimit() time.Duration {
	return cmp.Or(r.lookTimeout, engineLookTimeout)
}

// outOfTime reports whether the look's time at the engine is over.
func (run *configRun) outOfTime() bool {
	return !run.began.IsZero() && time.Since(run.began) >= run.lookLimit()
}

// write sends req, a write of the document, where the look has the time left
// that one request may take. Cut by the look's end it may land all the same, and
// nothing would say that it was the operator's.
func (run *configRun) write(ctx context.Context, eng *engine.Client, req engine.ApplyRequest) (engine.ApplyResult, error) {
	if limit := run.lookLimit(); !run.began.IsZero() && time.Since(run.began) > limit-limit/lookRequests {
		return engine.ApplyResult{}, fmt.Errorf("writing the document, which is left to the next look: %w", engine.ErrOutOfTime)
	}
	return eng.ApplyConfig(ctx, req)
}

// tookThird reports whether a third of the look's time is over. The rest is what
// a change of the document may need after the revisions the pods run are read
// (keepServing): the store's listing, the values, the dry run and the write.
func (run *configRun) tookThird() bool {
	return !run.began.IsZero() && time.Since(run.began) > run.lookLimit()/3
}

// tookLong reports whether the look has taken longer than slowLook.
func (run *configRun) tookLong() bool {
	return !run.began.IsZero() && time.Since(run.began) > cmp.Or(run.slowAfter, slowLook)
}

// slow reports whether the look has taken longer than slowLook, so that the
// next one comes at the resync interval.
//
// But for a look that activated a change of the Company's objects or Secrets,
// which is one of the applied hash: the next one finds whether the engine
// applied it, and pauses a Seat the change added, which works until then. One
// change is followed so once, however often its document is written. A document
// that holds a moving seat's pin (holdMoves) is not the one the objects ask for
// yet, and is not followed so.
func (run *configRun) slow() bool {
	if !run.tookLong() {
		return false
	}
	changed := run.wrote && !run.holding && run.recordedConfig().AppliedHash != run.company.Status.Config.AppliedHash
	return !changed
}

// restateWaits has the status say when the next look comes after a slow one:
// what it says was decided when something failed, before the look was over.
func (run *configRun) restateWaits() {
	for _, restate := range run.waits {
		restate(run.resyncInterval())
	}
}

// reconcile decides the Company's and its parts' conditions and, as the
// management policy allows, writes the document and its Secret values into
// the engine, and its seats' pauses. An error is one to retry with backoff:
// the API server did not answer. Everything about the objects, and an engine
// that cannot be reached, is a condition.
func (run *configRun) reconcile(ctx context.Context) (ctrl.Result, error) {
	result, err := run.reconcileDocument(ctx)
	if err != nil {
		return result, err
	}
	// Whatever became of the document: the usage totals are the engine's,
	// read through its operate routes apart from the document.
	run.readUsageTotals(ctx)
	// And the company's hold and withheld features, which live on the
	// engine's limits record.
	run.keepLimits(ctx)
	if !run.engineRuns() {
		run.emailSuspended()
		return result, nil
	}
	result = run.limitsLookResync(run.usageResync(result))
	// Whatever became of the document: a pause is not in it (see
	// syncPauses), whether the company has email is the engine's to say (see
	// readEmail), and neither are the credentials of the agents' own in it (see
	// syncSignIns). The pauses go first, since somebody asked for each. The
	// credentials go last: the engine asks an app about each, and apps that
	// give no answer can take all that is left of the look, which neither a
	// pause nor the one question about email must wait behind.
	eng := run.eng
	if eng == nil {
		// The document did not get as far as the engine (an object of it
		// is refused, or a Secret is missing), and its conditions say so.
		var resolveErr error
		if eng, resolveErr = run.Engines.Engine(ctx, run.company, run.class); resolveErr != nil {
			logf.FromContext(ctx).V(1).Info("No engine to read the seats' pauses from", "error", resolveErr.Error())
			run.emailUnread(resolveErr)
			return result, nil
		}
		eng = run.within(eng)
	}
	result = run.syncPauses(ctx, eng, result)
	result = run.readEmail(ctx, eng, result)
	return run.syncSignIns(ctx, eng, result), nil
}

// engineRuns reports whether the Company has an engine to talk to: it is
// accepted, with a class, not suspended, and its runtime is set up.
func (run *configRun) engineRuns() bool {
	c := run.company
	return run.class != nil && meta.IsStatusConditionTrue(c.Status.Conditions, crewletaiv1alpha1.ConditionAccepted) &&
		!suspended(c) && meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady) != nil
}

// reconcileDocument is reconcile's part for the company document.
func (run *configRun) reconcileDocument(ctx context.Context) (ctrl.Result, error) {
	c := run.company
	if !meta.IsStatusConditionTrue(c.Status.Conditions, crewletaiv1alpha1.ConditionAccepted) {
		// The runtime reconciler says why; its status write brings the
		// Company back here once it is accepted.
		return ctrl.Result{}, nil
	}
	class, refused, err := engineClassOf(ctx, run.Client, c)
	if err != nil {
		return ctrl.Result{}, err
	}
	if refused != nil {
		// Accepted is about to turn False; the runtime reconciler reports it.
		return ctrl.Result{}, nil
	}
	run.class = class
	// Before any early return, so a class that drops the grant drops the
	// condition whatever else the reconcile meets.
	run.operateUngranted = !render.OperateGranted(class)
	run.emailUnset = !hasEmail(c, class)

	doc, err := render.Company(run.input())
	// render reports every reference that does not resolve at once, so
	// the parts it does not name have none.
	run.objectsChecked = true
	// Whatever became of the document. What a seat's executor runs on is
	// stated when writeStatus asks.
	run.checkReported(render.ReportedOf(run.input()))
	if err != nil {
		refusals := render.RefErrors(err)
		if len(refusals) == 0 {
			return ctrl.Result{}, fmt.Errorf("rendering the document of Company %s/%s: %w", c.Namespace, c.Name, err)
		}
		run.refused(refusals)
		run.lookAtFleet(ctx)
		run.operateUnread(run.fleetErr)
		if run.policy() != crewletaiv1alpha1.ManagementPolicyEnforce {
			return ctrl.Result{}, nil
		}
		read, err := run.readOptional(ctx)
		if err != nil {
			return ctrl.Result{}, err
		}
		return run.withdrawHeld(ctx, read)
	}
	run.doc = doc
	rendered, err := revisionPlacement(doc.YAML)
	if err != nil {
		return ctrl.Result{}, err
	}
	run.rendered = &rendered

	// Read before the engine is reached, so that a missing Secret is
	// reported while the engine is still starting. Under Seed the values
	// are read only for the one write into an empty engine: once the engine
	// owns the document, the Secrets are no longer the operator's concern.
	// Under Observe nothing is pushed, so they are never read.
	if run.policy() == crewletaiv1alpha1.ManagementPolicyEnforce {
		blocked, err := run.resolveSecrets(ctx)
		if err != nil {
			return ctrl.Result{}, err
		}
		if blocked {
			run.lookAtFleet(ctx)
			run.operateUnread(run.fleetErr)
			return run.withdrawHeld(ctx, *run.read)
		}
	}

	if suspended(c) || meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady) == nil {
		// No engine runs, or the runtime has not been set up yet: a
		// change of spec.suspend or of RuntimeReady brings the Company
		// back here.
		return ctrl.Result{}, nil
	}
	eng, err := run.engine(ctx)
	if err != nil {
		run.unavailable(err)
		return ctrl.Result{RequeueAfter: engineRetryInterval}, nil
	}
	run.eng = eng
	result, err := run.converge(ctx, eng)
	if err != nil {
		if isAPIServerError(err) {
			if run.wrote {
				// Written, and not seen applied either (applyUnseen): the
				// Company says what it said before.
				run.applyUnseen()
				run.configApplied = nil
			}
			return ctrl.Result{}, err
		}
		result := run.engineFailed(ctx, eng, err)
		run.operateUnread(err)
		return result, nil
	}
	health, healthErr := run.readHealth(ctx, eng)
	run.readOperate(ctx)
	run.operateUnread(healthErr, run.fleetErr, run.toolsErr)
	result = run.verifyApplied(ctx, eng, health, healthErr, result)
	run.narrowPlacement(ctx, eng, health, healthErr)
	result = run.holdResync(result)
	result = run.identityResync(result)
	// For the seats' placement, if the verification did not need it.
	_, _ = run.fleetOf(ctx, eng)
	return result, nil
}

// resolveSecrets reads the values of every Secret key the document
// references into run.desired. blocked reports keys that are missing or too
// large, which it records on the parts that reference them.
func (run *configRun) resolveSecrets(ctx context.Context) (blocked bool, err error) {
	desired, err := secretsync.Resolve(ctx, run.APIReader, run.doc.Refs, run.doc.Optional)
	if err != nil {
		if !run.secretsMissing(err) {
			return false, err
		}
		run.readSecrets(desired, err)
		return true, nil
	}
	run.readSecrets(desired, nil)
	run.desired = &desired
	return false, nil
}

// readSecrets records what the reconcile read of the Secrets: desired, which
// Resolve returned with problems, the references whose Secret or key does not
// exist among them included. What was read of the other references holds
// whatever became of the missing ones: which a part goes without, which holds
// nothing.
func (run *configRun) readSecrets(desired secretsync.Desired, problems error) {
	run.secretsChecked = true
	run.read = &desired
	run.missing = desired.Missing()
	for _, e := range joined(problems) {
		if missing, ok := errors.AsType[*secretsync.MissingError](e); ok {
			run.missing = append(run.missing, missing)
		}
	}
	run.checkSecretValues(desired)
}

// isAPIServerError reports whether err came from the Kubernetes API server
// rather than from the engine.
func isAPIServerError(err error) bool {
	var status apierrors.APIStatus
	return errors.As(err, &status)
}

func (run *configRun) input() *render.Input {
	in := &render.Input{
		Company:   run.company,
		Class:     run.class,
		Engine:    documentEngine(run.company, run.class),
		StoreName: secretsync.StoreName,
		// The runtime reconciler reads the homes' StorageClass, which the
		// config reconciler may not: it holds the box pods' rights.
		KeepsHomes: meta.IsStatusConditionTrue(run.company.Status.Conditions, crewletaiv1alpha1.ConditionBoxHomesKept),
	}
	for _, p := range run.parts {
		switch o := p.obj.(type) {
		case *crewletaiv1alpha1.Unit:
			in.Units = append(in.Units, *o)
		case *crewletaiv1alpha1.Seat:
			in.Seats = append(in.Seats, *o)
		case *crewletaiv1alpha1.LLMProvider:
			in.LLMProviders = append(in.LLMProviders, *o)
		case *crewletaiv1alpha1.MCPServer:
			in.MCPServers = append(in.MCPServers, *o)
		case *crewletaiv1alpha1.Integration:
			in.Integrations = append(in.Integrations, *o)
		case *crewletaiv1alpha1.Schedule:
			in.Schedules = append(in.Schedules, *o)
		}
	}
	return in
}

// policy is the Company's management policy.
func (run *configRun) policy() crewletaiv1alpha1.ManagementPolicy {
	return render.ManagementPolicyOf(run.company)
}

// converge does what the management policy says with the engine's document.
// A revision someone wrote between its read and its write makes it start
// over once, from a fresh read; a second one in the same reconcile is an
// error, and the reconcile is retried.
func (run *configRun) converge(ctx context.Context, eng *engine.Client) (ctrl.Result, error) {
	for attempt := 1; ; attempt++ {
		result, err := run.convergeOnce(ctx, eng)
		lost := errors.Is(err, engine.ErrRevisionAdvanced) || errors.Is(err, engine.ErrAlreadyConfigured)
		if lost && attempt == 1 {
			logf.FromContext(ctx).V(1).Info("Another writer changed the engine's document during the apply; reading it again")
			continue
		}
		return result, err
	}
}

// convergeOnce is one attempt of converge, from a fresh read of the engine's
// document.
func (run *configRun) convergeOnce(ctx context.Context, eng *engine.Client) (ctrl.Result, error) {
	// The fleet is read after this attempt's read of the document, never
	// before it: confirmUnconfirmed, which runs before keepServing reads it
	// afresh, takes the epoch the fleet's activation names for the revision
	// this read returns, and an answer an attempt that lost its write read
	// describes the engine from before that revision.
	run.fleet, run.fleetErr = nil, nil
	// A confirmation is of the revision the read runs: another one runs once
	// the reconcile starts over.
	run.confirmed, run.reactivated, run.base = "", nil, nil
	active, err := activeConfig(ctx, eng)
	run.active, run.unsealed = nil, ""
	if revision, ok := engine.Unsealed(err); ok && run.policy() == crewletaiv1alpha1.ManagementPolicyEnforce {
		// A REVISION STORED WITHOUT A SEAL IS REPLACED, under Enforce: the
		// engine's own remedy for one is a whole document, which goes on
		// over it reading nothing from it, and the rendered document is
		// one. Nothing reads what it holds, the operator included, so the
		// reconcile goes on as over an engine with no document, but for the
		// write's base, which is this revision. Under Seed the operator
		// writes only into an engine with no document, and under Observe it
		// writes nothing, so there it stays what blocks the document
		// (revisionUnreadable), as a revision sealed in a way the engine
		// cannot open does under every policy: a write over one of those
		// would discard a document somebody sealed, and the engine refuses
		// it.
		run.unsealed, err = revision, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	runs := run.unsealed
	if active != nil {
		run.active = active.Document
		runs = active.RevisionID
	}
	// Before anything is decided from it: the revision the engine runs may be
	// a write of the operator's that the engine could not confirm
	// (config_unconfirmed.go).
	if err := run.settleUnconfirmed(ctx, eng, runs, active); err != nil {
		return ctrl.Result{}, err
	}
	switch policy := run.policy(); {
	case policy == crewletaiv1alpha1.ManagementPolicyObserve:
		return run.observe(ctx, eng, active)
	case policy == crewletaiv1alpha1.ManagementPolicySeed && active != nil:
		if err := run.seeded(active); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: run.resyncInterval()}, nil
	}
	if run.desired == nil {
		blocked, err := run.resolveSecrets(ctx)
		if blocked || err != nil {
			return ctrl.Result{}, err
		}
	}
	return run.enforce(ctx, eng, *run.desired, active)
}

// activationAhead is inSync's answer, and confirmUnconfirmed's, where the
// fleet's activation names a revision other than the one GET /config answered
// with: both read the fleet's activation pointer, so another write activated
// a revision between the two reads. It is a lost race
// (engine.ErrRevisionAdvanced), which converge reads again from the start
// once, as it reads a write that lost.
type activationAhead struct {
	// read is the revision GET /config answered with.
	read string
	// activation is the fleet's.
	activation engine.Activation
	// unconfirmed is whether read is a write of the operator's whose
	// activation the engine could not confirm, rather than a revision of the
	// rendered document the operator has not recorded.
	unconfirmed bool
}

func (e *activationAhead) Error() string {
	runs := fmt.Sprintf("the rendered document as revision %s, which the operator has not recorded", e.read)
	if e.unconfirmed {
		runs = fmt.Sprintf("revision %s, which the operator wrote and the engine could not confirm activating", e.read)
	}
	return fmt.Sprintf("the fleet runs %s, and its activation named revision %s (epoch %d) by the time the operator "+
		"read the fleet: another write activated a revision between the two reads", runs, e.activation.RevisionID,
		e.activation.Epoch)
}

func (e *activationAhead) Unwrap() error { return engine.ErrRevisionAdvanced }

// activeConfig is the fleet's active configuration, the revision the
// engine's activation pointer names, which every node answers whatever it
// runs itself (keepServing reads that), or nil when it has none yet.
func activeConfig(ctx context.Context, eng *engine.Client) (*engine.ActiveConfig, error) {
	active, err := eng.ActiveConfig(ctx)
	if errors.Is(err, engine.ErrNoActiveRevision) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &active, nil
}

// enforce makes the engine run the rendered document: under Enforce always,
// and under Seed for the one write into an engine with no document (active
// is nil then). Under Enforce active is nil too where the engine's active
// revision is one it stores without a seal, which the write replaces
// (run.unsealed), and which its nodes do not run.
func (run *configRun) enforce(
	ctx context.Context, eng *engine.Client, desired secretsync.Desired, active *engine.ActiveConfig,
) (ctrl.Result, error) {
	c := run.company
	if err := run.holdMoves(ctx, active); err != nil {
		return ctrl.Result{}, err
	}
	stateRef := types.NamespacedName{Namespace: c.Namespace, Name: secretSyncStateName(c)}
	state, err := secretsync.LoadState(ctx, run.APIReader, stateRef, c)
	if notOwned, ok := errors.AsType[*secretsync.NotOwnedError](err); ok {
		// The state of an earlier Company of this name, which the garbage
		// collector is about to delete, describes another engine's store:
		// start over, and take the Secret over with the next save. Anyone
		// else's Secret is left alone, and nothing is applied.
		if notOwned.Controller == nil || !isPreviousCompany(notOwned.Controller, c) {
			run.secretsSynced = &metav1.Condition{
				Type: crewletaiv1alpha1.ConditionSecretsSynced, Status: metav1.ConditionFalse,
				Reason: crewletaiv1alpha1.ReasonNameConflict, Message: capitalize(ended(notOwned.Error())),
			}
			run.block(crewletaiv1alpha1.ReasonNameConflict, capitalize(ended(notOwned.Error())))
			return ctrl.Result{}, nil
		}
		state, err = secretsync.State{}, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	state = run.settlePending(state, active)
	run.told = state.Retained()
	diffs, err := diffWith(run.doc, active)
	if err != nil {
		return ctrl.Result{}, err
	}
	// The running document keeps its names until the next one replaces
	// it: deleting one now would leave the engine resolving it to nothing
	// for as long as the new document fails to apply. That holds for the
	// value of a deleted Secret too, where the running revision reads it as
	// required; where it lets the value go, the value goes now, whatever
	// the next document reads of it (see config_withdraw.go).
	//
	// So do the names of every other revision an engine pod runs or starts
	// on: a pod applies the fleet's revision on its own loop, and one that
	// refused it runs the revision before it, resolving its references from
	// the store at every apply attempt, and a data pod starts on the
	// revision its volume names, which does not start without them
	// (keepServing).
	//
	// A revision stored without a seal keeps everything the store holds:
	// which names it references is what nobody can read, the operator
	// included, and it is not what the engine's nodes run. The engine
	// activates it again neither by a reload nor by a revert to it, so each
	// node goes on running the revision it applied before it, and boots that
	// one again when it restarts (it never adopts a body it cannot open),
	// reading the store as it finds it then. A name deleted now is one such a
	// node may start without, read as required by a revision nobody sees, for
	// as long as the replacement is held: by the engine refusing it, by a
	// seat somebody holds, or by a write that has not been sent yet. So
	// nothing is deleted before the write; the sync after it decides by the
	// revision then running, the replacement, as after any write.
	pushing := desired
	switch {
	case active != nil:
		state = run.adopt(state, active, diffs)
		pushing.Keep(active.RevisionID, storeNamesIn(active.Document)...)
		released, err := secretsync.Absent(ctx, run.APIReader, state.LetGoKeys(active.RevisionID))
		if err != nil {
			return ctrl.Result{}, err
		}
		pushing.Release(released...)
	case run.unsealed != "":
		pushing.KeepListed(run.unsealed)
	}
	if err := run.keepServing(ctx, eng, &pushing); err != nil {
		return ctrl.Result{}, err
	}
	// What the fleet keepServing read settles or marks, the sync below
	// saves, whatever it writes, before any activation is asked for.
	state, _ = run.settleRead(ctx, eng, active, state)
	// SecretKept is said of what the reconcile ends up keeping: a value the
	// sync below keeps for the running revision goes after the apply.
	defer run.tellKept()
	state, pushed, err := run.sync(ctx, eng, pushing, state, stateRef)
	run.reactivated, run.base = pushed.Reload, active
	if err != nil {
		return ctrl.Result{}, err
	}

	hash := appliedHash(run.doc, state, desired.Names())
	recorded := run.recordedConfig()
	// The engine runs the rendered document with every value only where the
	// revision it runs read the store after the last value the sync wrote:
	// the engine reads its store only when a revision activates. The state
	// says which values no activation is known to have read yet
	// (State.Written), settled above by the activation the engine runs where
	// that came after them, and every value is in it from before it was
	// written: a value rotated, or one written back although no Secret
	// changed (one somebody else overwrote, or one the store lost), which
	// leaves the hash where it was, and one a write of the document that
	// failed or lost its race left the next sync nothing to write. So the
	// recorded hash is no part of the question: a revision of the rendered
	// document that read every value is in sync whatever the operator
	// recorded, a write of it whose record the reconcile that made it never
	// saved included, and a withdrawal is all it owes (settle), activated by
	// the engine at the removal or else by the operator. One that did not is
	// activated again, which is how a rotated credential reaches a running
	// engine: by the engine itself, which re-activates the revision that
	// reads a value it is written (syncActivation), or else by the
	// operator's apply below.
	if active != nil && len(diffs) == 0 && len(state.Written()) == 0 {
		return run.keepInSync(ctx, eng, active, hash, pushed.Reload, pushed.ReloadAction, state, stateRef)
	}
	synced, err := run.syncActivation(ctx, eng, active, pushed.Reload)
	if err != nil {
		return ctrl.Result{}, err
	}
	if reloaded := synced; reloaded != nil && run.rendersAs(active, diffs) {
		// The engine runs the rendered document with every value the sync
		// left in its store, activated by the sync's own last request after
		// every write and removal: applying it again would be a second
		// activation of the same thing. It is recorded as the apply would
		// have been, and it read the store without every name withdrawn and
		// with every value written.
		run.recordApply(*reloaded, hash, false, active, diffs,
			strings.TrimPrefix(run.summary(active, diffs, state.Written()), "crewlet-operator: ")+", re-activated by the engine")
		state = state.Activated(reloaded.RevisionID, run.doc.Optional)
		if err := secretsync.SaveState(ctx, run.Client, stateRef, c, state); err != nil {
			return ctrl.Result{}, err
		}
		return run.cleanUp(ctx, eng, desired, state, stateRef)
	}
	// A revision the operator did not write, with other content: an edit
	// made through the engine's API or dashboard, or a document the engine
	// had before the operator took it over.
	drifted := active != nil && len(diffs) > 0 && active.RevisionID != recorded.RevisionID

	// THE DRY RUN IS THE WRITE'S OWN REQUEST, its summary included: the engine
	// holds a write's summary, and the activation pointer it rides with the
	// write's origin, to what the pointer carries, so a dry run sent without
	// the summary checks less than its write, and could pass a write the
	// engine then refuses, after the placement below has been widened and the
	// store's changes marked for it. Nothing between the two moves what the
	// summary is made of.
	summary := run.summary(active, diffs, state.Written())
	if _, err := eng.ApplyConfig(ctx, engine.ApplyRequest{Document: run.doc.YAML, Summary: summary, DryRun: true}); err != nil {
		if result, refused, saveErr := run.refusedByEngine(ctx, eng, active, pushed.Reload, pushed.ReloadAction, state, stateRef, err); refused {
			return result, saveErr
		}
		return ctrl.Result{}, err
	}
	// The pins go into the record before the write that activates them, not
	// with the status written after it: between the two the runtime
	// reconciler may see a Company that no longer asks for a pool the new
	// revision pins a seat to, and a record without it, and delete the pods
	// the engine is about to need.
	if err := run.widenPlacement(ctx, *run.rendered); err != nil {
		return ctrl.Result{}, err
	}
	// What the write's activation reads is marked before it is asked for,
	// so that a save lost after it still leaves what it read settled by the
	// next read of the engine; and so is how its document reads every name,
	// for the revision the engine stores, which a later read may find
	// running although its activation went unconfirmed, or its record was
	// never saved (settlePending).
	ahead := !state.Pends(hash)
	state = state.Pending(hash, run.doc.Optional)
	if state, err = run.markChanges(ctx, eng, state, stateRef, ahead); err != nil {
		return ctrl.Result{}, err
	}
	req := engine.ApplyRequest{Document: run.doc.YAML, Summary: summary}
	// THE WRITE IS CONDITIONED ON THE REVISION THIS RECONCILE READ, which its
	// diff, its drift, its summary and the names its sync kept were decided
	// against: the engine's document, a revision stored without a seal, which
	// the write replaces, or none, which makes it create-only (the one write
	// Seed makes, since Seed writes only where the read found no document).
	// Not on the revision the dry run names: a write that landed since the
	// read is the one the dry run was checked against, and a write
	// conditioned on that went over it unseen, reported as replacing the
	// revision the reconcile read. Conditioned on the read, the engine
	// refuses it before storing anything, and the reconcile starts over from
	// a fresh read (converge).
	// The engine's own activation of that revision at the sync is the
	// same document, read back (syncActivation): the write is conditioned
	// on it, or it would be refused over the sync's own activation.
	switch {
	case synced != nil:
		req.IfMatch = synced.RevisionID
	case active != nil:
		req.IfMatch = active.RevisionID
	case run.unsealed != "":
		req.IfMatch = run.unsealed
	default:
		req.CreateOnly = true
	}
	applied, err := run.write(ctx, eng, req)
	if err != nil {
		return run.writeFailed(ctx, eng, err, run.writeAttemptOf(req, hash, drifted, diffs), active, pushed.Reload,
			pushed.ReloadAction, state, stateRef)
	}
	run.recordApply(applied, hash, drifted, active, diffs, req.Summary)

	// The engine runs the new document now, which read the store without
	// every name the sync above withdrew: its activation is recorded, with
	// the Secret keys its document lets go without, before anything else is
	// deleted, so that a later reconcile knows a deletion whose own record a
	// failed write lost is one this revision goes without, and withdraws it.
	state = state.Activated(applied.RevisionID, run.doc.Optional)
	if err := secretsync.SaveState(ctx, run.Client, stateRef, c, state); err != nil {
		return ctrl.Result{}, err
	}
	return run.cleanUp(ctx, eng, desired, state, stateRef)
}

// cleanUp is what follows an apply: the names the new revision no longer
// references go, and so does the value of a deleted Secret the revision
// before it read as required, which the new one lets go: every absent name of
// desired is one the new document lets go without, or Resolve would have
// refused it. Which, is decided by the fleet's revision as read now: somebody
// may have activated another one since the apply, which keeps every name it
// references. And by every revision an engine pod runs or starts on, as it
// says now: the pods apply the new revision on their own loop, so right after
// the write they run the one before it still, and keep its names until a
// later reconcile finds them on the new one (heldResync). The new revision
// activated with a withdrawn value still in the store, so settle activates
// it again at once, for the engine to read the store without it. state is
// the state recording the new revision's activation.
func (run *configRun) cleanUp(
	ctx context.Context, eng *engine.Client, desired secretsync.Desired, state secretsync.State, stateRef types.NamespacedName,
) (ctrl.Result, error) {
	after, err := activeConfig(ctx, eng)
	if err != nil {
		return ctrl.Result{}, err
	}
	pushing := desired
	if after != nil {
		pushing.Keep(after.RevisionID, storeNamesIn(after.Document)...)
	}
	if err := run.keepServing(ctx, eng, &pushing); err != nil {
		return ctrl.Result{}, err
	}
	state, synced, err := run.sync(ctx, eng, pushing, state, stateRef)
	run.reactivated, run.base = synced.Reload, after
	if err != nil {
		return ctrl.Result{}, err
	}
	if _, err := run.settle(ctx, eng, after, synced.Reload, synced.ReloadAction, state, stateRef); err != nil {
		return ctrl.Result{}, err
	}
	return run.heldResync(ctrl.Result{RequeueAfter: applyPollInterval}), nil
}

// refusedByEngine ends the reconcile where the engine refused the rendered
// document, its dry run or its write, with err, for what no retry of the
// write changes and the Company's conditions now say: problems with the
// document, or its size (invalid), a human seat somebody holds that it takes
// away (seatHeld), or the operator's token refused the change (writeRefused,
// notGranted). It reports false for any other error, which goes back as one
// (engineFailed).
//
// Whatever the refusal, the sync before it may have changed the store under
// the revision the engine runs, and no write is coming to activate one that
// reads the change, so the activation owed is made now (settleRefused, which
// takes the sync's reload and reloadAction, as settle does),
// before the reconcile ends: a refused document went back as an error, which
// nothing settled, and for as long as somebody held the seat the engine went
// on starting tool servers and executor runs with the value of a Secret that no
// longer exists. Neither a held seat nor a managed document stops a reload of
// the running revision, which is admin's. A refusal the engine's own users
// clear is looked at again as engineRetry says, since nothing in the cluster
// changes when they do; one the Company's objects clear, a document the
// engine finds invalid or too large, when one of them changes.
func (run *configRun) refusedByEngine(
	ctx context.Context, eng *engine.Client, active *engine.ActiveConfig, reload *engine.Reload, reloadAction string,
	state secretsync.State, ref types.NamespacedName, err error,
) (ctrl.Result, bool, error) {
	switch {
	case run.invalid(err):
		result, saveErr := run.settleRefused(ctx, eng, active, reload, reloadAction, state, ref)
		return result, true, saveErr
	case run.seatHeld(err), run.writeRefused(err), run.notGranted(err):
		result, saveErr := run.settleRefused(ctx, eng, active, reload, reloadAction, state, ref)
		if saveErr != nil {
			return result, true, saveErr
		}
		wait := run.engineRetry(err)
		if result.RequeueAfter > 0 {
			// The look a failed activation's report promises, or the
			// pointer poll a value kept for another revision asks for
			// (heldResync), where that is sooner.
			wait = min(wait, result.RequeueAfter)
		}
		return ctrl.Result{RequeueAfter: wait}, true, nil
	}
	return ctrl.Result{}, false, nil
}

// writeAttempt is a write of the rendered document: the revision it was
// built on, which it is conditioned on ("" for none), its appliedHash, and
// what it replaced where that was more than the operator's own document
// (replaced, with driftedAt, the places a Drifted one differed at as
// ConfigApplied names them), which a write the engine could not confirm keeps
// for the report made once a read shows it runs.
type writeAttempt struct {
	base, hash string
	replaced   crewletaiv1alpha1.ReplacedRevision
	driftedAt  string
}

// writeAttemptOf is req, a write of the rendered document whose appliedHash
// is hash, as a writeAttempt: over a revision stored without a seal
// (run.unsealed), or drifted where the revision it was built on is somebody
// else's, which differed from the rendered document at diffs.
func (run *configRun) writeAttemptOf(req engine.ApplyRequest, hash string, drifted bool, diffs []render.Path) writeAttempt {
	attempt := writeAttempt{base: req.IfMatch, hash: hash}
	switch {
	case run.unsealed != "":
		attempt.replaced = crewletaiv1alpha1.ReplacedUnsealed
	case drifted:
		attempt.replaced, attempt.driftedAt = crewletaiv1alpha1.ReplacedDrifted, placesOf(diffs)
	}
	return attempt
}

// writeFailed ends the reconcile where the engine did not take the write,
// failing with err. A document it refused is settled as one (refusedByEngine,
// with the sync's reload and reloadAction).
// A write it stored and could not confirm activating is recorded in
// status.config.unconfirmed, the secret sync's state having recorded what its
// activation reads before it was sent, and settled by the next read of the
// revision the engine runs, never by sending the write again before it
// (config_unconfirmed.go). Any other failure goes back.
func (run *configRun) writeFailed(
	ctx context.Context, eng *engine.Client, err error, write writeAttempt, active *engine.ActiveConfig,
	reload *engine.Reload, reloadAction string, state secretsync.State, ref types.NamespacedName,
) (ctrl.Result, error) {
	if result, refused, saveErr := run.refusedByEngine(ctx, eng, active, reload, reloadAction, state, ref, err); refused {
		return result, saveErr
	}
	if stored, ok := engine.UnconfirmedActivation(err); ok {
		// How its document reads every name the state recorded before it
		// was sent (markChanges), and the changes it was sent after await
		// the revision the engine stored, which settles them once found
		// running however the fleet's pointer reads (State.Awaiting).
		after := run.unconfirmed(stored, write, err)
		if saveErr := secretsync.SaveState(ctx, run.Client, ref, run.company, state.Awaiting(stored)); saveErr != nil {
			return ctrl.Result{}, saveErr
		}
		return ctrl.Result{RequeueAfter: after}, nil
	}
	return ctrl.Result{}, err
}

// adopt is state recording the reading of active, the revision the engine
// runs, where its document is the one this reconcile rendered: diffs, where
// the two differ, is empty, and the engine's document references every store
// name as often as the rendered one. The operator knows then how that
// revision reads every name, render.Document.Optional of the rendered
// document, whoever activated it: a person who activated the operator's
// document again (crewlet config reload, the engine's gesture for a rotated
// credential), or the operator itself, where a failed write lost the record
// it made of the activation. It is the revision inSync adopts into
// status.config. Any other revision keeps the reading state records, or none.
func (run *configRun) adopt(state secretsync.State, active *engine.ActiveConfig, diffs []render.Path) secretsync.State {
	if len(diffs) > 0 || !maps.Equal(storeReferences(run.doc.YAML), storeReferences(active.Document)) {
		return state
	}
	return state.Adopted(active.RevisionID, run.doc.Optional)
}

// syncActivation is the engine's own activation of active at the sync, read
// back: the revision it activated when the sync changed its store, where the
// engine runs it with active's document, the one the operator read before
// the sync; nil where the operator has to activate a document itself.
//
// The engine re-activates its active revision whenever a request writes or
// removes a value that revision reads, once for all the values of one write,
// and answers what that did; reload, secretsync.Result.Reload, is the answer
// to the last such request of the sync, after which the store held, of every
// value the revision reads, what it holds now. It names no revision it was
// built on, so as in reactivate it is read back: the engine must run the
// revision it answered, with the document the operator read before the
// sync, or somebody else's write landed in between, and what the reconcile
// decided against its read no longer holds.
//
// A re-activation that failed, one the engine did not make because nothing
// the revision reads changed, and a write whose answer is not read, leave the
// activation to the operator, as before the engine re-activated at all.
func (run *configRun) syncActivation(
	ctx context.Context, eng *engine.Client, active *engine.ActiveConfig, reload *engine.Reload,
) (*engine.ApplyResult, error) {
	if active == nil || reload == nil {
		return nil, nil
	}
	log := logf.FromContext(ctx)
	if !reload.Landed() {
		// The engine sealed the values and says why it did not
		// re-activate: the operator's write or reload is the activation
		// instead.
		log.Info("The engine did not activate its document again after the secret sync",
			"error", reload.Error, "detail", reload.Detail)
		return nil, nil
	}
	now, err := activeConfig(ctx, eng)
	if err != nil {
		return nil, err
	}
	if now == nil || now.RevisionID != reload.RevisionID || !bytes.Equal(now.Document, active.Document) {
		log.Info("The engine runs another revision than the one it activated at the secret sync",
			"reloaded", reload.RevisionID)
		return nil, nil
	}
	return &engine.ApplyResult{RevisionID: reload.RevisionID, Epoch: reload.Epoch, Warnings: []string{}}, nil
}

// rendersAs reports whether active, the engine's document, is the rendered
// one: diffs is empty, and both reference every store name as often, so that
// the rendered document's reading of the store is that revision's, as adopt
// says. An activation of it again with every value the sync left in the
// store (syncActivation) is then what an apply of the rendered document
// would activate.
func (run *configRun) rendersAs(active *engine.ActiveConfig, diffs []render.Path) bool {
	return active != nil && len(diffs) == 0 &&
		maps.Equal(storeReferences(run.doc.YAML), storeReferences(active.Document))
}

// settleRead is state with every change of the store settled that the
// fleet's activation came after (State.Ran), or that awaits the revision
// this attempt read (State.Found: one the engine stored for an activation
// asked for after the change and could not confirm, which settles it however
// the pointer reads, and whether or not the fleet can be read), and every
// change no read of the fleet's activation pointer has followed marked by the
// epoch it names now (State.Observed), and whether that moved a mark, which
// the caller saves before it asks for an activation (markChanges' rule: a
// save lost after the activation must leave a change the activation settles).
// It reads the fleet the reconcile last read (fleetOf), which keepServing
// reads afresh after this attempt's read of the document. active is the
// revision that read returned, which GET /config opened: the activation
// settles only where it is that revision. Both read the fleet's activation
// pointer, so another revision there is one a write activated between the
// two reads, perhaps one no node opens. state holds only what earlier
// reconciles changed, so any read of the fleet this attempt makes followed
// it. A fleet that cannot be read, or answers without its activation, settles
// nothing by the pointer and marks nothing.
func (run *configRun) settleRead(
	ctx context.Context, eng *engine.Client, active *engine.ActiveConfig, state secretsync.State,
) (secretsync.State, bool) {
	next := state
	if active != nil {
		next = next.Found(active.RevisionID)
	}
	if len(next.Withdrawn()) == 0 && len(next.Written()) == 0 {
		return next, !next.SameMarks(state)
	}
	fleet, err := run.fleetOf(ctx, eng)
	if err != nil || fleet.Activation == nil {
		return next, !next.SameMarks(state)
	}
	if active != nil && fleet.Activation.RevisionID == active.RevisionID {
		next = next.Ran(fleet.Activation.Epoch)
	}
	next = next.Observed(fleet.Activation.Epoch)
	return next, !next.SameMarks(state)
}

// markChanges reads the fleet's activation pointer after the changes of the
// store state records that no read has followed yet, marks each with the
// epoch it names (State.Observed), and saves state, before the caller asks
// the engine for an activation: one the engine is later read running above
// that epoch came after every change, whoever made it, so a save lost after
// the activation the caller asks for leaves what that activation read settled
// by the next read of the engine (settleRead) rather than owed for good. A
// fleet that cannot be read, or answers without its activation, leaves them
// unread, for an activation the operator sees confirmed to settle; a save
// that fails is the caller's error, and no activation is asked for. changed
// says the caller changed state since it was saved, so that it is saved
// whether or not a change of the store was marked.
func (run *configRun) markChanges(
	ctx context.Context, eng *engine.Client, state secretsync.State, ref types.NamespacedName, changed bool,
) (secretsync.State, error) {
	if state.Unobserved() {
		fleet, err := eng.Fleet(ctx)
		if err != nil || fleet.Activation == nil {
			logf.FromContext(ctx).V(1).Info("Failed to read the fleet's activation pointer after a change of the "+
				"engine's secret store; the change waits for an activation the operator sees confirmed",
				"error", fmt.Sprint(err))
		} else {
			state, changed = state.Observed(fleet.Activation.Epoch), true
		}
	}
	if !changed {
		return state, nil
	}
	return state, secretsync.SaveState(ctx, run.Client, ref, run.company, state)
}

// sync pushes the desired values into the engine's secret store, deletes
// what nothing references and what the revision the engine runs goes
// without, and saves what it did, whether or not it got through, and what it
// is about to write before it writes it (secretsync.Sync). What it keeps for
// that revision is recorded (keep), for the reconcile to say once it knows it
// ends up keeping it (tellKept).
func (run *configRun) sync(
	ctx context.Context, eng *engine.Client, desired secretsync.Desired, state secretsync.State, ref types.NamespacedName,
) (secretsync.State, secretsync.Result, error) {
	next, result, syncErr := secretsync.Sync(ctx, eng, desired, state, engine.TokenLogin(render.TokenOperator),
		func(ahead secretsync.State) error {
			return secretsync.SaveState(ctx, run.Client, ref, run.company, ahead)
		})
	if err := secretsync.SaveState(ctx, run.Client, ref, run.company, next); err != nil {
		return next, result, errors.Join(syncErr, err)
	}
	if syncErr != nil {
		run.secretsSynced = &metav1.Condition{
			Type: crewletaiv1alpha1.ConditionSecretsSynced, Status: metav1.ConditionFalse,
			Reason: crewletaiv1alpha1.ReasonEngineUnavailable, Message: capitalize(ended(syncErr.Error())),
		}
		return next, result, syncErr
	}
	if len(result.Put) > 0 || len(result.Deleted) > 0 {
		// Names only: a store name says which Secret key it holds, never
		// the value.
		run.event(corev1.EventTypeNormal, "SecretsSynced", "SyncSecrets", "Wrote %d and deleted %d values in the engine's secret store: %s",
			len(result.Put), len(result.Deleted), strings.Join(slices.Concat(result.Put, result.Deleted), ", "))
	}
	if len(result.Overwritten) > 0 {
		// A Warning, because somebody holding a credential with the
		// operator's grant replaced a value Kubernetes is the source of, and
		// whoever did should hear that it was put back rather than find out
		// when their value stops working.
		by := make([]string, 0, len(result.Overwritten))
		for _, o := range result.Overwritten {
			by = append(by, fmt.Sprintf("%s (written by %s, with %s)", o.Name, o.By, o.Credential))
		}
		run.event(corev1.EventTypeWarning, "SecretOverwritten", "SyncSecrets",
			"Wrote back %d values somebody else had replaced in the engine's secret store; the Kubernetes Secret each refers to is their source: %s",
			len(result.Overwritten), strings.Join(by, ", "))
	}
	run.keep(desired, next, result.Retained)
	run.held = result.Held
	message := fmt.Sprintf("The engine's secret store holds the current value of each of the %d Secret keys the document references.",
		len(desired.Names()))
	var gone []string
	for _, m := range desired.Missing() {
		if !slices.Contains(run.retained, m.Key) {
			gone = append(gone, m.Key.String())
		}
	}
	if len(gone) > 0 {
		message += fmt.Sprintf(" It holds none for the %d it lets go without, whose Secret or key does not exist (%s): "+
			"the engine leaves each out.", len(gone), strings.Join(gone, ", "))
	}
	message += run.retainedSentence()
	message += run.heldSentence()
	if len(run.companyLeftOut) > 0 {
		message += " " + ended("The Company's own setup steps give values they let go without: "+
			strings.Join(run.leftOutLines(run.companyLeftOut), "; "))
	}
	if len(run.companyEmpty) > 0 {
		message += " " + sentences(run.companyEmpty)
	}
	run.secretsSynced = &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionSecretsSynced, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonSynced,
		Message: message,
	}
	return next, result, nil
}

// secretSyncStateName is the Secret that holds what the operator last pushed
// into a Company's engine's secret store (see secretsync.State).
func secretSyncStateName(c *crewletaiv1alpha1.Company) string { return c.Name + "-secret-sync" }

// storeNamePattern finds the ${NAME} references in a served document.
var storeNamePattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// storeNamesIn returns the secret-store names the operator owns that a
// document served by the engine references. The engine serves every
// reference written as a whole ${NAME}, which is how the operator writes
// them all.
func storeNamesIn(document []byte) []string {
	return slices.Sorted(maps.Keys(storeReferences(document)))
}

// storeReferences counts the references of document, rendered or served by
// the engine, to each secret-store name the operator owns.
func storeReferences(document []byte) map[string]int {
	engine.OneDocument.Lock()
	defer engine.OneDocument.Unlock()
	refs := map[string]int{}
	for _, m := range storeNamePattern.FindAllSubmatch(document, -1) {
		if name := string(m[1]); secretsync.Owns(name) {
			refs[name]++
		}
	}
	return refs
}

// appliedHash is status.config.appliedHash: the rendered document's hash and
// the fingerprints of the values it references, so that a rotated value
// changes it while the document does not.
func appliedHash(doc *render.Document, state secretsync.State, names []string) string {
	sum := sha256.Sum256([]byte(doc.Hash + "\n" + state.Digest(names)))
	return hex.EncodeToString(sum[:])
}

// diffWith compares the rendered document with the engine's; no active
// document is a difference everywhere, which the empty path stands for.
func diffWith(doc *render.Document, active *engine.ActiveConfig) ([]render.Path, error) {
	if active == nil {
		return []render.Path{{}}, nil
	}
	return render.Diff(doc.YAML, active.Document)
}

// keepInSync is enforce for an engine that runs the rendered document with
// every value it references, whose appliedHash is hash: it records the
// revision (inSync), makes the activation the secret sync's state owes
// (settle), and comes back at the resync, or sooner where that activation
// failed and its report says so, or a value is kept for a revision other than
// the fleet's (heldResync). reload and reloadAction are the sync's, as settle
// takes them.
func (run *configRun) keepInSync(
	ctx context.Context, eng *engine.Client, active *engine.ActiveConfig, hash string, reload *engine.Reload,
	reloadAction string, state secretsync.State, ref types.NamespacedName,
) (ctrl.Result, error) {
	if err := run.inSync(ctx, eng, active, hash); err != nil {
		return ctrl.Result{}, err
	}
	again, err := run.settle(ctx, eng, active, reload, reloadAction, state, ref)
	if err != nil {
		return ctrl.Result{}, err
	}
	next := run.resyncInterval()
	if again > 0 {
		next = min(again, next)
	}
	return run.heldResync(ctrl.Result{RequeueAfter: next}), nil
}

// inSync records an engine that runs the rendered document, with every
// value it references, without a write: possibly as a revision the operator
// has not recorded, such as a reload of the same document, which it adopts at
// the epoch the fleet's activation names for it, and from now: the engine is
// held to applying that epoch applyDeadline after the operator found it, not
// after the operator's last write, another revision's, which may be days old.
// It fails where the fleet cannot be read or answers without its activation,
// and with an *activationAhead, a lost race (engine.ErrRevisionAdvanced),
// where the activation names another revision: converge reads again from the
// start. hash is what it runs (appliedHash), which the record takes: the one
// recorded may be another, the operator's write of the same document whose
// record the reconcile that made it never saved being taken for in sync too.
// The overtaken writes go (status.config.overtaken): the operator records a
// revision of its own document, which none of them can say more about.
func (run *configRun) inSync(ctx context.Context, eng *engine.Client, active *engine.ActiveConfig, hash string) error {
	recorded := run.recordedConfig()
	config := recorded.DeepCopy()
	config.AppliedHash, config.Overtaken = hash, nil
	if recorded.RevisionID != active.RevisionID {
		// AT THE EPOCH IT ACTIVATED AS, which only the fleet's activation
		// says: the one recorded is the revision it replaces, so the
		// engine read as having applied it once it applied that one,
		// before it had applied this, and the Applied event paired this
		// revision with the other's epoch.
		fleet, err := run.fleetOf(ctx, eng)
		if err != nil {
			return fmt.Errorf("the engine runs the rendered document as revision %s, which the operator has not recorded, "+
				"and its fleet, which says as what epoch it activated, could not be read: %w", active.RevisionID, err)
		}
		switch {
		case fleet.Activation == nil:
			// The read of the document named a revision, so one is active:
			// the engine answered its fleet without reading the pointer.
			return fmt.Errorf("the engine runs the rendered document as revision %s, which the operator has not recorded, "+
				"and its fleet answered without its activation, which says as what epoch it activated", active.RevisionID)
		case fleet.Activation.RevisionID != active.RevisionID:
			return &activationAhead{read: active.RevisionID, activation: *fleet.Activation}
		}
		config.RevisionID = active.RevisionID
		config.Epoch = new(fleet.Activation.Epoch)
		found := metav1.NewTime(run.clock())
		config.AppliedAt = &found
		config.Objects = run.objectCounts()
	}
	if !equality.Semantic.DeepEqual(*config, recorded) {
		run.config = config
	}
	run.recordPlacement(*run.rendered, false)
	// The reason of the last write (Applied, DriftCorrected) stays until
	// the next one: it is what that write did.
	current := meta.FindStatusCondition(run.company.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied)
	switch {
	case run.confirmed != "" && run.configApplied != nil:
		// That write is one this reconcile has just found running, which
		// the engine could not confirm, and reported (confirmUnconfirmed).
	case current != nil && current.Status == metav1.ConditionTrue:
		kept := *current
		run.configApplied = &kept
	default:
		run.configApplied = &metav1.Condition{
			Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonApplied,
			Message: fmt.Sprintf("The engine runs the rendered document as revision %s.", active.RevisionID),
		}
	}
	run.applied = appliedVerdict{kind: appliedInRevision, revision: active.RevisionID}
	return nil
}

// recordApply records a revision the operator wrote.
func (run *configRun) recordApply(
	applied engine.ApplyResult, hash string, drifted bool, active *engine.ActiveConfig, diffs []render.Path, summary string,
) {
	now := metav1.Now()
	run.wrote = true
	run.config = &crewletaiv1alpha1.ConfigStatus{
		RevisionID:  applied.RevisionID,
		Epoch:       new(applied.Epoch),
		AppliedHash: hash,
		AppliedAt:   &now,
		Objects:     run.objectCounts(),
	}
	run.recordPlacement(*run.rendered, false)
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonApplied,
		Message: fmt.Sprintf("Applied the rendered document as revision %s.", applied.RevisionID),
	}
	run.applied = appliedVerdict{kind: appliedInRevision, revision: applied.RevisionID}
	switch {
	case run.unsealed != "":
		run.reportReplaced(&condition, applied.RevisionID, run.unsealed, crewletaiv1alpha1.ReplacedUnsealed, "")
	case run.policy() == crewletaiv1alpha1.ManagementPolicySeed:
		condition.Reason = crewletaiv1alpha1.ReasonSeeded
		condition.Message = fmt.Sprintf("Seeded the engine with the rendered document as revision %s; "+
			"under the Seed policy the engine owns the document from now on.", applied.RevisionID)
		run.applied = appliedVerdict{kind: appliedNotManaged, revision: applied.RevisionID, message: fmt.Sprintf(
			"Seeded into revision %s; under the Company's Seed policy the engine owns the document since, and changes to this object are not applied.",
			applied.RevisionID)}
	case drifted:
		run.reportReplaced(&condition, applied.RevisionID, active.RevisionID, crewletaiv1alpha1.ReplacedDrifted,
			placesOf(diffs))
	}
	run.configApplied = &condition
	// Activated, not applied: the engine applies it asynchronously, and
	// verifyApplied records the Applied event once it has.
	run.event(corev1.EventTypeNormal, "Activated", "ApplyConfig", "Activated revision %s as epoch %d (%s).",
		applied.RevisionID, applied.Epoch, summary)
	if len(applied.Warnings) > 0 {
		run.event(corev1.EventTypeWarning, "EngineWarnings", "ApplyConfig", "The engine runs revision %s with warnings: %s",
			applied.RevisionID, sentences(applied.Warnings))
	}
}

// reportReplaced says on condition, ConfigApplied for revision written, and in
// a Warning event what written replaced where that was more than the
// operator's own document: base, which was replaced (an Unsealed revision the
// engine stores without a seal, or a Drifted revision the operator did not
// write, which differed from the rendered document at driftedAt). recordApply
// reports a write the engine confirmed with it, and confirmUnconfirmed one it
// could not confirm, once a read shows it runs, so both say the same.
func (run *configRun) reportReplaced(
	condition *metav1.Condition, written, base string, replaced crewletaiv1alpha1.ReplacedRevision, driftedAt string,
) {
	switch replaced {
	case crewletaiv1alpha1.ReplacedUnsealed:
		// Not drift, which says what differed: what the revision held is
		// what nobody could read. Told as a Warning all the same, under the
		// reason of the condition it blocks a document with under the other
		// policies, since a revision went that nobody saw.
		condition.Message = fmt.Sprintf("Applied the rendered document as revision %s, replacing revision %s, which the "+
			"engine stores without a seal and does not open: a whole document replaces such a revision, reading nothing "+
			"from it.", written, base)
		run.event(corev1.EventTypeWarning, crewletaiv1alpha1.ReasonRevisionUnreadable, "ApplyConfig",
			"The engine's active revision %s was one it stores without a seal and does not open, so nobody could read "+
				"what it held and its nodes ran the revision before it; under the Enforce policy revision %s, the "+
				"rendered document, replaced it, reading nothing from it.", base, written)
	case crewletaiv1alpha1.ReplacedDrifted:
		condition.Reason = crewletaiv1alpha1.ReasonDriftCorrected
		condition.Message = fmt.Sprintf("Revision %s, which the operator did not write, differed from the rendered document at %s; "+
			"revision %s replaced it.", base, driftedAt, written)
		run.event(corev1.EventTypeWarning, crewletaiv1alpha1.ReasonDrifted, "DetectDrift",
			"The engine ran revision %s, which the operator did not write and which differed from the rendered document at %s; "+
				"under the Enforce policy revision %s replaced it.", base, driftedAt, written)
	}
}

// observe compares the rendered document with the engine's and reports the
// difference, writing nothing: no revision, and no Secret value.
func (run *configRun) observe(ctx context.Context, eng *engine.Client, active *engine.ActiveConfig) (ctrl.Result, error) {
	run.secretsSynced = notManaged(crewletaiv1alpha1.ConditionSecretsSynced,
		"Under the Company's Observe policy the operator does not write the engine's secret store.")
	if _, err := eng.ApplyConfig(ctx, engine.ApplyRequest{Document: run.doc.YAML, DryRun: true}); err != nil {
		if run.invalid(err) {
			return ctrl.Result{RequeueAfter: run.resyncInterval()}, nil
		}
		return ctrl.Result{}, err
	}
	diffs, err := diffWith(run.doc, active)
	if err != nil {
		return ctrl.Result{}, err
	}
	if len(diffs) == 0 {
		if run.company.Status.Config.RevisionID != active.RevisionID {
			run.config = &crewletaiv1alpha1.ConfigStatus{RevisionID: active.RevisionID, Objects: run.objectCounts()}
		}
		run.recordPlacement(*run.rendered, false)
		run.runningRevision = active.RevisionID
		run.configApplied = &metav1.Condition{
			Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonInSync,
			Message: fmt.Sprintf("The engine runs the rendered document as revision %s.", active.RevisionID),
		}
		run.applied = appliedVerdict{kind: appliedObserved, revision: active.RevisionID}
		return ctrl.Result{RequeueAfter: run.resyncInterval()}, nil
	}

	// The engine's own document is what runs, once the engine has applied
	// it, and nothing the operator does moves it: its pins join the record
	// until narrowPlacement finds it applied. No document runs nothing.
	if active == nil {
		run.recordPlacement(crewletaiv1alpha1.RevisionPlacement{}, true)
	} else {
		running, err := revisionPlacement(active.Document)
		if err != nil {
			return ctrl.Result{}, err
		}
		run.recordPlacement(running, false)
		run.runningRevision = active.RevisionID
	}
	message := "The engine runs no company document; under the Company's Observe policy the operator does not write one."
	revision := ""
	if active != nil {
		revision = active.RevisionID
		message = fmt.Sprintf("The engine runs revision %s, which differs from the rendered document at %s; "+
			"under the Company's Observe policy the operator does not overwrite it.", active.RevisionID, placesOf(diffs))
		for _, p := range diffs {
			if target := run.partAt(p); target != nil {
				target.drifted = append(target.drifted, p.String())
			}
		}
	} else {
		for _, p := range run.parts {
			p.drifted = append(p.drifted, "the engine runs no company document")
		}
	}
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonDrifted,
		Message: message,
	}
	if current := meta.FindStatusCondition(run.company.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied); current == nil ||
		current.Reason != condition.Reason || current.Message != bounded(condition.Message) {
		run.event(corev1.EventTypeWarning, crewletaiv1alpha1.ReasonDrifted, "DetectDrift", "%s", message)
	}
	run.configApplied = &condition
	run.applied = appliedVerdict{kind: appliedObserved, revision: revision}
	return ctrl.Result{RequeueAfter: run.resyncInterval()}, nil
}

// seeded records a Seed company whose engine has a document: from now on
// the engine owns it.
func (run *configRun) seeded(active *engine.ActiveConfig) error {
	running, err := revisionPlacement(active.Document)
	if err != nil {
		return err
	}
	run.recordPlacement(running, false)
	run.runningRevision = active.RevisionID
	prior := run.recordedConfig()
	recorded := prior.RevisionID
	switch seed := run.overtakenSeed(); {
	case recorded == "" && seed != nil:
		// Seeded by a write the engine could not confirm, and replaced
		// since: recorded as the seed, as a confirmed seed is.
		config := prior.DeepCopy()
		config.RevisionID, config.AppliedHash, config.AppliedAt = seed.RevisionID, seed.AppliedHash, seed.WrittenAt.DeepCopy()
		config.Objects, config.Overtaken = seed.Objects, nil
		run.config, recorded = config, seed.RevisionID
	case recorded != "" && len(prior.Overtaken) > 0:
		// The engine owns the document since the seed, and the operator
		// writes nothing more that one of them could say anything about.
		config := prior.DeepCopy()
		config.Overtaken = nil
		run.config = config
	}
	message := fmt.Sprintf("The engine had a company document (revision %s) before the operator seeded one; "+
		"under the Company's Seed policy the operator leaves it to the engine.", active.RevisionID)
	if recorded != "" {
		message = fmt.Sprintf("The engine was seeded with the rendered document as revision %s and owns the document since; "+
			"it runs revision %s.", recorded, active.RevisionID)
	}
	run.configApplied = &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonSeeded,
		Message: message,
	}
	run.secretsSynced = notManaged(crewletaiv1alpha1.ConditionSecretsSynced,
		"The Company's Seed policy handed the document, and the secret store, to the engine once it was seeded.")
	run.applied = appliedVerdict{kind: appliedNotManaged, message: "Under the Company's Seed policy the engine owns the document, " +
		"so changes to this object are not applied."}
	return nil
}

func notManaged(conditionType, message string) *metav1.Condition {
	return &metav1.Condition{
		Type: conditionType, Status: metav1.ConditionUnknown, Reason: crewletaiv1alpha1.ReasonNotManaged, Message: message,
	}
}

// refused records the references render could not resolve, each on the part
// that holds it, and blocks the document.
func (run *configRun) refused(refusals []*render.RefError) {
	for _, ref := range refusals {
		finding := ref.Field + ": " + ref.Message
		// A refusal of the Company's own (spec.llm.order) is in the
		// message below and on no part.
		target := run.part(render.ObjectRef{Kind: ref.Kind, Name: ref.Name})
		switch {
		case target == nil:
		case ref.Reason == crewletaiv1alpha1.ReasonConflict:
			target.conflicts = append(target.conflicts, finding)
			target.handleTaken = target.handleTaken || (ref.Kind == render.KindSeat && ref.Field == "spec.handle")
		case ref.Reason == crewletaiv1alpha1.ReasonPerSeatNotAllowed || ref.Reason == crewletaiv1alpha1.ReasonPoolCapacityExceeded:
			if target.unplaceableReason == "" {
				target.unplaceableReason = ref.Reason
			}
			target.unplaceable = append(target.unplaceable, finding)
		case unrunnable(ref.Reason):
			if target.unrunnableReason == "" {
				target.unrunnableReason = ref.Reason
			}
			target.unrunnable = append(target.unrunnable, finding)
		default:
			if target.unresolvedReason == "" {
				target.unresolvedReason = ref.Reason
			}
			target.unresolved = append(target.unresolved, finding)
		}
	}
	run.block(refusals[0].Reason, "The document cannot be rendered: "+sentences(refusalLines(refusals)))
}

// unrunnable reports whether reason refuses a part the engine cannot run as
// written, which the part reports as Applied=False rather than as an
// unresolved reference: a Seat whose harness login its pods cannot keep.
func unrunnable(reason string) bool {
	return reason == crewletaiv1alpha1.ReasonHarnessAuthNotPortable
}

// checkExecutors records each agent Seat's executor on its part, for decide
// to name on its Ready.
func (run *configRun) checkExecutors(executors map[string]render.Executor) {
	for _, p := range run.parts {
		if o, ok := p.obj.(*crewletaiv1alpha1.Seat); ok {
			if e, ok := executors[o.Name]; ok {
				p.executor = &e
			}
		}
	}
}

// checkReported records on each part what the render found wrong with its
// references that holds nothing, for decide to report and announce.
func (run *configRun) checkReported(reported []*render.RefError) {
	for _, ref := range reported {
		p := run.part(render.ObjectRef{Kind: ref.Kind, Name: ref.Name})
		if p == nil {
			continue
		}
		if p.reportedReason == "" {
			p.reportedReason = ref.Reason
		}
		p.reported = append(p.reported, ref.Field+": "+ref.Message)
	}
}

// announce emits a Warning event on a part whose decided status now shows a
// finding that holds nothing: a part whose ResolvedRefs turns False for a
// reported finding. The document applies with it, and nothing on the Company
// says so. The event follows the condition that shows the finding, from the
// status the part had to the one decided, rather than the finding alone: a
// part's ResolvedRefs says a finding that holds the document before a
// reported one, and a finding compared with a condition showing another
// reason would be announced again on every reconcile.
func (run *configRun) announce(p *part) {
	turned := func(condition string, reason string) *metav1.Condition {
		now := meta.FindStatusCondition(*conditionsOf(p.obj), condition)
		if reason == "" || now == nil || now.Status != metav1.ConditionFalse || now.Reason != reason {
			return nil
		}
		before := meta.FindStatusCondition(*conditionsOf(p.base), condition)
		if before != nil && before.Status == now.Status && before.Reason == now.Reason {
			return nil
		}
		return now
	}
	if len(p.unresolved) == 0 {
		if c := turned(crewletaiv1alpha1.ConditionResolvedRefs, p.reportedReason); c != nil {
			recordEvent(run.Recorder, p.obj, corev1.EventTypeWarning, c.Reason, "CheckReferences", "%s", sentences(p.reported))
		}
	}
}

func refusalLines(refusals []*render.RefError) []string {
	out := make([]string, len(refusals))
	for i, r := range refusals {
		out[i] = r.Error()
	}
	return out
}

// secretsMissing records the referenced Secret keys that are missing or too
// large on the parts that reference them, and blocks the document. It
// reports false for an error that is not about the references.
func (run *configRun) secretsMissing(err error) bool {
	var findings []string
	reason := ""
	for _, e := range joined(err) {
		var key secretref.Key
		var r string
		var missing *secretsync.MissingError
		var tooLarge *secretsync.TooLargeError
		switch {
		case errors.As(e, &missing):
			key, r = missing.Key, crewletaiv1alpha1.ReasonSecretNotFound
		case errors.As(e, &tooLarge):
			key, r = tooLarge.Key, crewletaiv1alpha1.ReasonSecretTooLarge
		default:
			return false
		}
		if reason == "" {
			reason = r
		}
		findings = append(findings, e.Error())
		for _, p := range run.parts {
			if p.requires(key, run.doc.StartValues) {
				if p.unresolvedReason == "" {
					p.unresolvedReason = r
				}
				p.unresolved = append(p.unresolved, e.Error())
			}
		}
	}
	message := sentences(findings)
	run.secretsSynced = &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionSecretsSynced, Status: metav1.ConditionFalse, Reason: reason, Message: message,
	}
	run.block(reason, "The document is not applied until the Secrets it references can be read: "+message)
	return true
}

// joined returns the errors err joins, or err alone.
func joined(err error) []error {
	var j interface{ Unwrap() []error }
	if errors.As(err, &j) {
		return j.Unwrap()
	}
	return []error{err}
}

// invalid records the engine's refusal of the rendered document and blocks
// the document: one it finds invalid, each problem on the part that rendered
// its place in the document, or one it refuses for its size (tooLarge). It
// reports false for an error that is not a refusal of the document.
func (run *configRun) invalid(err error) bool {
	if run.tooLarge(err) {
		return true
	}
	var verr *engine.ValidationError
	if !errors.As(err, &verr) {
		return false
	}
	for i := range verr.Problems {
		problem := &verr.Problems[i]
		// A problem of the Company's own is in the message below and on
		// no part.
		if target := run.problemPart(problem); target != nil {
			target.invalid = append(target.invalid, problem.String())
		}
	}
	run.block(crewletaiv1alpha1.ReasonInvalid, "The engine refused the rendered document: "+sentences(problemLines(verr)))
	run.event(corev1.EventTypeWarning, crewletaiv1alpha1.ReasonInvalid, "DryRunConfig",
		"The engine refused the rendered document; the revision it runs stays. %s", sentences(problemLines(verr)))
	return true
}

// tooLarge records the engine's refusal of the rendered document for its size
// (engine.DocumentTooLargeError), and reports false for any other error. The
// engine refuses it before it stores anything, the dry run as the write: the
// document, sealed as the activation's body that carries it to every node, is
// past what one value of the engine's coordination store holds, or the
// request's body that carries it is past what the engine reads of one
// request. No wait or retry changes that, and
// nothing the operator sends does: the document is applied whole, every
// object of the company rendered into it, so what does is a smaller one,
// which a change to the objects renders and reconciles at once. So it is
// blocked as a document the engine finds invalid is, under the same reason,
// on the Company alone, since no one object is at fault, with the sizes the
// engine named: the document as the engine stores it, its own encoding,
// which can be larger than the YAML sent, the document sealed and the most a
// value may be; or the bytes the operator sent. A document the engine client
// did not send, for a limit of its own, is blocked the same way, with the limit.
func (run *configRun) tooLarge(err error) bool {
	tooLarge, ok := errors.AsType[*engine.DocumentTooLargeError](err)
	if !ok {
		return false
	}
	refused := fmt.Sprintf("the operator sent it as %d bytes, more than the engine reads of one write",
		tooLarge.DocumentBytes)
	if tooLarge.BodyBytes > 0 {
		refused = fmt.Sprintf("it is %d bytes as the engine stores it, and %d sealed as the body that carries it "+
			"to every node, past the %d one value of the engine's coordination store holds",
			tooLarge.DocumentBytes, tooLarge.BodyBytes, tooLarge.MaxBodyBytes)
	}
	why := "The engine refused the rendered document for its size: " + refused
	if tooLarge.Unread != "" {
		why = "The operator did not send the rendered document, since it could not read it back: " + tooLarge.Unread
	}
	message := why + ". Make the company " +
		"document smaller: it carries the Company and every Seat, Unit, LLMProvider, MCPServer, Integration and " +
		"Schedule of the company, so shorten their longest texts, or remove objects the company can do without. " +
		"The engine stored nothing."
	run.block(crewletaiv1alpha1.ReasonInvalid, message)
	run.event(corev1.EventTypeWarning, crewletaiv1alpha1.ReasonInvalid, "DryRunConfig",
		"The rendered document is not applied; the revision the engine runs stays. %s", message)
	return true
}

func problemLines(verr *engine.ValidationError) []string {
	out := make([]string, len(verr.Problems))
	for i, p := range verr.Problems {
		out[i] = p.String()
	}
	return out
}

// problemPart is the part an engine's problem is about: the one that rendered
// its place in the document, or else the seat or unit the engine names. Nil
// for a problem of the Company's own (or of its class's platform providers).
func (run *configRun) problemPart(problem *engine.Problem) *part {
	if obj, ok := run.doc.Attribute(render.PathOf(problem.Segments)); ok {
		return run.part(obj)
	}
	// The engine names the unit a problem is about by its name, the Unit's
	// displayName or, unset, its metadata.name. Crewlet holds no name
	// unique, so two Units may carry one, and the problem is then the Unit's
	// only when one does: blaming the first would report another Unit's
	// problem on it.
	var named []*part
	for _, p := range run.parts {
		switch o := p.obj.(type) {
		case *crewletaiv1alpha1.Seat:
			if problem.Seat != "" && render.SeatHandle(o) == problem.Seat {
				return p
			}
		case *crewletaiv1alpha1.Unit:
			if problem.Unit != "" && cmp.Or(o.Spec.DisplayName, o.Name) == problem.Unit {
				named = append(named, p)
			}
		}
	}
	if len(named) == 1 {
		return named[0]
	}
	return nil
}

// block records a document that cannot be applied: ConfigApplied False with
// reason, and the parts blocked.
func (run *configRun) block(reason, message string) {
	run.configApplied = &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionFalse, Reason: reason,
		Message: message + " The engine keeps running the revision it runs.",
	}
	var blockers []string
	for _, p := range run.parts {
		if p.hasProblem() {
			blockers = append(blockers, p.ref.String())
		}
	}
	why := "the Company itself"
	if len(blockers) > 0 {
		why = strings.Join(blockers, ", ")
	}
	run.applied = appliedVerdict{kind: appliedBlocked, message: fmt.Sprintf(
		"Not applied: the document is applied whole, and %s keeps it from being applied (see ConfigApplied on Company %s).",
		why, run.company.Name)}
}

// engineFailed records err, the engine's, or a request's to it, which ended a
// reconcile before it could decide anything, as what it is: a refusal of the
// operator's token, a seat the document takes away while somebody holds it, a
// revision the engine cannot read, or an engine that could not be reached or
// answer now. It reads the fleet for the Seats' placement, and returns when to
// look at the engine again (engineRetry).
func (run *configRun) engineFailed(ctx context.Context, eng *engine.Client, err error) ctrl.Result {
	run.applyUnseen()
	if r := run.reactivated; r != nil && r.Landed() && run.base != nil &&
		run.recordedConfig().RevisionID != r.RevisionID {
		// The operator's document still, as a revision nothing records yet:
		// the next look finds it running and would take it for somebody's.
		run.reloadUnconfirmed(run.base, r.RevisionID)
	}
	if !run.writeRefused(err) && !run.notGranted(err) && !run.seatHeld(err) && !run.revisionUnreadable(err) {
		run.unavailable(err)
	}
	_, _ = run.fleetOf(ctx, eng)
	return ctrl.Result{RequeueAfter: run.engineRetry(err)}
}

// engineRetry is how soon the reconcile looks at a Company's engine again
// after err. A revision the engine cannot open is looked at again at the
// resync interval, as an engine with nothing to do is: the engine sends no
// Retry-After for it, no wait opens it, and nothing the operator sends does
// while it blocks the document. What does is given to the data pods (a key
// put back in the keyring Secret, which they read only when they start, or
// the build that sealed the revision), and the data pods restarting changes
// RuntimeReady, which runs the reconcile at once; or, for a revision stored
// without a seal, the Company's policy set to Enforce, which runs it at once
// too, or a whole document an admin sends. Under Enforce, though, the
// operator's own next look replaces a revision stored without a seal (one
// that landed after the reconcile's read, which is the only way one reaches
// here), so that look comes engineRetryInterval on rather than a resync
// later. A document the engine refuses for its size is looked at again at the
// resync interval too: no wait changes it and nothing the operator sends does,
// and a smaller one, which a change to the objects renders, reconciles at
// once. It meets this from the activation of the running revision again
// (reactivate), which the engine refuses so should the running document,
// sealed, be past what one value holds; a refusal of the rendered document is
// settled without a look on a timer (refusedByEngine). Anything else is asked again as retryAfter says.
// After a slow look all of them wait for the resync interval (slowLook).
func (run *configRun) engineRetry(err error) time.Duration {
	if run.slow() {
		return run.resyncInterval()
	}
	if _, ok := engine.Unsealed(err); ok && run.policy() == crewletaiv1alpha1.ManagementPolicyEnforce {
		return engineRetryInterval
	}
	if _, tooLarge := errors.AsType[*engine.DocumentTooLargeError](err); tooLarge ||
		errors.Is(err, engine.ErrRevisionUnreadable) {
		return run.resyncInterval()
	}
	return retryAfter(err)
}

// revisionUnreadable records an engine that cannot open the fleet's revision
// of the company document (engine.ErrRevisionUnreadable), and reports false
// for any other error. The engine shows that document to nobody and takes no
// write built from it, so the operator can neither see the document nor
// change it, but for the one write the engine takes over a revision stored
// without a seal: a whole document, which reads nothing from it and replaces
// it, and which converge sends under the Enforce policy. It is reported as
// what blocks the document, in the engine's words, with what restores the
// revision or replaces it: one of the company's own keys that the engine lacks
// is one that nothing in its keyring opens, and its log names the key that
// would. The keyring is a Secret's, which the operator renders into every pod
// and never rewrites, so a key gone from it is put back there, from the backup
// kept with the data volumes, and one it gained after the data pod started is
// one the pod takes when it restarts; a seal the engine's build does not read
// is most likely a newer build's, which the data pods run again, since no
// write replaces a document somebody sealed; and a revision without a seal no
// key opens, and a whole document replaces it: the rendered one under Enforce
// (unsealedRemedy).
func (run *configRun) revisionUnreadable(err error) bool {
	var apiErr *engine.APIError
	if !errors.Is(err, engine.ErrRevisionUnreadable) || !errors.As(err, &apiErr) {
		return false
	}
	revision := "the revision"
	if apiErr.RevisionID != "" {
		revision = "revision " + apiErr.RevisionID
	}
	said := fmt.Sprintf("The engine's keyring does not open %s of the company document, so the engine neither shows "+
		"the document nor takes another, and no wait changes that", revision)
	var remedy string
	switch apiErr.Code {
	case "unsealed_revision", "unsealed_fleet_revision":
		said = fmt.Sprintf("The engine does not open %s of the company document, which it stores without a seal, so "+
			"the engine shows the document to nobody and takes no write but a whole document that replaces it, reading "+
			"nothing from it, and no wait changes that", revision)
		remedy = "A revision without a seal was stored by an engine older than the keyring every engine now " +
			"requires, and no keyring opens it. "
		if apiErr.Code == "unsealed_fleet_revision" {
			remedy = "Every engine seals what it activates, so a revision on the fleet's activation pointer without a " +
				"seal was put there from outside the fleet, and no keyring opens it. "
		}
		remedy += run.unsealedRemedy()
	case "unknown_seal_revision":
		said = fmt.Sprintf("The engine does not read the seal of %s of the company document, so the engine neither "+
			"shows the document nor takes another, and no wait changes that", revision)
		class := "the Company's EngineClass"
		if run.class != nil {
			class = "EngineClass " + run.class.Name
		}
		remedy = fmt.Sprintf("A build of Crewlet newer than the one the data pod runs most likely sealed it, so the "+
			"keyring Secret %s is not at fault, and no write replaces it, since that would discard it unread. Run the "+
			"data pods on the build that sealed it: the engine image of %s, with the Company's spec.runtime.version as "+
			"its tag where the class allows that. A data pod still rolling to it takes it when it restarts.",
			keyringSecretName(run.company), class)
	case "unreadable_fleet_revision":
		remedy = fmt.Sprintf("Every pod of the company has its keyring from Secret %s: a data pod that has not "+
			"restarted since the Secret gained the key that the warning names takes it when it restarts, and a key "+
			"gone from the Secret is put back in it from the backup kept with the data volumes.",
			keyringSecretName(run.company))
	default:
		remedy = fmt.Sprintf("The keyring is Secret %s, which the operator never rewrites: put the key that the "+
			"warning names back in it from the backup kept with the data volumes, and the data pods restart with it.",
			keyringSecretName(run.company))
	}
	run.blockAndTell(crewletaiv1alpha1.ReasonRevisionUnreadable, "ReadConfig",
		ended(fmt.Sprintf("%s: %s", said, err))+" "+remedy)
	return true
}

// unsealedRemedy is what replaces a revision the engine stores without a seal,
// under the Company's policy: a whole document, which the operator sends
// itself only under Enforce. Seed writes only into an engine with no document
// and Observe writes nothing, so under those an admin of the company sends
// one, as the engine's hint says, or the policy is set to Enforce. Under
// Enforce converge replaces it as it reads it, so it blocks a document only
// where it lands after that read, until the next look.
func (run *configRun) unsealedRemedy() string {
	switch policy := run.policy(); policy {
	case crewletaiv1alpha1.ManagementPolicyEnforce:
		return "Under the Company's Enforce policy the operator replaces it with the rendered document at its next look."
	case crewletaiv1alpha1.ManagementPolicySeed:
		return "Under the Company's Seed policy the operator writes only into an engine with no document, so it does " +
			"not replace it: an admin of the company replaces it with a whole document, as the engine's hint says, or " +
			"the Company's policy is set to Enforce, under which the operator replaces it with the rendered document."
	default:
		return fmt.Sprintf("Under the Company's %s policy the operator writes nothing, so it does not replace it: an "+
			"admin of the company replaces it with a whole document, as the engine's hint says, or the Company's "+
			"policy is set to Enforce, under which the operator replaces it with the rendered document.", policy)
	}
}

// unavailable records an engine that could not be reached, that failed a
// request for a reason of its own, or that was too slow for what the look still
// had to do (engineLookTimeout).
func (run *configRun) unavailable(err error) {
	run.engineUnavailable(retryAfter(err), func(after time.Duration) string {
		switch {
		case errors.Is(err, engine.ErrOutOfTime):
			return fmt.Sprintf("The company's engine was too slow for the operator to finish its look at it within %s, the "+
				"longest one look takes. What was done stays done, and the operator looks again in %s, or once an object "+
				"of the company changes: %s", run.lookLimit(), after, err)
		case engine.Waitless(err):
			// The engine says waiting won't change what it met, so a promise
			// of a retry in ten seconds would contradict the words it quotes:
			// the operator asks again only because nothing else tells it that
			// somebody has cleared it.
			return fmt.Sprintf("The engine answered that waiting won't clear what it met, so somebody has to clear it "+
				"in the engine; the operator asks again every %s until then: %s", after, err)
		}
		return fmt.Sprintf("The operator's request to the company's engine failed, and it tries again in %s: %s", after, err)
	})
}

// engineUnavailable is ConfigApplied=False EngineUnavailable with the message
// said gives for how soon the next look comes: after, or later where the look
// turns out slow.
func (run *configRun) engineUnavailable(after time.Duration, said func(after time.Duration) string) {
	condition := &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionConfigApplied, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonEngineUnavailable, Message: ended(said(after)),
	}
	run.configApplied = condition
	run.waits = append(run.waits, func(after time.Duration) { condition.Message = ended(said(after)) })
}

// retryAfter is how soon the reconcile asks a Company's engine again after
// err: as soon as the engine asked to be asked again (engine.ErrUnavailable
// with a Retry-After), and never later than engineRetryInterval. The engine
// asks for seconds, and waiting the full interval would leave the status
// that much longer behind it; a longer wait than the interval would hold
// back a status for whatever a header says.
func retryAfter(err error) time.Duration {
	var apiErr *engine.APIError
	if errors.Is(err, engine.ErrUnavailable) && errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
		return min(apiErr.RetryAfter, engineRetryInterval)
	}
	return engineRetryInterval
}

// notGranted records an engine that knows the operator's token and will not
// let it make a request the operator needs (engine.ErrForbidden), and reports
// false for any other error. No retry with the token changes that, so it is
// reported as what blocks the document rather than as an engine that is
// down.
//
// The operator renders its own token with admin, the one grant every route it
// calls needs, so a token that lacks it is an engine started from a
// crewlet.yaml the operator did not write. A token refused for the seat it is
// bound to is a binding an admin of the company made in the engine's
// identity directory, which only they can undo: the operator's token acts as
// no seat.
func (run *configRun) notGranted(err error) bool {
	var apiErr *engine.APIError
	if !errors.Is(err, engine.ErrForbidden) || !errors.As(err, &apiErr) {
		return false
	}
	var message string
	if apiErr.Code == "seat_unavailable" {
		message = fmt.Sprintf("The engine refuses the operator's token every request: its identity directory binds "+
			"the token, which it knows as %s, to a seat the company no longer has (%s). An admin of the company "+
			"unbinds that service account, in the engine's dashboard or with `crewlet iam unbind`; the operator's "+
			"token needs no seat.", engine.TokenLogin(render.TokenOperator), strings.TrimSuffix(apiErr.Message, "."))
	} else {
		needs := "no grant the engine named: what it refused is not a permission"
		if len(apiErr.Grants) > 0 {
			needs = "the grant " + strings.Join(apiErr.Grants, " or ")
		}
		message = fmt.Sprintf("The engine refuses the operator's token a request the operator needs (%s, %s): "+
			"the request needs %s. The crewlet.yaml the operator renders for the data pod (Secret %s) grants its "+
			"token, %q, admin, so the engine runs a crewlet.yaml the operator did not write: check that Secret and "+
			"that the data pod has restarted since it changed.",
			apiErr.Code, cmp.Or(apiErr.Reason, "no reason given"), needs, bootstrapSecretName(run.company), render.TokenOperator)
	}
	run.blockAndTell(crewletaiv1alpha1.ReasonNotGranted, "ApplyConfig", message)
	return true
}

// seatHeld records an engine that refuses the document because it takes a
// human seat out of the company, or makes it an agent's, while something in
// the engine's identity directory holds the seat (engine.SeatHeldError), and
// reports false for any other error. A document replacing a revision stored
// without a seal (run.unsealed) is refused for every seat it does not keep as
// a human seat that something holds, since nobody can read which seats that
// revision had, and is told so. The document is valid and stays
// unapplied until an admin of the company frees each seat, which the
// operator neither can nor should do: a seat's holder is a person, or what a
// person set up. The message names each seat and what kind of thing holds
// it, never who: the engine names a holder by login, often an email address,
// which a status is no place for.
func (run *configRun) seatHeld(err error) bool {
	var held *engine.SeatHeldError
	if !errors.As(err, &held) {
		return false
	}
	var seats []string
	kinds := map[string]bool{}
	for _, handle := range slices.Sorted(maps.Keys(held.Held)) {
		holder := held.Held[handle]
		seats = append(seats, fmt.Sprintf("%s (held by %s)", handle, holder))
		kinds[holder.Kind] = true
	}
	// A Seat that is still there and is held is one the document makes an
	// agent's: the engine names only the seats the document takes away.
	for _, p := range run.parts {
		seat, ok := p.obj.(*crewletaiv1alpha1.Seat)
		if !ok {
			continue
		}
		if holder, ok := held.Held[render.SeatHandle(seat)]; ok {
			p.held = fmt.Sprintf("The engine's identity directory has %s on this seat, so the engine refuses a document "+
				"that makes it an agent's or leaves it out until an admin of the company frees it (see ConfigApplied on "+
				"Company %s).", holder, run.company.Name)
		}
	}
	// The remedy for each kind of holder present, and only those: a person
	// holds a human seat for as long as they are in the company, so they are
	// moved or removed, never unbound.
	var remedies []string
	if kinds[engine.HolderPerson] {
		remedies = append(remedies, "a person is moved to another human seat or removed")
	}
	if kinds[engine.HolderServiceAccount] {
		remedies = append(remedies, "a service account is unbound")
	}
	if kinds[engine.HolderInvitation] {
		remedies = append(remedies, "an open invitation is cancelled")
	}
	remedy := ""
	if len(remedies) > 0 {
		remedy = ": " + strings.Join(remedies, "; ")
	}
	what := "it takes human seats out of the company, or makes them agents', while its identity directory holds them"
	if run.unsealed != "" {
		// Replacing a revision nothing was read from, the engine asked about
		// every seat the document does not keep as a human seat, so it
		// cannot say the revision it replaces had them, and neither can the
		// operator.
		what = fmt.Sprintf("it replaces revision %s, which the engine does not open, and does not keep as human seats "+
			"these seats its identity directory holds", run.unsealed)
	}
	message := fmt.Sprintf("The engine refuses the rendered document: %s: %s. An admin of the company frees each seat "+
		"first, in the engine's dashboard or with `crewlet iam` (`crewlet iam seats` lists what holds each seat)%s. Or "+
		"keep each seat as a Human Seat.", what, strings.Join(seats, "; "), remedy)
	run.blockAndTell(crewletaiv1alpha1.ReasonSeatHeld, "DryRunConfig", message)
	return true
}

// blockAndTell blocks the document for reason and records a Warning event
// with the same message when ConfigApplied did not already carry that
// reason, so that a refusal every retry meets again is told once rather than
// at every retry.
func (run *configRun) blockAndTell(reason, action, message string) {
	if current := meta.FindStatusCondition(run.company.Status.Conditions, crewletaiv1alpha1.ConditionConfigApplied); current == nil ||
		current.Reason != reason {
		run.event(corev1.EventTypeWarning, reason, action, "%s", message)
	}
	run.block(reason, message)
}

// writeRefused records an engine that refuses the operator's token a change
// to the company document (engine.ErrConfigManaged), and reports false for any
// other error. The operator renders the engine's api.auth.company_writers
// itself and names its own token under Enforce, so this is an engine started
// from a crewlet.yaml the operator did not write, which no retry of the write
// changes: it is reported as that rather than as an engine that is down.
func (run *configRun) writeRefused(err error) bool {
	var apiErr *engine.APIError
	if !errors.Is(err, engine.ErrConfigManaged) || !errors.As(err, &apiErr) {
		return false
	}
	writers := "no token the engine named"
	if len(apiErr.ManagedBy) > 0 {
		writers = strings.Join(apiErr.ManagedBy, ", ")
	}
	// The engine names the writers and not the id it read the refused token
	// as, so the message says which id the operator renders for its token
	// rather than claiming the engine saw that one.
	message := fmt.Sprintf("The engine refuses the operator's token a change to the company document: its "+
		"api.auth.company_writers names %s. The crewlet.yaml the operator renders for the data pod (Secret %s) sets "+
		"that list only under Enforce, and then to its own token's id, %q, so the engine runs a crewlet.yaml the "+
		"operator did not write: check that Secret and that the data pod has restarted since it changed.",
		writers, bootstrapSecretName(run.company), render.TokenOperator)
	run.blockAndTell(crewletaiv1alpha1.ReasonWriteRefused, "ApplyConfig", message)
	return true
}

// part returns the part ref names, or nil.
func (run *configRun) part(ref render.ObjectRef) *part {
	for _, p := range run.parts {
		if p.ref == ref {
			return p
		}
	}
	return nil
}

// partAt returns the part that rendered the place p in the document, or nil
// when the Company (or its class) did.
func (run *configRun) partAt(p render.Path) *part {
	obj, ok := run.doc.Attribute(p)
	if !ok {
		return nil
	}
	return run.part(obj)
}

// placesOf lists the first few places of a diff, for a message.
func placesOf(diffs []render.Path) string {
	const shown = 5
	out := make([]string, 0, shown)
	for i, p := range diffs {
		if i == shown {
			break
		}
		if s := p.String(); s != "" {
			out = append(out, s)
		} else {
			out = append(out, "the whole document")
		}
	}
	if len(diffs) > shown {
		return fmt.Sprintf("%s and %d more places", strings.Join(out, ", "), len(diffs)-shown)
	}
	return strings.Join(out, ", ")
}

// summary is the X-Summary of a write: "crewlet-operator: " and the objects
// whose part of the document changed, or the Secrets whose values, written
// since a revision last activated (written, secretsync.State.Written), the
// write makes the engine read; for a write that replaces a revision stored
// without a seal (run.unsealed), that revision, and every object.
func (run *configRun) summary(active *engine.ActiveConfig, diffs []render.Path, written []string) string {
	var objects []string
	add := func(s string) {
		if !slices.Contains(objects, s) {
			objects = append(objects, s)
		}
	}
	companyRef := render.ObjectRef{Kind: render.KindCompany, Name: run.company.Name}.String()
	if active == nil {
		add(companyRef)
		for _, s := range run.doc.Sources {
			add(s.Object.String())
		}
	} else {
		for _, p := range diffs {
			if obj, ok := run.doc.Attribute(p); ok {
				add(obj.String())
			} else {
				add(companyRef)
			}
		}
	}
	for _, k := range run.doc.Refs {
		if slices.Contains(written, secretsync.StoreName(k)) && active != nil && len(diffs) == 0 {
			add("Secret " + k.Namespace + "/" + k.Name)
		}
	}
	if len(objects) == 0 {
		// Only the record of what was applied is gone (a status write
		// that failed after the apply); the document is the same.
		add(companyRef)
	}
	const shown = 8
	text := strings.Join(objects[:min(len(objects), shown)], ", ")
	if len(objects) > shown {
		text += fmt.Sprintf(" and %d more", len(objects)-shown)
	}
	if run.unsealed != "" {
		// What it replaced is the one record of it the engine's history
		// keeps: the revision itself shows nothing.
		return fmt.Sprintf("crewlet-operator: replaced revision %s, stored without a seal, with %s", run.unsealed, text)
	}
	return "crewlet-operator: " + text
}

// objectCounts is status.config.objects for the rendered document.
func (run *configRun) objectCounts() crewletaiv1alpha1.AppliedObjectCounts {
	var units, seats, providers, servers, integrations, schedules int32
	for _, p := range run.parts {
		switch p.ref.Kind {
		case render.KindUnit:
			units++
		case render.KindSeat:
			seats++
		case render.KindLLMProvider:
			providers++
		case render.KindMCPServer:
			servers++
		case render.KindIntegration:
			integrations++
		case render.KindSchedule:
			schedules++
		}
	}
	if use := run.company.Spec.LLM.UsePlatformProviders; use != nil && *use {
		for range run.class.Spec.PlatformLLMProviders {
			providers++
		}
	}
	return crewletaiv1alpha1.AppliedObjectCounts{
		Units: new(units), Seats: new(seats), LLMProviders: new(providers), MCPServers: new(servers), Integrations: new(integrations),
		Schedules: new(schedules),
	}
}

// readHealth reads the engine's /health, for verifyApplied, its fleet's
// alarms, for the EngineHealthy condition, and its verdict on each tool, for
// the Integrations' Healthy condition. A failure to read the tools leaves
// Healthy as it was: it is the engine's view, and the next look reads it
// again. A company with no Integration has no Healthy condition to decide,
// so its engine is not asked for the tools at all: the Integration that
// changes that is a watched object, whose creation runs the reconcile again.
func (run *configRun) readHealth(ctx context.Context, eng *engine.Client) (engine.Health, error) {
	health, healthErr := eng.Health(ctx)
	if healthErr != nil {
		logf.FromContext(ctx).V(1).Info("Failed to read the engine's health", "error", healthErr.Error())
	}
	run.engineHealthy = engineHealthy(run.fleetOf(ctx, eng))
	var seed *founderSeedState
	if run.company.Spec.Founder.Seat != "" && healthErr == nil && health.Identity == engine.IdentityUnclaimed {
		seed = run.founderSeed(ctx, eng)
	}
	access := ""
	if render.PublishesAccessToken(run.class) {
		access = apiAccessSecretName(run.company)
	}
	run.identityClaimed = identityClaimed(health, healthErr, run.humanSeats(ctx), access,
		dataStatefulSetName(run.company)+"-0", run.company, seed)

	if !run.connects() {
		return health, healthErr
	}
	tools, err := eng.Integrations(ctx)
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to read the engine's integration status", "error", err.Error())
		run.toolsErr = err
		return health, healthErr
	}
	run.health = make(map[string]engine.IntegrationStatus, len(tools))
	for _, t := range tools {
		run.health[t.Key] = t
	}
	return health, healthErr
}

// engine is the Company's engine as the operator reaches it. A class that
// publishes no access token has its status read (health, fleet, integrations)
// through the operate routes, with the credential the operator minted.
func (run *configRun) engine(ctx context.Context) (*engine.Client, error) {
	eng, err := run.Engines.Engine(ctx, run.company, run.class)
	eng = run.within(eng)
	if err != nil || run.class == nil || render.PublishesAccessToken(run.class) {
		return eng, err
	}
	op, err := run.operate(ctx)
	if err != nil {
		return nil, err
	}
	return eng.ReadingThrough(op), nil
}

// operate is the client of the Company's engine with the operate credential,
// resolved once a reconcile. The credential is read from its Secret with the
// uncached reader, and one reconcile asks for it for each of its operate
// reads (the status reads of a class that publishes no access token,
// OperateServed, the usage totals and their capabilities): one Secret read
// serves them all, and every one of them presents the same credential.
func (run *configRun) operate(ctx context.Context) (*engine.Client, error) {
	if !run.opResolved {
		run.op, run.opErr = run.Engines.Operate(ctx, run.company, run.class)
		run.op = run.within(run.op)
		run.opResolved = true
	}
	return run.op, run.opErr
}

// readOperate asks the engine what it serves on its operate routes, with the
// credential the operator minted, for OperateServed, once every data pod runs
// the current crewlet.yaml (RuntimeReady): before, a pod may not hold the
// grant yet, and a refusal would say nothing but to wait.
func (run *configRun) readOperate(ctx context.Context) {
	if run.operateUngranted {
		return
	}
	if !meta.IsStatusConditionTrue(run.company.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady) {
		run.operateServed = &metav1.Condition{
			Type: crewletaiv1alpha1.ConditionOperateServed, Status: metav1.ConditionUnknown,
			Reason: crewletaiv1alpha1.ReasonOperateNotReported,
			Message: "The engine's data pods do not all run the current crewlet.yaml yet (RuntimeReady), which grants the " +
				"operate routes; the operator asks the engine once they do.",
		}
		return
	}
	var capabilities engine.OperateCapabilities
	run.capabilitiesRead = true
	eng, err := run.operate(ctx)
	if err == nil {
		capabilities, err = eng.OperateCapabilities(ctx)
	}
	if err != nil {
		logf.FromContext(ctx).V(1).Info("Failed to read the engine's operate capabilities", "error", err.Error())
	}
	run.capabilities = capabilities
	run.operateServed = operateServed(capabilities, err, run.class.Name, run.operateSecret())
}

// operateUnread sets every condition read through the operate routes to
// Unknown when one of errs is such a read that failed, so that none of them
// stands on an answer from before it.
func (run *configRun) operateUnread(errs ...error) {
	for _, err := range errs {
		if failed, ok := errors.AsType[*engine.OperateReadError](err); ok && run.operateFailed == nil {
			run.operateFailed = failed
		}
	}
	if run.operateFailed == nil {
		return
	}
	unknown := func(conditionType string) *metav1.Condition {
		return &metav1.Condition{Type: conditionType, Status: metav1.ConditionUnknown,
			Reason: crewletaiv1alpha1.ReasonOperateReadFailed, Message: operateUnreadMessage(run.operateFailed)}
	}
	run.engineHealthy = unknown(crewletaiv1alpha1.ConditionEngineHealthy)
	run.identityClaimed = unknown(crewletaiv1alpha1.ConditionIdentityClaimed)
	// A definite answer of the capabilities read (outside the allowed
	// sources, the credential refused) says more than Unknown does.
	if !run.operateUngranted && (run.operateServed == nil || run.operateServed.Status != metav1.ConditionFalse) {
		run.operateServed = unknown(crewletaiv1alpha1.ConditionOperateServed)
	}
}

// operateSecret names the Secret the operate credential is in: beside the
// engine, or in the operator's own namespace (credentialsKey).
func (run *configRun) operateSecret() string {
	key, ok := credentialsKey(run.company, run.class, run.OperatorNamespace, operateSecretName(run.company))
	if !ok {
		return operateSecretName(run.company)
	}
	if key.Namespace == run.company.Namespace {
		return key.Name
	}
	return fmt.Sprintf("%s in the operator's namespace %s", key.Name, key.Namespace)
}

// operateUnreadMessage says which operate route failed and what it answered.
func operateUnreadMessage(failed *engine.OperateReadError) string {
	answered := "got no answer"
	if code := failed.StatusCode(); code != 0 {
		answered = fmt.Sprintf("answered %d", code)
	}
	return ended(fmt.Sprintf("The engine's status is read through its operate routes, and GET %s %s: %s",
		failed.Route, answered, failed.Err.Error()))
}

// operateServed is the OperateServed condition for what the engine, every data
// pod of which runs the current crewlet.yaml, answered the operator's GET
// /operate/capabilities.
func operateServed(capabilities engine.OperateCapabilities, err error, class, secret string) *metav1.Condition {
	c := &metav1.Condition{Type: crewletaiv1alpha1.ConditionOperateServed}
	switch {
	case err == nil:
		c.Status, c.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonOperateServed
		c.Message = fmt.Sprintf("The engine serves its operate routes to the operator: version %s; features %s.",
			strings.Join(capabilities.Versions, ", "), strings.Join(capabilities.Features, ", "))
	case errors.Is(err, engine.ErrNoRoute):
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonOperateUnserved
		c.Message = fmt.Sprintf("The engine answers the operator's operate requests as a path it does not serve: the "+
			"address the operator's pod calls from is outside EngineClass %s's spec.operate.allowedSources. Name the "+
			"blocks the operator's pods have addresses in, as the engine sees them.", class)
	case errors.Is(err, engine.ErrUnauthorized):
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonOperateCredentialRefused
		c.Message = fmt.Sprintf("The engine refuses the operate credential in Secret %s: the data pods run a crewlet.yaml "+
			"that holds the digest of another one, as after the Secret is edited by hand. The operator rolls them onto "+
			"the Secret's credential, and they admit it once they have restarted.", secret)
	default:
		c.Status, c.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonOperateNotReported
		c.Message = ended("The engine's operate routes could not be read: " + err.Error())
	}
	return c
}

// engineHealthy is the EngineHealthy condition for the alarms every live node
// of the engine reports on its fleet, or for the error that kept the fleet
// from being read.
//
// EVERY NODE, never the answering pod's own count: each node judges its own
// alarms, a seat pod those it measures of itself, so one pod's /health would
// miss every other pod's. Beside them are the engine's own, each about what it
// names, such as a tool server, and on no node. A node that has not evaluated a
// table yet, or an engine that has not judged those, is one not saying, never
// one with nothing firing.
func engineHealthy(fleet *engine.Fleet, err error) *metav1.Condition {
	c := &metav1.Condition{Type: crewletaiv1alpha1.ConditionEngineHealthy}
	if err != nil {
		c.Status, c.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonAlarmsNotReported
		c.Message = ended("The engine's fleet could not be read: " + err.Error())
		return c
	}
	if fleet == nil {
		fleet = &engine.Fleet{}
	}
	var silent []string
	var worst engine.FleetAlarm
	where, onNodes, firing := "", 0, map[string]bool{}
	longest := func(a engine.FleetAlarm, place string) {
		if where == "" || a.Since.Before(worst.Since) {
			worst, where = a, place
		}
	}
	for i := range fleet.Nodes {
		n := &fleet.Nodes[i]
		if n.Alarms == nil {
			silent = append(silent, n.ID)
			continue
		}
		for _, a := range n.Alarms {
			onNodes++
			firing[n.ID] = true
			longest(a, "on "+n.ID)
		}
	}
	for _, a := range fleet.Alarms {
		longest(a, "for "+a.Name)
	}
	var raises []string
	if onNodes > 0 {
		raises = append(raises, fmt.Sprintf("%d alarm(s) on %d node(s)", onNodes, len(firing)))
	}
	if n := len(fleet.Alarms) + fleet.MoreAlarms; n > 0 {
		raises = append(raises, fmt.Sprintf("%d alarm(s) of its own", n))
	}
	switch {
	case where != "":
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonAlarms
		c.Message = fmt.Sprintf("The engine raises %s; %s %s has stood longest.",
			strings.Join(raises, " and "), worst.Kind, where)
		switch worst.Kind {
		case alarmBackupAge:
			c.Message += " The engine trims its logs only behind a recent verified backup, and refuses " +
				"ordinary writes once a log reaches its ceiling: take one with `crewlet backup` in the data pod, " +
				"and read in its log why it took none of its own (docs/concepts/runtime.md, \"Backups\")."
		case alarmTrimBlocked:
			c.Message += " Something holds the trim of a log, which refuses ordinary writes once it reaches its " +
				"ceiling: `crewlet retention status` in the data pod names what."
		}
	case len(fleet.Nodes) == 0 || len(silent) > 0 || fleet.Alarms == nil:
		c.Status, c.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonAlarmsNotReported
		c.Message = "The engine has not evaluated its alarms yet"
		if len(silent) > 0 {
			c.Message += " on " + strings.Join(silent, ", ")
		}
		c.Message += "."
	default:
		c.Status, c.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonNoAlarms
		c.Message = "The engine raises no alarm."
	}
	return c
}

// humanSeats are the handles of the human seats of the company the engine
// runs, which are the seats a person can join on: those of the rendered
// document when this reconcile activated it, else those of the document the
// engine ran when the reconcile read it, which under Observe and Seed may
// not be the rendered one, and under Enforce is not while a refusal holds
// the rendered one back.
func (run *configRun) humanSeats(ctx context.Context) []string {
	document := run.doc.YAML
	if run.active != nil && !run.wrote {
		document = run.active
	}
	seats, err := render.HumanSeatsOf(document)
	if err != nil {
		// The engine served it, and the render wrote the other: neither
		// fails to parse. Said rather than hidden, and read as no seat.
		logf.FromContext(ctx).Error(err, "Failed to read the human seats of the company document")
	}
	return seats
}

// maxNamedSeats is how many of a company's Human seats IdentityClaimed names:
// enough to pick one from, and a bound on a message a company of hundreds of
// people would otherwise fill.
const maxNamedSeats = 5

// identityPollInterval is how soon the config reconciler looks at a
// Company's engine again while nobody has joined it (IdentityClaimed=False
// Unclaimed). The first person joins in the engine's dashboard or with
// `crewlet iam`, which nothing the operator watches announces, so the drift
// check's five minutes would leave the Company saying nobody has joined for
// that long after somebody has, while the person who just joined waits on
// it. Thirty seconds keeps that wait inside a minute and costs a company
// nobody has joined yet the few reads of one look twice a minute; once
// somebody has, the drift check is enough, and a company with no Human seat
// changes only through its objects, which the reconciler watches.
const identityPollInterval = 30 * time.Second

// identityResync looks again soon while nobody has joined the company.
func (run *configRun) identityResync(result ctrl.Result) ctrl.Result {
	if c := run.identityClaimed; c != nil && c.Reason == crewletaiv1alpha1.ReasonUnclaimed &&
		(result.RequeueAfter == 0 || result.RequeueAfter > identityPollInterval) {
		result.RequeueAfter = identityPollInterval
	}
	return result
}

// founderSeedState is where a Company's founder seed stands in the engine
// while nobody has joined, as IdentityClaimed tells it.
type founderSeedState struct {
	// id is the seed's invitation id, from its Secret.
	id string
	// invitation is the engine's invitation of that id; nil where the engine
	// holds none, not having issued it.
	invitation *engine.Invitation
	// err is why the seed's Secret or the engine's invitations could not be
	// read.
	err error
}

// founderSeed reads where the Company's founder seed stands: its invitation
// id, from the seed's Secret, and the engine's invitation of that id.
func (run *configRun) founderSeed(ctx context.Context, eng *engine.Client) *founderSeedState {
	ref := types.NamespacedName{Namespace: run.company.Namespace, Name: run.company.Spec.Founder.InvitationSecretRef.Name}
	secret := &corev1.Secret{}
	if err := run.APIReader.Get(ctx, ref, secret); err != nil {
		return &founderSeedState{err: fmt.Errorf("reading Secret %s: %w", ref, err)}
	}
	seed := &founderSeedState{id: string(secret.Data[crewletaiv1alpha1.FounderInvitationIDKey])}
	invitations, err := eng.Invitations(ctx)
	if err != nil {
		seed.err = err
		return seed
	}
	for i := range invitations {
		if invitations[i].ID == seed.id {
			seed.invitation = &invitations[i]
		}
	}
	return seed
}

// identityClaimed is the IdentityClaimed condition for what an engine's
// /health says about its identity directory, or for the error that kept it
// from saying. humanSeats are the handles of the company's human seats, and
// accessSecret the Secret that holds the access token the operator publishes,
// with which the first person is brought in, and dataPod the pod `crewlet
// iam` runs in: it reads the node to reach from a crewlet.yaml, which only
// the engine's pods hold. A Company with a founder seed is told where its
// invitation stands (seed, nil before anybody could read it) and, once
// somebody has joined, to remove the seed. One whose class publishes no
// access token (accessSecret empty) is told to seed its first person.
//
// A company that has never had anybody join is the state of every new
// company, and nothing else tells whoever created it that the next step is
// theirs: the engine signs nobody in until a person is invited or added,
// and only a holder of an admin credential can do that.
func identityClaimed(
	health engine.Health, err error, humanSeats []string, accessSecret, dataPod string,
	company *crewletaiv1alpha1.Company, seed *founderSeedState,
) *metav1.Condition {
	founder := company.Spec.Founder
	c := &metav1.Condition{Type: crewletaiv1alpha1.ConditionIdentityClaimed}
	tokenWay := ""
	if accessSecret != "" {
		tokenWay = fmt.Sprintf(" Bring the first person in with the access token in Secret %s (status.apiAccessSecretRef): "+
			"sign in to the dashboard with it and invite or add yourself onto your seat, or run `crewlet iam invite <email> "+
			"-seat <handle> -grants admin -config %s/%s -api http://127.0.0.1:%d` in pod %s with it in CREWLET_API_TOKEN.",
			accessSecret, configDir, configFile, render.APIPort, dataPod)
	}
	switch {
	case err != nil:
		c.Status, c.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonIdentityNotReported
		c.Message = ended("The engine's health could not be read: " + err.Error())
	case health.Identity == engine.IdentityReady:
		c.Status, c.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonPersonEnrolled
		c.Message = "A person has joined the company: the engine's identity directory holds someone on a Human seat, " +
			"who signs in to its dashboard as themselves once they have chosen a password."
		if founder.Seat != "" {
			c.Message += fmt.Sprintf(" Its founder seed has done its work: remove spec.founder, and then Secret %s, so "+
				"that a company whose people are all removed later is not seeded again.", founder.InvitationSecretRef.Name)
		}
	case health.Identity == engine.IdentityUnclaimed && len(humanSeats) == 0:
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonNoHumanSeat
		c.Message = "Nobody has joined the company, and nobody can: it has no Human seat to put a person on. " +
			"Add a Seat of kind Human for each person who signs in to the engine's dashboard."
	case health.Identity == engine.IdentityUnclaimed && founder.Seat != "":
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonUnclaimed
		c.Message = "Nobody has joined the company yet. " + founderSeedSays(company, humanSeats, seed) + tokenWay
	case health.Identity == engine.IdentityUnclaimed && accessSecret == "":
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonUnclaimed
		c.Message = fmt.Sprintf("Nobody has joined the company yet. Its Human seats are %s. Its class publishes no access "+
			"token (spec.accessToken None): seed the first person with the Company's spec.founder, whose invitation "+
			"the engine issues itself while nobody has joined.", seatList(humanSeats))
	case health.Identity == engine.IdentityUnclaimed:
		c.Status, c.Reason = metav1.ConditionFalse, crewletaiv1alpha1.ReasonUnclaimed
		c.Message = fmt.Sprintf("Nobody has joined the company yet. Its Human seats are %s.%s", seatList(humanSeats), tokenWay)
	case health.Identity == "":
		c.Status, c.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonIdentityNotReported
		c.Message = "The engine did not say whether anybody has joined the company."
	default:
		c.Status, c.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonIdentityNotReported
		c.Message = fmt.Sprintf("The engine could not say whether anybody has joined the company (%s): it could not "+
			"read its identity directory, and a directory it cannot read is not one nobody is in.", health.Identity)
	}
	return c
}

// inviteLinkPath is where an invitation's link goes under the dashboard's
// address (Crewlet's iamapi inviteURL), its id and secret by their keys.
const inviteLinkPath = "/dashboard#/invite/<invitationID>.<secret>"

// founderSeedSays is where a founder seed stands while nobody has joined: its
// seat not a Human seat yet, its invitation not issued yet, issued for another
// seat than the seed now names, open, or spent, or unread.
func founderSeedSays(company *crewletaiv1alpha1.Company, humanSeats []string, seed *founderSeedState) string {
	founder := company.Spec.Founder
	secret := founder.InvitationSecretRef.Name
	renew := fmt.Sprintf("write a new %s and %s into Secret %s, and the data pod restarts onto them",
		crewletaiv1alpha1.FounderInvitationIDKey, crewletaiv1alpha1.FounderSecretKey, secret)
	switch {
	case !slices.Contains(humanSeats, founder.Seat):
		return fmt.Sprintf("Its founder seed (spec.founder) names the seat %s, which the company the engine runs does "+
			"not declare as a Human seat: the engine issues the invitation once it does. Its Human seats are %s.",
			founder.Seat, seatList(humanSeats))
	case seed == nil || seed.err != nil:
		why := "it was not asked"
		if seed != nil {
			why = seed.err.Error()
		}
		return ended(fmt.Sprintf("Its founder seed (spec.founder) names the Human seat %s; whether the engine issued "+
			"its invitation could not be read: %s", founder.Seat, why))
	case seed.invitation == nil:
		return fmt.Sprintf("The engine has not issued the invitation of its founder seed (spec.founder) onto the "+
			"Human seat %s yet. If this persists, the data pod's log says why: founder_seed_refused for an id minted "+
			"too long before the engine first issues it or ahead of its clock, which needs a new %s and %s in Secret %s.",
			founder.Seat, crewletaiv1alpha1.FounderInvitationIDKey, crewletaiv1alpha1.FounderSecretKey, secret)
	case seed.invitation.Seat != founder.Seat:
		return ended(fmt.Sprintf("The engine issued the invitation of its founder seed's id onto the seat %s, and the "+
			"seed now names %s: it refuses an id it issued with another seat, address or secret, and keeps the earlier "+
			"invitation (founder_seed_mismatch in the data pod's log): %s", seed.invitation.Seat, founder.Seat, renew))
	case seed.invitation.State == engine.InvitationOpen:
		return fmt.Sprintf("The engine issued the invitation of its founder seed (spec.founder) onto the Human seat "+
			"%s, open until %s: deliver its link, %s"+inviteLinkPath+", from Secret %s's %s and %s, as long as they "+
			"and its address are the ones the engine issued it with. It keeps an invitation it issued and refuses an "+
			"id issued with another address or secret (founder_seed_mismatch in the data pod's log), so change any "+
			"of them only with a new %s.", founder.Seat, seed.invitation.ExpiresAt.UTC().Format(time.RFC3339),
			cmp.Or(company.Status.Endpoints.DashboardBaseURL, "<dashboardBaseURL>"), secret,
			crewletaiv1alpha1.FounderInvitationIDKey, crewletaiv1alpha1.FounderSecretKey,
			crewletaiv1alpha1.FounderInvitationIDKey)
	default:
		return ended(fmt.Sprintf("The invitation of its founder seed (spec.founder) onto the Human seat %s is %s, and "+
			"nobody is enrolled now (founder_seed_spent in the data pod's log): %s", founder.Seat,
			seed.invitation.State, renew))
	}
}

// seatList names the first maxNamedSeats of seats, and how many more.
func seatList(seats []string) string {
	named := seats[:min(len(seats), maxNamedSeats)]
	list := strings.Join(named, ", ")
	if more := len(seats) - len(named); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

// The engine's alarms about its logs' trim: no recent backup, which every log's
// trim waits behind, and a trim held by anything else.
const (
	alarmBackupAge   = "backup_age"
	alarmTrimBlocked = "trim_blocked"
)

// event records an event on the Company. Its note never carries a Secret
// value: every caller passes names, revisions and the engine's own words,
// which never repeat a value.
func (run *configRun) event(eventType, reason, action, note string, args ...any) {
	recordEvent(run.Recorder, run.company, eventType, reason, action, note, args...)
}

// maxEventNote is the most bytes an Event's note may hold: the API server
// refuses a longer one, and the recorder drops a refused Event without retry.
const maxEventNote = 1024

// recordEvent records an event on obj, its note formatted from note and args
// and cut to maxEventNote. A message names objects and quotes the engine's
// words, so one about many of them, or about a long refusal, outgrows the
// limit, and the whole Event would be lost to say none of it.
func recordEvent(recorder events.EventRecorder, obj runtime.Object, eventType, reason, action, note string, args ...any) {
	recorder.Eventf(obj, nil, eventType, reason, action, "%s", eventNote(fmt.Sprintf(note, args...)))
}

// eventNote is note cut to maxEventNote bytes on a rune boundary, ending in
// an ellipsis where it was cut.
func eventNote(note string) string {
	if len(note) <= maxEventNote {
		return note
	}
	const cut = "…"
	end := maxEventNote - len(cut)
	for end > 0 && !utf8.RuneStart(note[end]) {
		end--
	}
	return note[:end] + cut
}

// The most pins status.config.placement holds of each kind: the MaxItems of
// RevisionPlacement's lists.
const (
	maxPlacedPools = 64
	maxPlacedSeats = 1024
)

// The values a pin must have to name one of a company's pods: a seat pool's
// name, and a seat's handle, as the API admits them.
var (
	poolNamePattern   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	seatHandlePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// revisionPlacement reads where a company document pins its seats, as
// status.config.placement records it: only a value that can name one of the
// company's pods, and at most as many as the status holds.
func revisionPlacement(document []byte) (crewletaiv1alpha1.RevisionPlacement, error) {
	p, err := render.PlacementOf(document)
	if err != nil {
		return crewletaiv1alpha1.RevisionPlacement{}, err
	}
	return boundedPlacement(p.Pools, p.Seats), nil
}

// boundedPlacement keeps the pools and seats that can name a company's pods,
// sorted, the first in that order where there are more than the status
// holds. Under Enforce no document pins more: a company's pools are at most
// eight, and a seat beyond the thousandth in a PerSeat pool would be the
// thousandth pod. Under Observe or Seed the engine's own document may say
// anything; a pod pinned only by a seat beyond the bound is then kept for as
// long as the Company places the seat in it.
func boundedPlacement(pools, seats []string) crewletaiv1alpha1.RevisionPlacement {
	keep := func(values []string, pattern *regexp.Regexp, maxLength, maxItems int) []string {
		var out []string
		for _, v := range values {
			if len(v) <= maxLength && pattern.MatchString(v) {
				out = append(out, v)
			}
		}
		slices.Sort(out)
		out = slices.Compact(out)
		return out[:min(len(out), maxItems)]
	}
	placement := crewletaiv1alpha1.RevisionPlacement{
		Pools: keep(pools, poolNamePattern, 20, maxPlacedPools),
		Seats: keep(seats, seatHandlePattern, 63, maxPlacedSeats),
	}
	if len(placement.Pools) == 0 {
		placement.Pools = nil
	}
	if len(placement.Seats) == 0 {
		placement.Seats = nil
	}
	return placement
}

// recordPlacement records where the document the engine runs pins its seats.
//
// A revision the operator activates, or finds activated, runs only once the
// engine has applied it, and the engine keeps running the previous one if
// the apply fails. Until it is applied (exact is false) the record is
// therefore the union of what it already holds and the new document's pins,
// so that no pod the previous revision still needs goes; settled and
// narrowPlacement narrow it to the document alone (exact) once the engine
// reports it applied. The union is taken when the status is written, against
// the record as that write finds it, so that a pin an earlier write recorded
// and the cached Company does not show yet is kept.
func (run *configRun) recordPlacement(placement crewletaiv1alpha1.RevisionPlacement, exact bool) {
	if !exact {
		running := placement
		run.running = &running
	}
	run.placement = &placementUpdate{pins: placement, exact: exact}
}

// placementUpdate is a change to status.config.placement: pins that replace
// the record (exact) or join it.
type placementUpdate struct {
	pins  crewletaiv1alpha1.RevisionPlacement
	exact bool
}

// of is the record recorded becomes.
func (u *placementUpdate) of(recorded crewletaiv1alpha1.RevisionPlacement) crewletaiv1alpha1.RevisionPlacement {
	if u.exact {
		return boundedPlacement(u.pins.Pools, u.pins.Seats)
	}
	return boundedPlacement(slices.Concat(recorded.Pools, u.pins.Pools), slices.Concat(recorded.Seats, u.pins.Seats))
}

// widenPlacement adds pins to the Company's status.config.placement, as the
// API server holds it, ahead of the write that activates the revision that
// pins them.
func (run *configRun) widenPlacement(ctx context.Context, pins crewletaiv1alpha1.RevisionPlacement) error {
	update := placementUpdate{pins: pins}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		fresh := &crewletaiv1alpha1.Company{}
		if err := run.APIReader.Get(ctx, client.ObjectKeyFromObject(run.company), fresh); err != nil {
			return err
		}
		widened := update.of(fresh.Status.Config.Placement)
		if equality.Semantic.DeepEqual(widened, fresh.Status.Config.Placement) {
			return nil
		}
		base := fresh.DeepCopy()
		fresh.Status.Config.Placement = widened
		if err := run.Status().Patch(ctx, fresh, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
			if apierrors.IsConflict(err) {
				return err
			}
			return fmt.Errorf("recording where the next revision of Company %s/%s pins its seats: %w",
				run.company.Namespace, run.company.Name, err)
		}
		return nil
	})
}

// narrowPlacement narrows the record to the pins of the engine's own document
// (Observe, Seed) once the engine has applied that document: its record of
// its last apply names the document's revision, ended well, and is no later
// than the epoch it runs. Until then the engine may still be running an
// earlier revision, whose pins the record keeps.
func (run *configRun) narrowPlacement(ctx context.Context, eng *engine.Client, health engine.Health, healthErr error) {
	if run.running == nil || run.runningRevision == "" || healthErr != nil {
		return
	}
	fleet, err := run.fleetOf(ctx, eng)
	if err != nil {
		return
	}
	record := fleet.LastApply()
	if record.RevisionID == run.runningRevision && record.Status == engine.ApplyOK && health.AppliedEpoch >= record.Epoch {
		run.recordPlacement(*run.running, true)
	}
}
