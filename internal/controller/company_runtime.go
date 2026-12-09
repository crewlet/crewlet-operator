package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// drainPollInterval is how often a Company being deleted checks whether its
// data pods have stopped. Nothing the operator watches announces it: the
// StatefulSet is already gone, and the operator does not watch Pods.
const drainPollInterval = 5 * time.Second

// reconcileRuntime makes an accepted Company's engine exist and be reachable:
// its Secrets, bootstrap document, ServiceAccount, Services, routes, network
// policy and data StatefulSet. It records what it finds in the Company's
// status (RuntimeReady, Exposed, the endpoints, the engine and topology), which
// the caller writes.
//
// An error is one to retry (the API server did not answer, a write
// conflicted); everything about the Company or its class is a condition.
func (r *CompanyReconciler) reconcileRuntime(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, limit *boxLimitJudgement,
) (time.Duration, error) {
	again, err := r.reconcileRuntimeObjects(ctx, c, class, limit)
	conflict, ok := errors.AsType[*nameConflictError](err)
	if !ok {
		return again, err
	}
	// An object the Company does not own stops the runtime where it was
	// met; the pods are held back as they are, and the condition names the
	// object.
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return 0, err
	}
	runtimeReady, err := r.holdBack(ctx, c, existing, crewletaiv1alpha1.ReasonNameConflict, conflict.message())
	if err != nil {
		return 0, err
	}
	runtimeReady.ObservedGeneration = c.Generation
	meta.SetStatusCondition(&c.Status.Conditions, runtimeReady)
	return 0, nil
}

// reconcileRuntimeObjects writes the objects of an accepted Company's
// runtime, in order; see reconcileRuntime. It returns how soon a platform
// mail key's rotation or the box pods take their next step, or 0. limit is
// the box limit as the reconcile's start judged it (holdBoxLimit).
func (r *CompanyReconciler) reconcileRuntimeObjects(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, limit *boxLimitJudgement,
) (time.Duration, error) {
	if err := r.clearUnusedCredentials(ctx, c, class); err != nil {
		return 0, err
	}
	// The class's Vault names for this Company, checked before anything is
	// asked of Vault or rendered with them.
	inVault, err := render.VaultKeyringOf(c, class)
	var keyring *corev1.Secret
	var keyringHeld *held
	if err != nil {
		keyringHeld = &held{reason: crewletaiv1alpha1.ReasonKeyringNamesRefused,
			message: fmt.Sprintf("EngineClass %s keeps keyrings in Vault, and %v. Shorten the template or the Company's "+
				"name or namespace; the pods are held as they are.", class.Name, err)}
	} else if keyring, keyringHeld, err = r.ensureKeyring(ctx, c, inVault); err != nil {
		return 0, err
	}
	tokens, operate, credentialsHeld, err := r.reconcileCredentials(ctx, c, class)
	if err != nil {
		return 0, err
	}
	hold := cmp.Or(keyringHeld, credentialsHeld)
	c.Status.Endpoints.API = apiURL(c)

	platform, platformMissing, err := r.readPlatformValues(ctx, c, class)
	if err != nil {
		return 0, err
	}
	missing := platformMissing
	objects, objectsMissing, objectsHeld, err := r.readObjectCredentials(ctx, c, class)
	if err != nil {
		return 0, err
	}
	missing = append(missing, objectsMissing...)
	hold = cmp.Or(hold, objectsHeld)
	founder, founderMissing, err := r.readFounder(ctx, c)
	if err != nil {
		return 0, err
	}
	missing = append(missing, founderMissing...)
	if err := r.applyServiceAccount(ctx, c, class); err != nil {
		return 0, err
	}
	if err := r.applyServices(ctx, c, class); err != nil {
		return 0, err
	}
	exposed, addresses, err := r.reconcileExposure(ctx, c, class)
	if err != nil {
		return 0, err
	}
	exposed.ObservedGeneration = c.Generation
	meta.SetStatusCondition(&c.Status.Conditions, exposed)
	if err := r.reconcileNetworkPolicy(ctx, c, class); err != nil {
		return 0, err
	}
	// Written before the engine's crewlet.yaml, so the relay knows a key
	// before any engine signs with it.
	mail, mailHeld, err := r.reconcilePlatformMail(ctx, c, class, addresses.external)
	if err != nil {
		return 0, err
	}
	hold = cmp.Or(hold, mailHeld)
	// Granted before the engine is given a document that starts box pods.
	boxHeld, boxesAgain, err := r.reconcileBoxEngine(ctx, c, class, limit)
	if err != nil {
		return 0, err
	}
	hold = cmp.Or(hold, boxHeld)

	runtimeReady, err := r.reconcileWorkload(ctx, c, class,
		&workloadInputs{keyring, inVault, tokens, operate, objects, founder, platform, mail, missing, hold, addresses})
	if err != nil {
		return 0, err
	}
	runtimeReady.ObservedGeneration = c.Generation
	meta.SetStatusCondition(&c.Status.Conditions, runtimeReady)
	return soonest(mail.requeue(), ctrl.Result{RequeueAfter: boxesAgain}, r.keyringRetry(c, keyringHeld)).RequeueAfter, nil
}

