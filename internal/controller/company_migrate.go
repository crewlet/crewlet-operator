package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/vault"
)

// A keyring held in the clear moves into Vault in steps objects record, so a
// restarted operator resumes: wrap into <company>-keyring-vault, prove it with
// a Job as the engine, move the pods, then replace the keys once they run.
const (
	componentKeyringCheck = "keyring-check"
	keyringCheckContainer = "vault-check"
	// keyringCheckDeadlineSeconds bounds a check: a login and a decrypt per
	// entry take seconds, so only pulling the image takes long.
	keyringCheckDeadlineSeconds = 600
	// keyringCheckBackoffLimit lets a check that could not reach Vault try
	// twice more before the operator starts another after its backoff.
	keyringCheckBackoffLimit = 2
	keyringCheckTTLSeconds   = 86400
	// keyringWrapsAnnotation is the digest of the keyring in the clear that
	// <company>-keyring-vault wraps; keyringProvenAnnotation, the digest a
	// check proved it against.
	keyringWrapsAnnotation  = "crewlet.ai/wraps"
	keyringProvenAnnotation = "crewlet.ai/proven"
)

// stagedKeyringName is the Secret a keyring moving into Vault is wrapped into.
func stagedKeyringName(c *crewletaiv1alpha1.Company) string {
	return c.Name + "-keyring-vault"
}

// keyringCheckName is the Secret and NetworkPolicy of the keyring check, and
// the start of its Jobs' names.
func keyringCheckName(c *crewletaiv1alpha1.Company) string {
	return c.Name + "-keyring-check"
}

// migrates reports whether a Vault class moves a keyring held in the clear.
func migrates(class *crewletaiv1alpha1.EngineClass) bool {
	return class.Spec.Keyring.Source == crewletaiv1alpha1.KeyringSourceVault &&
		class.Spec.Keyring.Vault.PlaintextKeyrings == crewletaiv1alpha1.PlaintextKeyringsMigrate
}

// heldInTheClear reports whether a keyring Secret holds keys and no transit
// ciphertext: one the render keeps for a Secret class.
func heldInTheClear(keyring *corev1.Secret) bool {
	if keyring == nil || len(keyring.Data) == 0 {
		return false
	}
	for _, value := range keyring.Data {
		if strings.HasPrefix(strings.TrimSpace(string(value)), "vault:") {
			return false
		}
	}
	return true
}

// migrateKeyring takes a keyring held in the clear one step on its move into
// Vault, returning what the pods render from: the keyring held back on, or
// the wrapped copy once it is proved.
func (r *CompanyReconciler) migrateKeyring(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	keyring *corev1.Secret, v *render.VaultKeyring,
) (*runtimeKeyring, error) {
	ring := &runtimeKeyring{inVault: v}
	if !metav1.IsControlledBy(keyring, c) {
		ring.held = &held{reason: crewletaiv1alpha1.ReasonKeyringInvalid, message: fmt.Sprintf(
			"The keyring Secret %s/%s holds its keys in the clear and is not this Company's: the operator moves into Vault "+
				"only a keyring it made. The pods are held as they are.", keyring.Namespace, keyring.Name)}
		return ring, nil
	}
	plain := keyringOf(keyring, nil)
	digest := keyringDigest(plain)
	staged, err := r.readStagedKeyring(ctx, c)
	if err != nil {
		return nil, err
	}
	if staged == nil || staged.Annotations[keyringWrapsAnnotation] != digest {
		wrapped, err := vault.Encrypt(ctx, &vault.Target{
			Address: v.Address, CABundle: v.CABundle, AuthMount: v.AuthMount, Role: v.OperatorRole,
			TokenFile: r.VaultTokenFile, TransitMount: v.TransitMount, TransitKey: v.TransitKey,
		}, plain.Keys)
		if err != nil {
			message := fmt.Sprintf("The keyring could not be wrapped in Vault to move it there: %v. The pods keep running "+
				"on the keys in the clear; the operator retries.", err)
			ring.held = &held{reason: crewletaiv1alpha1.ReasonKeyringUnavailable, message: message}
			setKeyringCurrent(c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonKeyringMigrating, message)
			return ring, nil
		}
		r.vaultBackoff().forget(c.UID)
		if staged, err = r.writeStagedKeyring(ctx, c, staged, plain.ActiveKeyID, digest, wrapped); err != nil {
			return nil, err
		}
	}
	next := keyringOf(staged, v)
	check, err := render.KeyringCheckOf(plain, next)
	if err != nil {
		ring.held = &held{reason: crewletaiv1alpha1.ReasonKeyringInvalid, message: fmt.Sprintf(
			"The keyring cannot move into Vault: %v. The pods are held as they are.", err)}
		return ring, nil
	}
	if staged.Annotations[keyringProvenAnnotation] != digest {
		return r.proveStagedKeyring(ctx, c, class, staged, digest, check, ring)
	}
	started, err := r.startedFromStaged(ctx, c, staged)
	if err != nil || !started {
		setKeyringCurrent(c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonKeyringMigrating, fmt.Sprintf(
			"The pods move to the keyring wrapped in Vault (%s/%s), proved to open to the keys %s/%s holds in the clear, "+
				"which stay there until every data pod has started from it.",
			staged.Namespace, staged.Name, keyring.Namespace, keyring.Name))
		ring.secret = staged
		return ring, err
	}
	// Every data pod runs on the wrapped copy: the keys in the clear go.
	base := keyring.DeepCopy()
	keyring.Data = maps.Clone(staged.Data)
	patch := client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
	if err := r.Patch(ctx, keyring, patch, client.FieldOwner(FieldOwner)); err != nil {
		return nil, fmt.Errorf("moving the keyring Secret %s/%s into Vault: %w", keyring.Namespace, keyring.Name, err)
	}
	if err := r.clearKeyringMove(ctx, c); err != nil {
		return nil, err
	}
	version := 0
	for _, value := range keyring.Data {
		if n, ok := vault.KeyVersion(string(value)); ok && (version == 0 || n < version) {
			version = n
		}
	}
	setKeyringCurrent(c, metav1.ConditionTrue, crewletaiv1alpha1.ReasonKeyringAtNewestVersion, fmt.Sprintf(
		"The keyring moved into Vault, wrapped under version %d of transit key %s, and every data pod started from it.",
		version, v.TransitKey))
	r.rewrapChecks().after(c.UID, r.now(), vaultRewrapInterval)
	ring.secret = keyring
	return ring, nil
}

