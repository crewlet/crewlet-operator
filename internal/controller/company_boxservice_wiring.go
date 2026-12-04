package controller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"net"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// What wires a class's box service to its companies' engines (ADR-0014): the
// service's rights in each boxes namespace, the certificate it serves and the
// authority the engines trust it by, the engines' egress to it, and its report
// of each company on the Company's status.

// BoxRunnerRole is the ClusterRole that holds what a box service may do in a
// boxes namespace, granting nothing until a RoleBinding there binds it:
// config/sandboxd and the chart install it.
const BoxRunnerRole = "crewlet-box-runner"

// appNameLabel names the application an object is of.
const appNameLabel = "app.kubernetes.io/name"

// boxServiceBindingName is the RoleBinding in each boxes namespace that grants
// the class's box service BoxRunnerRole there.
const boxServiceBindingName = "crewlet-box-service"

// boxServiceGrantAnnotation records, on a company's boxes namespace, the box
// service granted BoxRunnerRole there, as <namespace>/<name>. It is written
// before the grant and removed once the grant and the service's boxes are
// gone, so a grant is withdrawn whatever stopped the reconciles that made it.
const boxServiceGrantAnnotation = "crewlet.ai/box-service-grant"

// The certificate the operator issues a box service, and its authorities. The
// certificate is of 90 days, issued again a month before it lapses, which the
// service reads again when it changes. An authority is of two years: the next
// one is made half a year before the current one lapses and given to the
// engines beside it, which read it as they roll, and issues the certificate
// once the current one cannot cover a whole one, so no engine is served a
// certificate it does not trust; the one it took over from stays trusted for
// a renewal period, while the service still serves what it issued.
const (
	boxServiceCAValidity   = 2 * 365 * 24 * time.Hour
	boxServiceCAAhead      = 180 * 24 * time.Hour
	boxServiceCertValidity = 90 * 24 * time.Hour
	boxServiceCertRenew    = 30 * 24 * time.Hour
)

// The keys of the service's TLS Secret, and of the engine's token Secret
// that holds the authority it trusts the service by.
const (
	tlsCertKey = "tls.crt"
	tlsKeyKey  = "tls.key"
	tlsCAKey   = "ca.crt"
)

// The keys of the operator's Secret of a box service's authorities, in the
// operator's own namespace: the authority that issues the certificate, the
// next one, while there is one, and the one handed over from, without its
// key, with when the engines stop trusting it.
const (
	caCertKey        = "ca.crt"
	caKeyKey         = "ca.key"
	nextCertKey      = "next.crt"
	nextKeyKey       = "next.key"
	previousCertKey  = "previous.crt"
	previousUntilKey = "previous.until"
)

// boxServiceCADir is where an engine pod of a class with a box service reads
// the service's authority, and boxServiceCAVolume the volume it is on.
const (
	boxServiceCADir    = "/etc/crewlet/box-service-ca"
	boxServiceCAVolume = "box-service-ca"
	envSSLCertDir      = "SSL_CERT_DIR"
	// systemCertDir is the system's own directory, which SSL_CERT_DIR would
	// otherwise take the place of.
	systemCertDir = "/etc/ssl/certs"
)

// boxServiceReportStale is how old a report may be before the service is
// taken to have stopped serving the company: several of its 30-second sweeps.
const boxServiceReportStale = 3 * time.Minute

// boxServiceRefresh is how soon a Company of a class with a box service is
// reconciled again, so its status follows the service's report.
const boxServiceRefresh = 2 * time.Minute

// boxServiceTLSName is the service's TLS Secret, in its namespace, which its
// Deployment mounts.
func boxServiceTLSName(s *crewletaiv1alpha1.BoxServiceSettings) string { return s.ServiceName + "-tls" }

// boxServiceCAName is the operator's Secret of the service's authorities, in
// the operator's namespace: never the service's, whose Secrets the service
// may read, and whoever holds an authority's key may stand in for the service.
func boxServiceCAName(s *crewletaiv1alpha1.BoxServiceSettings) string {
	return "box-service-ca." + s.Namespace + "." + s.ServiceName
}

