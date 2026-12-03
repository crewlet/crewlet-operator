package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilversion "k8s.io/apimachinery/pkg/util/version"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// minDigestTokenVersion is the first engine release that admits an API token
// by its SHA-256 (api.auth.tokens[].token_sha256), which a class that
// publishes no access token gives the engine in place of the operator's token.
var minDigestTokenVersion = utilversion.MustParseSemantic("v1.1.0")

// tokenMode reports whether the engine runs with a published access token, and why not as its class says:
// None on an image tagged older than minDigestTokenVersion keeps the mode the template runs
// (status.apiTokens). A tag that is no version is taken as able. The one place the mode is decided.
func tokenMode(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (bool, *imageRefusal) {
	if render.PublishesAccessToken(class) {
		return true, nil
	}
	image := requestedImage(c, class)
	version := semver(tagOf(image))
	if version == nil || !version.LessThan(minDigestTokenVersion) {
		return false, nil
	}
	keeps := slices.ContainsFunc(c.Status.APITokens.Template, func(t crewletaiv1alpha1.TokenDigest) bool {
		return t.ID == render.TokenAccess
	})
	message := fmt.Sprintf("EngineClass %s publishes no access token, and the engine image %s is older than %s, the first "+
		"engine release that admits a token by its SHA-256. Run %s or later.", class.Name, image, minDigestTokenVersion, minDigestTokenVersion)
	if keeps {
		message += " The engine keeps its access token, which stays published, until then."
	} else {
		message += " The data pods are not given a crewlet.yaml until then."
	}
	return keeps, &imageRefusal{reason: crewletaiv1alpha1.ReasonAccessTokenModeUnsupported, message: message}
}

// effectiveClass is the class with the access token mode tokenMode decides.
func effectiveClass(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) *crewletaiv1alpha1.EngineClass {
	if class == nil {
		return nil
	}
	publishes, _ := tokenMode(c, class)
	if publishes == render.PublishesAccessToken(class) {
		return class
	}
	kept := class.DeepCopy()
	kept.Spec.AccessToken = crewletaiv1alpha1.AccessTokenPublish
	return kept
}

// requestedImage is the engine image a Company asks for: the class's, with
// the tag replaced by spec.runtime.version where the class allows it.
func requestedImage(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) string {
	image := class.Spec.Engine.Image
	if version := c.Spec.Runtime.Version; version != "" {
		if a := class.Spec.Engine.AllowVersionOverride; a != nil && *a {
			image = withTag(image, version)
		}
	}
	return image
}

// credentialsKey is where the Secret of the operator's credentials of the name given is kept under a class
// (effectiveClass): beside the engine, or under None in the operator's own namespace; false where that is
// not known. The resolver that reads these Secrets and the reconciler that places them both ask here.
func credentialsKey(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, operatorNamespace, name string,
) (types.NamespacedName, bool) {
	if render.PublishesAccessToken(class) {
		return types.NamespacedName{Namespace: engineNamespace(c), Name: name}, true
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
		ours := controlledBy(secret, c)
		if key.Namespace != engineNamespace(c) {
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

// recordAPITokens records in status.apiTokens the tokens of the crewlet.yaml
// just written into the data pods' template, keeping those of the earlier one
// while a data pod may still run it.
func recordAPITokens(c *crewletaiv1alpha1.Company, sts *appsv1ac.StatefulSetApplyConfiguration, template []crewletaiv1alpha1.TokenDigest) {
	before := c.Status.APITokens
	next := crewletaiv1alpha1.APITokensStatus{Template: template}
	if !rolledOnto(sts) {
		for _, t := range slices.Concat(before.Previous, before.Template) {
			if !slices.Contains(template, t) && !slices.Contains(next.Previous, t) {
				next.Previous = append(next.Previous, t)
			}
		}
	}
	c.Status.APITokens = next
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

// keepWithdrawn holds a class that publishes no access token to that on every reconcile path: nothing of the
// operator's beside the engine, no apiAccessSecretRef, and no data pod admitting a withdrawn token, decided
// from status.apiTokens alone. It runs last, after whatever this reconcile wrote.
func (r *CompanyReconciler) keepWithdrawn(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (ctrl.Result, error) {
	class = effectiveClass(c, class)
	if class == nil || render.PublishesAccessToken(class) {
		return ctrl.Result{}, nil
	}
	if err := r.clearUnusedCredentials(ctx, c, class); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.deleteControlledIn(ctx, c, secretGVK, c.Namespace, apiAccessSecretName(c)); err != nil {
		return ctrl.Result{}, err
	}
	c.Status.APIAccessSecretRef = crewletaiv1alpha1.SecretReference{}

	existing, err := r.existingStatefulSet(ctx, c)
	if err != nil || existing == nil || suspended(c) {
		// Nothing runs, or suspending stops it and says so.
		return ctrl.Result{}, err
	}
	allowed, err := r.operatorTokenDigest(ctx, c, class)
	if err != nil {
		return ctrl.Result{}, err
	}
	record := c.Status.APITokens
	inTemplate := withdrawn(record.Template, allowed)
	if len(record.Template) == 0 {
		// A data StatefulSet with no record is one the operator cannot vouch
		// for, as after an upgrade from a release that kept none.
		inTemplate = []crewletaiv1alpha1.TokenDigest{{ID: "unrecorded"}}
	}
	if len(inTemplate) > 0 {
		return r.stopWithdrawn(ctx, c, existing, inTemplate)
	}
	if len(withdrawn(record.Previous, allowed)) > 0 {
		return ctrl.Result{}, r.deleteEarlierDataPods(ctx, c, existing)
	}
	return ctrl.Result{}, nil
}

// operatorTokenDigest is the SHA-256 of the operator's own token, as the
// operator keeps it now, or "" where it keeps none yet.
func (r *CompanyReconciler) operatorTokenDigest(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (string, error) {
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
	for _, t := range []string{crewletaiv1alpha1.ConditionAccepted, crewletaiv1alpha1.ConditionNamespacesReady} {
		if got := meta.FindStatusCondition(c.Status.Conditions, t); got != nil && got.Status == metav1.ConditionFalse {
			return fmt.Sprintf("%s is False (%s: %s)", t, got.Reason, strings.TrimSuffix(got.Message, "."))
		}
	}
	if got := meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionRuntimeReady); got != nil &&
		got.Reason != crewletaiv1alpha1.ReasonAccessTokenWithdrawn {
		return fmt.Sprintf("%s (%s)", got.Reason, strings.TrimSuffix(got.Message, "."))
	}
	return "the data pods' crewlet.yaml was not written"
}

// deleteEarlierDataPods deletes the data pods on an earlier revision, whose crewlet.yaml may admit a
// withdrawn token; the StatefulSet makes them again on the current one, once it has seen it.
func (r *CompanyReconciler) deleteEarlierDataPods(
	ctx context.Context, c *crewletaiv1alpha1.Company, sts *appsv1.StatefulSet,
) error {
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
		uid := pod.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, pod, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting data pod %s/%s: %w", pod.Namespace, pod.Name, err)
		}
	}
	return nil
}