// reconcileCredentials writes the engine's API credentials as its class has them, and
// status.apiAccessSecretRef: the API tokens, none under a class that forbids admin tokens, the
// access token where the class publishes one, and the operate credential where it grants the
// routes. tokens and operate are nil where there are none; hold is why the pods are held.
func (r *CompanyReconciler) reconcileCredentials(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (tokens, operate *corev1.Secret, hold *held, err error) {
	tokens, tokensHeld, err := r.reconcileAPITokens(ctx, c, class)
	if err != nil {
		return nil, nil, nil, err
	}
	operate, operateHeld, err := r.reconcileOperateCredential(ctx, c, class, tokens)
	if err != nil {
		return nil, nil, nil, err
	}
	c.Status.APIAccessSecretRef = crewletaiv1alpha1.SecretReference{}
	if render.PublishesAccessToken(class) {
		c.Status.APIAccessSecretRef.Name = apiAccessSecretName(c)
	} else if err := r.deleteControlledIn(ctx, c, secretGVK, c.Namespace, apiAccessSecretName(c)); err != nil {
		// The token it holds no longer opens the engine once the data pods
		// run without it (keepWithdrawn).
		return nil, nil, nil, err
	}
	return tokens, operate, cmp.Or(tokensHeld, operateHeld), nil
}

// reconcileAPITokens returns the engine's API tokens Secret, checked, and publishes the access
// token where the class does. Under a class that forbids admin tokens there is none: the one the
// operator made is deleted, and the company seed the data pods boot from is kept, which is
// deleted under any other class.
func (r *CompanyReconciler) reconcileAPITokens(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*corev1.Secret, *held, error) {
	if render.AdminTokensForbidden(class) {
		// The template that still admits the operator's token is stopped
		// on its record (keepWithdrawn), not on this Secret.
		return nil, nil, r.deleteAdminTokens(ctx, c)
	}
	if err := r.deleteControlled(ctx, c, secretGVK, companySeedSecretName(c)); err != nil {
		return nil, nil, err
	}
	tokens, hold, err := r.ensureAPITokens(ctx, c, class)
	if err != nil || tokens == nil || hold != nil {
		return tokens, hold, err
	}
	if hold := checkTokens(tokens, class); hold != nil {
		return tokens, hold, nil
	}
	if render.PublishesAccessToken(class) {
		if err := r.applyAPIAccess(ctx, c, tokens); err != nil {
			return nil, nil, err
		}
	}
	return tokens, nil, nil
}

// reconcileOperateCredential returns the engine's operate credential Secret, checked against
// tokens (nil for none), where the class grants the operate routes, and deletes the one the
// operator made where it grants none: a credential the engine no longer holds the digest of
// opens nothing, and one a platform supplies is its to keep.
func (r *CompanyReconciler) reconcileOperateCredential(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, tokens *corev1.Secret,
) (*corev1.Secret, *held, error) {
	if !render.OperateGranted(class) {
		if err := r.deleteControlled(ctx, c, secretGVK, operateSecretName(c)); err != nil {
			return nil, nil, err
		}
		return nil, nil, r.deleteOperatorSecret(ctx, c, operateSecretName(c))
	}
	operate, hold, err := r.ensureOperateCredential(ctx, c, class)
	if err != nil || operate == nil || hold != nil || tokens == nil {
		return operate, hold, err
	}
	return operate, checkOperateCredential(operate, tokens), nil
}

// workloadInputs is what the data pods are started from, as
// reconcileRuntimeObjects read it.
type workloadInputs struct {
	keyring *corev1.Secret
	// inVault is the class's Vault keyring for the Company, nil for none.
	inVault *render.VaultKeyring
	tokens  *corev1.Secret
	// operate is the operate credential Secret, nil where the class grants
	// no operate route.
	operate *corev1.Secret
	// objects are the S3 keys of the Company's own, or nil.
	objects *render.S3Credentials
	// founder is the Company's founder seed, or nil.
	founder *render.FounderInvitation
	// platform are the class's values for the engine's environment, keyed
	// as the bootstrap Secret holds them.
	platform map[string][]byte
	// mail is the Company's platform mail key, nil where its class hands
	// no mail to a relay.
	mail *platformMail
	// missing are the values that could not be read; hold is why the pods
	// are held back otherwise.
	missing []string
	hold    *held
	// addresses are where the engine is reached, which its crewlet.yaml
	// tells it.
	addresses engineAddresses
}

// reconcileWorkload writes the bootstrap Secret and the data StatefulSet and
// returns the RuntimeReady condition.
//
// What cannot be rendered (a keyring the engine could not open or that is
// gone, a platform Secret that is missing, a sign-in the engine would refuse
// at the address it is reached at) holds the pods back: the StatefulSet keeps running
// what it runs, and is only scaled to zero if the Company is suspended
// meanwhile. An engine image that is refused does not hold back anything else:
// the pods keep the image they run, and every other change still applies.
func (r *CompanyReconciler) reconcileWorkload(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	in *workloadInputs,
) (metav1.Condition, error) {
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return metav1.Condition{}, err
	}
	pools, err := r.planSeatPools(ctx, c, class)
	if err != nil {
		return metav1.Condition{}, err
	}
	// What is held back holds the seat pods back with the data pods: they
	// keep running what they run.
	holdBack := func(reason, message string) (metav1.Condition, error) {
		recordDataStatus(c, existing)
		if err := r.reconcileSeatPools(ctx, c, class, pools, nil); err != nil {
			return metav1.Condition{}, err
		}
		return r.holdBack(ctx, c, existing, reason, message)
	}
	if in.hold != nil {
		return holdBack(in.hold.reason, in.hold.message)
	}
	if len(in.missing) > 0 {
		return holdBack(crewletaiv1alpha1.ReasonSecretNotFound,
			ended("The engine's pods cannot be given the values they read from Secrets: "+strings.Join(in.missing, "; ")))
	}
	return r.runWorkload(ctx, c, class, in, existing, pools)
}