// keyringDigest names a keyring held in the clear: its active key and every
// key by id. It is a SHA-256 of 32-byte random keys, which says nothing of
// them, as the bootstrap hash does.
func keyringDigest(k render.Keyring) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d:%s", len(k.ActiveKeyID), k.ActiveKeyID)
	for _, id := range slices.Sorted(maps.Keys(k.Keys)) {
		key := strings.TrimSpace(k.Keys[id])
		_, _ = fmt.Fprintf(h, "%d:%s%d:%s", len(id), id, len(key), key)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// readStagedKeyring reads <company>-keyring-vault from the API server, nil
// when there is none or it is not the Company's.
func (r *CompanyReconciler) readStagedKeyring(ctx context.Context, c *crewletaiv1alpha1.Company) (*corev1.Secret, error) {
	staged := &corev1.Secret{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: stagedKeyringName(c)}, staged)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading Secret %s/%s: %w", c.Namespace, stagedKeyringName(c), err)
	case !metav1.IsControlledBy(staged, c):
		return nil, &nameConflictError{kind: "Secret", namespace: c.Namespace, name: staged.Name}
	}
	return staged, nil
}

// writeStagedKeyring writes the wrapped copy of the keyring of digest, in
// place of one that wraps another (a create, or a patch under an optimistic
// lock), with no proof recorded.
func (r *CompanyReconciler) writeStagedKeyring(
	ctx context.Context, c *crewletaiv1alpha1.Company, staged *corev1.Secret, active, digest string, wrapped map[string]string,
) (*corev1.Secret, error) {
	data := make(map[string][]byte, len(wrapped))
	for id, ciphertext := range wrapped {
		data[id] = []byte(ciphertext)
	}
	annotations := map[string]string{KeyringActiveKeyAnnotation: active, keyringWrapsAnnotation: digest}
	if staged == nil {
		staged = &corev1.Secret{
			Namespace: c.Namespace, Name: stagedKeyringName(c), Labels: labelsFor(c, componentKeyring), Annotations: annotations,
			Type: corev1.SecretTypeOpaque, Data: data,
		}
		if err := controllerutil.SetControllerReference(c, staged, r.Scheme()); err != nil {
			return nil, err
		}
		if err := r.Create(ctx, staged, client.FieldOwner(FieldOwner)); err != nil {
			return nil, fmt.Errorf("creating Secret %s/%s: %w", c.Namespace, staged.Name, err)
		}
		return staged, nil
	}
	base := staged.DeepCopy()
	staged.Annotations, staged.Data = annotations, data
	if err := r.Patch(ctx, staged, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}),
		client.FieldOwner(FieldOwner)); err != nil {
		return nil, fmt.Errorf("writing Secret %s/%s: %w", c.Namespace, staged.Name, err)
	}
	return staged, nil
}

