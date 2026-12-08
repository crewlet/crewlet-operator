package controller

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// A class's spec.platformMail has each company's engine sign the mail it
// hands to the platform's relay with a key of the company's own. The operator
// holds every key in two places: the active one in the data pods' crewlet.yaml,
// and every key the relay accepts in one Secret per company in the relay's
// namespace, which the relay finds by NotificationKeysLabel and maps to its
// Company by the company annotations. The Secret is written before the
// engine's crewlet.yaml, so the relay knows a key before any engine signs
// with it (ADR-0012).
const (
	// componentPlatformMail is the component of a Company's platform mail
	// keys Secret.
	componentPlatformMail = "platform-mail"

	// NotificationKeysLabel, set to notificationKeys, marks a Secret of
	// platform mail keys: the relay lists and watches only those.
	NotificationKeysLabel = "crewlet.ai/notification-keys"
	notificationKeys      = "true"

	// LinkHostsAnnotation is the host names, comma separated, that a mail's
	// links may point at: the host of the Company's
	// status.endpoints.dashboardBaseURL.
	LinkHostsAnnotation = "crewlet.ai/link-hosts"

	// The operator's own record of a rotation on the keys Secret: which key
	// the engine is given and since when, since when every data pod has run
	// with it, and the key minted for the relay ahead of the engine.
	platformMailActiveAnnotation  = "crewlet.ai/active-key-id"
	platformMailSinceAnnotation   = "crewlet.ai/active-key-since"
	platformMailRunningAnnotation = "crewlet.ai/active-key-running-since"
	platformMailNextAnnotation    = "crewlet.ai/next-key-id"
	platformMailNextSinceAnno     = "crewlet.ai/next-key-since"
	// platformMailHostRunningAnno is since when every data pod has run with
	// the first link host, while the Secret still names earlier ones.
	platformMailHostRunningAnno = "crewlet.ai/link-host-running-since"

	// platformMailPropagation is how long a new key is in the relay's
	// Secret before the engine is given it: long enough for the relay's
	// watch to have loaded it.
	platformMailPropagation = 5 * time.Minute
	// platformMailEarlierHosts is how many earlier link hosts the relay's
	// Secret keeps after address moves, so repeated moves cannot grow it.
	platformMailEarlierHosts = 4

	// platformMailOverlap is how long an old key stays accepted after every
	// data pod runs with the new one: the engine signs each attempt with its
	// current key, so this covers requests in flight across the pod roll.
	platformMailOverlap = time.Hour

	// A key's id is random hex of platformMailKeyIDBytes, unique among the
	// relay's keys in practice, and the key platformMailKeyBytes of random.
	platformMailKeyIDBytes = 16
	platformMailKeyBytes   = 32
)

// platformMail is what one reconcile found and decided about a Company's
// platform mail keys.
type platformMail struct {
	// secret is where the keys Secret is.
	secret types.NamespacedName
	// mail is what the data pods' crewlet.yaml is given.
	mail *render.PlatformMail
	// awaitingRun is whether old keys wait until every data pod runs with
	// the active one, which recordPlatformMailRun records.
	awaitingRun bool
	// host is the link host the data pods are given; awaitingHostRun is
	// whether the Secret still names hosts they ran with before and waits
	// for every data pod to run with host, which starts their overlap.
	host            string
	awaitingHostRun bool
	// again is how soon the next step of a rotation is due, or 0.
	again time.Duration
}

// requeue is when the mail key's rotation takes its next step: never for a
// company whose class hands no mail to a relay.
func (m *platformMail) requeue() ctrl.Result {
	if m == nil {
		return ctrl.Result{}
	}
	return ctrl.Result{RequeueAfter: m.again}
}

// engine is what the data pods' crewlet.yaml is given: nil for none.
func (m *platformMail) engine() *render.PlatformMail {
	if m == nil {
		return nil
	}
	return m.mail
}

// platformMailSecret is where the operator keeps a Company's platform mail
// keys under its class, or false where the class hands no mail to a relay.
func platformMailSecret(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) (types.NamespacedName, bool) {
	settings := class.Spec.PlatformMail
	if settings.URL == "" {
		return types.NamespacedName{}, false
	}
	return types.NamespacedName{Namespace: settings.KeysNamespace, Name: c.Namespace + "." + c.Name}, true
}