// runWorkload is reconcileWorkload for a Company whose pods are not held
// back: it writes the data pods' bootstrap Secret and StatefulSet, then the
// seat pools after them.
func (r *CompanyReconciler) runWorkload(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	in *workloadInputs, existing *appsv1.StatefulSet, pools *seatPlan,
) (metav1.Condition, error) {
	keyring, tokens, platform := in.keyring, in.tokens, in.platform
	// A suspended company stops its seat pods first, and its data pods
	// only once they are gone.
	seatPodsLeft, err := r.seatPodsLeftWhileSuspended(ctx, c)
	if err != nil {
		return metav1.Condition{}, err
	}
	holdBack := func(reason, message string) (metav1.Condition, error) {
		recordDataStatus(c, existing)
		if err := r.reconcileSeatPools(ctx, c, class, pools, nil); err != nil {
			return metav1.Condition{}, err
		}
		return r.holdBack(ctx, c, existing, reason, message)
	}
	claims, err := r.cachedDataClaims(ctx, c)
	if err != nil {
		return metav1.Condition{}, err
	}
	volume := dataVolumeSize(existing, class, claims)
	image, refusal := dataImage(c, class, existing, claims)
	bootstrap, err := render.Bootstrap(&render.BootstrapInput{
		Company:           c,
		Class:             class,
		Engine:            image,
		Keyring:           keyringOf(keyring, in.inVault),
		Tokens:            tokensOf(tokens),
		Objects:           in.objects,
		VolumeSize:        volume,
		ExternalURL:       in.addresses.external,
		PublicURL:         in.addresses.public,
		AllowedOrigins:    in.addresses.origins,
		ArtifactsURL:      in.addresses.artifacts,
		OperateCredential: operateCredentialOf(in.operate),
		Founder:           in.founder,
		PlatformMail:      in.mail.engine(),
	})
	if errors.Is(err, render.ErrNoAddress) {
		// engineAddressesOf always names both, so this is the operator's
		// own fault, not the keyring's.
		return metav1.Condition{}, err
	}
	if reason, message, refused := bootstrapRefusal(c, class, in, existing != nil || liveClaim(claims), err); refused {
		return holdBack(reason, message)
	}
	if err != nil {
		// Every refusal that is the Company's, its class's or its Secrets'
		// is one of the errors above; anything else is the operator's own
		// fault, which no edit of theirs clears, so it is the reconcile's
		// error rather than a reason on the Company naming a cause it is not.
		return metav1.Condition{}, fmt.Errorf("rendering the data pods' crewlet.yaml: %w", err)
	}

	if refusal != nil && existing == nil {
		recordDataStatus(c, existing)
		if err := r.reconcileSeatPools(ctx, c, class, pools, nil); err != nil {
			return metav1.Condition{}, err
		}
		if suspended(c) {
			return suspendedCondition("Once it resumes, its pods are held back: " + refusal.message), nil
		}
		return runtimeCondition(metav1.ConditionFalse, refusal.reason, refusal.message), nil
	}
	admitted, gated, err := r.gateTokens(ctx, c, class, existing, pools, image, bootstrap.YAML)
	if err != nil || gated != nil {
		return value(gated), err
	}

	if held, err := r.preflightGate(ctx, c, class, existing, image, refusal, bootstrap.YAML); held != nil {
		return holdBack(held.reason, held.message)
	} else if err != nil {
		return metav1.Condition{}, err
	}
	bootstrapHash, err := r.applyBootstrap(ctx, c, bootstrap, platform)
	if err != nil {
		return metav1.Condition{}, err
	}
	meshPorts, err := r.namespaceMeshPorts(ctx, c)
	if err != nil {
		return metav1.Condition{}, err
	}
	replicas := dataReplicas(c)
	if seatPodsLeft && existing != nil {
		replicas = value(existing.Spec.Replicas)
	}
	sts, err := r.applyStatefulSet(ctx, c, class, existing, replicas, &workload{
		image:          image,
		bootstrap:      bootstrap,
		bootstrapHash:  bootstrapHash,
		startupSeconds: dataPodStartupSeconds(class, volume),
		artifacts:      render.ArtifactsOpen(in.addresses.artifacts),
		meshPorts:      meshPorts,
	})
	if err != nil {
		return metav1.Condition{}, err
	}
	progress := rolloutOf(sts)
	recordRollout(c, sts, progress.ready)
	recordAPITokens(c, class.Name, sts, admitted)
	if err := r.recordPlatformMailRun(ctx, in.mail, progress.ready); err != nil {
		return metav1.Condition{}, err
	}
	if err := r.recordVersionOnClaims(ctx, c, claims); err != nil {
		return metav1.Condition{}, err
	}
	if err := r.reconcileSeatPools(ctx, c, class, pools, &seatInputs{
		keyring:   keyring,
		inVault:   in.inVault,
		objects:   in.objects,
		platform:  platform,
		image:     *sts.Spec.Template.Spec.Containers[0].Image,
		dataReady: progress.ready && *sts.Spec.Replicas > 0,
		meshPorts: meshPorts,
	}); err != nil {
		return metav1.Condition{}, err
	}

	switch {
	case seatPodsLeft:
		return suspendingCondition(), nil
	case suspended(c):
		// The StatefulSet was just applied with no replicas, whatever was
		// refused.
		if refusal != nil {
			return suspendedCondition("Once it resumes, its pods run " + image + ": " + refusal.message), nil
		}
		return suspendedCondition(""), nil
	case refusal != nil:
		return runtimeCondition(metav1.ConditionFalse, refusal.reason,
			refusal.message+" "+ended("The data pods keep running "+image)), nil
	case progress.ready:
		return runtimeCondition(metav1.ConditionTrue, crewletaiv1alpha1.ReasonPodsReady, progress.message), nil
	default:
		return runtimeCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonPodsNotReady, progress.message), nil
	}
}