// proveStagedKeyring runs the keyring check and reads it: the pods are held
// while it runs, for good when the copy holds other keys, and it runs again
// after a backoff when it ended without a verdict. A pass is recorded.
func (r *CompanyReconciler) proveStagedKeyring(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	staged *corev1.Secret, digest string, check *render.KeyringCheck, ring *runtimeKeyring,
) (*runtimeKeyring, error) {
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil {
		return nil, err
	}
	claims, err := r.dataClaims(ctx, c)
	if err != nil {
		return nil, err
	}
	image, _ := dataImage(c, class, existing, claims)
	migrating := func(step string) (*runtimeKeyring, error) {
		message := fmt.Sprintf("The keyring moves into Vault: %s. The pods are held as they are, on the keys in the clear.", step)
		ring.held = &held{reason: crewletaiv1alpha1.ReasonKeyringMigrating, message: message}
		setKeyringCurrent(c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonKeyringMigrating, message)
		return ring, nil
	}
	if image == "" {
		return migrating("the check waits for an engine image the Company may run")
	}
	sum := sha256.New()
	for _, part := range [][]byte{[]byte(image), check.Next, check.Current} {
		_, _ = fmt.Fprintf(sum, "%d:%s", len(part), part)
	}
	for _, f := range check.Files {
		_, _ = fmt.Fprintf(sum, "%d:%s%d:%s", len(f.Key), f.Key, len(f.Data), f.Data)
	}
	name := keyringCheckName(c) + "-" + hex.EncodeToString(sum.Sum(nil))[:10]
	if err := r.deleteKeyringChecks(ctx, c, name); err != nil {
		return nil, err
	}
	job := &batchv1.Job{}
	err = r.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: name}, job)
	switch {
	case apierrors.IsNotFound(err):
		if err := r.startKeyringCheck(ctx, c, class, name, image, check); err != nil {
			return nil, err
		}
		return migrating(fmt.Sprintf("Job %s proves, as the engine's role, that the wrapped copy %s/%s opens to the same keys",
			name, staged.Namespace, staged.Name))
	case err != nil:
		return nil, fmt.Errorf("reading Job %s/%s: %w", c.Namespace, name, err)
	case !job.DeletionTimestamp.IsZero():
		return migrating(fmt.Sprintf("Job %s, a check that ended without a verdict, is being replaced", name))
	}
	if jobConditionTrue(job, batchv1.JobComplete) {
		base := staged.DeepCopy()
		staged.Annotations[keyringProvenAnnotation] = digest
		if err := r.Patch(ctx, staged, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}),
			client.FieldOwner(FieldOwner)); err != nil {
			return nil, fmt.Errorf("recording the proof on Secret %s/%s: %w", staged.Namespace, staged.Name, err)
		}
		if err := r.clearKeyringChecks(ctx, c); err != nil {
			return nil, err
		}
		// Moved on the next pass, from the proof now recorded.
		ring.again = vaultRetryFirst
		return migrating(fmt.Sprintf("Job %s proved the wrapped copy; the pods move to it next", name))
	}
	failed := jobCondition(job, batchv1.JobFailed)
	if failed == nil {
		return migrating(fmt.Sprintf("Job %s proves, as the engine's role, that the wrapped copy %s/%s opens to the same keys",
			name, staged.Namespace, staged.Name))
	}
	said, _, err := r.jobFailure(ctx, c, name)
	if err != nil {
		return nil, err
	}
	if failed.Reason == batchv1.JobReasonPodFailurePolicy {
		message := fmt.Sprintf("The keyring wrapped in Vault (%s/%s) does not open, as the engine's role, to the keys %s "+
			"holds in the clear (Job %s): %s The pods are held as they are, on the keys in the clear. Delete %s to wrap "+
			"the keyring again.", staged.Namespace, staged.Name, keyringSecretName(c), name, said, staged.Name)
		ring.held = &held{reason: crewletaiv1alpha1.ReasonKeyringMigrationRefused, message: message}
		setKeyringCurrent(c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonKeyringMigrationRefused, message)
		return ring, nil
	}
	if err := r.deleteIfControlled(ctx, c, job, client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil {
		return nil, err
	}
	ring.again = r.vaultBackoff().next(c.UID)
	return migrating(fmt.Sprintf("Job %s ended without a verdict (%s): %s It runs again in %s", name, failed.Reason, said,
		ring.again))
}