// keyTimeline is a Company's platform mail keys as their Secret records them:
// the key the engine is given, since when, since when every data pod runs
// with it, and a key minted for the relay ahead of the engine.
type keyTimeline struct {
	active, next                         string
	activeSince, runningSince, nextSince time.Time
}

// timelineOf reads a keys Secret's record; a time it cannot read is unset.
func timelineOf(annotations map[string]string) keyTimeline {
	at := func(name string) time.Time {
		t, err := time.Parse(time.RFC3339, annotations[name])
		if err != nil {
			return time.Time{}
		}
		return t
	}
	return keyTimeline{
		active:       annotations[platformMailActiveAnnotation],
		next:         annotations[platformMailNextAnnotation],
		activeSince:  at(platformMailSinceAnnotation),
		runningSince: at(platformMailRunningAnnotation),
		nextSince:    at(platformMailNextSinceAnno),
	}
}

// annotations writes the record back, unset times and keys left out.
func (t *keyTimeline) annotations() map[string]string {
	out := map[string]string{}
	put := func(name, value string) {
		if value != "" {
			out[name] = value
		}
	}
	at := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	put(platformMailActiveAnnotation, t.active)
	put(platformMailSinceAnnotation, at(t.activeSince))
	put(platformMailRunningAnnotation, at(t.runningSince))
	put(platformMailNextAnnotation, t.next)
	put(platformMailNextSinceAnno, at(t.nextSince))
	return out
}

// retiring reports whether the relay holds a key beside the active and the
// next one: an old key, which leaves once the overlap after the data pods run
// with the active one is over.
func (t *keyTimeline) retiring(keys map[string][]byte) bool {
	others := len(keys) - 1
	if t.next != "" {
		others--
	}
	return others > 0
}

// mintKey is a new platform mail key and its id.
type mintKey func() (string, []byte, error)

// newPlatformMailKey mints a key from the system's random source.
func newPlatformMailKey() (string, []byte, error) {
	id := make([]byte, platformMailKeyIDBytes)
	key := make([]byte, platformMailKeyBytes)
	if _, err := rand.Read(id); err != nil {
		return "", nil, fmt.Errorf("generating a platform mail key id: %w", err)
	}
	if _, err := rand.Read(key); err != nil {
		return "", nil, fmt.Errorf("generating a platform mail key: %w", err)
	}
	return hex.EncodeToString(id), key, nil
}

// step moves a Company's keys on as of now, with the keys the relay holds:
// a first key at once, a rotation's new key into the relay first and into the
// engine platformMailPropagation later, and the old key out
// platformMailOverlap after every data pod runs with the new one. It updates
// the record and returns the keys the relay is to hold and how soon the next
// step is due (0 for none, or while it waits on the data pods). A key the
// relay no longer holds is never given to the engine.
func (t *keyTimeline) step(
	keys map[string][]byte, now time.Time, rotation time.Duration, mint mintKey,
) (map[string][]byte, time.Duration, error) {
	kept := maps.Clone(keys)
	if kept == nil {
		kept = map[string][]byte{}
	}
	if _, ok := kept[t.next]; !ok {
		t.next, t.nextSince = "", time.Time{}
	}
	promote := func() {
		*t = keyTimeline{active: t.next, activeSince: now}
	}
	if _, ok := kept[t.active]; !ok || t.activeSince.IsZero() {
		switch {
		case !ok && t.next != "":
			promote()
		case !ok:
			id, key, err := mint()
			if err != nil {
				return nil, 0, err
			}
			kept[id] = key
			*t = keyTimeline{active: id, activeSince: now}
		default:
			// A record that lost its times starts the key's age again.
			t.activeSince, t.runningSince = now, time.Time{}
		}
	}
	if t.next != "" && !now.Before(t.nextSince.Add(platformMailPropagation)) {
		promote()
	}
	if !t.runningSince.IsZero() && !now.Before(t.runningSince.Add(platformMailOverlap)) {
		maps.DeleteFunc(kept, func(id string, _ []byte) bool { return id != t.active && id != t.next })
	}
	retiring := t.retiring(kept)
	if rotation > 0 && t.next == "" && !retiring && !now.Before(t.activeSince.Add(rotation)) {
		id, key, err := mint()
		if err != nil {
			return nil, 0, err
		}
		kept[id] = key
		t.next, t.nextSince = id, now
	}

	var due time.Duration
	soon := func(at time.Time) {
		if d := max(at.Sub(now), time.Second); due == 0 || d < due {
			due = d
		}
	}
	switch {
	case t.next != "":
		soon(t.nextSince.Add(platformMailPropagation))
	case rotation > 0 && !retiring:
		soon(t.activeSince.Add(rotation))
	}
	if retiring && !t.runningSince.IsZero() {
		soon(t.runningSince.Add(platformMailOverlap))
	}
	return kept, due, nil
}