// dataImage is the image the data pods are to run, and why the one the Company asks for is refused, if
// it is: while a change of image is refused, the pods keep the image they run, and their crewlet.yaml
// is rendered for it. With no pods yet, a refused image is "" and nothing is written.
func dataImage(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, existing *appsv1.StatefulSet,
	claims []corev1.PersistentVolumeClaim,
) (string, *imageRefusal) {
	image, refusal := engineImage(c, class, versionFloor(c, claims))
	if refusal != nil && existing != nil {
		image = runningImage(existing)
	}
	return image, refusal
}

// gateTokens is what the class's token mode and status.apiTokens allow before the data pods get the
// crewlet.yaml rendered: the tokens it admits, or the RuntimeReady condition of a hold that writes
// nothing. THE IMAGE THE DATA PODS WILL RUN is what the mode is checked against, never the one asked for.
func (r *CompanyReconciler) gateTokens(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	existing *appsv1.StatefulSet, pools *seatPlan, image string, bootstrap []byte,
) ([]crewletaiv1alpha1.TokenDigest, *metav1.Condition, error) {
	holdBack := func(reason, message string) ([]crewletaiv1alpha1.TokenDigest, *metav1.Condition, error) {
		// Suspended, holdBack stops the engine as it drains; else stopAsDecided stops what runs.
		recordDataStatus(c, existing)
		if err := r.reconcileSeatPools(ctx, c, class, pools, nil); err != nil {
			return nil, nil, err
		}
		held, err := r.holdBack(ctx, c, existing, reason, message)
		return nil, &held, err
	}
	if mode := digestTokensRefusal(class, image); mode != nil {
		return holdBack(mode.reason, mode.message)
	}
	admitted, err := render.TokenDigestsOf(bootstrap)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the tokens of the data pods' crewlet.yaml: %w", err)
	}
	if dataStopped(existing) {
		// No data pod runs an earlier crewlet.yaml.
		c.Status.APITokens.Previous = nil
	}
	if len(earlierTokens(c.Status.APITokens, admitted)) > maxEarlierTokens {
		return holdBack(crewletaiv1alpha1.ReasonTokenRecordFull, fmt.Sprintf("The data pods' rollout has not finished, "+
			"and the tokens the crewlet.yaml files before it admit would be more than status.apiTokens.previous holds "+
			"(%d): the engine is stopped until no data pod runs an earlier one, and then runs the current one.", maxEarlierTokens))
	}
	return admitted, nil, nil
}

// seatPodsLeftWhileSuspended stops a suspended Company's seat pods and
// reports whether any is left; a Company that runs is not stopped.
func (r *CompanyReconciler) seatPodsLeftWhileSuspended(ctx context.Context, c *crewletaiv1alpha1.Company) (bool, error) {
	if !suspended(c) {
		return false, nil
	}
	return r.stopSeatPods(ctx, c)
}

