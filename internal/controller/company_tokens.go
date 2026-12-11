package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// minDigestTokenRelease is the first engine release that admits an API token
// by its SHA-256, from the version table: a class that publishes no access
// token gives the engine the operator's token so and never falls back.
var minDigestTokenRelease = render.ReadSince(render.KeyTokenSHA256)

// digestTokensRefusal is why the data pods of a class that publishes no access token cannot run
// image, or nil: one older than minDigestTokenRelease cannot admit the operator's token by its SHA-256,
// and only the class's own image may carry a tag that is no version, never one a Company named. Fails closed.
func digestTokensRefusal(class *crewletaiv1alpha1.EngineClass, image string) *imageRefusal {
	if render.PublishesAccessToken(class) {
		return nil
	}
	version := render.ParseVersion(render.ImageTag(image))
	switch {
	case version == nil && image == class.Spec.Engine.Image:
		return nil
	case version == nil:
		return &imageRefusal{
			reason: crewletaiv1alpha1.ReasonAccessTokenModeUnsupported,
			message: fmt.Sprintf("EngineClass %s publishes no access token, and the data pods would run the engine image %s, "+
				"whose tag is no version (such as v1.2.3): only the class's own image may carry such a tag, and a version a "+
				"Company names must be one, %s or later. The engine is not run until it is.", class.Name, image, minDigestTokenRelease),
		}
	case render.EngineReads(image, render.KeyTokenSHA256):
		return nil
	}
	return &imageRefusal{
		reason: crewletaiv1alpha1.ReasonAccessTokenModeUnsupported,
		message: fmt.Sprintf("EngineClass %s publishes no access token, and the data pods would run the engine image %s, "+
			"older than %s, the first engine release that admits a token by its SHA-256. The engine is not run until it "+
			"runs %s or later.", class.Name, image, minDigestTokenRelease, minDigestTokenRelease),
	}
}

// credentialsKey is where the Secret of the operator's credentials of the name given is kept under a class:
// beside the engine, or under None in the operator's own namespace; false where that is
// not known. The resolver that reads these Secrets and the reconciler that places them both ask here.
func credentialsKey(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, operatorNamespace, name string,
) (types.NamespacedName, bool) {
	if render.PublishesAccessToken(class) {
		return types.NamespacedName{Namespace: c.Namespace, Name: name}, true
	}
	if operatorNamespace == "" {
		return types.NamespacedName{}, false
	}
	return operatorSecretKey(c, operatorNamespace, name), true
}

// unusedCredentialsKey is where the class's other access token mode would keep
// the Secret of the name given; false where that is not known.
func unusedCredentialsKey(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, operatorNamespace, name string,
) (types.NamespacedName, bool) {
	other := class.DeepCopy()
	other.Spec.AccessToken = crewletaiv1alpha1.AccessTokenNone
	if !render.PublishesAccessToken(class) {
		other.Spec.AccessToken = crewletaiv1alpha1.AccessTokenPublish
	}
	return credentialsKey(c, other, operatorNamespace, name)
}

// credentialsNotPlaced is the hold on a class that publishes no access token
// while the operator does not know its own namespace.
func credentialsNotPlaced(reason string) *held {
	return &held{
		reason: reason,
		message: "The class publishes no access token, so the operator keeps its credentials in its own namespace, " +
			"which it does not know: set POD_NAMESPACE on the operator's Deployment.",
	}
}

// operatorSecretLabels are the labels of a Secret the operator keeps in its
// own namespace for a Company: the Company's, its namespace and its UID, which
// tell it from a Secret an earlier Company of the same name left there.
func operatorSecretLabels(c *crewletaiv1alpha1.Company, component string) map[string]string {
	labels := labelsFor(c, component)
	labels[crewletaiv1alpha1.CompanyNamespaceLabel] = c.Namespace
	labels[crewletaiv1alpha1.CompanyUIDLabel] = string(c.UID)
	return labels
}