// reconcilePlatformMail keeps the Company's platform mail keys Secret in the
// relay's namespace its class names, deletes any it left elsewhere, and
// returns what the data pods' crewlet.yaml is given; nil where the class
// hands no mail to a relay. A Secret of the name the operator did not make,
// or a write the API server refuses, holds the pods back.
func (r *CompanyReconciler) reconcilePlatformMail(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, external string,
) (*platformMail, *held, error) {
	key, enabled := platformMailSecret(c, class)
	if err := r.deletePlatformMailKeys(ctx, r.Client, c, key); err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, nil, nil
	}
	// The relay accepts links to the host the Secret names, and whoever writes
	// the Company chooses it, so only a host the class allows is published.
	host := linkHost(external)
	domains := class.Spec.PlatformMail.AllowedLinkDomains
	if refusal := linkHostRefusal(host, domains); refusal != "" {
		return nil, &held{
			reason: crewletaiv1alpha1.ReasonPlatformMailLinkHostRefused,
			message: fmt.Sprintf("EngineClass %s hands this Company's platform mail to a relay (spec.platformMail), and "+
				"people reach the Company at host %q, %s, so the operator publishes no key for it. The pods are held as "+
				"they are.", class.Name, host, refusal),
		}, nil
	}
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, key, secret)
	switch {
	case apierrors.IsNotFound(err):
		secret = nil
	case err != nil:
		return nil, nil, fmt.Errorf("reading Secret %s: %w", key, err)
	case !madeForCompany(secret, c):
		conflict := &nameConflictError{kind: "Secret", namespace: key.Namespace, name: key.Name, company: c.Name,
			controller: "no Company's platform mail labels"}
		return nil, &held{reason: crewletaiv1alpha1.ReasonNameConflict, message: conflict.message()}, nil
	case secret.Labels[crewletaiv1alpha1.CompanyUIDLabel] != string(c.UID):
		// AN EARLIER COMPANY OF THIS NAME LEFT IT: its keys are not this
		// Company's to sign with.
		uid := secret.UID
		if err := client.IgnoreNotFound(r.Delete(ctx, secret, client.Preconditions{UID: &uid})); err != nil {
			return nil, nil, fmt.Errorf("deleting Secret %s of an earlier Company: %w", key, err)
		}
		secret = nil
	}

	keys := map[string][]byte{}
	var timeline keyTimeline
	if secret != nil {
		for id, value := range secret.Data {
			if render.PlatformMailKeyValid(id, value) {
				keys[id] = value
			}
		}
		timeline = timelineOf(secret.Annotations)
	}
	rotation := time.Duration(class.Spec.PlatformMail.KeyRotationSeconds) * time.Second
	now := time.Now().UTC().Truncate(time.Second)
	kept, due, err := timeline.step(keys, now, rotation, newPlatformMailKey)
	if err != nil {
		return nil, nil, err
	}
	hosts, hostRunning, hostsDue := linkHosts(secret, host, domains, now)
	if hostsDue > 0 && (due == 0 || hostsDue < due) {
		due = hostsDue
	}
	annotations := platformMailAnnotations(c, &timeline, strings.Join(hosts, ","))
	if !hostRunning.IsZero() {
		annotations[platformMailHostRunningAnno] = hostRunning.Format(time.RFC3339)
	}
	if hold, err := r.writePlatformMailKeys(ctx, c, class, key, secret, annotations, kept); hold != nil || err != nil {
		return nil, hold, err
	}
	return &platformMail{
		secret:          key,
		mail:            &render.PlatformMail{URL: class.Spec.PlatformMail.URL, KeyID: timeline.active, Key: kept[timeline.active]},
		awaitingRun:     timeline.runningSince.IsZero() && timeline.retiring(kept),
		host:            host,
		awaitingHostRun: len(hosts) > 1 && hostRunning.IsZero(),
		again:           due,
	}, nil, nil
}