// boxServiceHost is the name the engines dial the service at.
func boxServiceHost(s *crewletaiv1alpha1.BoxServiceSettings) string {
	return s.ServiceName + "." + s.Namespace + ".svc"
}

// reconcileBoxServiceBinding grants the class's box service BoxRunnerRole in
// the Company's boxes namespace, and nowhere else. The service's
// ServiceAccount is named as its Service. A grant the API server refuses
// (the manager was given no right to bind the role) is reported, and holds
// nothing else back.
func (r *CompanyReconciler) reconcileBoxServiceBinding(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) (string, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return "", nil
	}
	s := &class.Spec.BoxService
	existing := &metav1.PartialObjectMetadata{}
	existing.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("RoleBinding"))
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: boxes, Name: boxServiceBindingName}, existing)
	switch {
	case err == nil && existing.Labels[managedByLabel] != FieldOwner:
		return fmt.Sprintf("RoleBinding %s/%s exists and is not the operator's, so it grants box service %s/%s "+
			"nothing; remove it to have the operator grant the service the Company's boxes namespace.",
			boxes, boxServiceBindingName, s.Namespace, s.ServiceName), nil
	case err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err):
		return "", fmt.Errorf("reading RoleBinding %s/%s: %w", boxes, boxServiceBindingName, err)
	}
	recorded, err := r.boxServiceGrant(ctx, r.APIReader, boxes)
	if err != nil {
		return "", err
	}
	if err := r.recordBoxServiceGrant(ctx, boxes, recorded, s.Namespace+"/"+s.ServiceName); err != nil {
		return "", err
	}
	binding := rbacv1ac.RoleBinding(boxServiceBindingName, boxes).
		WithLabels(labelsFor(c, componentBoxService)).
		WithRoleRef(rbacv1ac.RoleRef().WithAPIGroup(rbacv1.GroupName).WithKind("ClusterRole").WithName(BoxRunnerRole)).
		WithSubjects(rbacv1ac.Subject().WithKind(rbacv1.ServiceAccountKind).WithName(s.ServiceName).WithNamespace(s.Namespace))
	err = r.Apply(ctx, binding, client.FieldOwner(FieldOwner), client.ForceOwnership)
	if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
		return fmt.Sprintf("The operator could not grant box service %s/%s the Company's boxes namespace %s "+
			"(RoleBinding %s to ClusterRole %s), so it makes no box for the Company: %s Install the operator's "+
			"box service rights (the chart's sandboxd.enabled, or config/sandboxd) and the ClusterRole.",
			s.Namespace, s.ServiceName, boxes, boxServiceBindingName, BoxRunnerRole, ended(err.Error())), nil
	}
	return "", err
}

// boxServiceGrant reads the annotations of the boxes namespace through
// reader: nil where the namespace is gone, and every grant in it with it.
func (r *CompanyReconciler) boxServiceGrant(ctx context.Context, reader client.Reader, boxes string) (map[string]string, error) {
	ns := &metav1.PartialObjectMetadata{}
	ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	err := reader.Get(ctx, types.NamespacedName{Name: boxes}, ns)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading Namespace %s: %w", boxes, err)
	}
	if ns.Annotations == nil {
		return map[string]string{}, nil
	}
	return ns.Annotations, nil
}

// recordBoxServiceGrant records service as granted in the boxes namespace,
// or no grant for "", where its annotations as read say otherwise; nothing
// where the namespace is gone.
func (r *CompanyReconciler) recordBoxServiceGrant(
	ctx context.Context, boxes string, annotations map[string]string, service string,
) error {
	if annotations == nil || annotations[boxServiceGrantAnnotation] == service {
		return nil
	}
	value := any(service)
	if service == "" {
		value = nil
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"annotations": map[string]any{boxServiceGrantAnnotation: value}}})
	if err != nil {
		return err
	}
	ns := &metav1.PartialObjectMetadata{}
	ns.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Namespace"))
	ns.SetName(boxes)
	if err := r.Patch(ctx, ns, client.RawPatch(types.MergePatchType, patch), client.FieldOwner(FieldOwner)); err != nil {
		return fmt.Errorf("recording box service %q's grant on Namespace %s: %w", service, boxes, err)
	}
	return nil
}