// madeForCompany reports whether the operator made a Secret in its own
// namespace for a Company of this name, this one or an earlier one.
func madeForCompany(secret metav1.Object, c *crewletaiv1alpha1.Company) bool {
	l := secret.GetLabels()
	return l[managedByLabel] == FieldOwner && l[crewletaiv1alpha1.CompanyLabel] == c.Name &&
		l[crewletaiv1alpha1.CompanyNamespaceLabel] == c.Namespace
}

// clearUnusedCredentials deletes the operator's credential Secrets from where
// the class no longer keeps them, and reports one there it did not make
// (CredentialsPlaced=False), which it neither reads nor deletes.
func (r *CompanyReconciler) clearUnusedCredentials(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) error {
	var left []string
	for _, name := range []string{apiTokensSecretName(c), operateSecretName(c)} {
		key, ok := unusedCredentialsKey(c, class, r.OperatorNamespace, name)
		if !ok {
			continue
		}
		secret := &metav1.PartialObjectMetadata{}
		secret.SetGroupVersionKind(secretGVK)
		if err := r.APIReader.Get(ctx, key, secret); apierrors.IsNotFound(err) {
			continue
		} else if err != nil {
			return fmt.Errorf("reading Secret %s: %w", key, err)
		}
		ours := metav1.IsControlledBy(secret, c)
		if key.Namespace != c.Namespace {
			ours = madeForCompany(secret, c)
		}
		if !ours {
			left = append(left, "Secret "+key.String())
			continue
		}
		uid := secret.GetUID()
		if err := client.IgnoreNotFound(r.Delete(ctx, secret, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting Secret %s: %w", key, err)
		}
	}
	if len(left) == 0 {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionCredentialsPlaced)
		return nil
	}
	where := "beside the engine"
	if render.PublishesAccessToken(class) {
		where = "in the operator's namespace"
	}
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionCredentialsPlaced, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonCredentialsLeftBehind, ObservedGeneration: c.Generation,
		Message: fmt.Sprintf("%s is %s, where the operator keeps its credentials only under the class's other "+
			"accessToken mode, and the operator did not make it: it neither reads nor deletes it. Remove it once "+
			"nothing needs it.", strings.Join(left, " and "), where),
	})
	return nil
}

// maxEarlierTokens is how many earlier tokens status.apiTokens.previous holds (its MaxItems).
const maxEarlierTokens = 16