// platformMailAnnotations are the annotations of a Company's keys Secret: the
// Company's identity and link hosts, which the relay reads, and the record of
// its keys, which only the operator does.
func platformMailAnnotations(c *crewletaiv1alpha1.Company, timeline *keyTimeline, hosts string) map[string]string {
	annotations := timeline.annotations()
	annotations[crewletaiv1alpha1.CompanyUIDLabel] = string(c.UID)
	annotations[crewletaiv1alpha1.CompanyLabel] = c.Name
	annotations[crewletaiv1alpha1.CompanyNamespaceLabel] = c.Namespace
	annotations[LinkHostsAnnotation] = hosts
	return annotations
}

// linkHost is the host of the address people reach a company at, as every
// link its mail carries names it and the relay compares it: lowercase, without
// a port, and with a final dot if the address has one.
func linkHost(external string) string {
	u, err := url.Parse(strings.TrimSpace(external))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// linkHostRefusal says why the relay may not be told to accept links to a
// host, or "" when it may. A final dot stays in every link the engine builds,
// and the relay takes no link host written with one.
func linkHostRefusal(host string, domains []string) string {
	switch {
	case strings.HasSuffix(host, "."):
		return "written with a final dot, which every link the engine builds keeps and the relay cannot accept " +
			"links to. State the address without it (spec.exposure.dashboardBaseURL)"
	case !linkHostAllowed(host, domains):
		return fmt.Sprintf("outside the class's allowedLinkDomains (%s). Reach the Company under one of those "+
			"domains (spec.exposure.dashboardBaseURL, or the class's API route), or have the platform allow the "+
			"domain", strings.Join(domains, ", "))
	}
	return ""
}

// linkHosts are the hosts the relay is to accept links to: host first, then
// each host the Secret named before that the class still allows, which mail
// queued or signed before the move still links to. Those stay
// platformMailOverlap after every data pod runs with host, as old keys do: it
// returns since when they have, and how soon they leave (0 while it waits).
func linkHosts(
	existing *corev1.Secret, host string, domains []string, now time.Time,
) ([]string, time.Time, time.Duration) {
	hosts := []string{host}
	if existing == nil {
		return hosts, time.Time{}, 0
	}
	named := strings.Split(existing.Annotations[LinkHostsAnnotation], ",")
	var running time.Time
	if strings.TrimSpace(named[0]) == host {
		// The record is of this host only: a move restarts the overlap.
		running, _ = time.Parse(time.RFC3339, existing.Annotations[platformMailHostRunningAnno])
	}
	for _, earlier := range named {
		earlier = strings.TrimSpace(earlier)
		if len(hosts) > platformMailEarlierHosts {
			// Newest first: moves within the overlap keep the latest few.
			break
		}
		if earlier != "" && !slices.Contains(hosts, earlier) && linkHostRefusal(earlier, domains) == "" {
			hosts = append(hosts, earlier)
		}
	}
	switch {
	case len(hosts) == 1:
		return hosts, time.Time{}, 0
	case running.IsZero():
		return hosts, running, 0
	case !now.Before(running.Add(platformMailOverlap)):
		return []string{host}, time.Time{}, 0
	}
	return hosts, running, max(running.Add(platformMailOverlap).Sub(now), time.Second)
}

// linkHostAllowed reports whether a host is one of the domains or under one,
// on a label boundary, so that example.com allows nimbus.example.com and not
// nimbusexample.com.
func linkHostAllowed(host string, domains []string) bool {
	return host != "" && slices.ContainsFunc(domains, func(domain string) bool {
		return host == domain || strings.HasSuffix(host, "."+domain)
	})
}

// platformMailRecord is every annotation the operator writes on a keys
// Secret, so that one it no longer sets is removed.
var platformMailRecord = []string{
	platformMailActiveAnnotation, platformMailSinceAnnotation, platformMailRunningAnnotation,
	platformMailNextAnnotation, platformMailNextSinceAnno, crewletaiv1alpha1.CompanyUIDLabel,
	crewletaiv1alpha1.CompanyLabel, crewletaiv1alpha1.CompanyNamespaceLabel, LinkHostsAnnotation,
	platformMailHostRunningAnno,
}

// writePlatformMailKeys creates the keys Secret, or patches the one read at
// the version read, to hold exactly keys under annotations. A write the API
// server refuses for good (no such namespace, a forbidden or invalid write)
// holds the pods back.
func (r *CompanyReconciler) writePlatformMailKeys(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	key types.NamespacedName, existing *corev1.Secret,
	annotations map[string]string, keys map[string][]byte,
) (*held, error) {
	labels := operatorSecretLabels(c, componentPlatformMail)
	labels[NotificationKeysLabel] = notificationKeys
	var err error
	if existing == nil {
		// Create, never apply: a create fails if the Secret appeared in the
		// meantime, where an apply would overwrite it.
		err = r.Create(ctx, &corev1.Secret{
			Namespace: key.Namespace, Name: key.Name, Labels: labels, Annotations: annotations,
			Type: corev1.SecretTypeOpaque, Data: keys,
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
		for _, name := range platformMailRecord {
			delete(patched.Annotations, name)
		}
		maps.Copy(patched.Annotations, annotations)
		patched.Data = keys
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
			reason: crewletaiv1alpha1.ReasonPlatformMailKeysNotPublished,
			message: fmt.Sprintf("The operator could not write Secret %s, which gives the mail relay of EngineClass %s "+
				"(spec.platformMail) this Company's platform mail keys, and gives the engine no key the relay does not "+
				"hold: %s The pods are held as they are.", key, class.Name, ended(err.Error())),
		}, nil
	default:
		return nil, fmt.Errorf("writing Secret %s: %w", key, err)
	}
}

// recordPlatformMailRun records, once every data pod runs the crewlet.yaml
// just applied (ready), that they run with the active key and the current link
// host, which starts the overlap after which the old keys and the earlier
// hosts leave the relay.
func (r *CompanyReconciler) recordPlatformMailRun(ctx context.Context, mail *platformMail, ready bool) error {
	if mail == nil || !ready || (!mail.awaitingRun && !mail.awaitingHostRun) {
		return nil
	}
	secret := &corev1.Secret{}
	if err := r.APIReader.Get(ctx, mail.secret, secret); err != nil {
		return fmt.Errorf("reading Secret %s: %w", mail.secret, err)
	}
	patched := secret.DeepCopy()
	now := time.Now().UTC().Format(time.RFC3339)
	running := mail.awaitingRun && secret.Annotations[platformMailActiveAnnotation] == mail.mail.KeyID
	if running {
		patched.Annotations[platformMailRunningAnnotation] = now
	}
	hostRunning := mail.awaitingHostRun &&
		strings.HasPrefix(secret.Annotations[LinkHostsAnnotation], mail.host+",")
	if hostRunning {
		patched.Annotations[platformMailHostRunningAnno] = now
	}
	if maps.Equal(patched.Annotations, secret.Annotations) {
		return nil
	}
	err := r.Patch(ctx, patched, client.MergeFromWithOptions(secret, client.MergeFromWithOptimisticLock{}),
		client.FieldOwner(FieldOwner))
	if err != nil {
		return fmt.Errorf("recording that the data pods run with the platform mail key and host on Secret %s: %w",
			mail.secret, err)
	}
	if running {
		mail.awaitingRun = false
	}
	if hostRunning {
		mail.awaitingHostRun = false
	}
	if mail.again == 0 || platformMailOverlap < mail.again {
		mail.again = platformMailOverlap
	}
	return nil
}

// deletePlatformMailKeys deletes every keys Secret the operator made for a
// Company of this name, wherever it is, but the one at keep: one a class
// change or a moved keysNamespace left behind, and all of them once the
// Company is deleted. reader lists them: the cache on a reconcile, the API
// server for a deletion.
func (r *CompanyReconciler) deletePlatformMailKeys(
	ctx context.Context, reader client.Reader, c *crewletaiv1alpha1.Company, keep types.NamespacedName,
) error {
	list := &metav1.PartialObjectMetadataList{}
	list.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("SecretList"))
	if err := reader.List(ctx, list, client.MatchingLabels{
		managedByLabel:                          FieldOwner,
		NotificationKeysLabel:                   notificationKeys,
		crewletaiv1alpha1.CompanyLabel:          c.Name,
		crewletaiv1alpha1.CompanyNamespaceLabel: c.Namespace,
	}); err != nil {
		return fmt.Errorf("listing the platform mail keys of Company %s/%s: %w", c.Namespace, c.Name, err)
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