// startKeyringCheck writes the check's Secret (the keyring alone) and policy and
// creates its Job, whose pod reaches Vault as an engine pod does: its account,
// token, image and egress, with the documents mounted where the engine's are.
func (r *CompanyReconciler) startKeyringCheck(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	name, image string, check *render.KeyringCheck,
) error {
	if err := r.applyKeyringCheckPolicy(ctx, c, class); err != nil {
		return err
	}
	data := map[string][]byte{render.KeyringCheckNext: check.Next, render.KeyringCheckCurrent: check.Current}
	items := []*corev1ac.KeyToPathApplyConfiguration{
		corev1ac.KeyToPath().WithKey(render.KeyringCheckNext).WithPath(render.KeyringCheckNext),
		corev1ac.KeyToPath().WithKey(render.KeyringCheckCurrent).WithPath(render.KeyringCheckCurrent),
	}
	for _, f := range check.Files {
		data[f.Key] = f.Data
		items = append(items, corev1ac.KeyToPath().WithKey(f.Key).WithPath(f.Path))
	}
	secret := corev1ac.Secret(keyringCheckName(c), c.Namespace).
		WithLabels(labelsFor(c, componentKeyringCheck)).
		WithOwnerReferences(ownerReference(c)).
		WithType(corev1.SecretTypeOpaque).
		WithData(data)
	if err := r.apply(ctx, c, secretGVK, keyringCheckName(c), secret); err != nil {
		return err
	}

	spec, err := enginePodSpec(c, class, 0)
	if err != nil {
		return err
	}
	spec.WithRestartPolicy(corev1.RestartPolicyNever).
		WithVolumes(
			corev1ac.Volume().WithName(configVolumeName).WithSecret(corev1ac.SecretVolumeSource().
				WithSecretName(keyringCheckName(c)).WithItems(items...).WithDefaultMode(configFileMode)),
			vaultTokenVolumeOf(),
		)
	container := engineContainerBase(class, image, nil).
		WithName(keyringCheckContainer).
		WithVolumeMounts(
			corev1ac.VolumeMount().WithName(configVolumeName).WithMountPath(configDir).WithReadOnly(true),
			corev1ac.VolumeMount().WithName(vaultTokenVolume).WithMountPath(render.VaultTokenDir).WithReadOnly(true),
		).
		// What vault-check prints on a refusal is the condition's message.
		WithTerminationMessagePolicy(corev1.TerminationMessageFallbackToLogsOnError)
	// Replaced, not appended to: the base's arguments start the engine.
	container.Args = []string{secretsCommand, "vault-check", configFlag, configDir + "/" + render.KeyringCheckNext,
		"-against", configDir + "/" + render.KeyringCheckCurrent}
	spec.WithContainers(container)

	job := batchv1ac.Job(name, c.Namespace).
		WithLabels(labelsFor(c, componentKeyringCheck)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(batchv1ac.JobSpec().
			WithBackoffLimit(keyringCheckBackoffLimit).
			WithActiveDeadlineSeconds(keyringCheckDeadlineSeconds).
			WithTTLSecondsAfterFinished(keyringCheckTTLSeconds).
			// The verdict that the wrapped copy holds other keys fails the
			// Job at once; a pod the cluster took away is not counted.
			WithPodFailurePolicy(batchv1ac.PodFailurePolicy().WithRules(
				batchv1ac.PodFailurePolicyRule().
					WithAction(batchv1.PodFailurePolicyActionIgnore).
					WithOnPodConditions(batchv1ac.PodFailurePolicyOnPodConditionsPattern().
						WithType(corev1.DisruptionTarget).WithStatus(corev1.ConditionTrue)),
				batchv1ac.PodFailurePolicyRule().
					WithAction(batchv1.PodFailurePolicyActionFailJob).
					WithOnExitCodes(batchv1ac.PodFailurePolicyOnExitCodesRequirement().
						WithContainerName(keyringCheckContainer).
						WithOperator(batchv1.PodFailurePolicyOnExitCodesOpIn).
						WithValues(render.VaultCheckDiffers)))).
			WithTemplate(corev1ac.PodTemplateSpec().
				WithLabels(labelsFor(c, componentKeyringCheck)).
				WithSpec(spec)))
	return r.apply(ctx, c, jobGVK, name, job)
}

// applyKeyringCheckPolicy writes <c>-keyring-check, which admits no connection
// to the check's pods and, under networkPolicy Isolated, lets them reach what
// an engine pod may: Vault is among it, or the engine could not start.
func (r *CompanyReconciler) applyKeyringCheckPolicy(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) error {
	spec := networkingv1ac.NetworkPolicySpec().
		WithPodSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentKeyringCheck))).
		WithPolicyTypes(networkingv1.PolicyTypeIngress)
	if settings := class.Spec.NetworkPolicy; settings.Mode == crewletaiv1alpha1.NetworkPolicyIsolated {
		spec.WithPolicyTypes(networkingv1.PolicyTypeEgress).WithEgress(engineEgress(&settings)...)
	}
	policy := networkingv1ac.NetworkPolicy(keyringCheckName(c), c.Namespace).
		WithLabels(labelsFor(c, componentKeyringCheck)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(spec)
	return r.apply(ctx, c, networkPolicyGVK, keyringCheckName(c), policy)
}

