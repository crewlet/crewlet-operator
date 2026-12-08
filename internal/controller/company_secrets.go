package controller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/vault"
)

// The keyring Secret holds one key per keyring key, named by the key's id,
// whose value is the key's material in the form Crewlet's `material` field
// takes: base64 of 32 random bytes, as `crewlet secrets keygen` prints it.
// Which key seals new writes is not secret and is not a key of the Secret,
// so it is an annotation; the data then holds key ids only, which is what
// render.Keyring expects.
const (
	// KeyringActiveKeyAnnotation names the keyring key that seals new
	// writes.
	KeyringActiveKeyAnnotation = "crewlet.ai/active-key-id"
	// keyringKeyID is the id of the key a new keyring is created with:
	// Crewlet's own default (`crewlet secrets keygen`). It is stamped into
	// every envelope the key seals, so it never changes once used.
	keyringKeyID = "key-1"
	// keyringKeyBytes is the size of an AES-256 key.
	keyringKeyBytes = 32
	// apiTokenBytes is the entropy of each API token: as much as an AES-256
	// key, because a token opens the company's configuration and secret
	// store.
	apiTokenBytes = 32
	// minAPITokenLength is the shortest token the pods are started with: the
	// length of apiTokenBytes in unpadded base64url, the form the operator
	// generates. A platform that supplies the tokens Secret may use base64 or
	// hex instead, but nothing shorter than what the operator would have
	// generated.
	minAPITokenLength = 43
)

// apiTokenAlphabet is what a token may hold: the base64 and base64url
// alphabets, which hex is part of. The token is written into the engine's
// crewlet.yaml as it is, where a '$' would start a ${NAME} the engine
// expands, and a trailing newline (a Secret made with --from-file) would be
// part of a token no consumer sends.
var apiTokenAlphabet = regexp.MustCompile(`^[A-Za-z0-9_+/=-]*$`)

// The keys of the bootstrap Secret beyond configFile that hold the values
// the engine's environment reads from it.
const (
	platformKeyOTLPHeaders = "otlpHeaders"
	// platformKeyEnvPrefix is followed by the name of a class env variable
	// whose value comes from a Secret. Variable names hold only letters,
	// digits and '_', so the key is always a valid Secret key.
	platformKeyEnvPrefix = "env."
	// companyKeyEnvPrefix is followed by the name of a runtime.env variable
	// of the Company whose value comes from a Secret, copied for an engine
	// that runs outside the Company's namespace (readCompanyEnv).
	companyKeyEnvPrefix = "companyEnv."
)

// held is why the data pods are held back: RuntimeReady's reason and
// message.
type held struct {
	reason, message string
}

// ensureKeyring returns the company's keyring Secret, creating it with one
// fresh key if it does not exist and the company has no data yet.
//
// A keyring is generated once and never rewritten: every value the engine
// has sealed (its secret store, its configuration revisions) opens only
// with the keys it was sealed under, so a regenerated keyring loses them all.
// That is also why a keyring that disappears while the company's data does
// not is never generated again: the pods would roll onto keys that cannot
// open what is on the volumes. The pods are held back instead, until the
// Secret is restored or the data discarded.
//
// A class keeping keyrings in Vault gets each key from Vault already wrapped
// (wrappedKeyring), so the Secret holds ciphertext alone and the operator
// never sees a key.
func (r *CompanyReconciler) ensureKeyring(
	ctx context.Context, c *crewletaiv1alpha1.Company, inVault *render.VaultKeyring,
) (*corev1.Secret, *held, error) {
	return r.ensureGenerated(ctx, c, keyringSecretName(c), componentKeyring, func() (*corev1.Secret, *held, error) {
		if h, err := r.dataExists(ctx, c); h != nil || err != nil {
			return nil, h, err
		}
		if inVault != nil {
			return r.wrappedKeyring(ctx, c, inVault)
		}
		key := make([]byte, keyringKeyBytes)
		if _, err := rand.Read(key); err != nil {
			return nil, nil, fmt.Errorf("generating a keyring key: %w", err)
		}
		return &corev1.Secret{
			Annotations: map[string]string{KeyringActiveKeyAnnotation: keyringKeyID},
			Data:        map[string][]byte{keyringKeyID: []byte(base64.StdEncoding.EncodeToString(key))},
		}, nil, nil
	})
}

