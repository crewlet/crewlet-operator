package controller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// A class's spec.boxService has each company's engine drive its boxes on the
// class's box service with a token of the company's own (ADR-0014). The
// operator holds the token in the Secret <company>-box-service beside the
// engine, which the document names and the secret sync pushes into the
// engine's store, and the token's digest in the company's account, a Secret
// in the service's namespace (internal/boxaccount). The account is written
// before the token Secret, so the service knows a token before any engine
// presents it.
const (
	// componentBoxService is the component of a Company's box service
	// token and account Secrets.
	componentBoxService = "box-service"

	// The token Secret's keys beside render.BoxServiceTokenKey, and its
	// annotations: the active token's id, and the token minted ahead of the
	// engine during a rotation with its id.
	boxServiceNextKey        = "next"
	boxServiceTokenIDAnno    = "crewlet.ai/token-id"
	boxServiceNextTokenIDAno = "crewlet.ai/next-token-id"

	// The operator's own record of a rotation on the account: since when
	// the engine has had its token, since when a next token's digest has
	// been in the account, and since when old digests have been retiring.
	boxServiceActiveSinceAnno  = "crewlet.ai/active-token-since"
	boxServiceNextSinceAnno    = "crewlet.ai/next-token-since"
	boxServiceRetiringSinceAno = "crewlet.ai/retiring-tokens-since"

	// boxServicePropagation is how long a new token is in the account
	// before the engine is given it, where the service has not reported it
	// sooner: long enough for the service's watch of its account Secrets to
	// have loaded it.
	boxServicePropagation = time.Minute
	// boxServiceLoadPoll is how often the operator reads the service's report
	// while a new token waits for it.
	boxServiceLoadPoll = 5 * time.Second
	// defaultBoxServiceTokenRotation is how long the engine presents one
	// token where the class names no tokenRotationSeconds.
	defaultBoxServiceTokenRotation = 30 * 24 * time.Hour
	// boxServiceOverlap is how long an old token stays accepted after the
	// engine is given the new one: the secret sync pushes it within seconds
	// of the write, and an hour covers the retries of a sync that failed.
	boxServiceOverlap = time.Hour

	// A token's id is random hex of boxServiceTokenIDBytes, and the token
	// boxServiceTokenBytes of random in unpadded base64url, a bearer token's
	// alphabet.
	boxServiceTokenIDBytes = 8
	boxServiceTokenBytes   = 32
)

// boxServiceRecord is every annotation the operator writes on an account
// Secret, so that one it no longer sets is removed.
var boxServiceRecord = []string{
	boxServiceActiveSinceAnno, boxServiceNextSinceAnno, boxServiceRetiringSinceAno,
	crewletaiv1alpha1.CompanyUIDLabel, crewletaiv1alpha1.CompanyLabel, crewletaiv1alpha1.CompanyNamespaceLabel,
}