// boxServiceWithdrawPoll is how soon a withdrawal is looked at again while
// what it removes is still there: a box's pod has a second to stop.
const boxServiceWithdrawPoll = 5 * time.Second

// grantLeft is what is left of a box service's grant the class no longer
// names: why it is not all gone, and how soon to look again; zero once gone.
type grantLeft struct {
	message string
	again   time.Duration
}

// withdrawBoxServiceGrant withdraws the grant of a box service the class no
// longer names from the Company's boxes namespace, and removes everything the
// service made there, and the grant's record once a fresh look finds none of
// it left. The record and the BoxServiceReported condition are kept until
// then: without either there is no grant to look for, which an install
// without the box service's rights would be refused.
func (r *CompanyReconciler) withdrawBoxServiceGrant(ctx context.Context, c *crewletaiv1alpha1.Company) (grantLeft, error) {
	boxes := c.Status.Namespaces.Boxes
	if boxes == "" {
		return grantLeft{}, nil
	}
	if meta.FindStatusCondition(c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported) == nil {
		// A class that never named a service is the common case, and the
		// cache answers it. A record the cache holds no copy of yet is
		// read on the reconcile its arrival brings (namespaceChanged).
		cached, err := r.boxServiceGrant(ctx, r.Client, boxes)
		if err != nil || cached[boxServiceGrantAnnotation] == "" {
			return grantLeft{}, err
		}
	}
	recorded, err := r.boxServiceGrant(ctx, r.APIReader, boxes)
	if err != nil || recorded == nil {
		return grantLeft{}, err
	}
	service := cmp.Or(recorded[boxServiceGrantAnnotation], "the class named")
	left, err := r.withdrawBoxService(ctx, boxes)
	switch {
	case apierrors.IsForbidden(err):
		return grantLeft{again: forbiddenRetry, message: fmt.Sprintf("The class names no box service, and the "+
			"operator may not remove what box service %s was granted in the Company's boxes namespace %s "+
			"(RoleBinding %s, and the service's pods and Secrets): %s It keeps the grant's record and tries "+
			"again every minute: give the manager its box service rights again (the chart's sandboxd.enabled, "+
			"or config/sandboxd).", service, boxes, boxServiceBindingName, ended(err.Error()))}, nil
	case err != nil:
		return grantLeft{}, err
	case len(left) > 0:
		return grantLeft{again: boxServiceWithdrawPoll, message: fmt.Sprintf("The class names no box service, "+
			"and the operator is removing what box service %s was granted and made in the Company's boxes "+
			"namespace %s; still there: %s", service, boxes, ended(strings.Join(left, ", ")))}, nil
	}
	return grantLeft{}, r.recordBoxServiceGrant(ctx, boxes, recorded, "")
}

// withdrawBoxService removes what a box service the class no longer names
// left in the Company's boxes namespace: the operator's grant first, so the
// service makes nothing there any more, then every pod and Secret it made,
// which nothing else would remove. It returns what a second look still
// finds there, a pod given its second to stop, say.
func (r *CompanyReconciler) withdrawBoxService(ctx context.Context, boxes string) ([]string, error) {
	if _, err := r.boxServiceLeft(ctx, boxes, true); err != nil {
		return nil, err
	}
	return r.boxServiceLeft(ctx, boxes, false)
}