// wrappedKeyring is a new keyring Secret of one key, a data key Vault wraps
// under the company's transit key, asked as the operator's own role. A Vault
// that refuses or does not answer holds the pods with KeyringUnavailable, and
// the company is asked about again after its backoff (vaultBackoff).
func (r *CompanyReconciler) wrappedKeyring(
	ctx context.Context, c *crewletaiv1alpha1.Company, v *render.VaultKeyring,
) (*corev1.Secret, *held, error) {
	wrapped, err := vault.WrappedKeys(ctx, &vault.Target{
		Address: v.Address, CABundle: v.CABundle, AuthMount: v.AuthMount, Role: v.OperatorRole,
		TokenFile: r.VaultTokenFile, TransitMount: v.TransitMount, TransitKey: v.TransitKey,
	}, []string{keyringKeyID})
	if err != nil {
		return nil, &held{
			reason: crewletaiv1alpha1.ReasonKeyringUnavailable,
			message: fmt.Sprintf("The company's keyring could not be obtained from Vault: %v. The operator retries; the engine is not "+
				"started without it.", err),
		}, nil
	}
	r.vaultBackoff().forget(c.UID)
	return &corev1.Secret{
		Annotations: map[string]string{KeyringActiveKeyAnnotation: keyringKeyID},
		Data:        map[string][]byte{keyringKeyID: []byte(wrapped[keyringKeyID])},
	}, nil, nil
}

// keyringRetry is when a company held for its keyring asks Vault again:
// nothing the operator watches says Vault answers again, so the reconcile
// requeues itself, each time twice as late (vaultBackoff).
func (r *CompanyReconciler) keyringRetry(c *crewletaiv1alpha1.Company, h *held) ctrl.Result {
	if h == nil || h.reason != crewletaiv1alpha1.ReasonKeyringUnavailable {
		return ctrl.Result{}
	}
	return ctrl.Result{RequeueAfter: r.vaultBackoff().next(c.UID)}
}

// A company waiting on Vault asks again after vaultRetryFirst, doubling to
// vaultRetryMost: a blip clears within seconds, and an outage costs each
// waiting company one login every five minutes.
const (
	vaultRetryFirst = 5 * time.Second
	vaultRetryMost  = 5 * time.Minute
)

// vaultRetries is each waiting company's next delay, by UID. It lives in the
// manager's memory: a restart starts every company at vaultRetryFirst again.
type vaultRetries struct {
	mu    sync.Mutex
	delay map[types.UID]time.Duration
}

// next is how long company waits now, doubling the wait after it.
func (v *vaultRetries) next(company types.UID) time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	d := cmp.Or(v.delay[company], vaultRetryFirst)
	v.delay[company] = min(2*d, vaultRetryMost)
	return d
}

// forget ends company's wait: Vault answered.
func (v *vaultRetries) forget(company types.UID) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.delay, company)
}

// dataExists reports, as the hold it puts on the pods, that the company has
// a data StatefulSet or data volume claims, which a new keyring could not
// open. It reads the API server, not the cache: a cache that has not seen a
// claim yet must not cost the data on it. A claim being deleted does not
// count; its data goes with it.
func (r *CompanyReconciler) dataExists(ctx context.Context, c *crewletaiv1alpha1.Company) (*held, error) {
	var found []string
	sts := &appsv1.StatefulSet{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: engineNamespace(c), Name: dataStatefulSetName(c)}, sts)
	switch {
	case err == nil:
		found = append(found, "StatefulSet "+sts.Name)
	case !apierrors.IsNotFound(err):
		return nil, fmt.Errorf("reading StatefulSet %s/%s: %w", engineNamespace(c), dataStatefulSetName(c), err)
	}
	claims, err := r.dataClaims(ctx, c)
	if err != nil {
		return nil, err
	}
	for i := range claims {
		if claims[i].DeletionTimestamp.IsZero() {
			found = append(found, "PersistentVolumeClaim "+claims[i].Name)
		}
	}
	if len(found) == 0 {
		return nil, nil
	}
	return &held{
		reason: crewletaiv1alpha1.ReasonKeyringMissing,
		message: fmt.Sprintf("The keyring Secret %s/%s does not exist, and the company's data does (%s): a new keyring could not open "+
			"the secrets sealed on it, so none is generated. Restore the Secret from a backup, with its %s annotation. To discard "+
			"the data instead, delete the data volume claims first; the operator then generates a new keyring.",
			engineNamespace(c), keyringSecretName(c), strings.Join(found, ", "), KeyringActiveKeyAnnotation),
	}, nil
}