// boxServiceAccount is where the operator keeps a Company's account under its
// class, or false where the class names no box service.
func boxServiceAccount(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (types.NamespacedName, bool) {
	if !render.UsesBoxService(class) {
		return types.NamespacedName{}, false
	}
	return types.NamespacedName{Namespace: class.Spec.BoxService.Namespace, Name: c.Namespace + "." + c.Name}, true
}

// boxToken is one token: its id and its value, "" for none.
type boxToken struct{ id, value string }

// tokenRotation is a Company's box service tokens as its two Secrets hold
// them: the engine's token and a next one from the token Secret, and the
// times from the account's record.
type tokenRotation struct {
	active, next                          boxToken
	activeSince, nextSince, retiringSince time.Time
}

// mintToken is a new token.
type mintToken func() (boxToken, error)

// newBoxServiceToken mints a token from the system's random source.
func newBoxServiceToken() (boxToken, error) {
	id := make([]byte, boxServiceTokenIDBytes)
	value := make([]byte, boxServiceTokenBytes)
	if _, err := rand.Read(id); err != nil {
		return boxToken{}, fmt.Errorf("generating a box service token id: %w", err)
	}
	if _, err := rand.Read(value); err != nil {
		return boxToken{}, fmt.Errorf("generating a box service token: %w", err)
	}
	return boxToken{id: hex.EncodeToString(id), value: base64.RawURLEncoding.EncodeToString(value)}, nil
}

// step moves a Company's tokens on as of now, with the digests the account
// holds by token id and loaded, whether the service reports holding a
// token's: every new token (a first one, one for a token whose digest left
// the account, a rotation's) goes into the account first and to the engine
// once the service holds it, or boxServicePropagation later at the latest;
// a rotation's old digests leave boxServiceOverlap after that. It updates
// the rotation and returns the digests the account is to hold and how soon
// the next step is due (0 for none). A token whose digest the account does
// not hold is never given to the engine: removing its digest is how a leaked
// token is withdrawn.
func (t *tokenRotation) step(
	digests map[string]string, now time.Time, rotation time.Duration, mint mintToken, loaded func(id string) bool,
) (map[string]string, time.Duration, error) {
	kept := maps.Clone(digests)
	if kept == nil {
		kept = map[string]string{}
	}
	held := func(tok boxToken) bool {
		return tok.id != "" && tok.value != "" && kept[tok.id] == boxaccount.Digest(tok.value)
	}
	if !held(t.next) {
		t.next, t.nextSince = boxToken{}, time.Time{}
	}
	switch {
	case held(t.active) && !t.activeSince.IsZero():
	case held(t.active):
		// A record that lost its time starts the token's age again.
		t.activeSince = now
	case t.next.id == "":
		// A first token, or one for the engine's withdrawn token, waits for
		// the service as a rotation's does: the engine presents nothing the
		// service does not know.
		tok, err := mint()
		if err != nil {
			return nil, 0, err
		}
		kept[tok.id] = boxaccount.Digest(tok.value)
		t.next, t.nextSince = tok, now
	}
	if t.next.id != "" && (loaded(t.next.id) || !now.Before(t.nextSince.Add(boxServicePropagation))) {
		t.active, t.activeSince, t.next, t.nextSince = t.next, now, boxToken{}, time.Time{}
		t.retiringSince = now
	}
	retiring := false
	for id := range kept {
		retiring = retiring || (id != t.active.id && id != t.next.id)
	}
	switch {
	case !retiring:
		t.retiringSince = time.Time{}
	case t.retiringSince.IsZero():
		t.retiringSince = now
	case !now.Before(t.retiringSince.Add(boxServiceOverlap)):
		maps.DeleteFunc(kept, func(id, _ string) bool { return id != t.active.id && id != t.next.id })
		retiring, t.retiringSince = false, time.Time{}
	}
	if rotation > 0 && t.next.id == "" && !retiring && !now.Before(t.activeSince.Add(rotation)) {
		tok, err := mint()
		if err != nil {
			return nil, 0, err
		}
		kept[tok.id] = boxaccount.Digest(tok.value)
		t.next, t.nextSince = tok, now
	}

	return kept, t.due(now, rotation, retiring), nil
}

// due is how soon t's next step is due as of now, 0 for none: a waiting
// token's, a rotation's, or the old digests' leaving.
func (t *tokenRotation) due(now time.Time, rotation time.Duration, retiring bool) time.Duration {
	var due time.Duration
	soon := func(at time.Time) {
		if d := max(at.Sub(now), time.Second); due == 0 || d < due {
			due = d
		}
	}
	switch {
	case t.next.id != "":
		soon(minTime(t.nextSince.Add(boxServicePropagation), now.Add(boxServiceLoadPoll)))
	case rotation > 0 && !retiring:
		soon(t.activeSince.Add(rotation))
	}
	if retiring {
		soon(t.retiringSince.Add(boxServiceOverlap))
	}
	return due
}

// annotations writes the account's record of t, unset times left out.
func (t *tokenRotation) annotations() map[string]string {
	out := map[string]string{}
	for name, at := range map[string]time.Time{
		boxServiceActiveSinceAnno:  t.activeSince,
		boxServiceNextSinceAnno:    t.nextSince,
		boxServiceRetiringSinceAno: t.retiringSince,
	} {
		if !at.IsZero() {
			out[name] = at.UTC().Format(time.RFC3339)
		}
	}
	return out
}

// rotationOf reads the tokens from the token Secret and the times from the
// account; a time it cannot read is unset.
func rotationOf(token, account *corev1.Secret) tokenRotation {
	var t tokenRotation
	if token != nil {
		t.active = boxToken{id: token.Annotations[boxServiceTokenIDAnno], value: string(token.Data[render.BoxServiceTokenKey])}
		t.next = boxToken{id: token.Annotations[boxServiceNextTokenIDAno], value: string(token.Data[boxServiceNextKey])}
	}
	if account != nil {
		at := func(name string) time.Time {
			v, err := time.Parse(time.RFC3339, account.Annotations[name])
			if err != nil {
				return time.Time{}
			}
			return v
		}
		t.activeSince, t.nextSince, t.retiringSince =
			at(boxServiceActiveSinceAnno), at(boxServiceNextSinceAnno), at(boxServiceRetiringSinceAno)
	}
	return t
}

// boxServiceSettings is the account's settings under class for c: its boxes
// namespace and the class's limits, defaults filled in.
func boxServiceSettings(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) boxaccount.Settings {
	s := &class.Spec.BoxService
	limits := render.BoxLimitsOf(s)
	return boxaccount.Settings{
		BoxesNamespace:   c.Status.Namespaces.Boxes,
		Image:            s.Image,
		RuntimeClassName: s.RuntimeClassName,
		CPU:              limits.CPU,
		Memory:           limits.Memory,
		EphemeralStorage: limits.EphemeralStorage,
		MaxBoxes:         limits.MaxBoxes,
	}
}

// boxService is what one reconcile decided about a Company's box service:
// the authority its engine pods trust the service by, nil where the class
// names none, and how soon its next step is due, or 0.
type boxService struct {
	ca  []byte
	due time.Duration
}

// reconcileBoxService keeps the Company's account in the box service's
// namespace its class names and the engine's token beside the engine, grants
// the service the Company's boxes namespace, keeps the certificate it serves,
// and copies its report onto the status; it deletes any account it left
// elsewhere, and the token and the grant where the class names no service. A
// Secret of either name the operator did not make, or a write the API server
// refuses, holds the pods back; a grant it refuses is reported alone.
func (r *CompanyReconciler) reconcileBoxService(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (boxService, *held, error) {
	key, enabled := boxServiceAccount(c, class)
	if err := r.deleteBoxServiceAccounts(ctx, r.Client, c, key); err != nil {
		return boxService{}, nil, err
	}
	tokenKey := types.NamespacedName{Namespace: engineNamespace(c), Name: render.BoxServiceTokenSecretName(c)}
	if !enabled {
		left, err := r.withdrawBoxServiceGrant(ctx, c)
		if err != nil {
			return boxService{}, nil, err
		}
		clearBoxServiceStatus(c, left)
		return boxService{due: left.again}, nil, r.deleteControlled(ctx, c, secretGVK, tokenKey.Name)
	}
	notBound, err := r.reconcileBoxServiceBinding(ctx, c, class)
	if err != nil {
		return boxService{}, nil, err
	}
	if c.Status.Namespaces.Boxes == "" {
		// The class requires namespaces mode PerCompany, which runs no
		// engine before both namespaces are guarded.
		return boxService{}, nil, fmt.Errorf("company %s/%s has no boxes namespace in its status", c.Namespace, c.Name)
	}
	ca, err := r.reconcileBoxServiceTLS(ctx, class)
	if err != nil {
		return boxService{}, &held{
			reason: crewletaiv1alpha1.ReasonBoxServiceAccountNotPublished,
			message: fmt.Sprintf("The operator could not keep the certificate box service %s/%s serves with, which "+
				"the engine trusts it by: %s The pods are held as they are.", class.Spec.BoxService.Namespace,
				class.Spec.BoxService.ServiceName, ended(err.Error())),
		}, nil
	}
	account, hold, err := r.readCompanySecret(ctx, c, key, "no Company's box service account labels")
	if hold != nil || err != nil {
		return boxService{}, hold, err
	}
	token, hold, err := r.readCompanySecret(ctx, c, tokenKey, "no Company's box service token labels")
	if hold != nil || err != nil {
		return boxService{}, hold, err
	}

	digests := map[string]string{}
	if account != nil {
		for name, value := range account.Data {
			if id, ok := strings.CutPrefix(name, boxaccount.DigestPrefix); ok && id != "" {
				digests[id] = string(value)
			}
		}
	}
	report, reported, err := r.readBoxServiceReport(ctx, c, key)
	if err != nil {
		return boxService{}, nil, err
	}
	loaded := func(id string) bool { return reported && slices.Contains(report.Tokens, id) }
	rotation := rotationOf(token, account)
	now := time.Now().UTC().Truncate(time.Second)
	every := cmp.Or(time.Duration(class.Spec.BoxService.TokenRotationSeconds)*time.Second, defaultBoxServiceTokenRotation)
	kept, due, err := rotation.step(digests, now, every, newBoxServiceToken, loaded)
	if err != nil {
		return boxService{}, nil, err
	}
	settings, err := json.Marshal(boxServiceSettings(c, class))
	if err != nil {
		return boxService{}, nil, fmt.Errorf("encoding the box service account of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	data := map[string][]byte{boxaccount.SettingsKey: settings}
	for id, digest := range kept {
		data[boxaccount.DigestPrefix+id] = []byte(digest)
	}
	annotations := rotation.annotations()
	annotations[crewletaiv1alpha1.CompanyUIDLabel] = string(c.UID)
	annotations[crewletaiv1alpha1.CompanyLabel] = c.Name
	annotations[crewletaiv1alpha1.CompanyNamespaceLabel] = c.Namespace
	labels := operatorSecretLabels(c, componentBoxService)
	labels[boxaccount.Label] = boxaccount.LabelValue
	// The account first: the service knows a token before the engine has it.
	if hold, err := r.writeCompanySecret(ctx, class, key, account, labels, annotations, boxServiceRecord, data); hold != nil || err != nil {
		return boxService{}, hold, err
	}
	// No token for the engine until the service holds its first: the
	// document's reference to it waits, rather than the engine presenting
	// a token the service would refuse.
	tokenData, tokenAnnotations := map[string][]byte{}, map[string]string{}
	if rotation.active.id != "" {
		tokenData[render.BoxServiceTokenKey] = []byte(rotation.active.value)
		tokenAnnotations[boxServiceTokenIDAnno] = rotation.active.id
	}
	if rotation.next.id != "" {
		tokenData[boxServiceNextKey] = []byte(rotation.next.value)
		tokenAnnotations[boxServiceNextTokenIDAno] = rotation.next.id
	}
	hold, err = r.writeCompanySecret(ctx, class, tokenKey, token, labelsFor(c, componentBoxService), tokenAnnotations,
		[]string{boxServiceTokenIDAnno, boxServiceNextTokenIDAno}, tokenData)
	if hold != nil || err != nil {
		return boxService{}, hold, err
	}
	reportBoxService(c, class, key, notBound, &report, reported)
	return boxService{ca: ca, due: sooner(due, boxServiceRefresh)}, nil, nil
}

// readCompanySecret reads a Secret the operator keeps for the Company from the
// API server: nil where there is none, or where an earlier Company of the
// name left it, which it deletes; a hold where one of the name is not the
// operator's.
func (r *CompanyReconciler) readCompanySecret(
	ctx context.Context, c *crewletaiv1alpha1.Company, key types.NamespacedName, whose string,
) (*corev1.Secret, *held, error) {
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, key, secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil, nil
	case err != nil:
		return nil, nil, fmt.Errorf("reading Secret %s: %w", key, err)
	case !madeForCompany(secret, c):
		conflict := &nameConflictError{kind: "Secret", namespace: key.Namespace, name: key.Name, company: c.Name,
			controller: whose}
		return nil, &held{reason: crewletaiv1alpha1.ReasonNameConflict, message: conflict.message()}, nil
	case secret.Labels[crewletaiv1alpha1.CompanyUIDLabel] != "" &&
		secret.Labels[crewletaiv1alpha1.CompanyUIDLabel] != string(c.UID):
		// An earlier Company of this name left it: its tokens are not this
		// Company's to present.
		uid := secret.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, secret, client.Preconditions{UID: &uid})); err != nil {
			return nil, nil, fmt.Errorf("deleting Secret %s of an earlier Company: %w", key, err)
		}
		return nil, nil, nil
	}
	return secret, nil, nil
}

// writeCompanySecret creates the Secret at key, or patches the one read at
// the version read, to hold exactly data under labels and annotations, the
// record names of the operator's annotations it removes first. A write the
// API server refuses for good (no such namespace, a forbidden or invalid
// write) holds the pods back.
func (r *CompanyReconciler) writeCompanySecret(
	ctx context.Context, class *crewletaiv1alpha1.EngineClass, key types.NamespacedName, existing *corev1.Secret,
	labels, annotations map[string]string, record []string, data map[string][]byte,
) (*held, error) {
	var err error
	if existing == nil {
		// Create, never apply: a create fails if the Secret appeared in the
		// meantime, where an apply would overwrite it.
		err = r.Create(ctx, &corev1.Secret{
			Namespace: key.Namespace, Name: key.Name, Labels: labels, Annotations: annotations,
			Type: corev1.SecretTypeOpaque, Data: data,
		}, client.FieldOwner(FieldOwner))
	} else {
		patched := existing.DeepCopy()
		if patched.Labels == nil {
			patched.Labels = map[string]string{}
		}
		maps.Copy(patched.Labels, labels)
		if patched.Annotations == nil {
			patched.Annotations = map[string]string{}
		}
		for _, name := range record {
			delete(patched.Annotations, name)
		}
		maps.Copy(patched.Annotations, annotations)
		patched.Data = data
		if maps.Equal(patched.Labels, existing.Labels) && maps.Equal(patched.Annotations, existing.Annotations) &&
			maps.EqualFunc(patched.Data, existing.Data, bytes.Equal) {
			return nil, nil
		}
		err = r.Patch(ctx, patched, client.MergeFromWithOptions(existing, client.MergeFromWithOptimisticLock{}),
			client.FieldOwner(FieldOwner))
	}
	switch {
	case err == nil:
		return nil, nil
	case apierrors.IsNotFound(err) || apierrors.IsForbidden(err) || apierrors.IsInvalid(err):
		return &held{
			reason: crewletaiv1alpha1.ReasonBoxServiceAccountNotPublished,
			message: fmt.Sprintf("The operator could not write Secret %s, which gives the box service of EngineClass %s "+
				"(spec.boxService) this Company's account and its engine the token the account accepts: %s The pods "+
				"are held as they are.", key, class.Name, ended(err.Error())),
		}, nil
	default:
		return nil, fmt.Errorf("writing Secret %s: %w", key, err)
	}
}

// deleteBoxServiceAccounts deletes every account Secret the operator made for
// a Company of this name, wherever it is, but the one at keep: one a class
// change or a moved spec.boxService.namespace left behind, and all of them
// once the Company is deleted. reader lists them: the cache on a reconcile,
// the API server for a deletion.
func (r *CompanyReconciler) deleteBoxServiceAccounts(
	ctx context.Context, reader client.Reader, c *crewletaiv1alpha1.Company, keep types.NamespacedName,
) error {
	list := &metav1.PartialObjectMetadataList{}
	list.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("SecretList"))
	if err := reader.List(ctx, list, client.MatchingLabels{
		managedByLabel:                          FieldOwner,
		boxaccount.Label:                        boxaccount.LabelValue,
		crewletaiv1alpha1.CompanyLabel:          c.Name,
		crewletaiv1alpha1.CompanyNamespaceLabel: c.Namespace,
	}); err != nil {
		return fmt.Errorf("listing the box service accounts of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	for i := range list.Items {
		secret := &list.Items[i]
		if client.ObjectKeyFromObject(secret) == keep {
			continue
		}
		secret.SetGroupVersionKind(secretGVK)
		uid := secret.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, secret, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("deleting Secret %s/%s: %w", secret.Namespace, secret.Name, err)
		}
	}
	return nil
}

// The engine's variables naming the addresses a box off its host dials back
// to the engine: the tool bridge, and the telemetry receiver where the class
// sends telemetry. Crewlet refuses a launch into its remote cell while
// either names its host's loopback.
const (
	envBridgeURL          = "CREWLET_MCP_BRIDGE_URL"
	envBoxOTLPReceiverURL = "CREWLET_SANDBOX_OTEL_RECEIVER_URL"
)

// boxEngineURL is where a box of the class's box service reaches its engine:
// the engine's Service on the data pods' public listener, which serves the
// tool bridge and the telemetry receiver and relays a call to whichever
// node holds the seat, and which the boxes namespace's policy already lets a
// box reach (ADR-0009). Plain http inside the cluster, as every caller of
// the public port reaches it.
func boxEngineURL(c *crewletaiv1alpha1.Company) string {
	return fmt.Sprintf("http://%s.%s.svc:%d", engineServiceName(c), engineNamespace(c), render.PublicPort)
}

// sooner is the sooner of two steps due, 0 standing for none.
func sooner(a, b time.Duration) time.Duration {
	if a == 0 || (b > 0 && b < a) {
		return b
	}
	return a
}