// holdBack leaves the StatefulSets as they are, except that a suspended
// Company's are scaled to zero, its seat pods' first: suspending is how a
// platform stops an engine, and it must work while something else is wrong.
// The scale is the one change that needs nothing rendered. A suspended
// Company reports Suspended once its pods are stopped (Suspending until
// then), and says what will hold them back once it resumes.
func (r *CompanyReconciler) holdBack(
	ctx context.Context, c *crewletaiv1alpha1.Company, existing *appsv1.StatefulSet, reason, message string,
) (metav1.Condition, error) {
	if suspended(c) {
		stopped, err := r.stopEngine(ctx, c, existing)
		if err != nil || !stopped {
			return suspendingCondition(), err
		}
		return suspendedCondition("Once it resumes, its pods are held back: " + message), nil
	}
	return runtimeCondition(metav1.ConditionFalse, reason, message), nil
}

// stop stops a suspended Company's pods when nothing else of its runtime can
// be reconciled (it is not accepted), and records RuntimeReady=Suspended once
// they are, which is then true: Ready reads its claim that the engine is
// stopped from that condition.
func (r *CompanyReconciler) stop(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return err
	}
	stopped, err := r.stopEngine(ctx, c, existing)
	if err != nil {
		return err
	}
	condition := suspendedCondition("")
	if !stopped {
		condition = suspendingCondition()
	}
	condition.ObservedGeneration = c.Generation
	meta.SetStatusCondition(&c.Status.Conditions, condition)
	return nil
}

// stopEngine scales a Company's seat StatefulSets to zero and, once no seat
// pod is left, its data StatefulSet: a stopping seat pod hands its last
// records to a data pod, the only kind that keeps them, so the data pods
// outlive the seat pods' drain. It reports whether the data pods were
// stopped.
func (r *CompanyReconciler) stopEngine(ctx context.Context, c *crewletaiv1alpha1.Company, data *appsv1.StatefulSet) (bool, error) {
	left, err := r.stopSeatPods(ctx, c)
	if err != nil || left {
		return false, err
	}
	return true, r.scaleToZero(ctx, c, data)
}

// scaleToZero sets the replicas of a data StatefulSet the Company controls to
// zero, with a patch of that one field: it needs nothing rendered, so it works
// whatever else about the Company is wrong.
func (r *CompanyReconciler) scaleToZero(ctx context.Context, c *crewletaiv1alpha1.Company, sts *appsv1.StatefulSet) error {
	if sts == nil || !metav1.IsControlledBy(sts, c) || (sts.Spec.Replicas != nil && *sts.Spec.Replicas == 0) {
		return nil
	}
	base := sts.DeepCopy()
	sts.Spec.Replicas = new(int32(0))
	if err := r.Patch(ctx, sts, client.MergeFrom(base), client.FieldOwner(FieldOwner)); err != nil {
		return fmt.Errorf("scaling StatefulSet %s/%s to zero: %w", sts.Namespace, sts.Name, err)
	}
	return nil
}

// suspendingCondition is RuntimeReady for a suspended Company whose seat pods
// are still stopping, before its data pods stop.
func suspendingCondition() metav1.Condition {
	return runtimeCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonSuspending,
		"The Company is suspended: its seat pods are stopping, and its data pods stop once they have.")
}

// suspendedCondition is RuntimeReady for a suspended Company whose data
// StatefulSet is scaled to zero, or that has none; more adds to its message.
func suspendedCondition(more string) metav1.Condition {
	message := "The Company is suspended: its data pods are stopped and its data volumes kept."
	if more != "" {
		message += " " + more
	}
	return runtimeCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonSuspended, message)
}

// capitalize makes an error message, which starts in lower case, the start of
// a sentence.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// apply writes an object of the Company's with server-side apply, as the
// operator's field manager, taking over any field another manager set on it.
// The response, status included, is decoded into obj.
//
// It first makes sure the object is the Company's to write: one of that name
// that the Company does not control is someone else's (a user's Service, a
// namespace's default-deny NetworkPolicy), and taking it over would rewrite
// it and, through the owner reference the apply adds, have the garbage
// collector delete it with the Company. The operator would then be a
// confused deputy for anyone allowed to write Companies but not those
// objects. It is left alone and reported (*nameConflictError), as the
// Deployment and ReplicaSet controllers refuse to adopt an object another
// controller owns. The one object of another owner taken over is one an
// earlier Company of the same name controlled: it was deleted, the garbage
// collector is about to delete the object, and the apply replaces the owner
// reference with this Company's.
func (r *CompanyReconciler) apply(
	ctx context.Context, c *crewletaiv1alpha1.Company, gvk schema.GroupVersionKind, name string, obj runtime.ApplyConfiguration,
) error {
	// The object's own namespace: the engine's for what runs the engine,
	// the Company's for what a consumer of the Company reads there.
	namespace := c.Namespace
	if named, ok := obj.(interface{ GetNamespace() *string }); ok && named.GetNamespace() != nil {
		namespace = *named.GetNamespace()
	}
	if err := r.mayWrite(ctx, c, gvk, namespace, name); err != nil {
		return err
	}
	if err := r.Apply(ctx, obj, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return fmt.Errorf("applying %s %s/%s: %w", gvk.Kind, namespace, name, err)
	}
	return nil
}