// boxServiceLeft reads, from the API server, the operator's grant of a box
// service in the boxes namespace and every pod and Secret the service made
// there, deleting each where remove is set, and names them. A RoleBinding of
// the grant's name that is not the operator's is no grant of its own.
func (r *CompanyReconciler) boxServiceLeft(ctx context.Context, boxes string, remove bool) ([]string, error) {
	var left []string
	binding := &metav1.PartialObjectMetadata{}
	binding.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("RoleBinding"))
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: boxes, Name: boxServiceBindingName}, binding)
	switch {
	case err == nil && binding.Labels[managedByLabel] == FieldOwner:
		left = append(left, "RoleBinding "+boxServiceBindingName)
		uid := binding.UID
		if remove {
			if err := client.IgnoreNotFound(r.Delete(ctx, binding, client.Preconditions{UID: &uid})); err != nil {
				return nil, fmt.Errorf("deleting RoleBinding %s/%s: %w", boxes, boxServiceBindingName, err)
			}
		}
	case err != nil && !apierrors.IsNotFound(err):
		return nil, fmt.Errorf("reading RoleBinding %s/%s: %w", boxes, boxServiceBindingName, err)
	}
	for _, kind := range []string{"Pod", secretGVK.Kind} {
		list := &metav1.PartialObjectMetadataList{}
		list.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind(kind + "List"))
		if err := r.APIReader.List(ctx, list, client.InNamespace(boxes),
			client.MatchingLabels{managedByLabel: boxaccount.ManagedBy}); err != nil {
			return nil, fmt.Errorf("listing the box service's %ss in %s: %w", kind, boxes, err)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			left = append(left, kind+" "+obj.Name)
			if !remove {
				continue
			}
			obj.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind(kind))
			uid := obj.UID
			// A box's processes have the second the service gives them.
			opts := []client.DeleteOption{client.Preconditions{UID: &uid}}
			if kind == "Pod" {
				opts = append(opts, client.GracePeriodSeconds(1))
			}
			if err := client.IgnoreNotFound(r.Delete(ctx, obj, opts...)); err != nil {
				return nil, fmt.Errorf("deleting %s %s/%s of the box service: %w", kind, boxes, obj.Name, err)
			}
		}
	}
	return left, nil
}

// reconcileBoxServiceTLS keeps the service's authorities and its TLS Secret,
// and returns the authorities its certificate chains to, which every engine
// of the class is given. A TLS Secret of the name the operator did not make
// is the platform's own certificate, used as it is: its ca.crt is what the
// engines trust.
func (r *CompanyReconciler) reconcileBoxServiceTLS(ctx context.Context, class *crewletaiv1alpha1.EngineClass) ([]byte, error) {
	s := &class.Spec.BoxService
	tlsKey := types.NamespacedName{Namespace: s.Namespace, Name: boxServiceTLSName(s)}
	tls, err := r.readOperatorSecret(ctx, tlsKey)
	if err != nil {
		return nil, err
	}
	if tls != nil && tls.Labels[managedByLabel] != FieldOwner {
		if len(tls.Data[tlsCAKey]) == 0 {
			return nil, fmt.Errorf("the box service's certificate Secret %s is not the operator's and holds no %s "+
				"to give the engines", tlsKey, tlsCAKey)
		}
		return tls.Data[tlsCAKey], nil
	}
	caKey := types.NamespacedName{Namespace: r.OperatorNamespace, Name: boxServiceCAName(s)}
	cas, err := r.readOperatorSecret(ctx, caKey)
	if err != nil {
		return nil, err
	}
	if cas != nil && cas.Labels[managedByLabel] != FieldOwner {
		return nil, fmt.Errorf("the operator did not make Secret %s, where it keeps the box service's authorities", caKey)
	}
	now := time.Now()
	host := boxServiceHost(s)
	authorities, err := rotateBoxServiceAuthorities(dataOf(cas), boxServiceNames(host), now)
	if err != nil {
		return nil, err
	}
	// The authorities first: one the engines were given is never lost.
	if err := r.writeServiceSecret(ctx, caKey, cas, authorities); err != nil {
		return nil, err
	}
	issued, err := issueBoxServiceCert(dataOf(tls), authorities, host, now)
	if err != nil {
		return nil, err
	}
	if err := r.writeServiceSecret(ctx, tlsKey, tls, issued); err != nil {
		return nil, err
	}
	return issued[tlsCAKey], nil
}