// dataClaims lists a Company's data volume claims from the API server.
func (r *CompanyReconciler) dataClaims(ctx context.Context, c *crewletaiv1alpha1.Company) ([]corev1.PersistentVolumeClaim, error) {
	claims := &corev1.PersistentVolumeClaimList{}
	if err := r.APIReader.List(ctx, claims, client.InNamespace(engineNamespace(c)), client.MatchingLabels(selectorFor(c, componentData))); err != nil {
		return nil, fmt.Errorf("listing the data volume claims of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	return claims.Items, nil
}

// ensureAPITokens returns the company's API tokens Secret, creating it with
// fresh tokens if it does not exist: the operator's own, and the access token
// where the class publishes one. A token is never rewritten: the consumers of
// the access token hold a copy of it.
//
// Under a class that publishes no access token the Secret is the operator's
// alone, in its own namespace (credentialsKey).
func (r *CompanyReconciler) ensureAPITokens(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*corev1.Secret, *held, error) {
	key, ok := credentialsKey(c, class, r.OperatorNamespace, apiTokensSecretName(c))
	if !ok {
		return nil, credentialsNotPlaced(crewletaiv1alpha1.ReasonAPITokensInvalid), nil
	}
	return r.ensureGeneratedIn(ctx, c, key.Namespace, key.Name, componentAPI, func() (*corev1.Secret, *held, error) {
		data := map[string][]byte{}
		for _, id := range tokenIDs(class) {
			token, err := newAPIToken(id)
			if err != nil {
				return nil, nil, err
			}
			data[id] = token
		}
		return &corev1.Secret{Data: data}, nil, nil
	})
}

// ensureOperateCredential returns the company's operate credential Secret,
// creating it with a fresh credential if it does not exist. It is never
// rewritten: the data pods' crewlet.yaml holds the digest of the one it holds,
// and a platform may supply it from its own store instead (ensureGenerated).
// Under a class that publishes no access token it is in the operator's own
// namespace (credentialsKey).
func (r *CompanyReconciler) ensureOperateCredential(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (*corev1.Secret, *held, error) {
	key, ok := credentialsKey(c, class, r.OperatorNamespace, operateSecretName(c))
	if !ok {
		return nil, credentialsNotPlaced(crewletaiv1alpha1.ReasonOperateCredentialInvalid), nil
	}
	return r.ensureGeneratedIn(ctx, c, key.Namespace, key.Name, componentOperate, func() (*corev1.Secret, *held, error) {
		credential := make([]byte, apiTokenBytes)
		if _, err := rand.Read(credential); err != nil {
			return nil, nil, fmt.Errorf("generating the operate credential: %w", err)
		}
		return &corev1.Secret{
			Data: map[string][]byte{crewletaiv1alpha1.OperateCredentialKey: []byte(base64.RawURLEncoding.EncodeToString(credential))},
		}, nil, nil
	})
}

// checkOperateCredential holds the pods back on an operate credential Secret
// the platform supplies that lacks the credential, holds one too short to
// guard the operate routes, or holds one of the engine's API tokens, which
// Crewlet refuses to start on: that token would open the operate routes too.
func checkOperateCredential(operate, tokens *corev1.Secret) *held {
	key := crewletaiv1alpha1.OperateCredentialKey
	credential := operate.Data[key]
	var problem string
	switch {
	case len(credential) == 0:
		problem = "it has no key " + key
	case !apiTokenAlphabet.Match(credential):
		problem = "its credential holds characters outside base64 and base64url"
	case len(credential) < minAPITokenLength:
		problem = fmt.Sprintf("its credential is %d characters long", len(credential))
	default:
		for _, id := range []string{render.TokenOperator, render.TokenAccess} {
			if bytes.Equal(credential, tokens.Data[id]) {
				problem = fmt.Sprintf("its credential is the engine's %s API token, in Secret %s", id, tokens.Name)
			}
		}
	}
	if problem == "" {
		return nil
	}
	return &held{
		reason: crewletaiv1alpha1.ReasonOperateCredentialInvalid,
		message: fmt.Sprintf("Secret %s/%s does not hold an operate credential the engine can be granted: %s. Its key %s must "+
			"be at least %d characters of base64, base64url or hex, as long as %d random bytes in unpadded base64url, and none "+
			"of the engine's API tokens; or delete the Secret to have the operator generate it.",
			operate.Namespace, operate.Name, problem, key, minAPITokenLength, apiTokenBytes),
	}
}

// tokenIDs are the ids of the API tokens a class's companies' engines hold.
func tokenIDs(class *crewletaiv1alpha1.EngineClass) []string {
	if render.PublishesAccessToken(class) {
		return []string{render.TokenOperator, render.TokenAccess}
	}
	return []string{render.TokenOperator}
}

// newAPIToken is a fresh API token: apiTokenBytes random bytes in unpadded
// base64url.
func newAPIToken(id string) ([]byte, error) {
	token := make([]byte, apiTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return nil, fmt.Errorf("generating the %s API token: %w", id, err)
	}
	return []byte(base64.RawURLEncoding.EncodeToString(token)), nil
}

// ensureGenerated returns the Secret of the name given, creating it from
// generate when it does not exist, and never changes the data of a Secret
// that does. generate may refuse, with the hold it puts on the pods.
//
// An existing Secret that no one controls is adopted: it is what a Retain
// deletion of an earlier Company of this name kept, and the company's data
// volumes need it. One that another object controls is used as it is,
// which lets a platform supply the Secret from its own store (an
// ExternalSecret, for example) instead of having the operator generate it.
//
// The exception is a Secret an earlier Company of this name still controls:
// one deleted with deletionPolicy Delete, whose objects the garbage
// collector has not removed yet, as happens when a platform deletes a tenant
// and provisions it again at once. That Secret is about to be deleted, and
// pods started on it would roll onto a regenerated one as soon as it is, so
// the pods wait for it to go; its deletion requeues the Company.
func (r *CompanyReconciler) ensureGenerated(
	ctx context.Context, c *crewletaiv1alpha1.Company, name, component string,
	generate func() (*corev1.Secret, *held, error),
) (*corev1.Secret, *held, error) {
	return r.ensureGeneratedIn(ctx, c, engineNamespace(c), name, component, generate)
}

// ensureGeneratedIn is ensureGenerated in the namespace given: beside the
// engine, or the operator's own, whose Secrets carry the Company's labels and
// no owner reference.
func (r *CompanyReconciler) ensureGeneratedIn(
	ctx context.Context, c *crewletaiv1alpha1.Company, namespace, name, component string,
	generate func() (*corev1.Secret, *held, error),
) (*corev1.Secret, *held, error) {
	operators := namespace != engineNamespace(c)
	labels := labelsFor(c, component)
	if operators {
		labels = operatorSecretLabels(c, component)
	}
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, secret)
	if err == nil && operators && madeForCompany(secret, c) && secret.Labels[crewletaiv1alpha1.CompanyUIDLabel] != string(c.UID) {
		// AN EARLIER COMPANY OF THIS NAME LEFT IT, its finalizer removed
		// by force: nothing collects a Secret in the operator's namespace,
		// and its credentials are not this Company's to take over.
		uid := secret.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, secret, client.Preconditions{UID: &uid})); err != nil {
			return nil, nil, fmt.Errorf("deleting Secret %s/%s of an earlier Company: %w", namespace, name, err)
		}
		err = apierrors.NewNotFound(corev1.Resource("secrets"), name)
	}
	switch {
	case apierrors.IsNotFound(err):
		secret, h, err := generate()
		if h != nil || err != nil {
			return nil, h, err
		}
		secret.Namespace, secret.Name = namespace, name
		secret.Labels = labels
		secret.Type = corev1.SecretTypeOpaque
		if err := setController(c, secret, r.Scheme()); err != nil {
			return nil, nil, fmt.Errorf("owning Secret %s/%s: %w", namespace, name, err)
		}
		// Create, never apply: a create fails if the Secret appeared in the
		// meantime, where an apply would overwrite it.
		if err := r.Create(ctx, secret, client.FieldOwner(FieldOwner)); err != nil {
			return nil, nil, fmt.Errorf("creating Secret %s/%s: %w", namespace, name, err)
		}
		return secret, nil, nil
	case err != nil:
		return nil, nil, fmt.Errorf("reading Secret %s/%s: %w", namespace, name, err)
	}

	if operators || (runsElsewhere(c) && controlledBy(secret, c)) {
		return secret, nil, nil
	}
	if owner := metav1.GetControllerOf(secret); owner != nil {
		if isPreviousCompany(owner, c) {
			return nil, &held{
				reason: crewletaiv1alpha1.ReasonPreviousCompanyObjects,
				message: fmt.Sprintf("Secret %s/%s belongs to an earlier Company %s, which was deleted; the garbage collector "+
					"deletes it, and the pods wait until it has.", namespace, name, c.Name),
			}, nil
		}
		return secret, nil, nil
	}
	base := secret.DeepCopy()
	if err := setController(c, secret, r.Scheme()); err != nil {
		return nil, nil, fmt.Errorf("adopting Secret %s/%s: %w", namespace, name, err)
	}
	if secret.Labels == nil {
		secret.Labels = map[string]string{}
	}
	maps.Copy(secret.Labels, labels)
	// The patch carries the metadata only; the optimistic lock makes it fail
	// rather than apply to a Secret someone changed since it was read.
	patch := client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
	if err := r.Patch(ctx, secret, patch, client.FieldOwner(FieldOwner)); err != nil {
		return nil, nil, fmt.Errorf("adopting Secret %s/%s: %w", namespace, name, err)
	}
	return secret, nil, nil
}