// mayWrite returns a *nameConflictError unless the object of that kind and
// name does not exist, or is the Company's (see apply). It reads metadata
// only, from the informer the kind is watched with; the StatefulSet, the one
// kind cached whole, is read as itself, so that no second informer is started
// for it. An object an earlier Company of the name controlled is released
// from it first: the apply adds this Company as the controller, and an object
// may have only one.
func (r *CompanyReconciler) mayWrite(
	ctx context.Context, c *crewletaiv1alpha1.Company, gvk schema.GroupVersionKind, namespace, name string,
) error {
	var obj client.Object
	if gvk == statefulSetGVK {
		sts, err := r.statefulSetNamed(ctx, namespace, name)
		if err != nil || sts == nil {
			return err
		}
		obj = sts
	} else {
		m := &metav1.PartialObjectMetadata{}
		m.SetGroupVersionKind(gvk)
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, m); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("reading %s %s/%s: %w", gvk.Kind, namespace, name, err)
		}
		obj = m
	}
	if metav1.IsControlledBy(obj, c) {
		return nil
	}
	owner := metav1.GetControllerOf(obj)
	if owner == nil || !isPreviousCompany(owner, c) {
		controller := "no controller"
		if owner != nil {
			controller = "the controller " + owner.Kind + " " + owner.Name
		}
		return &nameConflictError{kind: gvk.Kind, namespace: namespace, name: name, company: c.Name, controller: controller}
	}
	release := &metav1.PartialObjectMetadata{}
	release.SetGroupVersionKind(gvk)
	release.Namespace, release.Name = obj.GetNamespace(), obj.GetName()
	release.ResourceVersion = obj.GetResourceVersion()
	release.OwnerReferences = obj.GetOwnerReferences()
	base := release.DeepCopy()
	release.OwnerReferences = slices.DeleteFunc(slices.Clone(release.OwnerReferences),
		func(o metav1.OwnerReference) bool { return o.UID == owner.UID })
	// A merge patch replaces the whole list; the optimistic lock makes it
	// fail rather than drop a reference added since the read.
	if err := r.Patch(ctx, release, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		return fmt.Errorf("releasing %s %s/%s from an earlier Company %s: %w", gvk.Kind, namespace, name, c.Name, err)
	}
	return nil
}

// nameConflictError is an object the operator would write for a Company that
// exists and is not the Company's.
type nameConflictError struct {
	kind, namespace, name, company, controller string
}

func (e *nameConflictError) Error() string { return e.message() }

// message is the condition message: what exists, and what to do.
func (e *nameConflictError) message() string {
	return fmt.Sprintf("%s %s/%s exists with %s, and the operator writes an object of that name for Company %s: "+
		"it changes or adopts no object it did not create. Rename or delete that %s, or give the Company another name.",
		e.kind, e.namespace, e.name, e.controller, e.company, e.kind)
}