// readOperatorSecret reads the Secret at key from the API server, nil where
// there is none.
func (r *CompanyReconciler) readOperatorSecret(ctx context.Context, key types.NamespacedName) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, key, secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading Secret %s: %w", key, err)
	}
	return secret, nil
}

// dataOf is secret's data, nil for no Secret.
func dataOf(secret *corev1.Secret) map[string][]byte {
	if secret == nil {
		return nil
	}
	return secret.Data
}

// writeServiceSecret creates the box service's Secret at key, or patches the
// one read at the version read, to hold exactly data; nothing where it does.
// It is the service's, which every company of the class names: no company's
// labels, so no company's deletion takes it.
func (r *CompanyReconciler) writeServiceSecret(
	ctx context.Context, key types.NamespacedName, existing *corev1.Secret, data map[string][]byte,
) error {
	var err error
	if existing == nil {
		labels := map[string]string{managedByLabel: FieldOwner, appNameLabel: "crewlet-sandboxd"}
		err = r.Create(ctx, &corev1.Secret{Namespace: key.Namespace, Name: key.Name, Labels: labels,
			Type: corev1.SecretTypeOpaque, Data: data}, client.FieldOwner(FieldOwner))
	} else {
		if maps.EqualFunc(existing.Data, data, bytes.Equal) {
			return nil
		}
		patched := existing.DeepCopy()
		patched.Data = data
		err = r.Patch(ctx, patched, client.MergeFromWithOptions(existing, client.MergeFromWithOptimisticLock{}),
			client.FieldOwner(FieldOwner))
	}
	if err != nil {
		return fmt.Errorf("writing Secret %s: %w", key, err)
	}
	return nil
}

// pemCertificate is the type of a certificate's PEM block.
const pemCertificate = "CERTIFICATE"

// boxServiceNames are the names the service's certificate holds, and the only
// ones its authorities may vouch for.
func boxServiceNames(host string) []string { return []string{host, host + ".cluster.local"} }

// authority is one certificate authority and its key.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// pem is a's certificate and key as the authorities' Secret holds them.
func (a *authority) pem() (cert, key []byte, err error) {
	der, err := x509.MarshalECPrivateKey(a.key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: pemCertificate, Bytes: a.cert.Raw}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}

// rotateBoxServiceAuthorities returns the authorities' Secret data for names
// as of now: the authority that issues, made where there is none, followed
// by the next one, made boxServiceCAAhead before the current one lapses,
// which takes its place once the current one cannot cover a whole
// certificate. The one it took the place of stays trusted, its key dropped,
// for boxServiceCertRenew: the service serves the certificate it issued
// until it reads the new one, and restarted engines trust only the bundle.
func rotateBoxServiceAuthorities(data map[string][]byte, names []string, now time.Time) (map[string][]byte, error) {
	current := parseAuthority(data[caCertKey], data[caKeyKey], names, now)
	next := parseAuthority(data[nextCertKey], data[nextKeyKey], names, now)
	previous, until := parsePreviousAuthority(data, names, now)
	if current == nil || now.Add(boxServiceCertValidity).After(current.cert.NotAfter) {
		if current != nil {
			previous, until = current.cert, now.Add(boxServiceCertRenew)
		}
		current, next = next, nil
	}
	var err error
	if current == nil {
		if current, err = newAuthority(names, now); err != nil {
			return nil, err
		}
	}
	if next == nil && now.Add(boxServiceCAAhead).After(current.cert.NotAfter) {
		if next, err = newAuthority(names, now); err != nil {
			return nil, err
		}
	}
	out := map[string][]byte{}
	if out[caCertKey], out[caKeyKey], err = current.pem(); err != nil {
		return nil, err
	}
	if next != nil {
		if out[nextCertKey], out[nextKeyKey], err = next.pem(); err != nil {
			return nil, err
		}
	}
	if previous != nil {
		out[previousCertKey] = pem.EncodeToMemory(&pem.Block{Type: pemCertificate, Bytes: previous.Raw})
		out[previousUntilKey] = []byte(until.UTC().Format(time.RFC3339))
	}
	return out, nil
}