// earlierTokens are the tokens a data pod not yet rolled may admit once the template holds
// template: those of the record's template and its previous ones, but template's own.
func earlierTokens(record crewletaiv1alpha1.APITokensStatus, template []crewletaiv1alpha1.TokenDigest) []crewletaiv1alpha1.TokenDigest {
	var out []crewletaiv1alpha1.TokenDigest
	for _, t := range slices.Concat(record.Previous, record.Template) {
		if !slices.Contains(template, t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// recordAPITokens records in status.apiTokens the class and tokens of the crewlet.yaml just
// written into the data pods' template, keeping the earlier ones while a data pod may run them.
func recordAPITokens(
	c *crewletaiv1alpha1.Company, class string, sts *appsv1ac.StatefulSetApplyConfiguration, template []crewletaiv1alpha1.TokenDigest,
) {
	next := crewletaiv1alpha1.APITokensStatus{ClassName: class, Template: template, TemplateWritten: new(true)}
	if !rolledOnto(sts) {
		next.Previous = earlierTokens(c.Status.APITokens, template)
	}
	c.Status.APITokens = next
}

// dataStopped reports whether no data pod runs: the StatefulSet asks for none and has none.
func dataStopped(sts *appsv1.StatefulSet) bool {
	return sts == nil || (value(sts.Spec.Replicas) == 0 && sts.Status.Replicas == 0)
}

// rolledOnto reports whether every data pod runs the StatefulSet's current
// template: the controller has seen it, and every pod it made is on it.
func rolledOnto(sts *appsv1ac.StatefulSetApplyConfiguration) bool {
	s := sts.Status
	if s == nil {
		return false
	}
	return value(s.ObservedGeneration) >= value(sts.Generation) && value(s.UpdatedReplicas) == value(s.Replicas)
}

// withdrawn are the tokens of the record that are not the operator's own
// token as it keeps it now, which under a class that publishes no access
// token is the only one the engine may admit.
func withdrawn(record []crewletaiv1alpha1.TokenDigest, allowed string) []crewletaiv1alpha1.TokenDigest {
	var out []crewletaiv1alpha1.TokenDigest
	for _, t := range record {
		if t.SHA256 != allowed {
			out = append(out, t)
		}
	}
	return out
}

// governingClass is the class whose access token mode the engine is held to: the one the Company
// names while it is accepted, else the one its template was written under (status.apiTokens),
// whatever it names now. Only a class known to be missing is judged as one that publishes none.
func (r *CompanyReconciler) governingClass(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, accepted bool,
) (*crewletaiv1alpha1.EngineClass, error) {
	if class == nil {
		// Not resolved this pass (an error, a panic, a refusal): resolve it again, and act on
		// nothing on an error, which proves nothing missing.
		named, _, err := engineClassOf(ctx, r.Client, c)
		if err != nil {
			return nil, fmt.Errorf("reading the EngineClass of Company %s/%s: %w", c.Namespace, c.Name, err)
		}
		class, accepted = named, false
	}
	name := c.Status.APITokens.ClassName
	if class != nil && (accepted || name == "" || class.Name == name) {
		return class, nil
	}
	if name != "" {
		written := &crewletaiv1alpha1.EngineClass{}
		err := r.Get(ctx, types.NamespacedName{Name: name}, written)
		if err == nil {
			return written, nil
		}
		if !apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("reading EngineClass %s, which the data pods' crewlet.yaml was written under: %w", name, err)
		}
	}
	if class != nil {
		return class, nil
	}
	return &crewletaiv1alpha1.EngineClass{Spec: crewletaiv1alpha1.EngineClassSpec{AccessToken: crewletaiv1alpha1.AccessTokenNone}}, nil
}

// keepWithdrawn holds a Company whose governing class publishes no access token to that on every
// return of the reconcile: nothing of the operator's beside the engine, no apiAccessSecretRef, and
// no data pod admitting a withdrawn token (status.apiTokens), said on every pass while it applies.
// It acts on what this pass finds, never on a condition an earlier one stored.
func (r *CompanyReconciler) keepWithdrawn(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, accepted bool,
) (ctrl.Result, error) {
	class, err := r.governingClass(ctx, c, class, accepted)
	if err != nil || render.PublishesAccessToken(class) {
		return ctrl.Result{}, err
	}
	// STOP FIRST, then clean up: an error in a cleanup must not keep a withdrawn token admitted.
	result, stopErr := r.stopWithdrawnTokens(ctx, c, class)
	clearErr := r.clearUnusedCredentials(ctx, c, class)
	accessErr := r.deleteControlledIn(ctx, c, secretGVK, c.Namespace, apiAccessSecretName(c))
	c.Status.APIAccessSecretRef = crewletaiv1alpha1.SecretReference{}
	return result, errors.Join(stopErr, clearErr, accessErr)
}

// stopWithdrawnTokens stops what still admits a token a class that publishes no access token withdrew:
// the engine while its template does (or it is suspended), and data pods on an earlier revision that do.
// If the operator's token cannot be read, only other tokens are judged withdrawn; with none, it retries.
func (r *CompanyReconciler) stopWithdrawnTokens(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (ctrl.Result, error) {
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil || existing == nil || (suspended(c) && dataStopped(existing)) {
		// Nothing runs, or a suspension stopped it and says so.
		return ctrl.Result{}, err
	}
	allowed, digestErr := r.operatorTokenDigest(ctx, c, class)
	// An operator token that cannot be read proves nothing withdrawn: only a token other than the
	// operator's is then, which the class withdrew whatever the operator's digest is.
	judge := func(tokens []crewletaiv1alpha1.TokenDigest) []crewletaiv1alpha1.TokenDigest {
		if digestErr == nil {
			return withdrawn(tokens, allowed)
		}
		return slices.DeleteFunc(slices.Clone(tokens), func(t crewletaiv1alpha1.TokenDigest) bool {
			return t.ID == render.TokenOperator
		})
	}
	record := c.Status.APITokens
	var result ctrl.Result
	switch ready := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady); {
	case suspended(c):
		// A SUSPENSION STOPS IT, whatever this pass did before: seat pods first, then the data pods.
		if result, err = r.stopSuspended(ctx, c, existing); err != nil {
			return result, errors.Join(digestErr, err)
		}
	case ready != nil && stoppedFor(ready.Reason):
		// This reconcile decided to stop it for another reason, which stopAsDecided acts on.
	default:
		inTemplate := judge(record.Template)
		if len(record.Template) == 0 && !value(record.TemplateWritten) {
			// A data StatefulSet with no record is one the operator cannot vouch
			// for, as after an upgrade from a release that kept none.
			inTemplate = []crewletaiv1alpha1.TokenDigest{{ID: "unrecorded"}}
		}
		if len(inTemplate) > 0 {
			result, err = r.stopWithdrawn(ctx, c, existing, inTemplate)
			return result, errors.Join(digestErr, err)
		}
	}
	if len(judge(record.Previous)) > 0 && !dataStopped(existing) {
		// Also while seat pods drain, when the data pods may have rolled onto a new template.
		err = r.deleteEarlierDataPods(ctx, c, existing)
	}
	return result, errors.Join(digestErr, err)
}

// stopSuspended stops a suspended Company's engine, its seat pods first, and says so in
// RuntimeReady: Suspending while they drain, which the reconcile looks at again, then Suspended.
func (r *CompanyReconciler) stopSuspended(
	ctx context.Context, c *crewletaiv1alpha1.Company, existing *appsv1.StatefulSet,
) (ctrl.Result, error) {
	stopped, err := r.stopEngine(ctx, c, existing)
	if err != nil {
		return ctrl.Result{}, err
	}
	ready := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
	switch {
	case !stopped:
		condition := suspendingCondition()
		condition.ObservedGeneration = c.Generation
		meta.SetStatusCondition(&c.Status.Conditions, condition)
		return ctrl.Result{RequeueAfter: drainPollInterval}, nil
	case ready == nil || ready.Reason != crewletaiv1alpha1.ReasonSuspended:
		condition := suspendedCondition("")
		condition.ObservedGeneration = c.Generation
		meta.SetStatusCondition(&c.Status.Conditions, condition)
	case ready.ObservedGeneration != c.Generation:
		// Said by an earlier pass, maybe of an older hold: said afresh for this generation, which Ready reads.
		condition := suspendedCondition("")
		condition.ObservedGeneration = c.Generation
		meta.SetStatusCondition(&c.Status.Conditions, condition)
	}
	return ctrl.Result{}, nil
}

// stoppedFor reports whether a RuntimeReady reason is one the engine is stopped for until it clears:
// an image too old for the class's token mode, or a record of earlier tokens that is full.
func stoppedFor(reason string) bool {
	return reason == crewletaiv1alpha1.ReasonAccessTokenModeUnsupported || reason == crewletaiv1alpha1.ReasonTokenRecordFull
}

// stopAsDecided stops the engine where this reconcile's RuntimeReady says it must not run (stoppedFor),
// its seat pods first, whatever the class; the reconcile looks again while they drain.
func (r *CompanyReconciler) stopAsDecided(ctx context.Context, c *crewletaiv1alpha1.Company) (ctrl.Result, error) {
	ready := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady)
	if ready == nil || !stoppedFor(ready.Reason) {
		return ctrl.Result{}, nil
	}
	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil || dataStopped(existing) {
		return ctrl.Result{}, err
	}
	return r.stopFor(ctx, c, existing)
}

// stopFor stops the engine, its seat pods first, keeping the RuntimeReady condition this reconcile
// decided, which says why; the reconcile looks again while seat pods are left.
func (r *CompanyReconciler) stopFor(
	ctx context.Context, c *crewletaiv1alpha1.Company, existing *appsv1.StatefulSet,
) (ctrl.Result, error) {
	stopped, err := r.stopEngine(ctx, c, existing)
	if err != nil || stopped {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: drainPollInterval}, nil
}

// operatorTokenDigest is the SHA-256 of the operator's own token, as the
// operator keeps it now, or "" where it keeps none yet.
func (r *CompanyReconciler) operatorTokenDigest(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (string, error) {
	if render.AdminTokensForbidden(class) {
		// No token is the operator's to keep: every recorded one is withdrawn.
		return "", nil
	}
	key, ok := credentialsKey(c, class, r.OperatorNamespace, apiTokensSecretName(c))
	if !ok {
		return "", nil
	}
	secret := &corev1.Secret{}
	if err := r.APIReader.Get(ctx, key, secret); apierrors.IsNotFound(err) {
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("reading Secret %s: %w", key, err)
	}
	token := secret.Data[render.TokenOperator]
	if len(token) == 0 {
		return "", nil
	}
	sum := sha256.Sum256(token)
	return hex.EncodeToString(sum[:]), nil
}

// stopWithdrawn stops an engine whose template still admits a token its class
// withdrew, its seat pods first, and records why.
func (r *CompanyReconciler) stopWithdrawn(
	ctx context.Context, c *crewletaiv1alpha1.Company, existing *appsv1.StatefulSet, tokens []crewletaiv1alpha1.TokenDigest,
) (ctrl.Result, error) {
	stopped, err := r.stopEngine(ctx, c, existing)
	if err != nil {
		return ctrl.Result{}, err
	}
	state, result := "is stopped", ctrl.Result{}
	if !stopped {
		state, result = "stops, its seat pods first", ctrl.Result{RequeueAfter: drainPollInterval}
	}
	ids := make([]string, 0, len(tokens))
	for _, t := range tokens {
		ids = append(ids, t.ID)
	}
	condition := runtimeCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonAccessTokenWithdrawn, fmt.Sprintf(
		"Its class publishes no access token, and the crewlet.yaml in the data pods' template still admits a token it "+
			"withdrew (%s); the operator cannot write one without it while %s, so the engine %s until it can.",
		strings.Join(ids, ", "), whyNotWritten(c), state))
	condition.ObservedGeneration = c.Generation
	meta.SetStatusCondition(&c.Status.Conditions, condition)
	return result, nil
}

// whyNotWritten says what kept this reconcile from writing the data pods a
// crewlet.yaml, from the conditions it decided.
func whyNotWritten(c *crewletaiv1alpha1.Company) string {
	if got := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionAccepted); got != nil &&
		got.Status == metav1.ConditionFalse {
		return fmt.Sprintf("%s is False (%s: %s)", crewletaiv1alpha1.ConditionAccepted, got.Reason,
			strings.TrimSuffix(got.Message, "."))
	}
	if got := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady); got != nil &&
		got.Reason != crewletaiv1alpha1.ReasonAccessTokenWithdrawn {
		return fmt.Sprintf("%s (%s)", got.Reason, strings.TrimSuffix(got.Message, "."))
	}
	return "the data pods' crewlet.yaml was not written"
}