// finalize stops a deleted Company's engine and settles its data volumes,
// then lets the deletion finish.
//
//  0. Every seat StatefulSet is deleted, and the operator waits until every
//     seat pod is gone: a seat pod drains on SIGTERM, handing its last
//     records to a data pod, so the data pods must still run.
//  1. The data StatefulSet is deleted and the operator waits until it and
//     every data pod are gone. Each pod drains on SIGTERM: running turns
//     finish, waiting ones are handed back. The Company's other objects stay
//     until then, so a draining engine keeps its Services, Secrets and routes.
//  2. Under box pods, the engine's grant and every box pod are deleted, and
//     the operator waits until every box pod is gone, a finalizer's hold
//     included (releaseBoxes).
//  3. With deletionPolicy Delete the data volume claims are deleted. With
//     Retain they are left, and so is the keyring Secret, which is released
//     from the Company: the volumes cannot be read without it.
//  4. The finalizer is removed; the garbage collector deletes everything else
//     the Company owns.
//
// Under Retain the StatefulSet is deleted with the Orphan propagation
// policy, and its pods are deleted by the operator once it is gone. A claim
// the StatefulSet controller made while the policy was Delete carries an
// owner reference to the StatefulSet, which that controller removes only on
// its next sync after the policy changes; a background deletion would let the
// garbage collector delete the claim, and the data with it, whatever Retain
// says. Orphaning has the garbage collector remove the references from every
// dependent before the StatefulSet goes, so no claim can be collected with
// it.
func (r *CompanyReconciler) finalize(ctx context.Context, c *crewletaiv1alpha1.Company) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(c, crewletaiv1alpha1.CompanyFinalizer) {
		return ctrl.Result{}, nil
	}
	log := logf.FromContext(ctx)
	retain := c.Spec.DeletionPolicy == crewletaiv1alpha1.DeletionPolicyRetain

	// A shipper holds the data volume mounted: it stops before the engine.
	r.backups().forget(c.UID)
	r.boxesNotices().forget(c.UID)
	if err := r.deleteBackupJobs(ctx, c); err != nil {
		return ctrl.Result{}, err
	}

	// The seat pods go first: each drains into a data pod, which keeps
	// what it hands over, so the data pods outlive them.
	left, err := r.deleteSeatPools(ctx, c)
	if err != nil {
		return ctrl.Result{}, err
	}
	if left {
		log.V(1).Info("Waiting for the seat pods to stop")
		return ctrl.Result{RequeueAfter: drainPollInterval}, nil
	}

	sts, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return ctrl.Result{}, err
	}
	if sts != nil && metav1.IsControlledBy(sts, c) {
		propagation := metav1.DeletePropagationBackground
		if retain {
			propagation = metav1.DeletePropagationOrphan
		}
		if err := r.deleteIfControlled(ctx, c, sts, client.PropagationPolicy(propagation)); err != nil {
			return ctrl.Result{}, err
		}
		log.V(1).Info("Waiting for the data StatefulSet to be deleted")
		return ctrl.Result{RequeueAfter: drainPollInterval}, nil
	}
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(c.Namespace), client.MatchingLabels(selectorFor(c, componentData))); err != nil {
		return ctrl.Result{}, fmt.Errorf("listing the data pods of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	if len(pods.Items) > 0 {
		if retain {
			// Orphaned with the StatefulSet: nothing else deletes them.
			for i := range pods.Items {
				pod := &pods.Items[i]
				if err := r.Delete(ctx, pod); err != nil && !apierrors.IsNotFound(err) {
					return ctrl.Result{}, fmt.Errorf("deleting data pod %s/%s: %w", pod.Namespace, pod.Name, err)
				}
			}
		}
		log.V(1).Info("Waiting for the data pods to stop", "pods", len(pods.Items))
		return ctrl.Result{RequeueAfter: drainPollInterval}, nil
	}
	// The engine has stopped, so it starts no more boxes.
	if kept, result, err := r.releaseBoxes(ctx, c); kept || err != nil {
		return result, err
	}

	switch c.Spec.DeletionPolicy {
	case crewletaiv1alpha1.DeletionPolicyDelete:
		if err := r.deleteDataVolumes(ctx, c); err != nil {
			return ctrl.Result{}, err
		}
	case crewletaiv1alpha1.DeletionPolicyRetain:
		if err := r.orphanKeyring(ctx, c); err != nil {
			return ctrl.Result{}, err
		}
	}

	// The objects of the Company outside its namespace, with no owner
	// reference to collect them. The relay stops taking its mail once the
	// engine has stopped.
	if err := r.deleteOperatorSecrets(ctx, c); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.deletePlatformMailKeys(ctx, r.APIReader, c, types.NamespacedName{}); err != nil {
		return ctrl.Result{}, err
	}
	base := c.DeepCopy()
	controllerutil.RemoveFinalizer(c, crewletaiv1alpha1.CompanyFinalizer)
	if err := r.Patch(ctx, c, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
		return ctrl.Result{}, fmt.Errorf("removing the finalizer of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	log.Info("Released the deleted Company", "deletionPolicy", c.Spec.DeletionPolicy)
	return ctrl.Result{}, nil
}

// deleteDataVolumes deletes a Company's data volume claims. The
// StatefulSet's own retention policy says the same, but it acts through the
// garbage collector after the StatefulSet is gone and only on claims it has
// already marked, which a deletionPolicy changed just before the deletion
// has not reached; deleting them here makes the policy hold whenever it was
// set.
func (r *CompanyReconciler) deleteDataVolumes(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	claims, err := r.dataClaims(ctx, c)
	if err != nil {
		return err
	}
	for i := range claims {
		claim := &claims[i]
		if err := r.Delete(ctx, claim); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting PersistentVolumeClaim %s/%s: %w", claim.Namespace, claim.Name, err)
		}
	}
	return nil
}

// issuerRefusal says why a Company's client at an issuer cannot be served: its
// class names no issuer, or people reach the engine at an address that is not
// https, which Crewlet refuses an issuer on.
func issuerRefusal(class *crewletaiv1alpha1.EngineClass, external string) string {
	if class.Spec.SignIn.OIDCIssuer == "" {
		return "EngineClass " + class.Name + " names no issuer (spec.signIn.oidcIssuer)"
	}
	return "the engine is told people reach it at " + external + ", which is not https"
}

// bootstrapRefusal is the reason and message a Company's pods are held back
// with for a render refusal the Company, its class or its Secrets can clear,
// or false for any other error. held is whether a volume already holds the
// company's data (a StatefulSet or a live claim).
func bootstrapRefusal(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, in *workloadInputs,
	held bool, err error) (reason, message string, refused bool) {
	if refused, ok := errors.AsType[*render.AddressError](err); ok {
		// The engine would refuse this crewlet.yaml at every start, so the
		// pods keep the one they run, which named an address it took.
		return crewletaiv1alpha1.ReasonAddressRefused, addressRefusalMessage(c, class, refused), true
	}
	if small, ok := errors.AsType[*render.VolumeError](err); ok {
		// The engine could not reserve its state logs on this stream at a
		// start with a log to create, so the pods keep the one they run: an
		// engine whose logs the stream already holds runs on, and one that
		// already refuses it at least has its cause named here rather than
		// in a restart loop's previous log.
		return crewletaiv1alpha1.ReasonDataVolumeTooSmall, volumeTooSmallMessage(c, class, held, small), true
	}
	if errors.Is(err, render.ErrSignInNotAcknowledged) {
		// The engine would refuse this crewlet.yaml at every start, so the
		// pods keep the one they run, which requires a second factor or
		// was given at an address that needed no acknowledgement.
		return crewletaiv1alpha1.ReasonInsecureSignInNotAcknowledged, fmt.Sprintf(
			"EngineClass %s lets people sign in with a password alone (spec.signIn.secondFactor Optional), and the engine "+
				"is told people reach it at %s, which is not a loopback address: Crewlet refuses to start so without the "+
				"class's acknowledgement. Set the class's spec.signIn.acceptInsecure to true to allow password-only sign-in "+
				"there, or its spec.signIn.secondFactor to Required. The pods are held as they are.",
			class.Name, in.addresses.external), true
	}
	if errors.Is(err, render.ErrIssuerSignInRefused) {
		// The engine would refuse this crewlet.yaml at every start, so the
		// pods keep the one they run, which named no client at an issuer.
		return crewletaiv1alpha1.ReasonIssuerSignInRefused, fmt.Sprintf(
			"Company %s names its client at an OpenID Connect issuer (spec.signIn.oidcClientID), and %s. Set EngineClass "+
				"%s's spec.signIn.oidcIssuer and reach the company over https, or remove the client id. The pods are held "+
				"as they are.",
			c.Name, issuerRefusal(class, in.addresses.external), class.Name), true
	}
	if errors.Is(err, render.ErrPlatformMailNotHTTPS) {
		// The engine would refuse this crewlet.yaml at every start, so the
		// pods keep the one they run.
		return crewletaiv1alpha1.ReasonPlatformMailLinksNotHTTPS, fmt.Sprintf(
			"EngineClass %s hands this Company's platform mail to a relay (spec.platformMail), and the engine is told "+
				"people reach it at %s, which is not https on the default port: every link a mail carries is built on "+
				"it, which the relay refuses, and Crewlet refuses to start so. Reach the Company over https (the class's "+
				"API route, or the Company's spec.exposure.dashboardBaseURL), or name a class that relays no mail. The "+
				"pods are held as they are.",
			class.Name, in.addresses.external), true
	}
	if errors.Is(err, render.ErrFounderSeedRequired) {
		// Crewlet refuses to start so, and nobody could join an engine that
		// did, so the pods keep the crewlet.yaml they run.
		return crewletaiv1alpha1.ReasonFounderSeedRequired, fmt.Sprintf(
			"EngineClass %s forbids admin tokens (spec.adminTokens Forbidden), so the engine admits no API token and "+
				"its first person comes only from the Company's founder seed: set spec.founder. The pods are held as "+
				"they are.", class.Name), true
	}
	if invalid, ok := errors.AsType[*render.FounderSeedError](err); ok {
		// The engine would refuse it at every start, or never admit its
		// link, so the pods keep the crewlet.yaml they run.
		return crewletaiv1alpha1.ReasonFounderSeedInvalid, fmt.Sprintf(
			"Secret %s/%s (spec.founder.invitationSecretRef) does not hold a founder seed the engine takes: %s. Write the "+
				"first person's bare email address under %s, a lowercase UUIDv7 minted now under %s, and 32 random bytes "+
				"in unpadded base64url under %s, the last not the operate credential; a value written with a trailing "+
				"newline, as `kubectl create secret --from-file` keeps one, is none of these. The pods are held as they are.",
			c.Namespace, c.Spec.Founder.InvitationSecretRef.Name, strings.Join(invalid.Problems, "; "),
			crewletaiv1alpha1.FounderEmailKey, crewletaiv1alpha1.FounderInvitationIDKey,
			crewletaiv1alpha1.FounderSecretKey), true
	}
	if errors.Is(err, render.ErrKeyringInvalid) {
		keyring := in.keyring
		return crewletaiv1alpha1.ReasonKeyringInvalid,
			fmt.Sprintf("Secret %s/%s is not a keyring the engine can use: %s. The operator never rewrites a keyring, since the "+
				"engine's sealed data opens only with its keys: repair the Secret, setting the annotation %s to the id of the key "+
				"that seals new writes.", keyring.Namespace, keyring.Name, err, KeyringActiveKeyAnnotation), true
	}
	return "", "", false
}