// parsePreviousAuthority is the authority data holds as handed over from,
// and until when it is trusted; nil once that has passed, or where data
// holds none for names that is valid now.
func parsePreviousAuthority(data map[string][]byte, names []string, now time.Time) (*x509.Certificate, time.Time) {
	until, err := time.Parse(time.RFC3339, string(data[previousUntilKey]))
	if err != nil || !now.Before(until) {
		return nil, time.Time{}
	}
	cert := parseAuthorityCert(data[previousCertKey], names, now)
	if cert == nil {
		return nil, time.Time{}
	}
	return cert, until
}

// issueBoxServiceCert returns the service's TLS data for host as of now: the
// certificate data holds where the issuing authority of authorities signed it
// and it names host and lapses no sooner than boxServiceCertRenew, else one
// that authority issues again. Its ca.crt is every authority the engines are
// to trust: the issuing one, the next, and the one handed over from.
func issueBoxServiceCert(data, authorities map[string][]byte, host string, now time.Time) (map[string][]byte, error) {
	caCert, err := parseCert(authorities[caCertKey])
	if err != nil {
		return nil, err
	}
	caKey, err := parseKey(authorities[caKeyKey])
	if err != nil {
		return nil, err
	}
	trusted := slices.Concat(authorities[caCertKey], authorities[nextCertKey], authorities[previousCertKey])
	if leaf, err := parseCert(data[tlsCertKey]); err == nil && leaf.CheckSignatureFrom(caCert) == nil &&
		slices.Contains(leaf.DNSNames, host) && now.Add(boxServiceCertRenew).Before(leaf.NotAfter) {
		if _, err := parseKey(data[tlsKeyKey]); err == nil {
			return map[string][]byte{tlsCertKey: data[tlsCertKey], tlsKeyKey: data[tlsKeyKey], tlsCAKey: trusted}, nil
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     boxServiceNames(host),
		NotBefore:    now.Add(-time.Hour),
		// Never past its authority: a certificate is valid only while its
		// chain is.
		NotAfter:    minTime(now.Add(boxServiceCertValidity), caCert.NotAfter),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		tlsCertKey: pem.EncodeToMemory(&pem.Block{Type: pemCertificate, Bytes: der}),
		tlsKeyKey:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		tlsCAKey:   trusted,
	}, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// parseAuthority is the authority of certData and keyData, nil where they
// hold none for names alone, under constraintsFor, that is valid now.
func parseAuthority(certData, keyData []byte, names []string, now time.Time) *authority {
	cert := parseAuthorityCert(certData, names, now)
	if cert == nil {
		return nil
	}
	key, err := parseKey(keyData)
	if err != nil {
		return nil
	}
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pub.Equal(&key.PublicKey) {
		return nil
	}
	return &authority{cert: cert, key: key}
}

// parseAuthorityCert is the authority certificate of certData, nil where it
// holds none for names alone, under constraintsFor, that is valid now.
func parseAuthorityCert(certData []byte, names []string, now time.Time) *x509.Certificate {
	cert, err := parseCert(certData)
	if err != nil || !cert.IsCA || !now.Before(cert.NotAfter) || !constrainedTo(cert, names) {
		return nil
	}
	return cert
}

func parseCert(data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	return x509.ParseCertificate(block.Bytes)
}

func parseKey(data []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	return x509.ParseECPrivateKey(block.Bytes)
}

// everyIP is every IPv4 and IPv6 address, which an authority excludes.
var everyIP = []*net.IPNet{
	{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 32)},
	{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)},
}