// startedFromStaged reports whether every data pod runs, ready, on the
// bootstrap Secret that carries the wrapped copy: the StatefulSet's rollout
// is over, on the template that hashes that Secret, with at least one pod.
func (r *CompanyReconciler) startedFromStaged(
	ctx context.Context, c *crewletaiv1alpha1.Company, staged *corev1.Secret,
) (bool, error) {
	sts, err := r.existingStatefulSet(ctx, c)
	if err != nil || sts == nil {
		return false, err
	}
	bootstrap := &corev1.Secret{}
	err = r.APIReader.Get(ctx, types.NamespacedName{Namespace: c.Namespace, Name: bootstrapSecretName(c)}, bootstrap)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading Secret %s/%s: %w", c.Namespace, bootstrapSecretName(c), err)
	}
	for id, ciphertext := range staged.Data {
		if !bytes.Equal(bootstrap.Data[render.WrappedEntryKey(id)], ciphertext) {
			return false, nil
		}
	}
	return sts.Spec.Template.Annotations[BootstrapHashAnnotation] == hashOf(bootstrap.Data) && rolledOut(sts), nil
}

// rolledOut reports whether a StatefulSet's every pod runs, ready, on its
// current template, with at least one pod.
func rolledOut(sts *appsv1.StatefulSet) bool {
	replicas := int32(1)
	if sts.Spec.Replicas != nil {
		replicas = *sts.Spec.Replicas
	}
	st := sts.Status
	return replicas > 0 && st.ObservedGeneration >= sts.Generation && st.UpdateRevision != "" &&
		st.CurrentRevision == st.UpdateRevision && st.UpdatedReplicas == replicas && st.ReadyReplicas == replicas
}

// clearKeyringMove deletes what a move into Vault left: the wrapped copy and
// the checks' objects (clearKeyringChecks).
func (r *CompanyReconciler) clearKeyringMove(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	if err := r.clearKeyringChecks(ctx, c); err != nil {
		return err
	}
	return r.deleteControlled(ctx, c, secretGVK, stagedKeyringName(c))
}

// clearKeyringChecks deletes the keyring checks' Jobs, the Secret they read
// and their policy.
func (r *CompanyReconciler) clearKeyringChecks(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	if err := r.deleteKeyringChecks(ctx, c, ""); err != nil {
		return err
	}
	if err := r.deleteControlled(ctx, c, secretGVK, keyringCheckName(c)); err != nil {
		return err
	}
	return r.deleteControlled(ctx, c, networkPolicyGVK, keyringCheckName(c))
}

// deleteKeyringChecks deletes the Company's keyring check Jobs but the one
// named keep, with their pods.
func (r *CompanyReconciler) deleteKeyringChecks(ctx context.Context, c *crewletaiv1alpha1.Company, keep string) error {
	jobs := &metav1.PartialObjectMetadataList{}
	jobs.SetGroupVersionKind(batchv1.SchemeGroupVersion.WithKind("JobList"))
	if err := r.List(ctx, jobs, client.InNamespace(c.Namespace), client.MatchingLabels(selectorFor(c, componentKeyringCheck))); err != nil {
		return fmt.Errorf("listing the keyring check Jobs of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range jobs.Items {
		if jobs.Items[i].Name == keep {
			continue
		}
		if err := r.deleteIfControlled(ctx, c, &jobs.Items[i], client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil {
			return err
		}
	}
	return nil
}
