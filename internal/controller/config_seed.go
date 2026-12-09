package controller

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// Under a class that forbids admin tokens the operator holds no credential
// that writes the company document or the secret store. The engine takes its
// first document from a file instead: Crewlet's run -company imports it only
// while no company exists, as a revision of the node's own, and ignores it
// from then on. So the rendered document is that seed, kept in the Secret
// companySeedSecretName beside the engine, which the data pods mount and do
// not start without; after the first boot the company's people own it.

// companySeedFile is the seed's key in its Secret and its file name.
const companySeedFile = "company.yaml"

// componentCompanySeed labels the Secret that holds the seed.
const componentCompanySeed = "company-seed"

// companySeedSecretName is the Secret holding the document a data pod of a
// class that forbids admin tokens boots its first company from.
func companySeedSecretName(c *crewletaiv1alpha1.Company) string { return c.Name + "-company-seed" }

// reconcileSeed is reconcileDocument under a class that forbids admin tokens:
// it writes the rendered document as the seed, reports that the engine's
// people own the document, and reads the engine's status through the
// operate routes alone.
func (run *configRun) reconcileSeed(ctx context.Context) (ctrl.Result, error) {
	c, class := run.company, run.class
	run.secretsSynced = notManaged(crewletaiv1alpha1.ConditionSecretsSynced, fmt.Sprintf(
		"EngineClass %s forbids admin tokens: the operator writes nothing into the engine's secret store, which the "+
			"company's people keep on its dashboard.", class.Name))
	written, err := run.writeSeed(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !written {
		return ctrl.Result{}, nil
	}
	run.applied = appliedVerdict{kind: appliedNotManaged, message: fmt.Sprintf("EngineClass %s forbids admin tokens, so "+
		"this object reaches the engine only in the document its first boot imports; the company's people own the "+
		"document from then on.", class.Name)}
	if suspended(c) || !run.engineRuns() {
		run.configApplied = seedCondition(c, class, nil, nil)
		return ctrl.Result{}, nil
	}
	eng, err := run.engine(ctx)
	if err != nil {
		run.configApplied = seedCondition(c, class, nil, err)
		run.operateUnread(err)
		return ctrl.Result{RequeueAfter: engineRetryInterval}, nil
	}
	run.eng = eng
	health, healthErr := run.readHealth(ctx, eng)
	run.readOperate(ctx)
	run.operateUnread(healthErr, run.fleetErr, run.toolsErr)
	run.configApplied = seedCondition(c, class, &health, healthErr)
	_, _ = run.fleetOf(ctx, eng)
	return run.identityResync(ctrl.Result{RequeueAfter: run.resyncInterval()}), nil
}

// writeSeed applies the rendered document to the seed Secret, unless it
// references a Secret, whose value no admin token can put in the engine's
// store, or the Secret's name is another object's. false is a seed refused,
// and the last one written, if any, is kept.
func (run *configRun) writeSeed(ctx context.Context) (bool, error) {
	c := run.company
	if names := storeNamesIn(run.doc.YAML); len(names) > 0 {
		message := fmt.Sprintf("EngineClass %s forbids admin tokens, so the operator cannot write the values of Secrets "+
			"into the engine's secret store, and the document its first boot imports may reference none; this one "+
			"references %d (%s). Remove the references and set those credentials on the engine's dashboard.",
			run.class.Name, len(names), strings.Join(names, ", "))
		run.block(crewletaiv1alpha1.ReasonSeedRefused, message)
		return false, nil
	}
	key := types.NamespacedName{Namespace: c.Namespace, Name: companySeedSecretName(c)}
	existing := &metav1.PartialObjectMetadata{}
	existing.SetGroupVersionKind(secretGVK)
	switch err := run.APIReader.Get(ctx, key, existing); {
	case apierrors.IsNotFound(err):
	case err != nil:
		return false, fmt.Errorf("reading Secret %s: %w", key, err)
	case !metav1.IsControlledBy(existing, c):
		message := fmt.Sprintf("Secret %s, where the operator keeps the document the engine's first boot imports, "+
			"exists and is not the Company's: the operator does not overwrite it. Rename or delete it.", key)
		run.block(crewletaiv1alpha1.ReasonNameConflict, message)
		return false, nil
	}
	secret := corev1ac.Secret(key.Name, key.Namespace).
		WithLabels(labelsFor(c, componentCompanySeed)).
		WithOwnerReferences(ownerReference(c)).
		WithType(corev1.SecretTypeOpaque).
		WithData(map[string][]byte{companySeedFile: run.doc.YAML})
	if err := run.Apply(ctx, secret, client.FieldOwner(FieldOwner), client.ForceOwnership); err != nil {
		return false, fmt.Errorf("applying Secret %s: %w", key, err)
	}
	logf.FromContext(ctx).V(1).Info("Wrote the company seed", "secret", key.String())
	return true, nil
}

// seedCondition is ConfigApplied for a class that forbids admin tokens: True
// once the engine reports a company, Unknown before or while it cannot say.
func seedCondition(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, health *engine.Health, err error,
) *metav1.Condition {
	condition := &metav1.Condition{Type: crewletaiv1alpha1.ConditionConfigApplied}
	owned := fmt.Sprintf("EngineClass %s forbids admin tokens, so the operator hands the engine the rendered document "+
		"only as the seed its first boot imports (Secret %s's %s), and the company's people own the document from then "+
		"on.", class.Name, companySeedSecretName(c), companySeedFile)
	switch {
	case err != nil:
		condition.Status, condition.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonNotManaged
		condition.Message = owned + " Whether the engine runs a company could not be read: " + ended(err.Error())
	case health != nil && health.Configured:
		condition.Status, condition.Reason = metav1.ConditionTrue, crewletaiv1alpha1.ReasonSeeded
		condition.Message = owned + " The engine runs a company document."
	default:
		condition.Status, condition.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonNotManaged
		condition.Message = owned + " The engine does not run a company yet."
	}
	return condition
}

// adminlessIdentityClaimed is IdentityClaimed under a class that forbids admin
// tokens: the health's identity verdict, and while nobody has joined, where
// the founder seed's link is and what the engine's log says if it is not
// issued, since the operator can read neither the seats nor the invitations.
func adminlessIdentityClaimed(
	health engine.Health, err error, company *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) *metav1.Condition {
	founder := company.Spec.Founder
	if err != nil || health.Identity != engine.IdentityUnclaimed {
		return identityClaimed(health, err, nil, "", "", company, nil)
	}
	if founder.Seat == "" {
		return &metav1.Condition{
			Type: crewletaiv1alpha1.ConditionIdentityClaimed, Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonUnclaimed,
			Message: fmt.Sprintf("Nobody has joined the company yet, and nobody can: EngineClass %s forbids admin tokens, "+
				"so the founder seed (spec.founder) is the only way in. Set it.", class.Name),
		}
	}
	return &metav1.Condition{
		Type: crewletaiv1alpha1.ConditionIdentityClaimed, Status: metav1.ConditionFalse, Reason: crewletaiv1alpha1.ReasonUnclaimed,
		Message: fmt.Sprintf("Nobody has joined the company yet. Its founder seed (spec.founder) names the Human seat %s: "+
			"deliver its link, %s"+inviteLinkPath+", from Secret %s's %s and %s. EngineClass %s forbids admin tokens, so "+
			"the operator reads neither the company's seats nor its invitations: the data pod's log says "+
			"founder_seed_not_issued while the document the engine runs declares no Human seat %s, and "+
			"founder_seed_refused, founder_seed_mismatch or founder_seed_spent where the seed needs a new %s and %s.",
			founder.Seat, cmp.Or(company.Status.Endpoints.DashboardBaseURL, "<dashboardBaseURL>"),
			founder.InvitationSecretRef.Name, crewletaiv1alpha1.FounderInvitationIDKey, crewletaiv1alpha1.FounderSecretKey,
			class.Name, founder.Seat, crewletaiv1alpha1.FounderInvitationIDKey, crewletaiv1alpha1.FounderSecretKey),
	}
}

// companySeedDir is where a data pod mounts its company seed: beside, never
// inside, the config directory, whose Secret rolls the pods when it changes.
const companySeedDir = "/etc/crewlet-seed"

// companySeedVolume is the data pod's volume of its company seed.
const companySeedVolume = "company-seed"

// withCompanySeed has a data pod of a class that forbids admin tokens boot its
// first company from the seed Secret. The volume is not optional: the pod
// waits for the seed, since an engine started without one runs no company and
// its founder's seat would never exist. The seed is outside the bootstrap
// hash, because the engine reads it only while it has no company.
func withCompanySeed(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	spec *corev1ac.PodSpecApplyConfiguration, container *corev1ac.ContainerApplyConfiguration,
) {
	if !render.AdminTokensForbidden(class) {
		return
	}
	spec.WithVolumes(corev1ac.Volume().WithName(companySeedVolume).WithSecret(corev1ac.SecretVolumeSource().
		WithSecretName(companySeedSecretName(c)).
		WithItems(corev1ac.KeyToPath().WithKey(companySeedFile).WithPath(companySeedFile)).
		WithDefaultMode(configFileMode)))
	container.WithVolumeMounts(corev1ac.VolumeMount().WithName(companySeedVolume).
		WithMountPath(companySeedDir).WithReadOnly(true))
	container.WithArgs(companySeedFlag, companySeedDir+"/"+companySeedFile)
}

// companySeedFlag is Crewlet's run flag naming the company file it imports
// while no company exists.
const companySeedFlag = "-company"