// constrain holds template, an authority, to vouching for names alone: the
// engines add it to the authorities they trust every server by, so one that
// could vouch for another DNS name, any IP address, URI or mailbox would let
// whoever holds its key stand in for any server an engine dials. The empty
// constraint matches every URI host and mailbox domain.
func constrain(template *x509.Certificate, names []string) {
	template.PermittedDNSDomainsCritical = true
	template.PermittedDNSDomains = names
	template.ExcludedIPRanges = everyIP
	template.ExcludedURIDomains = []string{""}
	template.ExcludedEmailAddresses = []string{""}
}

// constrainedTo reports whether cert is constrained as constrain makes an
// authority for names.
func constrainedTo(cert *x509.Certificate, names []string) bool {
	want := &x509.Certificate{}
	constrain(want, names)
	return cert.PermittedDNSDomainsCritical && slices.Equal(cert.PermittedDNSDomains, want.PermittedDNSDomains) &&
		slices.EqualFunc(cert.ExcludedIPRanges, want.ExcludedIPRanges, func(a, b *net.IPNet) bool { return a.String() == b.String() }) &&
		slices.Equal(cert.ExcludedURIDomains, want.ExcludedURIDomains) &&
		slices.Equal(cert.ExcludedEmailAddresses, want.ExcludedEmailAddresses) &&
		len(cert.PermittedIPRanges)+len(cert.PermittedURIDomains)+len(cert.PermittedEmailAddresses)+
			len(cert.ExcludedDNSDomains) == 0
}

// newAuthority is a fresh self-signed authority, valid boxServiceCAValidity,
// that vouches for names alone (constrain).
func newAuthority(names []string, now time.Time) (*authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "crewlet box service authority"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(boxServiceCAValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	constrain(template, names)
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &authority{cert: cert, key: key}, nil
}

// BoxServiceCAKey is the key, in each engine pod's bootstrap Secret, of the
// authority the engine trusts its class's box service by: there, a new one
// changes the Secret's hash and so rolls the pods, which read it only at
// start.
const BoxServiceCAKey = "box-service-ca.crt"

// withBoxServiceCA gives an engine pod of a class with a box service the
// authority it trusts the service by, the BoxServiceCAKey of its bootstrap
// Secret alone, in a directory of its own that SSL_CERT_DIR adds to the
// system's (engineEnv).
func withBoxServiceCA(
	class *crewletaiv1alpha1.EngineClass, bootstrap string,
	spec *corev1ac.PodSpecApplyConfiguration, container *corev1ac.ContainerApplyConfiguration,
) {
	if !render.UsesBoxService(class) {
		return
	}
	spec.WithVolumes(corev1ac.Volume().WithName(boxServiceCAVolume).WithSecret(corev1ac.SecretVolumeSource().
		WithSecretName(bootstrap).
		WithItems(corev1ac.KeyToPath().WithKey(BoxServiceCAKey).WithPath(tlsCAKey)).
		WithDefaultMode(configFileMode)))
	container.WithVolumeMounts(corev1ac.VolumeMount().WithName(boxServiceCAVolume).
		WithMountPath(boxServiceCADir).WithReadOnly(true))
}

// boxServiceEgress admits an engine pod to its class's box service, in the
// service's namespace on its port, under networkPolicy Isolated; nothing for
// a class with none.
func boxServiceEgress(class *crewletaiv1alpha1.EngineClass) []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration {
	if !render.UsesBoxService(class) {
		return nil
	}
	s := &class.Spec.BoxService
	port := s.Port
	if port == 0 {
		port = render.DefaultBoxServicePort
	}
	return []*networkingv1ac.NetworkPolicyEgressRuleApplyConfiguration{
		networkingv1ac.NetworkPolicyEgressRule().
			WithPorts(networkingv1ac.NetworkPolicyPort().WithProtocol(corev1.ProtocolTCP).WithPort(intstr.FromInt32(port))).
			WithTo(networkingv1ac.NetworkPolicyPeer().WithNamespaceSelector(metav1ac.LabelSelector().
				WithMatchLabels(map[string]string{corev1.LabelMetadataName: s.Namespace}))),
	}
}

// readBoxServiceReport reads the service's report of the Company at
// account, false where there is none of it. A report of another UID is of an
// earlier Company of the name, and none of this one's.
func (r *CompanyReconciler) readBoxServiceReport(
	ctx context.Context, c *crewletaiv1alpha1.Company, account types.NamespacedName,
) (boxaccount.Report, bool, error) {
	cm := &corev1.ConfigMap{}
	err := r.APIReader.Get(ctx, account, cm)
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		return boxaccount.Report{}, false, fmt.Errorf("reading the box service's report %s: %w", account, err)
	}
	var report boxaccount.Report
	read := err == nil && cm.Labels[boxaccount.ReportLabel] == boxaccount.LabelValue &&
		json.Unmarshal([]byte(cm.Data[boxaccount.ReportKey]), &report) == nil && !report.ReportedAt.IsZero() &&
		report.UID == string(c.UID)
	return report, read, nil
}