// isPreviousCompany reports whether an owner reference names an earlier
// Company of the same name as c: one that was deleted, since names are
// unique among the objects that exist.
func isPreviousCompany(owner *metav1.OwnerReference, c *crewletaiv1alpha1.Company) bool {
	gv, err := schema.ParseGroupVersion(owner.APIVersion)
	return err == nil && gv.Group == crewletaiv1alpha1.GroupVersion.Group && owner.Kind == "Company" &&
		owner.Name == c.Name && owner.UID != c.UID
}

// checkTokens holds the pods back on a tokens Secret the platform supplies
// (see ensureGenerated) that lacks a token or holds one too short to guard
// the engine: the pods could not start without a token, consumers must not
// be handed an empty one, and a short one opens the company's configuration
// and secret store to whoever guesses it. The operator never rewrites the
// Secret, since the consumers of the access token hold a copy of it.
func checkTokens(tokens *corev1.Secret, class *crewletaiv1alpha1.EngineClass) *held {
	var problems []string
	for _, id := range tokenIDs(class) {
		switch token := tokens.Data[id]; {
		case len(token) == 0:
			problems = append(problems, "it has no key "+id)
		case !apiTokenAlphabet.Match(token):
			problems = append(problems, fmt.Sprintf("its %s token holds characters outside base64 and base64url", id))
		case len(token) < minAPITokenLength:
			problems = append(problems, fmt.Sprintf("its %s token is %d characters long", id, len(token)))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return &held{
		reason: crewletaiv1alpha1.ReasonAPITokensInvalid,
		message: fmt.Sprintf("Secret %s/%s does not hold the engine's API tokens: %s. Each of %s must be at least %d "+
			"characters of base64, base64url or hex, as long as %d random bytes in unpadded base64url (`openssl rand -base64 32` "+
			"prints one); or delete the Secret to have the operator generate it.",
			tokens.Namespace, tokens.Name, strings.Join(problems, "; "), strings.Join(tokenIDs(class), " and "),
			minAPITokenLength, apiTokenBytes),
	}
}

// keyringOf reads the keys a keyring Secret holds. render.Bootstrap refuses
// a keyring the engine could not use (render.ErrKeyringInvalid), which is
// reported as KeyringInvalid.
func keyringOf(secret *corev1.Secret, inVault *render.VaultKeyring) render.Keyring {
	keys := make(map[string]string, len(secret.Data))
	for id, material := range secret.Data {
		keys[id] = string(material)
	}
	return render.Keyring{ActiveKeyID: secret.Annotations[KeyringActiveKeyAnnotation], Keys: keys, Vault: inVault}
}

// tokensOf reads the API tokens a tokens Secret holds. render.Bootstrap gives
// the engine the access token only where the class publishes one.
func tokensOf(secret *corev1.Secret) render.APITokens {
	return render.APITokens{
		Operator: string(secret.Data[render.TokenOperator]),
		Access:   string(secret.Data[render.TokenAccess]),
	}
}

// operateCredentialOf reads the credential an operate credential Secret
// holds: empty for none, where the class grants no operate route.
func operateCredentialOf(secret *corev1.Secret) string {
	if secret == nil {
		return ""
	}
	return string(secret.Data[crewletaiv1alpha1.OperateCredentialKey])
}

// applyAPIAccess writes the Secret the Company's status.apiAccessSecretRef
// names: the access token and the API's in-cluster URL, for the company's
// consumers. It is a copy rather than a reference to the tokens Secret so
// that a consumer can be allowed to read it without the operator's own
// token: both Secrets are in the Company's namespace, so that holds only
// for a consumer granted read on this one by resourceNames.
func (r *CompanyReconciler) applyAPIAccess(ctx context.Context, c *crewletaiv1alpha1.Company, tokens *corev1.Secret) error {
	secret := corev1ac.Secret(apiAccessSecretName(c), c.Namespace).
		WithLabels(labelsFor(c, componentAPI)).
		WithOwnerReferences(ownerReference(c)).
		WithType(corev1.SecretTypeOpaque).
		WithData(map[string][]byte{
			crewletaiv1alpha1.APIAccessTokenKey: tokens.Data[render.TokenAccess],
			crewletaiv1alpha1.APIAccessURLKey:   []byte(apiURL(c)),
		})
	return r.apply(ctx, c, secretGVK, apiAccessSecretName(c), secret)
}

// platformValue is one value the engine's pods are given from a Secret the
// EngineClass references in the platform's namespace.
type platformValue struct {
	// key is the key of the bootstrap Secret that holds it.
	key string
	// from is the Secret key it is copied from.
	from crewletaiv1alpha1.NamespacedSecretKeyReference
	// field is the class field that references it, for messages.
	field string
}

// platformValues lists what a class gives each of its companies' engines
// from the platform's Secrets: the telemetry headers and the env values that
// come from Secrets, except a variable the Company's own
// runtime.env replaces. They are copied rather than referenced because a pod
// reads Secrets from its own namespace only. The copy is the tenant's to
// read: whatever reaches an engine pod reaches code the tenant runs there.
func platformValues(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) []platformValue {
	var values []platformValue
	if ref := class.Spec.Telemetry.HeadersSecretRef; ref.Name != "" {
		values = append(values, platformValue{key: platformKeyOTLPHeaders, from: ref, field: "spec.telemetry.headersSecretRef"})
	}
	for _, env := range class.Spec.PodTemplate.Spec.Env {
		if env.ValueFrom.SecretKeyRef.Name == "" || overridden(c, env.Name) {
			continue
		}
		values = append(values, platformValue{
			key:   platformKeyEnvPrefix + env.Name,
			from:  env.ValueFrom.SecretKeyRef,
			field: fmt.Sprintf("spec.podTemplate.spec.env[name=%s]", env.Name),
		})
	}
	return values
}

// overridden reports whether the Company's runtime.env replaces the class's
// variable of that name.
func overridden(c *crewletaiv1alpha1.Company, name string) bool {
	return slices.ContainsFunc(c.Spec.Runtime.Env, func(e crewletaiv1alpha1.EnvVar) bool { return e.Name == name })
}

// readPlatformValues reads the values the class gives each of its companies'
// engines from the platform's Secrets, keyed as platformValue.key: the
// bootstrap Secret holds them, so the pods never read the platform's
// namespace. It returns what it could not read; the caller holds the pods
// back then, rather than start them with a value missing.
func (r *CompanyReconciler) readPlatformValues(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (data map[string][]byte, missing []string, err error) {
	data = map[string][]byte{}
	sources := map[types.NamespacedName]*corev1.Secret{}
	for _, v := range platformValues(c, class) {
		at := types.NamespacedName{Namespace: v.from.Namespace, Name: v.from.Name}
		source, read := sources[at]
		if !read {
			source = &corev1.Secret{}
			if err := r.APIReader.Get(ctx, at, source); apierrors.IsNotFound(err) {
				source = nil
			} else if err != nil {
				return nil, nil, fmt.Errorf("reading Secret %s, which EngineClass %s references: %w", at, class.Name, err)
			}
			sources[at] = source
		}
		if source == nil {
			missing = append(missing, fmt.Sprintf("Secret %s (EngineClass %s, %s) does not exist", at, class.Name, v.field))
			continue
		}
		value, ok := source.Data[v.from.Key]
		if !ok {
			missing = append(missing, fmt.Sprintf("Secret %s (EngineClass %s, %s) has no key %s", at, class.Name, v.field, v.from.Key))
			continue
		}
		data[v.key] = value
	}
	// Two keys of one missing Secret say the same thing twice.
	return data, slices.Compact(missing), nil
}

// readCompanyEnv reads the values the Company's runtime.env takes from its
// own Secrets, keyed companyKeyEnvPrefix and the variable's name, for an
// engine in the workload namespace: a pod reads Secrets of its own namespace
// only, so the bootstrap Secret carries them there, as it carries the
// class's (readPlatformValues). An engine in the Company's namespace
// references them where they are, and gets none.
func (r *CompanyReconciler) readCompanyEnv(
	ctx context.Context, c *crewletaiv1alpha1.Company,
) (data map[string][]byte, missing []string, err error) {
	data = map[string][]byte{}
	if !runsElsewhere(c) {
		return data, nil, nil
	}
	for _, v := range c.Spec.Runtime.Env {
		ref := v.ValueFrom.SecretKeyRef
		if v.Value != nil || ref.Name == "" {
			continue
		}
		at := types.NamespacedName{Namespace: c.Namespace, Name: ref.Name}
		source := &corev1.Secret{}
		if err := r.APIReader.Get(ctx, at, source); apierrors.IsNotFound(err) {
			missing = append(missing, fmt.Sprintf("Secret %s (spec.runtime.env[name=%s]) does not exist", at, v.Name))
			continue
		} else if err != nil {
			return nil, nil, fmt.Errorf("reading Secret %s, which spec.runtime.env references: %w", at, err)
		}
		value, ok := source.Data[ref.Key]
		if !ok {
			missing = append(missing, fmt.Sprintf("Secret %s (spec.runtime.env[name=%s]) has no key %s", at, v.Name, ref.Key))
			continue
		}
		data[companyKeyEnvPrefix+v.Name] = value
	}
	return data, missing, nil
}

// readObjectCredentials reads the keys the Company's
// spec.objects.credentialsSecretRef names, for its class's S3 bucket: nil
// when the class keeps files elsewhere or the Company names no Secret, which
// leaves the engine to the pod's own identity. It returns what it could not
// read, and a hold for a key the engine would not read as it is; the caller
// holds the pods back on either.
//
// Both keys are written into the engine's crewlet.yaml as they are (see
// render.Bootstrap for why no credential is a reference to the pod's
// environment), and Crewlet replaces every ${NAME} in that file with a value
// of the pod's environment, so a key holding one would reach the bucket as
// another key. Crewlet has no escape for a reference, so the key cannot be
// written so that it reads as it is: the Secret has to change.
func (r *CompanyReconciler) readObjectCredentials(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (creds *render.S3Credentials, missing []string, hold *held, err error) {
	ref := c.Spec.Objects.CredentialsSecretRef
	if class.Spec.Objects.Backend != crewletaiv1alpha1.ObjectBackendS3 || ref.Name == "" {
		return nil, nil, nil, nil
	}
	at := types.NamespacedName{Namespace: c.Namespace, Name: ref.Name}
	secret := &corev1.Secret{}
	if err := r.APIReader.Get(ctx, at, secret); apierrors.IsNotFound(err) {
		return nil, []string{fmt.Sprintf("Secret %s (spec.objects.credentialsSecretRef) does not exist", at)}, nil, nil
	} else if err != nil {
		return nil, nil, nil, fmt.Errorf("reading Secret %s, which spec.objects.credentialsSecretRef names: %w", at, err)
	}
	var referring []string
	for _, key := range []string{crewletaiv1alpha1.S3AccessKeyIDKey, crewletaiv1alpha1.S3SecretAccessKeyKey} {
		switch value := secret.Data[key]; {
		case len(value) == 0:
			missing = append(missing, fmt.Sprintf("Secret %s (spec.objects.credentialsSecretRef) has no key %s", at, key))
		case render.HoldsReference(string(value)):
			referring = append(referring, key)
		}
	}
	if len(missing) > 0 {
		return nil, missing, nil, nil
	}
	if len(referring) > 0 {
		return nil, nil, &held{
			reason: crewletaiv1alpha1.ReasonObjectCredentialsInvalid,
			message: fmt.Sprintf("Secret %s (spec.objects.credentialsSecretRef) holds a ${NAME} reference in %s. The "+
				"operator writes the object store's keys into the engine's crewlet.yaml as they are, and Crewlet "+
				"replaces every ${NAME} there with a value of the pod's environment, so the engine would reach the "+
				"bucket with another key: issue a key without '${' followed by a name and '}'.",
				at, strings.Join(referring, " and ")),
		}, nil
	}
	return &render.S3Credentials{
		AccessKeyID:     string(secret.Data[crewletaiv1alpha1.S3AccessKeyIDKey]),
		SecretAccessKey: string(secret.Data[crewletaiv1alpha1.S3SecretAccessKeyKey]),
	}, nil, nil, nil
}

// readFounder reads the founder seed the Company's spec.founder names: nil
// for none, and what it could not read, which holds the pods back. The values
// are checked by render.Bootstrap, which the caller reports.
func (r *CompanyReconciler) readFounder(
	ctx context.Context, c *crewletaiv1alpha1.Company,
) (founder *render.FounderInvitation, missing []string, err error) {
	ref := c.Spec.Founder.InvitationSecretRef
	if ref.Name == "" {
		return nil, nil, nil
	}
	at := types.NamespacedName{Namespace: c.Namespace, Name: ref.Name}
	secret := &corev1.Secret{}
	if err := r.APIReader.Get(ctx, at, secret); apierrors.IsNotFound(err) {
		return nil, []string{fmt.Sprintf("Secret %s (spec.founder.invitationSecretRef) does not exist", at)}, nil
	} else if err != nil {
		return nil, nil, fmt.Errorf("reading Secret %s, which spec.founder.invitationSecretRef names: %w", at, err)
	}
	keys := []string{
		crewletaiv1alpha1.FounderEmailKey, crewletaiv1alpha1.FounderInvitationIDKey, crewletaiv1alpha1.FounderSecretKey,
	}
	for _, key := range keys {
		if len(secret.Data[key]) == 0 {
			missing = append(missing, fmt.Sprintf("Secret %s (spec.founder.invitationSecretRef) has no key %s", at, key))
		}
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	return &render.FounderInvitation{
		Seat:         c.Spec.Founder.Seat,
		Email:        string(secret.Data[crewletaiv1alpha1.FounderEmailKey]),
		InvitationID: string(secret.Data[crewletaiv1alpha1.FounderInvitationIDKey]),
		Secret:       string(secret.Data[crewletaiv1alpha1.FounderSecretKey]),
	}, nil, nil
}

// orphanKeyring removes the Company from the owners of its keyring Secret, so
// that the Secret outlives the Company with the data volumes a Retain
// deletion keeps. A keyring someone else controls is not the operator's to
// keep or drop.
func (r *CompanyReconciler) orphanKeyring(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	if runsElsewhere(c) {
		// The workload namespace's objects carry no owner reference, and a
		// Retain deletion keeps the namespace with the keyring in it.
		return nil
	}
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: engineNamespace(c), Name: keyringSecretName(c)}, secret)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the keyring Secret %s/%s: %w", engineNamespace(c), keyringSecretName(c), err)
	}
	if !controlledBy(secret, c) {
		return nil
	}
	base := secret.DeepCopy()
	secret.OwnerReferences = slices.DeleteFunc(secret.OwnerReferences, func(o metav1.OwnerReference) bool { return o.UID == c.UID })
	patch := client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
	if err := r.Patch(ctx, secret, patch, client.FieldOwner(FieldOwner)); err != nil {
		return fmt.Errorf("keeping the keyring Secret %s/%s: %w", engineNamespace(c), secret.Name, err)
	}
	return nil
}

// operatorSecretKey is where the operator keeps a Company's Secret of the
// name given in its own namespace: named for the Company's namespace too,
// which holds no dot.
func operatorSecretKey(c *crewletaiv1alpha1.Company, operatorNamespace, name string) types.NamespacedName {
	return types.NamespacedName{Namespace: operatorNamespace, Name: c.Namespace + "." + name}
}

// deleteOperatorSecret deletes the Secret of the name given that the operator
// keeps in its own namespace for the Company (operatorSecretKey), when it
// made it.
func (r *CompanyReconciler) deleteOperatorSecret(ctx context.Context, c *crewletaiv1alpha1.Company, name string) error {
	if r.OperatorNamespace == "" {
		return nil
	}
	key := operatorSecretKey(c, r.OperatorNamespace, name)
	secret := &corev1.Secret{}
	if err := r.APIReader.Get(ctx, key, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !madeForCompany(secret, c) {
		return nil
	}
	err := r.Delete(ctx, secret, client.Preconditions{UID: &secret.UID})
	if client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("deleting Secret %s: %w", key, err)
	}
	return nil
}

// deleteOperatorSecrets deletes every Secret the operator keeps in its own
// namespace for the Company, which no owner reference collects.
func (r *CompanyReconciler) deleteOperatorSecrets(ctx context.Context, c *crewletaiv1alpha1.Company) error {
	for _, name := range []string{apiTokensSecretName(c), operateSecretName(c)} {
		if err := r.deleteOperatorSecret(ctx, c, name); err != nil {
			return err
		}
	}
	return nil
}