// deleteEarlierDataPods deletes the data pods on an earlier revision, whose crewlet.yaml may admit a
// withdrawn token; the StatefulSet makes them again on the current one, once it has seen it. The
// StatefulSet is read live, so a stale cached revision never takes a pod already on the current one.
func (r *CompanyReconciler) deleteEarlierDataPods(
	ctx context.Context, c *crewletaiv1alpha1.Company, cached *appsv1.StatefulSet,
) error {
	sts := &appsv1.StatefulSet{}
	if err := r.APIReader.Get(ctx, client.ObjectKeyFromObject(cached), sts); err != nil {
		return client.IgnoreNotFound(err)
	}
	current := sts.Status.UpdateRevision
	if current == "" || sts.Status.ObservedGeneration < sts.Generation {
		return nil
	}
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(sts.Namespace), client.MatchingLabels(selectorFor(c, componentData))); err != nil {
		return fmt.Errorf("listing the data pods of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Labels[appsv1.ControllerRevisionHashLabelKey] == current || !pod.DeletionTimestamp.IsZero() {
			continue
		}
		// A delete, not an eviction: it bypasses the data pods' PodDisruptionBudget, which with one
		// data replica would refuse every eviction and keep the withdrawn token admitted.
		uid := pod.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, pod, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting data pod %s/%s: %w", pod.Namespace, pod.Name, err)
		}
	}
	return nil
}