// reportBoxService copies the service's report of the Company onto its
// status, and says on BoxServiceReported whether it is fresh, or why there
// is none: a grant the operator could not make (notBound), or a service
// that wrote none lately. Neither holds anything back.
func reportBoxService(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, account types.NamespacedName,
	notBound string, report *boxaccount.Report, read bool,
) {
	if read {
		c.Status.BoxService = crewletaiv1alpha1.BoxServiceStatus{
			ReportedAt: &metav1.Time{Time: report.ReportedAt},
			Boxes:      count32(report.Boxes), Paused: count32(report.Paused), MaxBoxes: count32(report.MaxBoxes),
			BoxesMade: count64(report.BoxesMade), AtCapacity: count64(report.AtCapacity),
			BoxSeconds: count64(report.BoxSeconds),
		}
	}
	s := &class.Spec.BoxService
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxServiceReported, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonBoxServiceNotReporting, ObservedGeneration: c.Generation,
	}
	switch {
	case notBound != "":
		condition.Reason, condition.Message = crewletaiv1alpha1.ReasonBoxServiceNotBound, notBound
	case !read:
		condition.Message = fmt.Sprintf("Box service %s/%s has written no report of the Company (ConfigMap %s): it is "+
			"not running, or does not serve the Company's account yet.", s.Namespace, s.ServiceName, account)
	case time.Since(report.ReportedAt) > boxServiceReportStale:
		condition.Message = fmt.Sprintf("Box service %s/%s last reported the Company at %s, and reports every account "+
			"every 30 seconds while it runs.", s.Namespace, s.ServiceName, report.ReportedAt.UTC().Format(time.RFC3339))
	default:
		condition.Status = metav1.ConditionTrue
		condition.Reason = crewletaiv1alpha1.ReasonBoxServiceReporting
		condition.Message = fmt.Sprintf("Box service %s/%s serves the Company: %d of its %d boxes now.",
			s.Namespace, s.ServiceName, report.Boxes, report.MaxBoxes)
	}
	meta.SetStatusCondition(&c.Status.Conditions, condition)
}

// count32 and count64 are a count the service wrote as the status holds it:
// never below the fields' minimum of 0, nor past what an int32 holds. The
// service writes the report, and one value the API server refuses would
// fail every write of the Company's status.
func count32[T int | int32](n T) *int32 { return new(int32(min(max(int64(n), 0), math.MaxInt32))) }

func count64(n int64) *int64 { return new(max(n, 0)) }

// clearBoxServiceStatus removes what a class's box service reported, where
// the class names none, and says on BoxServiceReported why its grant is not
// all withdrawn yet, where it is not.
func clearBoxServiceStatus(c *crewletaiv1alpha1.Company, left grantLeft) {
	c.Status.BoxService = crewletaiv1alpha1.BoxServiceStatus{}
	if left.message == "" {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionBoxServiceReported)
		return
	}
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionBoxServiceReported, Status: metav1.ConditionFalse,
		Reason: crewletaiv1alpha1.ReasonBoxServiceNotWithdrawn, Message: left.message, ObservedGeneration: c.Generation,
	})
}
